package bridge

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const DefaultTermMaxLines = 800

// TermControlEvent represents a structured server->client control event sent on
// /ws/v1/terminal?protocol=framed Text frames (opened, cursor, exit).
type TermControlEvent struct {
	Type                  string `json:"type"`
	StreamID              string `json:"stream_id,omitempty"`
	Seq                   int64  `json:"seq,omitempty"`
	ReplayThroughChunkSeq int64  `json:"replay_through_chunk_seq,omitempty"`
	Reason                string `json:"reason,omitempty"`
}

// ParseTermControlEvent parses a /ws/v1/terminal Text frame into a structured
// control event. Returns (ev, true) ONLY for known protocol control event types
// ("opened", "cursor", "exit") so arbitrary shell JSON output is never swallowed.
func ParseTermControlEvent(data []byte) (TermControlEvent, bool) {
	if len(data) < 2 || data[0] != '{' {
		return TermControlEvent{}, false
	}
	var ev TermControlEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return TermControlEvent{}, false
	}
	switch ev.Type {
	case "opened", "cursor", "exit":
		return ev, true
	default:
		return TermControlEvent{}, false
	}
}

type ansiState int

const (
	ansiStateNormal ansiState = iota
	ansiStateEsc
	ansiStateCSI
	ansiStateOSC
	ansiStateOSCEsc
)

// TermScreen is a lightweight, bounded ANSI/VT100 terminal screen & scrollback
// buffer designed for browser WASM WebSocket PTY streams. It handles multi-byte
// UTF-8 split across frames, CR in-place progress overwrite, BS/DEL editing,
// tab stops, CSI screen/line erase & cursor movement, SGR stripping, and OSC
// window titles cleanly.
type TermScreen struct {
	MaxLines  int
	lines     []string
	curRunes  []rune
	col       int
	utf8Carry []byte
	state     ansiState
	csiBuf    strings.Builder
	oscBuf    strings.Builder
	title     string
}

func (sc *TermScreen) maxLines() int {
	if sc.MaxLines > 0 {
		return sc.MaxLines
	}
	return DefaultTermMaxLines
}

// Clear resets the scrollback buffer, active line, and escape parser state.
func (sc *TermScreen) Clear() {
	sc.lines = nil
	sc.curRunes = nil
	sc.col = 0
	sc.utf8Carry = nil
	sc.state = ansiStateNormal
	sc.csiBuf.Reset()
	sc.oscBuf.Reset()
}

// Title returns the latest OSC 0/2 terminal title, if any.
func (sc *TermScreen) Title() string {
	return sc.title
}

// AppendInfo appends a diagnostic status line (e.g. connection or exit note).
func (sc *TermScreen) AppendInfo(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	if len(sc.curRunes) > 0 {
		sc.commitLine()
	}
	sc.lines = append(sc.lines, msg)
	sc.trimLines()
}

// WriteBytes consumes raw PTY bytes, preserving incomplete trailing UTF-8
// sequences across WebSocket chunk boundaries.
func (sc *TermScreen) WriteBytes(raw []byte) {
	if len(raw) == 0 {
		return
	}
	sc.utf8Carry = append(sc.utf8Carry, raw...)
	i := 0
	for i < len(sc.utf8Carry) {
		if !utf8.FullRune(sc.utf8Carry[i:]) {
			break
		}
		r, sz := utf8.DecodeRune(sc.utf8Carry[i:])
		i += sz
		sc.feedRune(r)
	}
	if i > 0 {
		sc.utf8Carry = append(sc.utf8Carry[:0], sc.utf8Carry[i:]...)
	}
}

func (sc *TermScreen) feedRune(r rune) {
	switch sc.state {
	case ansiStateNormal:
		switch r {
		case 0x1b:
			sc.state = ansiStateEsc
		case '\r':
			sc.col = 0
		case '\n':
			sc.commitLine()
		case '\b', 0x7f:
			if sc.col > 0 {
				sc.col--
			}
		case '\t':
			next := ((sc.col / 8) + 1) * 8
			for sc.col < next {
				sc.putRune(' ')
			}
		case '\a':
			// Ignore BEL
		default:
			if r >= 0x20 {
				sc.putRune(r)
			}
		}

	case ansiStateEsc:
		switch r {
		case '[':
			sc.state = ansiStateCSI
			sc.csiBuf.Reset()
		case ']':
			sc.state = ansiStateOSC
			sc.oscBuf.Reset()
		default:
			sc.state = ansiStateNormal
		}

	case ansiStateCSI:
		if r >= 0x40 && r <= 0x7e {
			sc.handleCSI(sc.csiBuf.String(), r)
			sc.csiBuf.Reset()
			sc.state = ansiStateNormal
		} else if sc.csiBuf.Len() < 64 {
			sc.csiBuf.WriteRune(r)
		}

	case ansiStateOSC:
		if r == '\a' {
			sc.handleOSC(sc.oscBuf.String())
			sc.oscBuf.Reset()
			sc.state = ansiStateNormal
		} else if r == 0x1b {
			sc.state = ansiStateOSCEsc
		} else if sc.oscBuf.Len() < 256 {
			sc.oscBuf.WriteRune(r)
		}

	case ansiStateOSCEsc:
		if r == '\\' {
			sc.handleOSC(sc.oscBuf.String())
			sc.oscBuf.Reset()
		}
		sc.state = ansiStateNormal
	}
}

func (sc *TermScreen) putRune(r rune) {
	for len(sc.curRunes) < sc.col {
		sc.curRunes = append(sc.curRunes, ' ')
	}
	if sc.col < len(sc.curRunes) {
		sc.curRunes[sc.col] = r
	} else {
		sc.curRunes = append(sc.curRunes, r)
	}
	sc.col++
}

func (sc *TermScreen) commitLine() {
	line := strings.TrimRight(string(sc.curRunes), " ")
	sc.lines = append(sc.lines, line)
	sc.curRunes = sc.curRunes[:0]
	sc.col = 0
	sc.trimLines()
}

func (sc *TermScreen) trimLines() {
	limit := sc.maxLines()
	if len(sc.lines) > limit {
		excess := len(sc.lines) - limit
		sc.lines = append([]string(nil), sc.lines[excess:]...)
	}
}

func (sc *TermScreen) handleCSI(params string, final rune) {
	switch final {
	case 'J':
		if params == "2" || params == "3" {
			sc.lines = nil
			sc.curRunes = sc.curRunes[:0]
			sc.col = 0
		}
	case 'K':
		switch params {
		case "", "0":
			if sc.col < len(sc.curRunes) {
				sc.curRunes = sc.curRunes[:sc.col]
			}
		case "2":
			sc.curRunes = sc.curRunes[:0]
			sc.col = 0
		}
	case 'C':
		sc.col += parseCSIParam(params, 1)
	case 'D':
		sc.col = max(0, sc.col-parseCSIParam(params, 1))
	case 'G':
		sc.col = max(0, parseCSIParam(params, 1)-1)
	case 'H', 'f':
		if params == "" || params == "1;1" {
			sc.col = 0
		}
	case 'm':
		// Strip SGR attributes cleanly.
	}
}

func (sc *TermScreen) handleOSC(payload string) {
	if idx := strings.IndexByte(payload, ';'); idx > 0 {
		code := payload[:idx]
		if code == "0" || code == "2" {
			if t := strings.TrimSpace(payload[idx+1:]); t != "" {
				sc.title = t
			}
		}
	}
}

func parseCSIParam(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	if semi := strings.IndexByte(raw, ';'); semi >= 0 {
		raw = raw[:semi]
	}
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			return def
		}
		n = n*10 + int(r-'0')
	}
	if n <= 0 {
		return def
	}
	return n
}

// SnapshotLines returns a copy of all visible scrollback + active lines and the
// latest terminal OSC title.
func (sc *TermScreen) SnapshotLines() ([]string, string) {
	out := make([]string, 0, len(sc.lines)+1)
	out = append(out, sc.lines...)
	cur := string(sc.curRunes)
	if cur != "" || len(out) == 0 {
		out = append(out, cur)
	}
	return out, sc.title
}
