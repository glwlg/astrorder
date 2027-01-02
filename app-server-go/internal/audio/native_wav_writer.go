package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"astrorder.dev/app-server/internal/store"
)

const (
	maxRecordedWAVDataBytes = 500 * 1024 * 1024 // 500 MB (~4.3h of 16kHz 16-bit mono PCM)
	maxMixSkewBytes         = VADSampleRate * 2 / 2
	wavHeaderBytes          = 44
)

// NativeRecordingAttachment describes a persisted audio file registered in Astrorder's
// attachment store and ready for meeting waveform playback & download.
type NativeRecordingAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	URL       string `json:"url"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

func resolveAttachmentsDir(opts Options) string {
	if d := strings.TrimSpace(opts.AttachmentsDir); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv("ASTRORDER_ATTACHMENTS_DIR")); d != "" {
		return d
	}
	if res := strings.TrimSpace(opts.ResourceDir); res != "" {
		clean := filepath.Clean(res)
		if strings.EqualFold(filepath.Base(clean), "r2t2") && strings.EqualFold(filepath.Base(filepath.Dir(clean)), "plugins") {
			return filepath.Join(filepath.Dir(filepath.Dir(clean)), "attachments")
		}
	}
	if d := strings.TrimSpace(os.Getenv("ASTRORDER_DATA_DIR")); d != "" {
		return filepath.Join(d, "attachments")
	}
	return ""
}

func (s *Service) attachmentsDir() string {
	if s == nil {
		return ""
	}
	return resolveAttachmentsDir(s.options)
}

func sanitizeWAVFileName(title string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(title) {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	base := strings.Trim(strings.TrimSpace(b.String()), ".")
	if runes := []rune(base); len(runes) > 48 {
		base = string(runes[:48])
	}
	if base == "" {
		base = "会议录音-" + time.Now().Format("20060102-1504")
	}
	return base + ".wav"
}

func sanitizeAudioUploadFileName(rawName, mimeType string) string {
	base := filepath.Base(strings.TrimSpace(rawName))
	if base == "" || base == "." || base == "/" || base == `\` {
		ext := ".wav"
		switch strings.ToLower(strings.TrimSpace(mimeType)) {
		case "audio/mpeg":
			ext = ".mp3"
		case "audio/mp4", "audio/x-m4a":
			ext = ".m4a"
		case "audio/ogg":
			ext = ".ogg"
		case "audio/webm":
			ext = ".webm"
		case "audio/flac":
			ext = ".flac"
		case "audio/aac":
			ext = ".aac"
		}
		return "导入会议音频-" + time.Now().Format("20060102-1504") + ext
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(strings.TrimSpace(b.String()), ".")
	if clean == "" {
		return "导入会议音频.wav"
	}
	return clean
}

func buildWAVHeader(dataBytes uint32, sampleRate uint32, channels uint16, bitsPerSample uint16) [wavHeaderBytes]byte {
	var hdr [wavHeaderBytes]byte
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample/8)
	blockAlign := channels * (bitsPerSample / 8)

	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataBytes)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)  // PCM linear quantization
	binary.LittleEndian.PutUint16(hdr[22:24], channels)
	binary.LittleEndian.PutUint32(hdr[24:28], sampleRate)
	binary.LittleEndian.PutUint32(hdr[28:32], byteRate)
	binary.LittleEndian.PutUint16(hdr[32:34], blockAlign)
	binary.LittleEndian.PutUint16(hdr[34:36], bitsPerSample)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataBytes)
	return hdr
}

// recordingWAVWriter incrementally writes 16kHz 16-bit mono PCM (mixing system + mic
// tracks on the fly when dualTrack is enabled) directly to a temp file on disk and
// atomically publishes it into Astrorder's attachment blob store on FinalizeAndStore.
type recordingWAVWriter struct {
	mu        sync.Mutex
	dir       string
	tmpPath   string
	file      *os.File
	dualTrack bool
	sysBuf    []byte
	micBuf    []byte
	dataBytes int64
	closed    bool
	finalized bool
	result    *NativeRecordingAttachment
}

func newRecordingWAVWriter(dir string, dualTrack bool) (*recordingWAVWriter, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return nil, errors.New("attachments directory is empty")
	}
	if err := os.MkdirAll(cleanDir, 0o700); err != nil {
		return nil, fmt.Errorf("create attachments dir: %w", err)
	}
	f, err := os.CreateTemp(cleanDir, ".meeting-rec-*.wav.tmp")
	if err != nil {
		return nil, fmt.Errorf("create temp wav: %w", err)
	}
	hdr := buildWAVHeader(0, VADSampleRate, 1, 16)
	if _, err := f.Write(hdr[:]); err != nil {
		tmpName := f.Name()
		_ = f.Close()
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("write wav placeholder header: %w", err)
	}
	return &recordingWAVWriter{
		dir:       cleanDir,
		tmpPath:   f.Name(),
		file:      f,
		dualTrack: dualTrack,
	}, nil
}

func (w *recordingWAVWriter) writePCMBytesLocked(pcm []byte) {
	if w.file == nil || len(pcm) == 0 || w.dataBytes >= maxRecordedWAVDataBytes {
		return
	}
	evenLen := len(pcm) &^ 1
	if evenLen == 0 {
		return
	}
	rem := maxRecordedWAVDataBytes - w.dataBytes
	if int64(evenLen) > rem {
		evenLen = int(rem) &^ 1
	}
	if evenLen == 0 {
		return
	}
	if n, err := w.file.Write(pcm[:evenLen]); err == nil && n > 0 {
		w.dataBytes += int64(n)
	}
}

func (w *recordingWAVWriter) drainMixedLocked(flushAll bool) {
	// Mix overlapping prefix of system + mic tracks with int16 saturation clamping.
	overlap := len(w.sysBuf)
	if len(w.micBuf) < overlap {
		overlap = len(w.micBuf)
	}
	overlap &= ^1
	if overlap > 0 {
		mixed := make([]byte, overlap)
		for i := 0; i < overlap; i += 2 {
			a := int32(int16(binary.LittleEndian.Uint16(w.sysBuf[i : i+2])))
			b := int32(int16(binary.LittleEndian.Uint16(w.micBuf[i : i+2])))
			sum := a + b
			if sum > 32767 {
				sum = 32767
			} else if sum < -32768 {
				sum = -32768
			}
			binary.LittleEndian.PutUint16(mixed[i:i+2], uint16(int16(sum)))
		}
		w.writePCMBytesLocked(mixed)
		w.sysBuf = w.sysBuf[overlap:]
		w.micBuf = w.micBuf[overlap:]
	}

	if flushAll {
		if len(w.sysBuf) > 0 {
			w.writePCMBytesLocked(w.sysBuf)
			w.sysBuf = w.sysBuf[:0]
		}
		if len(w.micBuf) > 0 {
			w.writePCMBytesLocked(w.micBuf)
			w.micBuf = w.micBuf[:0]
		}
		return
	}

	// Keep skew bounded if one track pauses or stops emitting temporarily.
	if len(w.sysBuf) > maxMixSkewBytes && len(w.micBuf) == 0 {
		excess := (len(w.sysBuf) - maxMixSkewBytes) &^ 1
		if excess > 0 {
			w.writePCMBytesLocked(w.sysBuf[:excess])
			w.sysBuf = w.sysBuf[excess:]
		}
	}
	if len(w.micBuf) > maxMixSkewBytes && len(w.sysBuf) == 0 {
		excess := (len(w.micBuf) - maxMixSkewBytes) &^ 1
		if excess > 0 {
			w.writePCMBytesLocked(w.micBuf[:excess])
			w.micBuf = w.micBuf[excess:]
		}
	}
}

// WriteTrack appends a 16kHz mono 16-bit PCM chunk from the given track ("system" | "mic").
func (w *recordingWAVWriter) WriteTrack(track string, pcm16 []byte) {
	if w == nil || len(pcm16) < 2 {
		return
	}
	evenLen := len(pcm16) &^ 1
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.file == nil {
		return
	}
	if !w.dualTrack {
		w.writePCMBytesLocked(pcm16[:evenLen])
		return
	}
	if track == "system" {
		w.sysBuf = append(w.sysBuf, pcm16[:evenLen]...)
	} else {
		w.micBuf = append(w.micBuf, pcm16[:evenLen]...)
	}
	w.drainMixedLocked(false)
}

// SetSingleTrack flushes pending dual-track mix buffers and switches to direct streaming
// (e.g. when dual mode degrades to system-only or mic-only mid-meeting).
func (w *recordingWAVWriter) SetSingleTrack() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.dualTrack {
		return
	}
	w.drainMixedLocked(true)
	w.dualTrack = false
}

// Discard aborts recording and removes the temporary WAV file.
func (w *recordingWAVWriter) Discard() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.closed = true
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	if w.tmpPath != "" {
		_ = os.Remove(w.tmpPath)
		w.tmpPath = ""
	}
}

// FinalizeAndStore patches the RIFF/WAVE header, moves the completed file into the
// attachment blob root, and registers it in SQLite attachments table (when st != nil).
func (w *recordingWAVWriter) FinalizeAndStore(ctx context.Context, st *store.Store, title string) (*NativeRecordingAttachment, error) {
	if w == nil {
		return nil, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finalized {
		return w.result, nil
	}
	w.finalized = true
	if w.closed || w.file == nil {
		return nil, nil
	}
	if w.dualTrack {
		w.drainMixedLocked(true)
	}
	dataBytes := w.dataBytes
	f := w.file
	tmpPath := w.tmpPath
	w.file = nil
	w.tmpPath = ""
	w.closed = true

	if dataBytes == 0 {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, nil
	}

	hdr := buildWAVHeader(uint32(dataBytes), VADSampleRate, 1, 16)
	if _, err := f.WriteAt(hdr[:], 0); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("patch wav header: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("sync wav file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("close wav file: %w", err)
	}

	attID := randomAudioID("att")
	storageName := randomAudioID("rec") + ".blob"
	targetPath := filepath.Join(w.dir, storageName)
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("publish wav attachment: %w", err)
	}

	fileName := sanitizeWAVFileName(title)
	totalSize := int64(wavHeaderBytes) + dataBytes
	createdAt := time.Now().UTC().Format(time.RFC3339)

	if st != nil {
		if ctx == nil || ctx.Err() != nil {
			ctx = context.Background()
		}
		storeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if _, err := st.AddAttachment(storeCtx, map[string]any{
			"id":           attID,
			"name":         fileName,
			"media_type":   "audio/wav",
			"size":         totalSize,
			"storage_name": storageName,
		}); err != nil {
			_ = os.Remove(targetPath)
			return nil, fmt.Errorf("register wav attachment: %w", err)
		}
	}

	w.result = &NativeRecordingAttachment{
		ID:        attID,
		Name:      fileName,
		MediaType: "audio/wav",
		URL:       "/api/v1/attachments/" + attID,
		SizeBytes: totalSize,
		CreatedAt: createdAt,
	}
	return w.result, nil
}

// saveUploadedAudioAttachment persists an imported meeting audio file directly into
// Astrorder's attachment blob store so clients can play waveform audio without uploading twice.
func (s *Service) saveUploadedAudioAttachment(ctx context.Context, fileName, mimeType string, data []byte) (*NativeRecordingAttachment, error) {
	if s == nil || s.options.Store == nil || len(data) == 0 {
		return nil, nil
	}
	dir := s.attachmentsDir()
	if dir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	attID := randomAudioID("att")
	storageName := randomAudioID("aud") + ".blob"
	tmp, err := os.CreateTemp(dir, ".meeting-imp-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	target := filepath.Join(dir, storageName)
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	cleanName := sanitizeAudioUploadFileName(fileName, mimeType)
	cleanMime := strings.TrimSpace(mimeType)
	if cleanMime == "" {
		cleanMime = "audio/wav"
	}
	if ctx == nil || ctx.Err() != nil {
		ctx = context.Background()
	}
	storeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if _, err := s.options.Store.AddAttachment(storeCtx, map[string]any{
		"id":           attID,
		"name":         cleanName,
		"media_type":   cleanMime,
		"size":         int64(len(data)),
		"storage_name": storageName,
	}); err != nil {
		_ = os.Remove(target)
		return nil, err
	}
	return &NativeRecordingAttachment{
		ID:        attID,
		Name:      cleanName,
		MediaType: cleanMime,
		URL:       "/api/v1/attachments/" + attID,
		SizeBytes: int64(len(data)),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}
