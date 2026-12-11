package audio

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/store"
)

const (
	VoiceprintEnabledKey    = "plugin:voiceprint:enabled"
	SileroVADModelName      = "silero_vad.onnx"
	SpeakerModelName        = "3dspeaker_speech_campplus_sv_zh-cn_16k-common.onnx"
	SherpaWinRuntimeURL     = "https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.3/sherpa-onnx-v2.0.3-win-x64-shared-MT-Release-no-tts-lib.tar.bz2"
	SileroVADModelURL       = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx"
	SpeakerModelURL         = "https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/3dspeaker_speech_campplus_sv_zh-cn_16k-common.onnx"
	sherpaPrimaryWinDLLName = "sherpa-onnx-c-api.dll"
)

// ErrVoiceprintNotReady indicates the speaker embedding engine is not enabled or loaded.
var ErrVoiceprintNotReady = errors.New("本地声纹识别引擎未就绪。")

// VoiceprintEngine abstracts native Silero VAD + CAM++ speaker embedding inference.
type VoiceprintEngine interface {
	NewVAD(opts VADConfig) (VADSession, error)
	ExtractEmbedding(pcm16 []byte) ([]float32, error)
	EmbeddingDim() int
	Close()
}

// VoiceprintEngineLoader constructs a VoiceprintEngine from local asset paths (injectable in tests).
type VoiceprintEngineLoader func(runtimeDir, vadModelPath, speakerModelPath string) (VoiceprintEngine, error)

// VoiceprintManager downloads, loads, and manages the local Silero VAD + 3D-Speaker CAM++ engine.
type VoiceprintManager struct {
	store       *store.Store
	resourceDir string
	runtimeDir  string
	modelDir    string
	dllPath     string
	vadPath     string
	speakerPath string
	httpClient  *http.Client
	appCtx      context.Context
	loader      VoiceprintEngineLoader

	mu            sync.RWMutex
	cancel        context.CancelFunc
	workerRunning bool
	workerWg      sync.WaitGroup
	engine        VoiceprintEngine
	state         string // disabled, installing, ready, error
	errText       string
	progress      *float64
	enabled       bool
}

func newVoiceprintManager(opts Options, r2t2ResourceDir string, appCtx context.Context) *VoiceprintManager {
	resDir := strings.TrimSpace(opts.VoiceprintDir)
	if resDir == "" {
		if env := strings.TrimSpace(os.Getenv("ASTRORDER_VOICEPRINT_DIR")); env != "" {
			resDir = env
		} else if r2t2ResourceDir != "" {
			resDir = filepath.Join(filepath.Dir(r2t2ResourceDir), "voiceprint")
		} else {
			resDir = filepath.Join(os.TempDir(), "astrorder-voiceprint")
		}
	}

	runtimeDir := filepath.Join(resDir, "runtime")
	modelDir := filepath.Join(resDir, "models")
	loader := opts.VoiceprintLoader
	if loader == nil {
		loader = loadNativeVoiceprintEngine
	}

	m := &VoiceprintManager{
		store:       opts.Store,
		resourceDir: resDir,
		runtimeDir:  runtimeDir,
		modelDir:    modelDir,
		dllPath:     filepath.Join(runtimeDir, sherpaPrimaryWinDLLName),
		vadPath:     filepath.Join(modelDir, SileroVADModelName),
		speakerPath: filepath.Join(modelDir, SpeakerModelName),
		httpClient:  opts.HTTPClient,
		appCtx:      appCtx,
		loader:      loader,
		state:       "disabled",
	}

	if enabled, err := m.readEnabled(appCtx); err == nil {
		m.enabled = enabled
	}
	return m
}

func (m *VoiceprintManager) readEnabled(ctx context.Context) (bool, error) {
	if m.store == nil {
		return false, nil
	}
	pref, err := m.store.GetPreference(ctx, VoiceprintEnabledKey)
	if err != nil {
		return false, err
	}
	if !pref.Exists || pref.Value == nil {
		return false, nil
	}
	b, ok := pref.Value.(bool)
	return b && ok, nil
}

func (m *VoiceprintManager) persistEnabled(ctx context.Context, val bool) error {
	if m.store == nil {
		return nil
	}
	return m.store.SetPreference(ctx, VoiceprintEnabledKey, val, true)
}

func (m *VoiceprintManager) assetsAvailable() bool {
	modelsReady := fileExists(m.vadPath) && fileExists(m.speakerPath)
	if runtime.GOOS == "windows" {
		return modelsReady && fileExists(m.dllPath)
	}
	return modelsReady
}

// Restore loads the local voiceprint engine on app startup if previously enabled
// and local files are already present (never triggering implicit downloads).
func (m *VoiceprintManager) Restore(ctx context.Context) error {
	m.mu.RLock()
	en := m.enabled
	m.mu.RUnlock()

	// Also auto-load silently if assets were pre-installed on disk even before first toggle.
	if !en && !m.assetsAvailable() {
		return nil
	}
	if !m.assetsAvailable() {
		m.mu.Lock()
		m.state = "error"
		m.errText = "本地声纹模型资源未下载，请在会议设置中启用以下载（约 35 MB）。"
		m.mu.Unlock()
		return errors.New(m.errText)
	}
	return m.Enable(false, false)
}

func (m *VoiceprintManager) Enable(wait bool, persist bool) error {
	if m.appCtx.Err() != nil {
		return errors.New("服务已关闭。")
	}

	m.mu.Lock()
	if persist {
		if err := m.persistEnabled(m.appCtx, true); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("保存配置失败: %w", err)
		}
	}
	m.enabled = true
	if m.engine != nil && m.state == "ready" {
		m.mu.Unlock()
		return nil
	}
	if m.workerRunning {
		m.mu.Unlock()
		if wait {
			m.workerWg.Wait()
			m.mu.RLock()
			defer m.mu.RUnlock()
			if m.state == "ready" {
				return nil
			}
			if m.errText != "" {
				return errors.New(m.errText)
			}
			return errors.New("本地声纹引擎初始化失败。")
		}
		return nil
	}

	ctx, cancel := context.WithCancel(m.appCtx)
	m.cancel = cancel
	m.state = "installing"
	m.errText = ""
	prog := 0.0
	m.progress = &prog
	m.workerRunning = true
	m.workerWg.Add(1)
	m.mu.Unlock()

	readyCh := make(chan error, 1)
	go m.initWorker(ctx, readyCh)

	if wait {
		return <-readyCh
	}
	return nil
}

func (m *VoiceprintManager) Disable() error {
	m.mu.Lock()
	if err := m.persistEnabled(m.appCtx, false); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("保存配置失败: %w", err)
	}
	m.enabled = false
	if m.cancel != nil {
		m.cancel()
	}
	eng := m.engine
	m.engine = nil
	m.state = "disabled"
	m.errText = ""
	m.progress = nil
	m.mu.Unlock()

	m.workerWg.Wait()
	if eng != nil {
		eng.Close()
	}
	return nil
}

func (m *VoiceprintManager) Close() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	eng := m.engine
	m.engine = nil
	m.state = "disabled"
	m.mu.Unlock()

	m.workerWg.Wait()
	if eng != nil {
		eng.Close()
	}
}

func (m *VoiceprintManager) IsReady() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state == "ready" && m.engine != nil
}

// NewVAD returns a neural Silero VAD session if loaded, or transparently falls back
// to AdaptiveVAD so speech segmentation always works cleanly. Both are wrapped in
// boundedVADSession so continuous monologues never stall or overflow VAD buffers.
func (m *VoiceprintManager) NewVAD(cfg VADConfig) (VADSession, bool) {
	if m != nil {
		m.mu.RLock()
		eng := m.engine
		ready := m.state == "ready"
		m.mu.RUnlock()
		if ready && eng != nil {
			if vad, err := eng.NewVAD(cfg); err == nil && vad != nil {
				return NewBoundedVAD(vad, cfg), true
			}
		}
	}
	return NewBoundedVAD(NewAdaptiveVAD(cfg), cfg), false
}

// ExtractEmbedding extracts an L2-normalized speaker embedding vector from 16kHz mono PCM16.
func (m *VoiceprintManager) ExtractEmbedding(pcm16 []byte) ([]float32, error) {
	if m == nil {
		return nil, ErrVoiceprintNotReady
	}
	m.mu.RLock()
	eng := m.engine
	ready := m.state == "ready"
	m.mu.RUnlock()
	if !ready || eng == nil {
		return nil, ErrVoiceprintNotReady
	}
	return eng.ExtractEmbedding(pcm16)
}

func (m *VoiceprintManager) Status(profileCount int) map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()

	res := map[string]any{
		"id":                     "sherpa-voiceprint",
		"name":                   "本地声纹与神经 VAD",
		"enabled":                m.enabled,
		"state":                  m.state,
		"available":              m.assetsAvailable(),
		"progress":               m.progress,
		"error":                  nil,
		"vad_model":              SileroVADModelName,
		"model":                  SpeakerModelName,
		"profile_count":          profileCount,
		"system_audio_supported": isSystemAudioCaptureSupported(),
	}
	if m.errText != "" {
		res["error"] = m.errText
	}
	return res
}

func (m *VoiceprintManager) initWorker(ctx context.Context, readyCh chan<- error) {
	defer func() {
		m.mu.Lock()
		m.workerRunning = false
		m.mu.Unlock()
		m.workerWg.Done()
	}()

	finishErr := func(err error) {
		m.mu.Lock()
		if !m.enabled || ctx.Err() != nil {
			m.state = "disabled"
			m.errText = ""
		} else {
			m.state = "error"
			m.errText = err.Error()
		}
		m.progress = nil
		m.mu.Unlock()
		readyCh <- err
	}

	if err := m.ensureAssets(ctx); err != nil {
		finishErr(err)
		return
	}

	if ctx.Err() != nil {
		finishErr(ctx.Err())
		return
	}

	eng, err := m.loader(m.runtimeDir, m.vadPath, m.speakerPath)
	if err != nil {
		finishErr(err)
		return
	}

	m.mu.Lock()
	if !m.enabled || ctx.Err() != nil {
		m.state = "disabled"
		m.errText = ""
		m.progress = nil
		m.mu.Unlock()
		eng.Close()
		readyCh <- errors.New("初始化已取消。")
		return
	}
	if m.engine != nil {
		m.engine.Close()
	}
	m.engine = eng
	m.state = "ready"
	m.errText = ""
	m.progress = nil
	m.mu.Unlock()
	readyCh <- nil
}

func (m *VoiceprintManager) ensureAssets(ctx context.Context) error {
	if m.assetsAvailable() {
		return nil
	}
	if err := os.MkdirAll(m.runtimeDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(m.modelDir, 0o755); err != nil {
		return err
	}

	// Reuse R2T2 network mirror/proxy resolution logic.
	helper := &LocalR2T2Manager{store: m.store, httpClient: m.httpClient}
	netCfg := helper.resolveDownloadNetworkConfig(ctx)
	dlClient, err := helper.buildDownloadClient(netCfg)
	if err != nil {
		return err
	}

	resolveGH := func(rawURL string) []string {
		var out []string
		if mirrored := applyGitHubMirror(rawURL, netCfg.GitHubMirror); mirrored != "" {
			out = append(out, mirrored)
		}
		if isChinaMirrorSetting(netCfg.Mirror) {
			out = append(out, DefaultCNGitHubProxy+"/"+rawURL)
		}
		out = append(out, rawURL)
		return dedupeURLs(out)
	}

	type dlTask struct {
		urls   []string
		target string
	}
	var tasks []dlTask
	runtimeArchive := filepath.Join(m.resourceDir, "sherpa-runtime.tar.bz2")

	if runtime.GOOS == "windows" && !fileExists(m.dllPath) {
		tasks = append(tasks, dlTask{urls: resolveGH(SherpaWinRuntimeURL), target: runtimeArchive})
	}
	if !fileExists(m.vadPath) {
		tasks = append(tasks, dlTask{urls: resolveGH(SileroVADModelURL), target: m.vadPath})
	}
	if !fileExists(m.speakerPath) {
		tasks = append(tasks, dlTask{urls: resolveGH(SpeakerModelURL), target: m.speakerPath})
	}

	total := len(tasks)
	for i, task := range tasks {
		if err := m.downloadCandidates(ctx, dlClient, task.urls, task.target, i, total); err != nil {
			return err
		}
	}

	if runtime.GOOS == "windows" && fileExists(runtimeArchive) && !fileExists(m.dllPath) {
		if err := extractTarBz2SharedLibs(runtimeArchive, m.runtimeDir); err != nil {
			return fmt.Errorf("解压声纹运行时失败: %w", err)
		}
		_ = os.Remove(runtimeArchive)
	}

	if !m.assetsAvailable() {
		return errors.New("本地声纹识别引擎资源不完整。")
	}
	return nil
}

func (m *VoiceprintManager) downloadCandidates(ctx context.Context, client *http.Client, urls []string, target string, index, total int) error {
	var lastErr error
	for _, u := range urls {
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
		err := m.downloadOne(ctx, client, u, target, index, total)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("未配置有效的声纹模型下载地址。")
}

func (m *VoiceprintManager) downloadOne(ctx context.Context, client *http.Client, targetURL, target string, index, total int) error {
	part := target + ".part"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Astrorder/0.1")

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
		return fmt.Errorf("download error (%s): %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d for %s", resp.StatusCode, targetURL)
	}

	out, err := os.Create(part)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = out.Close()
			_ = os.Remove(part)
		}
	}()

	buf := make([]byte, 256*1024)
	var received int64
	for {
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				return wErr
			}
			received += int64(n)
			var frac float64
			if resp.ContentLength > 0 {
				frac = float64(received) / float64(resp.ContentLength)
			}
			p := (float64(index) + frac) / float64(total)
			m.mu.Lock()
			m.progress = &p
			m.mu.Unlock()
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(part, target); err != nil {
		_ = os.Remove(part)
		return err
	}
	done = true
	return nil
}

// extractTarBz2SharedLibs extracts .dll/.dylib/.so files flat into destDir.
func extractTarBz2SharedLibs(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	tr := tar.NewReader(bzip2.NewReader(f))
	extracted := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		lower := strings.ToLower(base)
		if !strings.HasSuffix(lower, ".dll") && !strings.HasSuffix(lower, ".dylib") && !strings.Contains(lower, ".so") {
			continue
		}
		if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			continue
		}
		dstPath := filepath.Join(destDir, base)
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		extracted++
	}
	if extracted == 0 {
		return errors.New("压缩包内未找到声纹运行时动态库")
	}
	return nil
}
