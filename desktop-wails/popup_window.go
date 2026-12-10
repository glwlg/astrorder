package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	maxPopupWindows    = 16
	defaultPopupWidth  = 1180
	defaultPopupHeight = 820
	minPopupWidth      = 640
	minPopupHeight     = 460
	maxPopupWidth      = 2400
	maxPopupHeight     = 1600
)

var popupWindowSeq atomic.Uint64

func sanitizePopupPath(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") || strings.HasPrefix(trimmed, "//") {
		return "", errors.New("无效的弹窗路由")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil || parsed.Scheme != "" || parsed.Host != "" {
		return "", errors.New("无效的弹窗路由")
	}
	if parsed.Path != "/popout" {
		return "", errors.New("仅允许打开独立工作台窗口路由")
	}
	return parsed.RequestURI(), nil
}

func normalizePopupKey(rawKey string) string {
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		return "popout-anon-" + strconv.FormatUint(popupWindowSeq.Add(1), 10)
	}
	sum := sha256.Sum256([]byte(trimmed))
	return "popout-" + hex.EncodeToString(sum[:8])
}

func clampPopupSize(width, height int) (int, int) {
	if width <= 0 {
		width = defaultPopupWidth
	}
	if height <= 0 {
		height = defaultPopupHeight
	}
	if width < minPopupWidth {
		width = minPopupWidth
	} else if width > maxPopupWidth {
		width = maxPopupWidth
	}
	if height < minPopupHeight {
		height = minPopupHeight
	} else if height > maxPopupHeight {
		height = maxPopupHeight
	}
	return width, height
}

func formatPopupWindowTitle(rawTitle string) (cleanTitle, windowTitle string) {
	cleanTitle = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(rawTitle, "\r", " "), "\n", " "))
	runes := []rune(cleanTitle)
	if len(runes) > 72 {
		cleanTitle = string(runes[:72]) + "…"
	}
	if cleanTitle == "" {
		return "", "星序"
	}
	return cleanTitle, cleanTitle + " · 星序"
}

func (s *ShellService) lookupPopupWindow(id uint) (*application.WebviewWindow, bool) {
	s.popupMu.Lock()
	defer s.popupMu.Unlock()
	for _, win := range s.popupWindows {
		if win != nil && win.ID() == id {
			return win, true
		}
	}
	return nil, false
}

func (s *ShellService) removePopupWindow(target *application.WebviewWindow) {
	if target == nil {
		return
	}
	s.popupMu.Lock()
	defer s.popupMu.Unlock()
	for key, win := range s.popupWindows {
		if win == target {
			delete(s.popupWindows, key)
		}
	}
}

func (s *ShellService) OpenPopupWindow(key, rawPath, title string, width, height int) error {
	if s.app == nil {
		return errors.New("desktop application not available")
	}
	cleanPath, err := sanitizePopupPath(rawPath)
	if err != nil {
		return err
	}
	cleanTitle, windowTitle := formatPopupWindowTitle(title)
	w, h := clampPopupSize(width, height)
	winKey := normalizePopupKey(key)

	s.popupMu.Lock()
	if s.popupWindows == nil {
		s.popupWindows = make(map[string]*application.WebviewWindow)
	}
	if existing := s.popupWindows[winKey]; existing != nil {
		s.popupMu.Unlock()
		existing.SetTitle(windowTitle)
		revealWindow(existing)
		detail, _ := json.Marshal(map[string]string{
			"path":  cleanPath,
			"title": cleanTitle,
		})
		existing.ExecJS("window.dispatchEvent(new CustomEvent('astrorder:popout-load',{detail:" + string(detail) + "}))")
		return nil
	}
	if len(s.popupWindows) >= maxPopupWindows {
		s.popupMu.Unlock()
		return errors.New("同时打开的独立窗口已达上限，请先关闭部分窗口")
	}

	opts := application.WebviewWindowOptions{
		Name:             winKey,
		Title:            windowTitle,
		Width:            w,
		Height:           h,
		MinWidth:         minPopupWidth,
		MinHeight:        minPopupHeight,
		URL:              cleanPath,
		Frameless:        true,
		BackgroundColour: application.NewRGB(226, 224, 214),
		EnableFileDrop:   true,
	}
	applyPlatformMainWindowOptions(&opts)
	win := s.app.Window.NewWithOptions(opts)
	bindWindowStateEvents(win)
	bindWindowDisplayEvents(s, win, minPopupWidth, minPopupHeight)
	s.popupWindows[winKey] = win
	s.popupMu.Unlock()

	win.RegisterHook(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		s.removePopupWindow(win)
		unregisterStandardWindow(win)
		if s.webAI != nil {
			s.webAI.hideForHost(win)
		}
	})
	win.Show().Focus()
	return nil
}
