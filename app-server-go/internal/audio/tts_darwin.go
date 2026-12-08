//go:build darwin

package audio

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func isSystemTTSSupported() bool {
	return true
}

func synthesizeSystemTTS(ctx context.Context, text string, voice string, rate float64) ([]byte, error) {
	tmpFile, err := os.CreateTemp("", "astrorder-tts-*.wav")
	if err != nil {
		return nil, fmt.Errorf("create temp wav: %w", err)
	}
	outPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(outPath)

	// macOS `say` default rate ~175 wpm; scale smoothly with 0.6..1.8.
	wpm := int(math.Round(175.0 * rate))
	if wpm < 110 {
		wpm = 110
	}
	if wpm > 320 {
		wpm = 320
	}

	args := []string{"-r", strconv.Itoa(wpm), "-o", outPath, "--data-format=LEI16@22050"}
	if strings.EqualFold(voice, "female") {
		args = append(args, "-v", "Tingting")
	}
	args = append(args, text)

	cmd := exec.CommandContext(ctx, "/usr/bin/say", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Retry once without explicit -v in case Tingting isn't installed on this macOS locale.
		if strings.EqualFold(voice, "female") {
			fallback := exec.CommandContext(ctx, "/usr/bin/say", "-r", strconv.Itoa(wpm), "-o", outPath, "--data-format=LEI16@22050", text)
			if out2, err2 := fallback.CombinedOutput(); err2 != nil {
				return nil, fmt.Errorf("macos say tts failed: %w (%s)", err2, string(out2))
			}
		} else {
			return nil, fmt.Errorf("macos say tts failed: %w (%s)", err, string(out))
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read generated tts wav: %w", err)
	}
	return data, nil
}
