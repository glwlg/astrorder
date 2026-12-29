package main

import "strings"

type astrorderWindowCandidate struct {
	Handle  uintptr
	Title   string
	ExePath string
	Visible bool
	Iconic  bool
}

func baseExeName(p string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(p), `/\`)
	if trimmed == "" {
		return ""
	}
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
		return trimmed[idx+1:]
	}
	return trimmed
}

func isAstrorderMainTitle(title string) bool {
	t := strings.TrimSpace(title)
	return t == "星序" || strings.EqualFold(t, "Astrorder")
}

func isWailsClassicExe(exePath string) bool {
	switch strings.ToLower(baseExeName(exePath)) {
	case "astrorder-wails.exe", "astrorder-wails", "astrorder-legacy.exe", "astrorder-legacy":
		return true
	default:
		return false
	}
}

func isPrimaryNativeAstrorderExe(exePath string) bool {
	switch strings.ToLower(baseExeName(exePath)) {
	case "astrorder.exe", "astrorder", "astrorder-mygo.exe", "astrorder-mygo":
		return true
	default:
		return false
	}
}

func scoreAstrorderWindowCandidate(c astrorderWindowCandidate) int {
	if c.Handle == 0 || !isAstrorderMainTitle(c.Title) {
		return -1
	}
	switch {
	case isPrimaryNativeAstrorderExe(c.ExePath):
		if c.Visible && !c.Iconic {
			return 100
		}
		if c.Visible {
			return 95
		}
		return 90
	case isWailsClassicExe(c.ExePath):
		if c.Visible && !c.Iconic {
			return 30
		}
		if c.Visible {
			return 25
		}
		return 20
	default:
		if c.Visible && !c.Iconic {
			return 70
		}
		if c.Visible {
			return 65
		}
		return 60
	}
}

// selectBestAstrorderWindow picks the best Astrorder main window to focus after a
// PuTTY bastion handoff, strictly preferring the primary native MyGo client
// (Astrorder.exe) over the classic Wails WebView secondary binary (Astrorder-Wails.exe).
func selectBestAstrorderWindow(candidates []astrorderWindowCandidate) (astrorderWindowCandidate, bool) {
	bestScore := -1
	var best astrorderWindowCandidate
	for _, c := range candidates {
		score := scoreAstrorderWindowCandidate(c)
		if score > bestScore {
			bestScore = score
			best = c
		}
	}
	return best, bestScore >= 0
}
