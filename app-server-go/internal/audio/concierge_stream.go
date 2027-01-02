package audio

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	// Calibrated for cross-device 3D-Speaker CAM++ matching (home mic vs outdoor Bluetooth HFP earbuds).
	// Strangers / background TV typically score < 0.25; same speaker across different mics scores 0.36-0.78.
	conciergeOwnerMatchThreshold = 0.36
	conciergeOwnerCompetitorGap  = 0.06
	conciergeShortFollowupWindow = 8 * time.Second
)

// startConciergeNativeCapture defaults to startWASAPICapture and can be overridden in unit tests.
var startConciergeNativeCapture = startWASAPICapture

// ownerVoiceprintCheck holds the decision returned by verifyOwnerVoiceprint.
type ownerVoiceprintCheck struct {
	Accepted       bool
	Gated          bool
	OwnerVerified  bool
	Score          float64
	MatchedSpeaker string
	Reason         string
	Embedding      []float32
}

// resolveOwnerVoiceprint selects the user's ("owner") enrolled speaker profile from
// the local voiceprint library using explicit ID -> ownerName -> self aliases -> single profile.
func resolveOwnerVoiceprint(profiles []SpeakerProfile, requestedID, ownerName string) *SpeakerProfile {
	if len(profiles) == 0 {
		return nil
	}
	reqID := strings.TrimSpace(requestedID)
	if reqID != "" {
		for i := range profiles {
			if profiles[i].ID == reqID {
				cp := profiles[i]
				return &cp
			}
		}
	}

	cleanOwner := strings.TrimSpace(ownerName)
	if cleanOwner != "" {
		for i := range profiles {
			if strings.EqualFold(strings.TrimSpace(profiles[i].Name), cleanOwner) {
				cp := profiles[i]
				return &cp
			}
		}
		for i := range profiles {
			name := strings.TrimSpace(profiles[i].Name)
			if name != "" && (strings.Contains(name, cleanOwner) || strings.Contains(cleanOwner, name)) {
				cp := profiles[i]
				return &cp
			}
		}
	}

	selfAliases := []string{"我", "本尊", "本人", "自己", "me", "self", "owner"}
	for i := range profiles {
		name := strings.TrimSpace(profiles[i].Name)
		for _, alias := range selfAliases {
			if strings.EqualFold(name, alias) {
				cp := profiles[i]
				return &cp
			}
		}
	}

	if len(profiles) == 1 {
		cp := profiles[0]
		return &cp
	}
	return nil
}

// verifyOwnerVoiceprint gates a VAD speech chunk so only the enrolled owner's voiceprint
// is transcribed and forwarded to the Noosphere Avatar.
func verifyOwnerVoiceprint(
	vp *VoiceprintManager,
	pcm16 []byte,
	owner *SpeakerProfile,
	allProfiles []SpeakerProfile,
	gateEnabled bool,
	lastVerifiedAt time.Time,
	now time.Time,
) ownerVoiceprintCheck {
	if !gateEnabled || vp == nil || !vp.IsReady() || owner == nil || len(owner.Embedding) == 0 {
		return ownerVoiceprintCheck{
			Accepted:      true,
			Gated:         false,
			OwnerVerified: false,
		}
	}

	durSec := float64(len(pcm16)/2) / float64(VADSampleRate)
	if durSec < minEmbeddingSeconds {
		if !lastVerifiedAt.IsZero() && now.Sub(lastVerifiedAt) <= conciergeShortFollowupWindow {
			return ownerVoiceprintCheck{
				Accepted:       true,
				Gated:          true,
				OwnerVerified:  true,
				Score:          1.0,
				MatchedSpeaker: owner.Name,
				Reason:         "short_followup",
			}
		}
		return ownerVoiceprintCheck{
			Accepted: false,
			Gated:    true,
			Reason:   "too_short_unverified",
		}
	}

	emb, err := vp.ExtractEmbedding(pcm16)
	if err != nil || len(emb) == 0 {
		return ownerVoiceprintCheck{
			Accepted: false,
			Gated:    true,
			Reason:   "embedding_failed",
		}
	}

	ownerSim := CosineSimilarity(emb, owner.Embedding)
	otherBestSim := -1.0
	otherBestName := ""
	for _, p := range allProfiles {
		if p.ID == owner.ID || len(p.Embedding) != len(emb) {
			continue
		}
		sim := CosineSimilarity(emb, p.Embedding)
		if sim > otherBestSim {
			otherBestSim = sim
			otherBestName = p.Name
		}
	}

	if ownerSim >= conciergeOwnerMatchThreshold && otherBestSim < ownerSim+conciergeOwnerCompetitorGap {
		return ownerVoiceprintCheck{
			Accepted:       true,
			Gated:          true,
			OwnerVerified:  true,
			Score:          ownerSim,
			MatchedSpeaker: owner.Name,
			Embedding:      emb,
		}
	}

	matched := otherBestName
	if otherBestSim < conciergeOwnerMatchThreshold {
		matched = ""
	}
	return ownerVoiceprintCheck{
		Accepted:       false,
		Gated:          true,
		OwnerVerified:  false,
		Score:          ownerSim,
		MatchedSpeaker: matched,
		Reason:         "voiceprint_mismatch",
		Embedding:      emb,
	}
}

// handleConciergeVoiceStream powers hands-free continuous voice listening for the
// full-screen Desktop & Mobile PWA Holographic Avatar, with Silero/Adaptive VAD,
// real-time RMS audio-level feedback, echo-safe mute control, and 3D-Speaker CAM++
// Owner Voiceprint Gating so only the owner's voice is transcribed and sent to the Avatar.
func (s *Service) handleConciergeVoiceStream(conn *websocket.Conn, r *http.Request) {
	if s == nil || conn == nil || r == nil {
		return
	}
	var wsWriteMu sync.Mutex
	sendJSON := func(v any) error {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		return writeWSJSON(conn, v)
	}
	if s.plugin == nil {
		_ = sendJSON(map[string]any{
			"type":    "error",
			"code":    "asr_unavailable",
			"message": "本地流式语音转写引擎未就绪。",
		})
		_ = conn.Close(websocket.StatusTryAgainLater, "ASR unavailable")
		return
	}

	q := r.URL.Query()
	capture := strings.ToLower(strings.TrimSpace(q.Get("capture")))
	if capture != "native" {
		capture = "browser"
	}
	gateEnabled := q.Get("gate") != "0" && !strings.EqualFold(q.Get("gate"), "false")
	reqOwnerID := strings.TrimSpace(q.Get("owner_profile_id"))
	reqOwnerName := strings.TrimSpace(q.Get("owner_name"))
	if s.options.Store != nil {
		if reqOwnerID == "" || reqOwnerName == "" {
			if pref, err := s.options.Store.GetPreference(r.Context(), "concierge:settings"); err == nil && pref.Exists && pref.Value != nil {
				if raw, mErr := json.Marshal(pref.Value); mErr == nil {
					var cfg struct {
						VoiceprintGateEnabled *bool  `json:"voiceprint_gate_enabled"`
						OwnerVoiceprintID     string `json:"owner_voiceprint_id"`
						OwnerVoiceprintName   string `json:"owner_voiceprint_name"`
					}
					if json.Unmarshal(raw, &cfg) == nil {
						if q.Get("gate") == "" && cfg.VoiceprintGateEnabled != nil {
							gateEnabled = *cfg.VoiceprintGateEnabled
						}
						if reqOwnerID == "" {
							reqOwnerID = strings.TrimSpace(cfg.OwnerVoiceprintID)
						}
						if reqOwnerName == "" {
							reqOwnerName = strings.TrimSpace(cfg.OwnerVoiceprintName)
						}
					}
				}
			}
		}
		if reqOwnerName == "" {
			if pref, err := s.options.Store.GetPreference(r.Context(), "noosphere:identity"); err == nil && pref.Exists && pref.Value != nil {
				if raw, mErr := json.Marshal(pref.Value); mErr == nil {
					var id struct {
						OwnerName string `json:"owner_name"`
					}
					if json.Unmarshal(raw, &id) == nil {
						reqOwnerName = strings.TrimSpace(id.OwnerName)
					}
				}
			}
		}
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	_, unregister := s.registerStream(cancel)
	defer unregister()

	var releaseNativeSlot func()
	if capture == "native" {
		releaseNativeSlot = s.claimNativeConciergeStream(ctx, cancel)
		defer releaseNativeSlot()
		if ctx.Err() != nil {
			return
		}
	}

	var profiles []SpeakerProfile
	if s.speakerProfiles != nil {
		profiles, _ = s.speakerProfiles.List(ctx)
	}
	owner := resolveOwnerVoiceprint(profiles, reqOwnerID, reqOwnerName)
	vpReady := s.voiceprint != nil && s.voiceprint.IsReady()
	vpGated := gateEnabled && vpReady && owner != nil

	vadCfg := VADConfig{
		Threshold:          0.46,
		MinSilenceDuration: 0.62,
		MinSpeechDuration:  0.32,
		MaxSpeechDuration:  16.0,
		WindowSize:         vadFrameSize,
	}
	var (
		vad           VADSession
		usedNeuralVAD bool
	)
	if s.voiceprint != nil {
		vad, usedNeuralVAD = s.voiceprint.NewVAD(vadCfg)
	}
	if vad == nil {
		vad = NewBoundedVAD(NewAdaptiveVAD(vadCfg), vadCfg)
		usedNeuralVAD = false
	}
	defer vad.Close()

	transcribePCM := func(runCtx context.Context, pcm []byte) (string, error) {
		if s.plugin == nil {
			return "", errors.New("本地流式语音转写引擎未就绪")
		}
		return s.plugin.TranscribePCM(runCtx, pcm)
	}

	var (
		muted           atomic.Bool
		gateOn          atomic.Bool
		maxRMSBits      atomic.Uint64
		pcmCh           = make(chan []byte, 128)
		workerWg        sync.WaitGroup
		vpMu            sync.RWMutex
		lastRejectedEmb []float32
		early           = newEarlyTranscriber(earlyDefaultPauseMs, transcribePCM)
	)
	defer early.Reset()
	gateOn.Store(gateEnabled)

	recordRMS := func(pcm []byte) {
		if len(pcm) == 0 {
			return
		}
		rms := ComputePCM16RMS(pcm)
		for {
			oldBits := maxRMSBits.Load()
			if rms <= math.Float64frombits(oldBits) {
				return
			}
			if maxRMSBits.CompareAndSwap(oldBits, math.Float64bits(rms)) {
				return
			}
		}
	}

	enqueuePCM := func(pcm []byte) {
		if len(pcm) == 0 || muted.Load() {
			return
		}
		recordRMS(pcm)
		cp := append([]byte(nil), pcm...)
		select {
		case pcmCh <- cp:
		default:
		}
	}

	captureCtx, cancelCapture := context.WithCancel(ctx)
	defer cancelCapture()

	var (
		captureDone   <-chan error
		micAvailable  = true
		effectiveMode = capture
		micNotice     string
	)

	if capture == "native" {
		doneCh, err := startConciergeNativeCapture(captureCtx, false, func(pcm []byte) {
			enqueuePCM(pcm)
		})
		if err != nil {
			code := "capture_lost"
			msg := "本机麦克风启动失败：" + err.Error()
			micNotice = err.Error()
			if errors.Is(err, ErrNoCaptureDevice) {
				code = "no_native_mic"
				micNotice = "no_native_mic"
				msg = "未检测到可用的本机麦克风，已停止聆听。"
			}
			_ = sendJSON(map[string]any{
				"type":          "error",
				"code":          code,
				"message":       msg,
				"mic_available": false,
				"mic_notice":    micNotice,
			})
			_ = conn.Close(websocket.StatusNormalClosure, "Capture Unavailable")
			return
		}
		captureDone = doneCh
	}

	vadLabel := "adaptive"
	if usedNeuralVAD {
		vadLabel = "silero"
	}
	ownerID := ""
	ownerName := ""
	if owner != nil {
		ownerID = owner.ID
		ownerName = owner.Name
	}

	if err := sendJSON(map[string]any{
		"type":               "ready",
		"sample_rate":        VADSampleRate,
		"capture_mode":       effectiveMode,
		"mic_available":      micAvailable,
		"mic_notice":         micNotice,
		"vad_engine":         vadLabel,
		"voiceprint_ready":   vpReady,
		"voiceprint_gated":   vpGated,
		"owner_profile_id":   ownerID,
		"owner_profile_name": ownerName,
	}); err != nil {
		cancelCapture()
		if captureDone != nil {
			<-captureDone
		}
		return
	}

	var (
		captureLost   atomic.Bool
		captureExited chan struct{}
	)
	if captureDone != nil {
		captureExited = make(chan struct{})
		go func() {
			defer close(captureExited)
			capErr, _ := <-captureDone
			if captureCtx.Err() == nil {
				captureLost.Store(true)
				cancelCapture()
				log.Printf("[concierge-stream] native mic capture lost: err=%v", capErr)
				msg := "麦克风连接已断开，已停止聆听。"
				if capErr != nil {
					msg = "麦克风连接已断开（" + capErr.Error() + "），已停止聆听。"
				}
				_ = sendJSON(map[string]any{
					"type":     "speech_state",
					"speaking": false,
				})
				_ = sendJSON(map[string]any{
					"type":          "error",
					"code":          "capture_lost",
					"message":       msg,
					"mic_available": false,
				})
				cancel()
			}
		}()
	}

	// Real-time RMS audio meter at ~15fps so the 3D holographic sphere pulses organically with live voice.
	levelDone := make(chan struct{})
	go func() {
		defer close(levelDone)
		ticker := time.NewTicker(64 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-captureCtx.Done():
				return
			case <-ticker.C:
				rms := 0.0
				if !muted.Load() {
					rms = math.Float64frombits(maxRMSBits.Swap(0))
				} else {
					maxRMSBits.Store(0)
				}
				if err := sendJSON(map[string]any{
					"type": "level",
					"rms":  rms,
				}); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Server-side VAD + Owner Voiceprint Gate + R2T2 ASR Worker
	workerWg.Add(1)
	go func() {
		defer workerWg.Done()
		var (
			wasSpeaking    bool
			lastVerifiedAt time.Time
		)

		handleChunk := func(ck SpeechChunk) {
			if len(ck.PCM16) < (VADSampleRate/4)*2 {
				return
			}
			now := time.Now()
			vpMu.RLock()
			curOwner := owner
			curProfiles := profiles
			vpMu.RUnlock()
			curGate := gateOn.Load()
			durSec := float64(len(ck.PCM16)/2) / float64(VADSampleRate)
			check := verifyOwnerVoiceprint(s.voiceprint, ck.PCM16, curOwner, curProfiles, curGate, lastVerifiedAt, now)
			log.Printf("[concierge-stream] chunk dur=%.2fs gate=%v accepted=%v verified=%v sim=%.3f reason=%s",
				durSec, curGate, check.Accepted, check.OwnerVerified, check.Score, check.Reason)
			if !check.Accepted {
				canEnroll := false
				if len(check.Embedding) > 0 && curOwner != nil {
					vpMu.Lock()
					lastRejectedEmb = append([]float32(nil), check.Embedding...)
					vpMu.Unlock()
					canEnroll = true
				}
				_ = sendJSON(map[string]any{
					"type":            "rejected",
					"reason":          check.Reason,
					"score":           check.Score,
					"threshold":       conciergeOwnerMatchThreshold,
					"matched_speaker": check.MatchedSpeaker,
					"can_enroll":      canEnroll,
				})
				return
			}
			if check.OwnerVerified {
				lastVerifiedAt = now
			}
			text, earlyHit := early.Take(ctx)
			if !earlyHit {
				var err error
				text, err = transcribePCM(ctx, ck.PCM16)
				if err != nil {
					if ctx.Err() == nil {
						log.Printf("[concierge-stream] TranscribePCM bytes=%d err=%v", len(ck.PCM16), err)
					}
					return
				}
			}
			text = strings.TrimSpace(text)
			if text == "" {
				log.Printf("[concierge-stream] TranscribePCM returned empty text for dur=%.2fs", durSec)
				return
			}
			_ = sendJSON(map[string]any{
				"type":             "utterance",
				"text":             text,
				"owner_verified":   check.OwnerVerified,
				"voiceprint_gated": check.Gated,
				"score":            check.Score,
				"speaker":          check.MatchedSpeaker,
				"early_hit":        earlyHit,
			})
		}

		for pcm := range pcmCh {
			if muted.Load() {
				early.Reset()
				if wasSpeaking {
					wasSpeaking = false
					_ = sendJSON(map[string]any{"type": "speech_state", "speaking": false})
				}
				_ = vad.Flush()
				continue
			}
			early.Feed(ctx, pcm)
			chunks := vad.AcceptPCM16(pcm)
			speakingNow := vad.IsSpeech()
			if speakingNow != wasSpeaking {
				wasSpeaking = speakingNow
				_ = sendJSON(map[string]any{"type": "speech_state", "speaking": speakingNow})
			}
			for _, ck := range chunks {
				if wasSpeaking {
					wasSpeaking = false
					_ = sendJSON(map[string]any{"type": "speech_state", "speaking": false})
				}
				handleChunk(ck)
			}
		}
	}()

	var stopOnce sync.Once
	shutdown := func() {
		stopOnce.Do(func() {
			cancelCapture()
			if captureExited != nil {
				<-captureExited
			}
			<-levelDone
			close(pcmCh)
			workerWg.Wait()
		})
	}
	defer func() {
		cancel()
		shutdown()
		if captureLost.Load() {
			_ = conn.Close(websocket.StatusNormalClosure, "Capture Lost")
		}
	}()

	for {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if msgType == websocket.MessageBinary {
			if capture == "browser" {
				enqueuePCM(data)
			}
			continue
		}
		if msgType == websocket.MessageText {
			var ctrl wsControlMessage
			if err := json.Unmarshal(data, &ctrl); err != nil {
				continue
			}
			switch ctrl.Type {
			case "mute":
				muted.Store(ctrl.Muted)
				if ctrl.Muted {
					maxRMSBits.Store(0)
				}
			case "set_gate":
				if ctrl.Enabled != nil {
					gateOn.Store(*ctrl.Enabled)
					vpMu.RLock()
					hasOwner := owner != nil
					vpMu.RUnlock()
					_ = sendJSON(map[string]any{
						"type":             "gate_updated",
						"voiceprint_gated": *ctrl.Enabled && vpReady && hasOwner,
						"gate_enabled":     *ctrl.Enabled,
					})
				}
			case "enroll_last":
				vpMu.Lock()
				emb := append([]float32(nil), lastRejectedEmb...)
				curOwner := owner
				vpMu.Unlock()
				if len(emb) > 0 && curOwner != nil && s.speakerProfiles != nil {
					if summary, err := s.speakerProfiles.UpsertByName(ctx, curOwner.Name, emb, 1); err == nil {
						if refreshed, lErr := s.speakerProfiles.List(ctx); lErr == nil {
							nextOwner := resolveOwnerVoiceprint(refreshed, curOwner.ID, curOwner.Name)
							vpMu.Lock()
							profiles = refreshed
							if nextOwner != nil {
								owner = nextOwner
							}
							lastRejectedEmb = nil
							vpMu.Unlock()
						}
						_ = sendJSON(map[string]any{
							"type":         "enrolled",
							"speaker_name": summary.Name,
							"sample_count": summary.SampleCount,
						})
					}
				}
			case "cancel", "stop":
				shutdown()
				_ = sendJSON(map[string]any{"type": "done"})
				_ = conn.Close(websocket.StatusNormalClosure, "Done")
				return
			}
		}
	}
}
