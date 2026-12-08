//go:build windows

package audio

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const windowsSAPITTSScript = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Speech
$text = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String($env:ASTRORDER_TTS_B64))
$outPath = $env:ASTRORDER_TTS_OUT
$pref = $env:ASTRORDER_TTS_VOICE
$rate = [int]$env:ASTRORDER_TTS_RATE
$synth = New-Object System.Speech.Synthesis.SpeechSynthesizer
try {
    $voices = @($synth.GetInstalledVoices() | Where-Object { $_.Enabled })
    $zhVoices = @($voices | Where-Object { $_.VoiceInfo.Culture.Name -like 'zh*' })
    if ($zhVoices.Count -eq 0) { $zhVoices = $voices }
    $chosen = $null
    if ($pref -eq 'female') {
        $chosen = $zhVoices | Where-Object { $_.VoiceInfo.Name -match 'Huihui|Yaoyao|Xiaoxiao|Xiaoyi' -or $_.VoiceInfo.Gender -eq 'Female' } | Select-Object -First 1
    } else {
        $chosen = $zhVoices | Where-Object { $_.VoiceInfo.Name -match 'Kangkang|Yunxi|Yunjian|Yunyang' -or $_.VoiceInfo.Gender -eq 'Male' } | Select-Object -First 1
    }
    if (-not $chosen -and $zhVoices.Count -gt 0) {
        $chosen = $zhVoices | Select-Object -First 1
    }
    if ($chosen) {
        $synth.SelectVoice($chosen.VoiceInfo.Name)
    }
    $synth.Rate = $rate
    $synth.Volume = 100
    $synth.SetOutputToWaveFile($outPath)
    $synth.Speak($text)
} finally {
    $synth.Dispose()
}
`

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

	// Map multiplier 0.6..1.8 -> SAPI Rate -4..+6 (1.0 -> 0, 1.08 -> 1).
	sapiRate := int(math.Round((rate - 1.0) * 10.0))
	if sapiRate < -6 {
		sapiRate = -6
	}
	if sapiRate > 6 {
		sapiRate = 6
	}

	cmd := exec.CommandContext(
		ctx,
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-Command", windowsSAPITTSScript,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(
		os.Environ(),
		"ASTRORDER_TTS_B64="+base64.StdEncoding.EncodeToString([]byte(text)),
		"ASTRORDER_TTS_OUT="+outPath,
		"ASTRORDER_TTS_VOICE="+voice,
		"ASTRORDER_TTS_RATE="+strconv.Itoa(sapiRate),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("windows sapi tts failed: %w (%s)", err, string(out))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read generated tts wav: %w", err)
	}
	return data, nil
}
