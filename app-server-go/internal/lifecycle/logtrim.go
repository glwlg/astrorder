package lifecycle

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

const (
	// DefaultMaxAppLogBytes caps app.log at 32 MB before in-place tail compaction.
	DefaultMaxAppLogBytes int64 = 32 * 1024 * 1024
	// DefaultKeepAppLogTailBytes retains the newest 8 MB of complete log lines
	// after compaction so the telemetry dashboard keeps recent 24h metrics intact.
	DefaultKeepAppLogTailBytes int64 = 8 * 1024 * 1024
	logTrimCheckIntervalBytes  int64 = 1 * 1024 * 1024
)

// ResolveAppLogLimits returns (maxBytes, keepTailBytes) honoring optional
// ASTRORDER_APP_LOG_MAX_MB (clamped to 4..256 MB).
func ResolveAppLogLimits() (int64, int64) {
	maxBytes := DefaultMaxAppLogBytes
	if raw := strings.TrimSpace(os.Getenv("ASTRORDER_APP_LOG_MAX_MB")); raw != "" {
		if mb, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if mb < 4 {
				mb = 4
			} else if mb > 256 {
				mb = 256
			}
			maxBytes = mb * 1024 * 1024
		}
	}
	keepBytes := maxBytes / 4
	if keepBytes < 1*1024*1024 {
		keepBytes = 1 * 1024 * 1024
	}
	if keepBytes > DefaultKeepAppLogTailBytes && maxBytes == DefaultMaxAppLogBytes {
		keepBytes = DefaultKeepAppLogTailBytes
	}
	return maxBytes, keepBytes
}

// TrimLogFile compacts path in place whenever its size exceeds maxBytes,
// retaining at most keepTailBytes from the end aligned to a newline boundary
// so structured JSON log lines stay valid. Safe to run while an O_APPEND
// stdout/stderr descriptor points to the same file on both Windows and Linux.
func TrimLogFile(path string, maxBytes, keepTailBytes int64) (bool, error) {
	if strings.TrimSpace(path) == "" || maxBytes <= 0 {
		return false, nil
	}
	if keepTailBytes <= 0 || keepTailBytes >= maxBytes {
		keepTailBytes = maxBytes / 4
		if keepTailBytes <= 0 {
			keepTailBytes = maxBytes / 2
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() <= maxBytes {
		return false, nil
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return false, err
	}
	size := stat.Size()
	if size <= maxBytes {
		return false, nil
	}

	readSize := keepTailBytes
	if readSize > size {
		readSize = size
	}
	startOffset := size - readSize
	buf := make([]byte, readSize)
	n, err := f.ReadAt(buf, startOffset)
	if err != nil && err != io.EOF {
		return false, err
	}
	tail := buf[:n]
	if startOffset > 0 {
		if nl := bytes.IndexByte(tail, '\n'); nl >= 0 && nl+1 <= len(tail) {
			tail = tail[nl+1:]
		}
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	written := 0
	for written < len(tail) {
		w, wErr := f.Write(tail[written:])
		if wErr != nil {
			return false, wErr
		}
		written += w
	}
	if err := f.Truncate(int64(len(tail))); err != nil {
		return false, err
	}
	_ = f.Sync()
	return true, nil
}

type boundedLogWriter struct {
	mu            sync.Mutex
	dst           io.Writer
	logPath       string
	maxBytes      int64
	keepTailBytes int64
	checkInterval int64
	writtenSince  int64
}

// NewBoundedLogWriter wraps dst so that when dst is a regular *os.File pointing
// to logPath, oversized logs are compacted immediately on startup and re-checked
// periodically as new bytes are written. For non-file writers (buffers, pipes,
// TTYs) or mismatched paths, dst is returned unchanged.
func NewBoundedLogWriter(dst io.Writer, logPath string, maxBytes, keepTailBytes int64) io.Writer {
	if dst == nil || strings.TrimSpace(logPath) == "" || maxBytes <= 0 {
		return dst
	}
	f, ok := dst.(*os.File)
	if !ok {
		return dst
	}
	dstInfo, err := f.Stat()
	if err != nil || !dstInfo.Mode().IsRegular() {
		return dst
	}
	pathInfo, err := os.Stat(logPath)
	if err != nil || !os.SameFile(dstInfo, pathInfo) {
		return dst
	}

	_, _ = TrimLogFile(logPath, maxBytes, keepTailBytes)
	checkInterval := logTrimCheckIntervalBytes
	if maxBytes/8 > 0 && maxBytes/8 < checkInterval {
		checkInterval = maxBytes / 8
	}
	return &boundedLogWriter{
		dst:           dst,
		logPath:       logPath,
		maxBytes:      maxBytes,
		keepTailBytes: keepTailBytes,
		checkInterval: checkInterval,
	}
}

func (w *boundedLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	n, err := w.dst.Write(p)
	w.writtenSince += int64(n)
	if w.writtenSince >= w.checkInterval {
		w.writtenSince = 0
		_, _ = TrimLogFile(w.logPath, w.maxBytes, w.keepTailBytes)
	}
	return n, err
}
