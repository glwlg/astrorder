package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	audioTranscodeCacheDirName = ".audio-wav-cache"
	audioTranscodeTimeout      = 120 * time.Second
)

type transcodeCall struct {
	done chan struct{}
	path string
	err  error
}

// audioTranscoder converts non-WAV audio blobs into cached stereo 44.1kHz WAV files
// via ffmpeg, keyed by source path + file size + mtime with singleflight deduplication
// and atomic temp-file rename so concurrent readers never observe partial WAVs.
type audioTranscoder struct {
	cacheDir  string
	lookPath  func(string) (string, error)
	runFFmpeg func(ctx context.Context, ffmpegBin, srcPath, dstPath string) error

	mu       sync.Mutex
	inflight map[string]*transcodeCall
}

func newAudioTranscoder(cacheDir string) *audioTranscoder {
	return &audioTranscoder{
		cacheDir:  cacheDir,
		lookPath:  exec.LookPath,
		runFFmpeg: defaultRunFFmpegToWAV,
		inflight:  make(map[string]*transcodeCall),
	}
}

func defaultRunFFmpegToWAV(ctx context.Context, ffmpegBin, srcPath, dstPath string) error {
	cmd := exec.CommandContext(ctx, ffmpegBin,
		"-hide_banner", "-loglevel", "error",
		"-y",
		"-i", srcPath,
		"-vn",
		"-ac", "2",
		"-ar", "44100",
		"-f", "wav",
		dstPath,
	)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail != "" {
			return fmt.Errorf("ffmpeg: %s", detail)
		}
		return err
	}
	return nil
}

func isAudioAttachmentForTranscode(name, mediaType string) bool {
	mt := normalizeMediaType(mediaType)
	if strings.HasPrefix(mt, "audio/") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".wav", ".wave", ".mp3", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".webm", ".flac", ".amr", ".wma", ".aiff", ".aif", ".caf":
		return true
	case ".mp4":
		return mt == "" || mt == "audio/mp4" || mt == "application/octet-stream" || mt == "video/mp4"
	default:
		return false
	}
}

func isRIFFWAVHeader(b []byte) bool {
	return len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

func isRIFFWAVFile(f *os.File) bool {
	if f == nil {
		return false
	}
	var hdr [12]byte
	n, _ := f.ReadAt(hdr[:], 0)
	return isRIFFWAVHeader(hdr[:n])
}

// isNativePCMWAVFile reports whether f is a RIFF/WAVE container with standard
// PCM (tag 1) or IEEE float (tag 3) encoding that MyGo's pure-Go decoder plays directly.
func isNativePCMWAVFile(f *os.File) bool {
	if !isRIFFWAVFile(f) {
		return false
	}
	var buf [4096]byte
	n, _ := f.ReadAt(buf[:], 0)
	if n < 36 {
		return false
	}
	off := 12
	for off+8 <= n {
		chunkID := string(buf[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(buf[off+4 : off+8]))
		off += 8
		if chunkID == "fmt " {
			if chunkSize < 16 || off+16 > n {
				return false
			}
			tag := binary.LittleEndian.Uint16(buf[off : off+2])
			bits := int(binary.LittleEndian.Uint16(buf[off+14 : off+16]))
			if tag == 0xfffe && chunkSize >= 40 && off+26 <= n {
				tag = binary.LittleEndian.Uint16(buf[off+24 : off+26])
			}
			return (tag == 1 && bits >= 8 && bits <= 32 && bits%8 == 0) ||
				(tag == 3 && (bits == 32 || bits == 64))
		}
		if chunkSize < 0 {
			return false
		}
		off += chunkSize + (chunkSize & 1)
	}
	return false
}

func isValidCachedWAV(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 44 {
		return false
	}
	return isRIFFWAVFile(f)
}

func wavDownloadFilename(name string) string {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "audio.wav"
	}
	ext := filepath.Ext(clean)
	if strings.EqualFold(ext, ".wav") {
		return clean
	}
	stem := strings.TrimSuffix(clean, ext)
	if stem == "" {
		stem = "audio"
	}
	return stem + ".wav"
}

func (t *audioTranscoder) cacheKey(srcPath string, info os.FileInfo) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", srcPath, info.Size(), info.ModTime().UnixNano())))
	return hex.EncodeToString(sum[:16])
}

// TranscodeToWAV returns the path of a cached stereo 44.1kHz WAV file for srcPath,
// invoking ffmpeg once per unique (path, size, mtime) and publishing atomically.
func (t *audioTranscoder) TranscodeToWAV(ctx context.Context, srcPath string, info os.FileInfo) (string, error) {
	if t == nil || strings.TrimSpace(t.cacheDir) == "" {
		return "", &Error{Status: http.StatusInternalServerError, Detail: "Audio transcode cache is not configured"}
	}
	key := t.cacheKey(srcPath, info)
	cachePath := filepath.Join(t.cacheDir, key+".wav")

	// Fast path: already transcoded and valid on disk.
	if isValidCachedWAV(cachePath) {
		return cachePath, nil
	}

	t.mu.Lock()
	if isValidCachedWAV(cachePath) {
		t.mu.Unlock()
		return cachePath, nil
	}
	if existing, ok := t.inflight[key]; ok {
		t.mu.Unlock()
		select {
		case <-existing.done:
			return existing.path, existing.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &transcodeCall{done: make(chan struct{})}
	t.inflight[key] = call
	t.mu.Unlock()

	outPath, err := t.transcodeOnce(ctx, srcPath, cachePath)

	t.mu.Lock()
	call.path = outPath
	call.err = err
	close(call.done)
	delete(t.inflight, key)
	t.mu.Unlock()

	return outPath, err
}

func (t *audioTranscoder) transcodeOnce(ctx context.Context, srcPath, cachePath string) (string, error) {
	lookPath := t.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	ffmpegBin, err := lookPath("ffmpeg")
	if err != nil {
		return "", &Error{
			Status: http.StatusNotImplemented,
			Detail: "本机未安装 ffmpeg，暂无法实时转码该音频格式为 WAV",
			Err:    err,
		}
	}

	if err := os.MkdirAll(t.cacheDir, 0o700); err != nil {
		return "", &Error{Status: http.StatusInternalServerError, Detail: "Failed to create audio transcode cache directory", Err: err}
	}

	tmpFile, err := os.CreateTemp(t.cacheDir, ".transcode-*.wav.tmp")
	if err != nil {
		return "", &Error{Status: http.StatusInternalServerError, Detail: "Failed to allocate temporary WAV file", Err: err}
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	// Detach from a single caller's cancellation when sharing inflight work, while bounding total runtime.
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), audioTranscodeTimeout)
	defer cancel()

	runner := t.runFFmpeg
	if runner == nil {
		runner = defaultRunFFmpegToWAV
	}
	if err := runner(runCtx, ffmpegBin, srcPath, tmpPath); err != nil {
		var attErr *Error
		if errors.As(err, &attErr) {
			return "", attErr
		}
		return "", &Error{
			Status: http.StatusUnprocessableEntity,
			Detail: "音频实时转码 WAV 失败：" + err.Error(),
			Err:    err,
		}
	}

	if !isValidCachedWAV(tmpPath) {
		return "", &Error{
			Status: http.StatusUnprocessableEntity,
			Detail: "音频实时转码失败：未生成有效的 WAV 文件",
		}
	}

	if err := atomicPublishWAV(tmpPath, cachePath); err != nil {
		return "", &Error{Status: http.StatusInternalServerError, Detail: "Failed to publish transcoded WAV file", Err: err}
	}
	keepTmp = true
	return cachePath, nil
}

func atomicPublishWAV(tmpPath, cachePath string) error {
	if err := os.Rename(tmpPath, cachePath); err == nil {
		return nil
	} else {
		// On Windows, Rename fails if cachePath already exists; if a valid file is already there, reuse it.
		if isValidCachedWAV(cachePath) {
			_ = os.Remove(tmpPath)
			return nil
		}
		_ = os.Remove(cachePath)
		if retryErr := os.Rename(tmpPath, cachePath); retryErr == nil {
			return nil
		}
		return err
	}
}

func (h *Handler) serveTranscodedAudio(
	response http.ResponseWriter,
	request *http.Request,
	canonical, name, mediaType string,
	info os.FileInfo,
	file *os.File,
	reqFormat string,
) error {
	if reqFormat != "wav" {
		return &Error{Status: http.StatusBadRequest, Detail: "不支持的音频目标格式：" + reqFormat}
	}
	alreadyWAV := isNativePCMWAVFile(file)
	if !alreadyWAV && !isRIFFWAVFile(file) && !isAudioAttachmentForTranscode(name, mediaType) {
		return &Error{Status: http.StatusUnsupportedMediaType, Detail: "仅支持对音频附件执行 WAV 转码"}
	}

	wavName := wavDownloadFilename(name)
	disposition := "inline"
	if request.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}

	if alreadyWAV {
		response.Header().Set("Content-Type", "audio/wav")
		response.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": wavName}))
		response.Header().Set("X-Astrorder-Audio-Transcoded", "passthrough")
		http.ServeContent(response, request, wavName, info.ModTime(), file)
		return nil
	}

	if h.transcoder == nil {
		return &Error{Status: http.StatusNotImplemented, Detail: "音频转码服务未初始化"}
	}
	cachePath, err := h.transcoder.TranscodeToWAV(request.Context(), canonical, info)
	if err != nil {
		return err
	}

	wavFile, err := os.Open(cachePath)
	if err != nil {
		return &Error{Status: http.StatusInternalServerError, Detail: "Failed to open transcoded WAV file", Err: err}
	}
	defer wavFile.Close()
	wavInfo, err := wavFile.Stat()
	if err != nil || !wavInfo.Mode().IsRegular() {
		return &Error{Status: http.StatusInternalServerError, Detail: "Failed to inspect transcoded WAV file", Err: err}
	}

	response.Header().Set("Content-Type", "audio/wav")
	response.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": wavName}))
	response.Header().Set("X-Astrorder-Audio-Transcoded", "wav")
	http.ServeContent(response, request, wavName, wavInfo.ModTime(), wavFile)
	return nil
}
