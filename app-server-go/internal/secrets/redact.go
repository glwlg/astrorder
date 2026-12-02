package secrets

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"sort"
	"strings"
)

const minScrubLength = 4

type scrubRule struct {
	needle      string
	replacement string
}

// Scrubber redacts secret values and common encoded variants (URL, Base64, JSON-escaped)
// from arbitrary text and byte streams.
type Scrubber struct {
	rules  []scrubRule
	maxLen int
}

// NewScrubber constructs a Scrubber from a list of secret values (raw values -> generic tag).
func NewScrubber(values []string) *Scrubber {
	labeled := make(map[string]string, len(values))
	for _, v := range values {
		if len(v) >= minScrubLength {
			labeled[v] = "[REDACTED:SECRET]"
		}
	}
	return newScrubberFromMap(labeled)
}

// NewLabeledScrubber constructs a Scrubber from field label -> secret value pairs.
func NewLabeledScrubber(fields map[string]string) *Scrubber {
	labeled := make(map[string]string, len(fields))
	for label, val := range fields {
		if len(val) < minScrubLength {
			continue
		}
		tag := "[REDACTED:SECRET]"
		if strings.TrimSpace(label) != "" {
			tag = "[REDACTED:" + strings.TrimSpace(label) + "]"
		}
		labeled[val] = tag
	}
	return newScrubberFromMap(labeled)
}

func newScrubberFromMap(valToTag map[string]string) *Scrubber {
	seen := make(map[string]string)
	addVariant := func(variant, tag string) {
		if len(variant) < minScrubLength {
			return
		}
		if _, exists := seen[variant]; !exists {
			seen[variant] = tag
		}
	}
	for raw, tag := range valToTag {
		addVariant(raw, tag)
		addVariant(url.QueryEscape(raw), tag)
		addVariant(base64.StdEncoding.EncodeToString([]byte(raw)), tag)
		addVariant(base64.RawStdEncoding.EncodeToString([]byte(raw)), tag)
		addVariant(base64.URLEncoding.EncodeToString([]byte(raw)), tag)
		if encodedJSON, err := json.Marshal(raw); err == nil && len(encodedJSON) >= 2 {
			inner := string(encodedJSON[1 : len(encodedJSON)-1])
			addVariant(inner, tag)
		}
	}
	rules := make([]scrubRule, 0, len(seen))
	maxLen := 0
	for needle, rep := range seen {
		rules = append(rules, scrubRule{needle: needle, replacement: rep})
		if len(needle) > maxLen {
			maxLen = len(needle)
		}
	}
	// Replace longest variants first so partial substrings don't break full replacements.
	sort.Slice(rules, func(i, j int) bool {
		if len(rules[i].needle) != len(rules[j].needle) {
			return len(rules[i].needle) > len(rules[j].needle)
		}
		return rules[i].needle < rules[j].needle
	})
	return &Scrubber{rules: rules, maxLen: maxLen}
}

// ScrubString returns the redacted string and whether any replacement occurred.
func (s *Scrubber) ScrubString(input string) (string, bool) {
	if s == nil || len(s.rules) == 0 || input == "" {
		return input, false
	}
	out := input
	changed := false
	for _, r := range s.rules {
		if strings.Contains(out, r.needle) {
			out = strings.ReplaceAll(out, r.needle, r.replacement)
			changed = true
		}
	}
	return out, changed
}

// ScrubBytes returns redacted bytes and whether any replacement occurred.
func (s *Scrubber) ScrubBytes(input []byte) ([]byte, bool) {
	if s == nil || len(s.rules) == 0 || len(input) == 0 {
		return input, false
	}
	out := input
	changed := false
	for _, r := range s.rules {
		needle := []byte(r.needle)
		if bytes.Contains(out, needle) {
			out = bytes.ReplaceAll(out, needle, []byte(r.replacement))
			changed = true
		}
	}
	return out, changed
}

// RedactingWriter wraps an io.Writer and scrubs secrets even if split across Write boundaries.
type RedactingWriter struct {
	dst      io.Writer
	scrubber *Scrubber
	buf      []byte
}

// NewRedactingWriter wraps dst with streaming secret redaction. Call Close to flush remaining bytes.
func (s *Scrubber) NewRedactingWriter(dst io.Writer) *RedactingWriter {
	return &RedactingWriter{dst: dst, scrubber: s}
}

func (w *RedactingWriter) Write(p []byte) (int, error) {
	if w.scrubber == nil || len(w.scrubber.rules) == 0 {
		return w.dst.Write(p)
	}
	w.buf = append(w.buf, p...)
	scrubbed, _ := w.scrubber.ScrubBytes(w.buf)
	w.buf = scrubbed

	keep := w.scrubber.maxLen - 1
	if keep < 0 {
		keep = 0
	}
	if len(w.buf) <= keep {
		return len(p), nil
	}
	flushLen := len(w.buf) - keep
	if _, err := w.dst.Write(w.buf[:flushLen]); err != nil {
		return 0, err
	}
	w.buf = append([]byte(nil), w.buf[flushLen:]...)
	return len(p), nil
}

// Close flushes and scrubs any buffered tail bytes.
func (w *RedactingWriter) Close() error {
	if len(w.buf) == 0 {
		return nil
	}
	scrubbed, _ := w.scrubber.ScrubBytes(w.buf)
	w.buf = nil
	_, err := w.dst.Write(scrubbed)
	return err
}
