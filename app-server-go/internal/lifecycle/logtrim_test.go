package lifecycle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrimLogFilePreservesCleanNewlineAlignedTail(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")

	var buf bytes.Buffer
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&buf, `{"seq":%04d,"msg":"http request","path":"/api/v1/test"}`+"\n", i)
	}
	if err := os.WriteFile(logPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	trimmed, err := TrimLogFile(logPath, 4096, 1024)
	if err != nil {
		t.Fatalf("TrimLogFile error: %v", err)
	}
	if !trimmed {
		t.Fatalf("expected file to be trimmed")
	}

	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(after)) > 1024 || len(after) == 0 {
		t.Fatalf("expected trimmed size in (0, 1024], got %d", len(after))
	}
	lines := strings.Split(strings.TrimSpace(string(after)), "\n")
	if !strings.HasPrefix(lines[0], `{"seq":`) {
		t.Fatalf("first preserved line is truncated: %q", lines[0])
	}
	if !strings.Contains(lines[len(lines)-1], `"seq":0399`) {
		t.Fatalf("last line missing newest entry: %q", lines[len(lines)-1])
	}

	// Second call when below maxBytes must be a no-op.
	trimmedAgain, err := TrimLogFile(logPath, 4096, 1024)
	if err != nil || trimmedAgain {
		t.Fatalf("expected no-op on already bounded log, trimmed=%v err=%v", trimmedAgain, err)
	}
}

func TestBoundedLogWriterCompactsAppendFileDuringWrites(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")

	seed := strings.Repeat(`{"msg":"old-entry","pad":"0123456789abcdef"}`+"\n", 200)
	if err := os.WriteFile(logPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	w := NewBoundedLogWriter(f, logPath, 2048, 512)
	// Startup compaction should already have shrunk the seed file below 2048 bytes.
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 512 {
		t.Fatalf("expected startup compaction <= 512 bytes, got %d", info.Size())
	}

	// Stream additional entries exceeding maxBytes and verify file stays bounded and appends cleanly.
	for i := 0; i < 120; i++ {
		line := fmt.Sprintf(`{"seq":%03d,"msg":"live-entry","pad":"abcdef0123456789"}`+"\n", i)
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}

	info, err = os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 2048 {
		t.Fatalf("expected live writes to stay bounded <= 2048 bytes, got %d", info.Size())
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `"seq":119`) {
		t.Fatalf("expected latest appended line to be present after compaction")
	}
}

func TestBoundedLogWriterIgnoresNonFileWriters(t *testing.T) {
	var buf bytes.Buffer
	w := NewBoundedLogWriter(&buf, "/nonexistent/app.log", 1024, 256)
	if w != &buf {
		t.Fatalf("expected non-file writer to pass through unchanged")
	}
}
