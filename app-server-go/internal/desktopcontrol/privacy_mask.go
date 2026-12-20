package desktopcontrol

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
)

// WindowPrivacyRect describes a visible top-level window for screenshot privacy masking.
type WindowPrivacyRect struct {
	PID      int
	WindowID int
	AppName  string
	Title    string
	Bounds   ElementRect
}

// matchesExcludedApp reports whether a window's app name or title matches any configured exclusion rule.
func matchesExcludedApp(win WindowPrivacyRect, excluded []string) bool {
	if len(excluded) == 0 {
		return false
	}
	appNorm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(win.AppName)), ".exe")
	titleNorm := strings.ToLower(strings.TrimSpace(win.Title))
	for _, rule := range excluded {
		r := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rule)), ".exe")
		if r == "" {
			continue
		}
		if (appNorm != "" && strings.Contains(appNorm, r)) || (titleNorm != "" && strings.Contains(titleNorm, r)) {
			return true
		}
	}
	return false
}

// ApplyPrivacyMasks blacks out excluded sensitive application windows (e.g. password managers)
// and/or everything outside an isolated private target window directly on screenshot pixels
// before any image leaves the host or reaches a cloud vision model.
func ApplyPrivacyMasks(res *CallResult, windows []WindowPrivacyRect, excludedApps []string, keepOnly *WindowPrivacyRect) int {
	if res == nil || len(res.Images) == 0 {
		return 0
	}
	var denyRects []image.Rectangle
	for _, w := range windows {
		if w.Bounds.W <= 0 || w.Bounds.H <= 0 {
			continue
		}
		if matchesExcludedApp(w, excludedApps) {
			denyRects = append(denyRects, image.Rect(w.Bounds.X, w.Bounds.Y, w.Bounds.X+w.Bounds.W, w.Bounds.Y+w.Bounds.H))
		}
	}
	var keepRect *image.Rectangle
	if keepOnly != nil && keepOnly.Bounds.W > 0 && keepOnly.Bounds.H > 0 {
		r := image.Rect(keepOnly.Bounds.X, keepOnly.Bounds.Y, keepOnly.Bounds.X+keepOnly.Bounds.W, keepOnly.Bounds.Y+keepOnly.Bounds.H)
		keepRect = &r
	}
	if len(denyRects) == 0 && keepRect == nil {
		return 0
	}

	maskedImages := 0
	for i := range res.Images {
		b64 := strings.TrimSpace(res.Images[i].DataBase64)
		if b64 == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) == 0 {
			continue
		}
		srcImg, format, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		bounds := srcImg.Bounds()
		rgba := image.NewRGBA(bounds)
		draw.Draw(rgba, bounds, srcImg, bounds.Min, draw.Src)

		black := image.NewUniform(color.RGBA{R: 0, G: 0, B: 0, A: 255})
		changed := false

		// Private mode: blackout all pixels outside keepRect.
		if keepRect != nil {
			kr := keepRect.Intersect(bounds)
			if kr.Empty() {
				draw.Draw(rgba, bounds, black, image.Point{}, draw.Src)
				changed = true
			} else {
				// Top strip
				if kr.Min.Y > bounds.Min.Y {
					draw.Draw(rgba, image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Max.X, kr.Min.Y), black, image.Point{}, draw.Src)
					changed = true
				}
				// Bottom strip
				if kr.Max.Y < bounds.Max.Y {
					draw.Draw(rgba, image.Rect(bounds.Min.X, kr.Max.Y, bounds.Max.X, bounds.Max.Y), black, image.Point{}, draw.Src)
					changed = true
				}
				// Left strip
				if kr.Min.X > bounds.Min.X {
					draw.Draw(rgba, image.Rect(bounds.Min.X, kr.Min.Y, kr.Min.X, kr.Max.Y), black, image.Point{}, draw.Src)
					changed = true
				}
				// Right strip
				if kr.Max.X < bounds.Max.X {
					draw.Draw(rgba, image.Rect(kr.Max.X, kr.Min.Y, bounds.Max.X, kr.Max.Y), black, image.Point{}, draw.Src)
					changed = true
				}
			}
		}

		// Excluded sensitive apps: blackout their bounding rectangles.
		for _, dr := range denyRects {
			inter := dr.Intersect(bounds)
			if !inter.Empty() {
				draw.Draw(rgba, inter, black, image.Point{}, draw.Src)
				changed = true
			}
		}

		if !changed {
			continue
		}

		var buf bytes.Buffer
		var encErr error
		mime := strings.ToLower(strings.TrimSpace(res.Images[i].MimeType))
		if format == "jpeg" || strings.Contains(mime, "jpeg") || strings.Contains(mime, "jpg") {
			encErr = jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 85})
			res.Images[i].MimeType = "image/jpeg"
		} else {
			encErr = png.Encode(&buf, rgba)
			res.Images[i].MimeType = "image/png"
		}
		if encErr != nil {
			continue
		}
		res.Images[i].DataBase64 = base64.StdEncoding.EncodeToString(buf.Bytes())
		maskedImages++
	}
	return maskedImages
}

func base64DecodeString(raw string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
}

// ParseWindowPrivacyRects extracts visible window bounds from a "windows" capability CallResult.
func ParseWindowPrivacyRects(res *CallResult) []WindowPrivacyRect {
	if res == nil || res.Data == nil {
		return nil
	}
	var rawList []any
	if arr, ok := res.Data["windows"].([]any); ok {
		rawList = arr
	} else if arr, ok := res.Data["items"].([]any); ok {
		rawList = arr
	}
	out := make([]WindowPrivacyRect, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		bounds, okB := parseRectAny(m["bounds"])
		if !okB {
			bounds, okB = parseRectAny(m["window_bounds"])
		}
		if !okB {
			continue
		}
		pid, _ := coerceInt(m["pid"])
		wid, _ := coerceInt(m["window_id"])
		out = append(out, WindowPrivacyRect{
			PID:      pid,
			WindowID: wid,
			AppName:  firstMapString(m, "app_name", "app", "process_name"),
			Title:    firstMapString(m, "title", "window_title", "name"),
			Bounds:   bounds,
		})
	}
	return out
}
