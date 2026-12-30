package attachments

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func synthPCM16WAV(sampleRate, channels, durationMs int) []byte {
	numFrames := sampleRate * durationMs / 1000
	dataLen := numFrames * channels * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataLen))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*channels*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataLen))
	for i := 0; i < numFrames; i++ {
		s := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
		for ch := 0; ch < channels; ch++ {
			_ = binary.Write(&buf, binary.LittleEndian, s)
		}
	}
	return buf.Bytes()
}

func encodeAudioFixtureWithFFmpeg(t *testing.T, ext string, extraArgs ...string) []byte {
	t.Helper()
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "in.wav")
	outPath := filepath.Join(dir, "out"+ext)
	if err := os.WriteFile(wavPath, synthPCM16WAV(16000, 1, 500), 0o600); err != nil {
		t.Fatalf("write seed wav: %v", err)
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", wavPath}
	args = append(args, extraArgs...)
	args = append(args, outPath)
	cmd := exec.Command(ffmpegBin, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not encode %s fixture: %v (%s)", ext, err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(outPath)
	if err != nil || len(raw) == 0 {
		t.Fatalf("read encoded %s fixture: err=%v len=%d", ext, err, len(raw))
	}
	return raw
}

func TestAttachmentAudioTranscodeMP3CacheRangeAndDefaultIntact(t *testing.T) {
	mp3Bytes := encodeAudioFixtureWithFFmpeg(t, ".mp3", "-c:a", "libmp3lame", "-b:a", "64k")

	root := t.TempDir()
	st := &memoryStore{rows: make(map[string]map[string]any)}
	rawHandler, err := NewHandler(Options{
		Authorizer:   allowBrowser{},
		Store:        st,
		Root:         root,
		MaxSize:      8 << 20,
		AllowedTypes: []string{"audio/mpeg", "audio/wav", "audio/mp4", "audio/ogg", "audio/flac", "audio/webm", "audio/aac", "text/plain"},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)

	var ffmpegCalls atomic.Int32
	realRunner := h.transcoder.runFFmpeg
	h.transcoder.runFFmpeg = func(ctx context.Context, ffmpegBin, srcPath, dstPath string) error {
		ffmpegCalls.Add(1)
		return realRunner(ctx, ffmpegBin, srcPath, dstPath)
	}

	// Upload MP3 attachment
	upResp := httptest.NewRecorder()
	h.ServeHTTP(upResp, multipartRequest(t, "weekly-sync.mp3", "audio/mpeg", mp3Bytes, ""))
	if upResp.Code != http.StatusCreated {
		t.Fatalf("upload mp3=%d %s", upResp.Code, upResp.Body.String())
	}
	var up map[string]any
	if err := json.Unmarshal(upResp.Body.Bytes(), &up); err != nil {
		t.Fatal(err)
	}
	id := up["id"].(string)

	// 1. Default GET without format=wav MUST stream original MP3 & support Range untouched!
	origResp := httptest.NewRecorder()
	h.ServeHTTP(origResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id, nil))
	if origResp.Code != http.StatusOK || origResp.Header().Get("Content-Type") != "audio/mpeg" || !bytes.Equal(origResp.Body.Bytes(), mp3Bytes) {
		t.Fatalf("default mp3 download failed: code=%d ct=%q len=%d want=%d", origResp.Code, origResp.Header().Get("Content-Type"), origResp.Body.Len(), len(mp3Bytes))
	}
	rangeOrigReq := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id, nil)
	rangeOrigReq.Header.Set("Range", "bytes=0-15")
	rangeOrigResp := httptest.NewRecorder()
	h.ServeHTTP(rangeOrigResp, rangeOrigReq)
	if rangeOrigResp.Code != http.StatusPartialContent || !bytes.Equal(rangeOrigResp.Body.Bytes(), mp3Bytes[:16]) {
		t.Fatalf("default mp3 range failed: code=%d len=%d", rangeOrigResp.Code, rangeOrigResp.Body.Len())
	}
	if ffmpegCalls.Load() != 0 {
		t.Fatalf("expected 0 ffmpeg calls on default streaming, got %d", ffmpegCalls.Load())
	}

	// 2. Concurrent GET ?format=wav requests deduplicate via singleflight + atomic rename and return identical valid 44.1kHz stereo WAV!
	const concurrency = 4
	var wg sync.WaitGroup
	bodies := make([][]byte, concurrency)
	codes := make([]int, concurrency)
	cts := make([]string, concurrency)
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		i := i
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"?format=wav", nil))
			codes[i] = rec.Code
			cts[i] = rec.Header().Get("Content-Type")
			bodies[i] = append([]byte(nil), rec.Body.Bytes()...)
		}()
	}
	wg.Wait()

	for i := 0; i < concurrency; i++ {
		if codes[i] != http.StatusOK || cts[i] != "audio/wav" {
			t.Fatalf("worker %d: code=%d ct=%q body=%q", i, codes[i], cts[i], string(bodies[i]))
		}
		if len(bodies[i]) <= 44 || !isRIFFWAVHeader(bodies[i]) {
			t.Fatalf("worker %d: invalid WAV header len=%d", i, len(bodies[i]))
		}
		if i > 0 && !bytes.Equal(bodies[i], bodies[0]) {
			t.Fatalf("worker %d WAV bytes differed from worker 0 (%d vs %d)", i, len(bodies[i]), len(bodies[0]))
		}
	}
	if got := ffmpegCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 ffmpeg invocation across %d concurrent requests, got %d", concurrency, got)
	}

	// Verify WAV header is stereo (2 ch) 44100 Hz
	wav := bodies[0]
	channels := binary.LittleEndian.Uint16(wav[22:24])
	sampleRate := binary.LittleEndian.Uint32(wav[24:28])
	if channels != 2 || sampleRate != 44100 {
		t.Fatalf("expected 2ch 44100Hz WAV, got %dch %dHz", channels, sampleRate)
	}

	// 3. Subsequent replay hits mtime+size cache (0 new ffmpeg calls) AND supports Range!
	replayReq := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"?format=wav", nil)
	replayReq.Header.Set("Range", "bytes=0-43")
	replayResp := httptest.NewRecorder()
	h.ServeHTTP(replayResp, replayReq)
	if replayResp.Code != http.StatusPartialContent || !bytes.Equal(replayResp.Body.Bytes(), wav[:44]) {
		t.Fatalf("cached wav range failed: code=%d len=%d", replayResp.Code, replayResp.Body.Len())
	}
	if got := ffmpegCalls.Load(); got != 1 {
		t.Fatalf("expected cache hit (still 1 ffmpeg call), got %d", got)
	}

	// 4. Updating source mtime invalidates cache key and re-transcodes cleanly.
	storageName := st.rows[id]["storage_name"].(string)
	blobPath := filepath.Join(root, storageName)
	future := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(blobPath, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	reResp := httptest.NewRecorder()
	h.ServeHTTP(reResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"?format=wav", nil))
	if reResp.Code != http.StatusOK || !isRIFFWAVHeader(reResp.Body.Bytes()) {
		t.Fatalf("re-transcode after mtime change failed: code=%d", reResp.Code)
	}
	if got := ffmpegCalls.Load(); got != 2 {
		t.Fatalf("expected 2nd ffmpeg call after mtime change, got %d", got)
	}
}

func TestAttachmentAudioTranscodeAllFormatsAndErrors(t *testing.T) {
	root := t.TempDir()
	st := &memoryStore{rows: make(map[string]map[string]any)}
	rawHandler, err := NewHandler(Options{
		Authorizer:   allowBrowser{},
		Store:        st,
		Root:         root,
		MaxSize:      8 << 20,
		AllowedTypes: []string{"audio/wav", "audio/ogg", "audio/flac", "audio/mpeg", "audio/mp4", "audio/aac", "audio/webm", "audio/opus", "text/plain"},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)

	var ffmpegCalls atomic.Int32
	realRunner := h.transcoder.runFFmpeg
	h.transcoder.runFFmpeg = func(ctx context.Context, ffmpegBin, srcPath, dstPath string) error {
		ffmpegCalls.Add(1)
		return realRunner(ctx, ffmpegBin, srcPath, dstPath)
	}

	// 1. Already-WAV attachment with ?format=wav serves directly with ZERO ffmpeg calls!
	wavSeed := synthPCM16WAV(16000, 1, 250)
	wavSaved, err := h.SaveBytes(context.Background(), "native.wav", "audio/wav", wavSeed)
	if err != nil {
		t.Fatalf("save wav: %v", err)
	}
	wavID := wavSaved["id"].(string)
	wavResp := httptest.NewRecorder()
	h.ServeHTTP(wavResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+wavID+"?format=wav", nil))
	if wavResp.Code != http.StatusOK || wavResp.Header().Get("X-Astrorder-Audio-Transcoded") != "passthrough" || !bytes.Equal(wavResp.Body.Bytes(), wavSeed) {
		t.Fatalf("wav passthrough failed: code=%d hdr=%q len=%d", wavResp.Code, wavResp.Header().Get("X-Astrorder-Audio-Transcoded"), wavResp.Body.Len())
	}
	if ffmpegCalls.Load() != 0 {
		t.Fatalf("expected 0 ffmpeg calls for already-WAV file, got %d", ffmpegCalls.Load())
	}

	// 2. Non-audio attachment with ?format=wav returns 415 JSON error.
	txtSaved, err := h.SaveBytes(context.Background(), "notes.txt", "text/plain", []byte("not audio"))
	if err != nil {
		t.Fatalf("save txt: %v", err)
	}
	txtResp := httptest.NewRecorder()
	h.ServeHTTP(txtResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+txtSaved["id"].(string)+"?format=wav", nil))
	if txtResp.Code != http.StatusUnsupportedMediaType || !strings.Contains(txtResp.Body.String(), `"detail"`) {
		t.Fatalf("expected 415 for non-audio format=wav, got %d %s", txtResp.Code, txtResp.Body.String())
	}

	// 3. Unsupported ?format=ogg returns 400 JSON error.
	badFmtResp := httptest.NewRecorder()
	h.ServeHTTP(badFmtResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+wavID+"?format=ogg", nil))
	if badFmtResp.Code != http.StatusBadRequest || !strings.Contains(badFmtResp.Body.String(), `"detail"`) {
		t.Fatalf("expected 400 for unsupported format=ogg, got %d %s", badFmtResp.Code, badFmtResp.Body.String())
	}

	// 4. Missing ffmpeg returns 501 JSON error with helpful detail.
	fakeMP3Saved, err := h.SaveBytes(context.Background(), "missing-bin.mp3", "audio/mpeg", []byte("ID3\x03\x00\x00\x00\x00\x00\x00fake-mp3"))
	if err != nil {
		t.Fatalf("save fake mp3: %v", err)
	}
	h.transcoder.lookPath = func(string) (string, error) {
		return "", errors.New("executable file not found in $PATH")
	}
	noFFResp := httptest.NewRecorder()
	h.ServeHTTP(noFFResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+fakeMP3Saved["id"].(string)+"?format=wav", nil))
	if noFFResp.Code != http.StatusNotImplemented || !strings.Contains(noFFResp.Body.String(), "ffmpeg") {
		t.Fatalf("expected 501 JSON mentioning ffmpeg, got %d %s", noFFResp.Code, noFFResp.Body.String())
	}

	// 5. Real multi-format transcode matrix (M4A/AAC, ADTS AAC, OGG Vorbis, Opus, FLAC, WebM) stored as .blob files.
	h.transcoder.lookPath = exec.LookPath
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		formats := []struct {
			name      string
			ext       string
			mediaType string
			args      []string
		}{
			{name: "meeting.m4a", ext: ".m4a", mediaType: "audio/mp4", args: []string{"-c:a", "aac", "-b:a", "64k"}},
			{name: "clip.aac", ext: ".aac", mediaType: "audio/aac", args: []string{"-c:a", "aac", "-f", "adts"}},
			{name: "notes.ogg", ext: ".ogg", mediaType: "audio/ogg", args: []string{"-c:a", "libvorbis"}},
			{name: "voice.opus", ext: ".opus", mediaType: "audio/opus", args: []string{"-c:a", "libopus"}},
			{name: "studio.flac", ext: ".flac", mediaType: "audio/flac", args: []string{"-c:a", "flac"}},
			{name: "browser.webm", ext: ".webm", mediaType: "audio/webm", args: []string{"-c:a", "libopus"}},
		}
		for _, fm := range formats {
			t.Run("transcode_"+fm.ext, func(t *testing.T) {
				raw := encodeAudioFixtureWithFFmpeg(t, fm.ext, fm.args...)
				saved, err := h.SaveBytes(context.Background(), fm.name, fm.mediaType, raw)
				if err != nil {
					t.Fatalf("save %s: %v", fm.name, err)
				}
				resp := httptest.NewRecorder()
				h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+saved["id"].(string)+"?format=wav", nil))
				if resp.Code != http.StatusOK || resp.Header().Get("Content-Type") != "audio/wav" || !isRIFFWAVHeader(resp.Body.Bytes()) {
					t.Fatalf("%s->wav failed: code=%d ct=%q len=%d body=%q", fm.name, resp.Code, resp.Header().Get("Content-Type"), resp.Body.Len(), resp.Body.String())
				}
			})
		}
	}
}

func TestAttachmentDownloadInfersVideoMIMEForOctetStreamMP4(t *testing.T) {
	rawHandler, err := NewHandler(Options{
		Authorizer:   allowBrowser{},
		Store:        &memoryStore{rows: make(map[string]map[string]any)},
		Root:         t.TempDir(),
		MaxSize:      8 << 20,
		AllowedTypes: []string{"application/octet-stream", "video/mp4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)
	saved, err := h.SaveBytes(context.Background(), "Fancun_Rec_20261230_125005.mp4", "application/octet-stream", []byte("0000ftypmp42"))
	if err != nil {
		t.Fatalf("save mp4: %v", err)
	}
	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+saved["id"].(string), nil)
	req.Header.Set("Range", "bytes=0-3")
	h.ServeHTTP(resp, req)
	if resp.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", resp.Code)
	}
	if ct := resp.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("expected Content-Type video/mp4, got %q", ct)
	}
	if cd := resp.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
		t.Fatalf("expected inline Content-Disposition, got %q", cd)
	}
}
