package bridge

import (
	"fmt"
	"testing"
)

func TestTermScreenANSIVTAndUTF8Split(t *testing.T) {
	var sc TermScreen

	sc.WriteBytes([]byte("\x1b]0;bash - /repo\x07"))
	sc.WriteBytes([]byte("\x1b[32mhello\x1b[0m world\r\n"))
	sc.WriteBytes([]byte("downloading 10%\rdownloading 100%\r\n"))
	zh := []byte("状态: 星序就绪\r\n")
	sc.WriteBytes(zh[:8])
	sc.WriteBytes(zh[8:])
	sc.WriteBytes([]byte("abx\bc\x1b[K"))

	lines, title := sc.SnapshotLines()
	if title != "bash - /repo" {
		t.Fatalf("expected OSC title %q, got %q", "bash - /repo", title)
	}
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines, got %d: %q", len(lines), lines)
	}
	if lines[0] != "hello world" || lines[1] != "downloading 100%" || lines[2] != "状态: 星序就绪" || lines[3] != "abc" {
		t.Fatalf("unexpected lines: %q", lines)
	}

	sc.WriteBytes([]byte("\x1b[2Jfresh"))
	lines, _ = sc.SnapshotLines()
	if len(lines) != 1 || lines[0] != "fresh" {
		t.Fatalf("expected cleared screen with 'fresh', got %q", lines)
	}

	for i := 0; i < DefaultTermMaxLines+120; i++ {
		sc.WriteBytes([]byte(fmt.Sprintf("line-%d\n", i)))
	}
	lines, _ = sc.SnapshotLines()
	if len(lines) > DefaultTermMaxLines+1 {
		t.Fatalf("scrollback exceeded cap: %d > %d", len(lines), DefaultTermMaxLines+1)
	}
}

func TestParseTermControlEvent(t *testing.T) {
	if ev, ok := ParseTermControlEvent([]byte(`{"type":"opened","replay_through_chunk_seq":42}`)); !ok || ev.ReplayThroughChunkSeq != 42 {
		t.Fatalf("expected opened event, got ok=%v ev=%+v", ok, ev)
	}
	if ev, ok := ParseTermControlEvent([]byte(`{"type":"cursor","seq":55}`)); !ok || ev.Seq != 55 {
		t.Fatalf("expected cursor event, got ok=%v ev=%+v", ok, ev)
	}
	if ev, ok := ParseTermControlEvent([]byte(`{"type":"exit","reason":"shell exited"}`)); !ok || ev.Reason != "shell exited" {
		t.Fatalf("expected exit event, got ok=%v ev=%+v", ok, ev)
	}
	for _, raw := range []string{`{"foo":"bar"}`, `{"type":"close"}`, `plain output`, `{broken`} {
		if ev, ok := ParseTermControlEvent([]byte(raw)); ok {
			t.Fatalf("expected non-event %q to return false, got %+v", raw, ev)
		}
	}
}
