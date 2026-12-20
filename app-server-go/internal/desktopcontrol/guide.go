package desktopcontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// EventGuideOverlay broadcasts non-intrusive visual screen guidance annotations
// (boxes, circles, arrows, step badges, answer cards) to the transparent click-through overlay.
const EventGuideOverlay = "desktop_control.guide"

const (
	defaultGuideTTLMs = 8000
	minGuideTTLMs     = 1500
	maxGuideTTLMs     = 30000
	maxGuideMarks     = 24
)

// GuideMark represents one visual annotation drawn on the user's screen without clicking or typing.
type GuideMark struct {
	Kind         string `json:"kind"` // box | circle | arrow | step | label | card | clear
	X            int    `json:"x,omitempty"`
	Y            int    `json:"y,omitempty"`
	W            int    `json:"w,omitempty"`
	H            int    `json:"h,omitempty"`
	R            int    `json:"r,omitempty"`
	X2           int    `json:"x2,omitempty"`
	Y2           int    `json:"y2,omitempty"`
	StepNum      int    `json:"step_num,omitempty"`
	Label        string `json:"label,omitempty"`
	Title        string `json:"title,omitempty"`
	Text         string `json:"text,omitempty"`
	Color        string `json:"color,omitempty"`
	Target       string `json:"target,omitempty"`        // optional semantic @"target" description auto-resolved to coordinates
	ElementLabel int    `json:"element_label,omitempty"` // optional UIA [N] label auto-resolved to coordinates
}

var guideSeqCounter atomic.Uint64

func parseGuideMarks(raw any) ([]GuideMark, error) {
	if raw == nil {
		return nil, nil
	}
	var bytes []byte
	var err error
	switch v := raw.(type) {
	case []GuideMark:
		return v, nil
	case string:
		trim := strings.TrimSpace(v)
		if trim == "" {
			return nil, nil
		}
		bytes = []byte(trim)
	default:
		bytes, err = json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid guide marks: %v", ErrInvalidInput, err)
		}
	}
	var marks []GuideMark
	if err := json.Unmarshal(bytes, &marks); err != nil {
		return nil, fmt.Errorf("%w: guide marks must be a JSON array: %v", ErrInvalidInput, err)
	}
	return marks, nil
}

// invokeGuide publishes visual-only Guide annotations to the transparent click-through overlay.
// Safe in BOTH read_only and interactive modes: it never posts mouse or keyboard events.
func (s *Service) invokeGuide(ctx context.Context, payload map[string]any) (any, error) {
	clearFlag := payloadBool(payload, "clear")
	ttlMs := defaultGuideTTLMs
	if rawTTL, ok := payload["ttl_ms"]; ok && rawTTL != nil {
		if n, ok := coerceInt(rawTTL); ok && n > 0 {
			ttlMs = n
		}
	}
	if ttlMs < minGuideTTLMs {
		ttlMs = minGuideTTLMs
	}
	if ttlMs > maxGuideTTLMs {
		ttlMs = maxGuideTTLMs
	}

	marks, err := parseGuideMarks(payload["marks"])
	if err != nil {
		return nil, err
	}

	// Shorthand single-mark parameters for ergonomic CLI & tool calls.
	if len(marks) == 0 && !clearFlag {
		kind := strings.ToLower(strings.TrimSpace(payloadString(payload, "kind")))
		target := payloadString(payload, "target")
		elLabel, _ := coerceInt(payload["element_label"])
		if elLabel <= 0 {
			elLabel, _ = coerceInt(payload["label_id"])
		}
		cardText := payloadString(payload, "text", "answer")
		if kind == "" {
			switch {
			case target != "" || elLabel > 0:
				kind = "box"
			case cardText != "":
				kind = "card"
			case payload["x"] != nil && payload["y"] != nil:
				if payload["w"] != nil && payload["h"] != nil {
					kind = "box"
				} else if payload["x2"] != nil && payload["y2"] != nil {
					kind = "arrow"
				} else {
					kind = "circle"
				}
			}
		}
		if kind != "" {
			x, _ := coerceInt(payload["x"])
			y, _ := coerceInt(payload["y"])
			w, _ := coerceInt(payload["w"])
			h, _ := coerceInt(payload["h"])
			r, _ := coerceInt(payload["r"])
			x2, _ := coerceInt(payload["x2"])
			y2, _ := coerceInt(payload["y2"])
			stepNum, _ := coerceInt(payload["step_num"])
			marks = append(marks, GuideMark{
				Kind:         kind,
				X:            x,
				Y:            y,
				W:            w,
				H:            h,
				R:            r,
				X2:           x2,
				Y2:           y2,
				StepNum:      stepNum,
				Label:        payloadString(payload, "label", "caption"),
				Title:        payloadString(payload, "title"),
				Text:         cardText,
				Color:        payloadString(payload, "color"),
				Target:       target,
				ElementLabel: elLabel,
			})
		}
	}

	if clearFlag || (len(marks) == 1 && strings.EqualFold(strings.TrimSpace(marks[0].Kind), "clear")) {
		seq := guideSeqCounter.Add(1)
		if s.eventPub != nil {
			_ = s.eventPub.Publish(ctx, EventGuideOverlay, map[string]any{
				"seq":   seq,
				"clear": true,
				"marks": []GuideMark{},
			})
		}
		return map[string]any{"ok": true, "cleared": true, "seq": seq}, nil
	}

	if len(marks) == 0 {
		return nil, fmt.Errorf("%w: guide requires 'marks', 'target', 'text', or 'clear=true'", ErrInvalidInput)
	}
	if len(marks) > maxGuideMarks {
		marks = marks[:maxGuideMarks]
	}

	normalized := make([]GuideMark, 0, len(marks))
	for _, m := range marks {
		m.Kind = strings.ToLower(strings.TrimSpace(m.Kind))
		if m.Kind == "" {
			m.Kind = "box"
		}
		switch m.Kind {
		case "box", "circle", "arrow", "step", "label", "card", "clear":
		default:
			return nil, fmt.Errorf("%w: unsupported guide mark kind %q", ErrInvalidInput, m.Kind)
		}

		// Auto-resolve UIA [N] element label or semantic @"target" description to screen coordinates.
		if m.ElementLabel > 0 && s.snapIndex != nil {
			if el, ok := s.snapIndex.FindByLabel(m.ElementLabel); ok && el.Bounds.W > 0 {
				if m.Kind == "box" {
					m.X, m.Y, m.W, m.H = el.Bounds.X, el.Bounds.Y, el.Bounds.W, el.Bounds.H
				} else {
					cx, cy := el.Bounds.Center()
					if m.Kind == "arrow" && (m.X != 0 || m.Y != 0) {
						m.X2, m.Y2 = cx, cy
					} else {
						m.X, m.Y = cx, cy
					}
				}
				if m.Label == "" {
					m.Label = el.Name
				}
			}
		} else if strings.TrimSpace(m.Target) != "" {
			resPayload := map[string]any{"target": m.Target}
			for _, k := range []string{"app", "window", "pid", "window_id"} {
				if v, ok := payload[k]; ok && v != nil {
					resPayload[k] = v
				}
			}
			if found, rErr := s.ResolveTarget(ctx, resPayload); rErr == nil && found.Found {
				if m.Kind == "box" && found.Bounds.W > 0 && found.Bounds.H > 0 {
					m.X, m.Y, m.W, m.H = found.Bounds.X, found.Bounds.Y, found.Bounds.W, found.Bounds.H
				} else if m.Kind == "arrow" {
					if m.X == 0 && m.Y == 0 {
						m.X = maxInt(24, found.X-110)
						m.Y = maxInt(24, found.Y-80)
					}
					m.X2, m.Y2 = found.X, found.Y
				} else {
					m.X, m.Y = found.X, found.Y
				}
				if m.Label == "" {
					m.Label = firstNonEmptyString(found.Name, m.Target)
				}
			}
		}

		if m.Kind == "box" {
			if m.W <= 0 {
				m.W = 84
			}
			if m.H <= 0 {
				m.H = 36
			}
		}
		if m.Kind == "circle" && m.R <= 0 {
			m.R = 28
		}
		if m.Kind == "arrow" && m.X == m.X2 && m.Y == m.Y2 {
			m.X = maxInt(20, m.X2-90)
			m.Y = maxInt(20, m.Y2-70)
		}
		normalized = append(normalized, m)
	}

	seq := guideSeqCounter.Add(1)
	if s.eventPub != nil {
		_ = s.eventPub.Publish(ctx, EventGuideOverlay, map[string]any{
			"seq":        seq,
			"clear":      false,
			"ttl_ms":     ttlMs,
			"marks":      normalized,
			"created_at": time.Now().UTC().Format(time.RFC3339),
		})
	}
	return map[string]any{
		"ok":     true,
		"seq":    seq,
		"ttl_ms": ttlMs,
		"count":  len(normalized),
		"marks":  normalized,
	}, nil
}

// publishRiskConfirmationGuide draws a prominent amber box over a blocked high-risk target
// so the user visually sees exactly which button triggered the safety confirmation gate.
func (s *Service) publishRiskConfirmationGuide(ctx context.Context, verdict SafetyVerdict) {
	if s == nil || s.eventPub == nil {
		return
	}
	marks := make([]GuideMark, 0, 2)
	if verdict.Bounds.W > 0 && verdict.Bounds.H > 0 {
		marks = append(marks, GuideMark{
			Kind:  "box",
			X:     verdict.Bounds.X,
			Y:     verdict.Bounds.Y,
			W:     verdict.Bounds.W,
			H:     verdict.Bounds.H,
			Label: firstNonEmptyString(verdict.ElementName, "高危操作待确认"),
			Color: "#f59e0b",
		})
	}
	marks = append(marks, GuideMark{
		Kind:  "card",
		Title: "安全门禁 · 待确认",
		Text:  verdict.Reason,
		Color: "#f59e0b",
	})
	seq := guideSeqCounter.Add(1)
	_ = s.eventPub.Publish(ctx, EventGuideOverlay, map[string]any{
		"seq":    seq,
		"clear":  false,
		"ttl_ms": 10000,
		"marks":  marks,
	})
}
