package audio

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	MaxStreamBytes = 16000 * 2 * 60 * 10 // 10 minutes of 16kHz 16-bit mono = 19,200,000 bytes
)

type wsControlMessage struct {
	Type       string `json:"type"`
	Bookmarked bool   `json:"bookmarked,omitempty"`
	Muted      bool   `json:"muted,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	ClusterID  string `json:"cluster_id,omitempty"`
	SegmentID  string `json:"segment_id,omitempty"`
	Speaker    string `json:"speaker,omitempty"`
	ProfileID  string `json:"profile_id,omitempty"`
	ApplyToAll bool   `json:"apply_to_all,omitempty"`
}

func (s *Service) handleLocalStream(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowserWebSocket(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin is validated by AuthorizeBrowser
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	releaseActivity := s.plugin.BeginActivity()
	defer releaseActivity()

	// Ensure local plugin is running (waking transparently if idle-sleeping) and verified healthy
	if err := s.plugin.EnsureRunning(r.Context()); err != nil || !s.plugin.IsHealthy(r.Context()) {
		_ = writeWSJSON(conn, map[string]any{
			"type":    "error",
			"message": "R2T2 本地流式听写插件未运行。",
		})
		_ = conn.Close(1013, "Try Again Later")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "concierge" {
		if !s.isNoosphereAvatarPluginEnabled(r.Context()) {
			_ = writeWSJSON(conn, map[string]any{
				"type":      "error",
				"message":   "插件「识海化身」未启用，请先在功能与插件中开启。",
				"plugin_id": "workspace-noosphere-avatar",
			})
			_ = conn.Close(websocket.StatusPolicyViolation, "Noosphere Avatar plugin disabled")
			return
		}
		s.handleConciergeVoiceStream(conn, r)
		return
	}
	diarize := r.URL.Query().Get("diarize") == "1" || strings.EqualFold(r.URL.Query().Get("diarize"), "true")
	if diarize || mode == "system" || mode == "dual" {
		s.handleDiarizedMeetingStream(conn, r, mode)
		return
	}

	s.handleSimpleLocalStream(conn, r)
}

// handleSimpleLocalStream preserves the lightweight single-buffer real-time dictation
// protocol used by chat voice input and existing WebSocket tests.
// When ?companion_id=<id> is provided, PCM16 is captured from the remote audio
// companion's microphone instead of the browser WebSocket binary stream.
func (s *Service) handleSimpleLocalStream(conn *websocket.Conn, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	_, unregister := s.registerStream(cancel)
	defer unregister()

	var wsWriteMu sync.Mutex
	sendJSON := func(v any) error {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		return writeWSJSON(conn, v)
	}

	var pcmMu sync.Mutex
	pcm := make([]byte, 0, 32000*10)
	pendingCommits := make([][]byte, 0, 4)
	var transcript string
	stopping := false
	changed := make(chan struct{}, 1)
	signalChanged := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}

	captureCtx, cancelCapture := context.WithCancel(ctx)
	defer cancelCapture()

	companionID := strings.TrimSpace(r.URL.Query().Get("companion_id"))
	var (
		companionWaitDone chan struct{}
		readyPayload      = map[string]any{
			"type":        "ready",
			"sample_rate": 16000,
		}
	)
	if companionID != "" {
		capRes, capErr := s.companions.StartCapture(captureCtx, companionID, "mic", func(_ byte, data []byte) {
			if len(data) == 0 {
				return
			}
			pcmMu.Lock()
			if len(pcm)+len(data) > MaxStreamBytes {
				pcmMu.Unlock()
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": "单次流式听写不能超过 10 分钟。",
				})
				_ = conn.Close(1009, "Message Too Big")
				cancel()
				return
			}
			pcm = append(pcm, data...)
			pcmMu.Unlock()
			signalChanged()
		})
		if capErr != nil {
			_ = sendJSON(map[string]any{
				"type":    "error",
				"message": capErr.Error(),
			})
			_ = conn.Close(1013, "Companion Audio Unavailable")
			return
		}
		readyPayload["companion_id"] = capRes.CompanionID
		readyPayload["companion_name"] = capRes.CompanionName
		companionWaitDone = make(chan struct{})
		go func() {
			defer close(companionWaitDone)
			if err, ok := <-capRes.Done; ok && err != nil && captureCtx.Err() == nil {
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": err.Error(),
				})
				_ = conn.Close(1013, "Companion Disconnected")
				cancel()
			}
		}()
	}

	if err := sendJSON(readyPayload); err != nil {
		cancelCapture()
		if companionWaitDone != nil {
			<-companionWaitDone
		}
		return
	}

	inferDone := make(chan struct{})

	go func() {
		defer close(inferDone)
		lastInferenceSize := 0

		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}

			for {
				pcmMu.Lock()
				var commitBuf []byte
				if len(pendingCommits) > 0 {
					commitBuf = pendingCommits[0]
					pendingCommits = pendingCommits[1:]
				}
				pcmMu.Unlock()
				if commitBuf == nil {
					break
				}
				segText := transcript
				if len(commitBuf) > 0 {
					t, err := s.plugin.TranscribePCM(ctx, commitBuf)
					if err != nil {
						if ctx.Err() == nil {
							_ = sendJSON(map[string]any{
								"type":    "error",
								"message": "本地流式听写失败，请重试。",
							})
							_ = conn.Close(1011, "Internal Error")
						}
						return
					}
					segText = t
				}
				lastInferenceSize = 0
				transcript = ""
				_ = sendJSON(map[string]any{
					"type": "segment",
					"text": segText,
				})
			}

			pcmMu.Lock()
			currentPCM := append([]byte(nil), pcm...)
			isStopping := stopping
			pcmMu.Unlock()

			size := len(currentPCM)
			if size > lastInferenceSize && (isStopping || size-lastInferenceSize >= 32000) {
				t, err := s.plugin.TranscribePCM(ctx, currentPCM)
				if err != nil {
					if ctx.Err() == nil {
						_ = sendJSON(map[string]any{
							"type":    "error",
							"message": "本地流式听写失败，请重试。",
						})
						_ = conn.Close(1011, "Internal Error")
					}
					return
				}
				lastInferenceSize = size
				transcript = t
				_ = sendJSON(map[string]any{
					"type": "transcript",
					"text": transcript,
				})
			}

			if isStopping {
				pcmMu.Lock()
				stillPending := len(pendingCommits) > 0 || len(pcm) != lastInferenceSize
				pcmMu.Unlock()
				if !stillPending {
					_ = sendJSON(map[string]any{
						"type": "done",
						"text": transcript,
					})
					_ = conn.Close(websocket.StatusNormalClosure, "Done")
					return
				}
				signalChanged()
			}
		}
	}()

	defer func() {
		cancelCapture()
		if companionWaitDone != nil {
			<-companionWaitDone
		}
		cancel()
		<-inferDone
	}()

	for {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			cancel()
			return
		}

		if msgType == websocket.MessageBinary {
			if companionID != "" {
				continue
			}
			pcmMu.Lock()
			if len(pcm)+len(data) > MaxStreamBytes {
				pcmMu.Unlock()
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": "单次流式听写不能超过 10 分钟。",
				})
				_ = conn.Close(1009, "Message Too Big")
				cancel()
				return
			}
			pcm = append(pcm, data...)
			pcmMu.Unlock()
			signalChanged()
			continue
		}

		if msgType == websocket.MessageText {
			var ctrl wsControlMessage
			if err := json.Unmarshal(data, &ctrl); err != nil {
				continue
			}
			if ctrl.Type == "cancel" {
				cancelCapture()
				if companionWaitDone != nil {
					<-companionWaitDone
				}
				_ = sendJSON(map[string]any{
					"type": "cancelled",
				})
				_ = conn.Close(websocket.StatusNormalClosure, "Cancelled")
				cancel()
				return
			}
			if ctrl.Type == "commit" {
				pcmMu.Lock()
				commitBuf := append([]byte(nil), pcm...)
				pcm = make([]byte, 0, 32000*10)
				pendingCommits = append(pendingCommits, commitBuf)
				pcmMu.Unlock()
				signalChanged()
				continue
			}
			if ctrl.Type == "stop" {
				cancelCapture()
				if companionWaitDone != nil {
					<-companionWaitDone
				}
				pcmMu.Lock()
				stopping = true
				pcmMu.Unlock()
				signalChanged()
				select {
				case <-inferDone:
				case <-ctx.Done():
				}
				return
			}
		}
	}
}

type diarizedTrackMsg struct {
	pcm        []byte
	flush      bool
	bookmarked bool
}

// handleDiarizedMeetingStream powers server-side Silero/Adaptive VAD segmentation,
// real-time 3D-Speaker CAM++ voiceprint diarization, optional Windows WASAPI loopback +
// mic dual-track capture, and post-meeting global AHC refinement.
func (s *Service) handleDiarizedMeetingStream(conn *websocket.Conn, r *http.Request, mode string) {
	companionID := strings.TrimSpace(r.URL.Query().Get("companion_id"))
	if companionID != "" {
		mode = normalizeCompanionCaptureMode(mode)
	} else if mode != "system" && mode != "dual" {
		mode = "browser"
	}
	micSource := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mic_source")))
	streamMeetingID := strings.TrimSpace(r.URL.Query().Get("meeting_id"))
	offsetSec, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("offset_sec")))
	if offsetSec < 0 {
		offsetSec = 0
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	_, unregister := s.registerMeetingStream(cancel)
	defer unregister()

	var wsWriteMu sync.Mutex
	sendJSON := func(v any) error {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		return writeWSJSON(conn, v)
	}

	var profiles []SpeakerProfile
	if s.speakerProfiles != nil {
		profiles, _ = s.speakerProfiles.List(ctx)
	}
	diarizer := newMeetingDiarizer("", s.voiceprint, s.sessionCache, profiles)
	if s.options.Store != nil {
		if pref, err := s.options.Store.GetPreference(ctx, "noosphere:identity"); err == nil && pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				var id struct {
					OwnerName string `json:"owner_name"`
				}
				if json.Unmarshal(raw, &id) == nil && strings.TrimSpace(id.OwnerName) != "" {
					diarizer.SetSelfSpeakerName(id.OwnerName)
				}
			}
		}
	}
	unregisterDiarizer := s.registerDiarizer(diarizer)
	defer unregisterDiarizer()

	vadCfg := VADConfig{
		Threshold:          0.48,
		MinSilenceDuration: 0.35,
		MinSpeechDuration:  0.25,
		MaxSpeechDuration:  8.0,
		WindowSize:         vadFrameSize,
	}

	// Capture context is cancelled first on "stop" so VAD tracks flush cleanly before ctx ends.
	captureCtx, cancelCapture := context.WithCancel(ctx)
	defer cancelCapture()

	var (
		tracksMu          sync.Mutex
		tracksWg          sync.WaitGroup
		activeTracks      []chan diarizedTrackMsg
		browserTrackCh    chan diarizedTrackMsg
		effectiveMode     = mode
		notices           []string
		usedNeuralVAD     bool
		maxRMSBits        atomic.Uint64
		sendLevels        = mode == "system" || mode == "dual" || companionID != ""
		companionName     string
		companionWaitDone chan struct{}
	)

	recordRMS := func(pcm []byte) {
		if !sendLevels || len(pcm) == 0 {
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

	spawnTrack := func(trackName string) chan diarizedTrackMsg {
		vad, neural := s.voiceprint.NewVAD(vadCfg)
		if neural {
			usedNeuralVAD = true
		}
		ch := make(chan diarizedTrackMsg, 512)
		tracksMu.Lock()
		activeTracks = append(activeTracks, ch)
		tracksMu.Unlock()

		tracksWg.Add(1)
		go func() {
			defer tracksWg.Done()
			defer vad.Close()

			type queuedSpeechChunk struct {
				chunk      SpeechChunk
				bookmarked bool
			}

			var (
				preRollPCM        []byte
				previewPCM        []byte
				previewBytesSince int
				previewStart      int
				startedAt         = time.Now()
				emitCh            = make(chan queuedSpeechChunk, 64)
				emitWg            sync.WaitGroup
				previewWg         sync.WaitGroup
				emitInFlight      atomic.Int32
				previewInFlight   atomic.Bool
				previewGen        atomic.Uint64
			)
			const (
				maxPreRollBytes    = VADSampleRate * 2 * 4 / 10 // 0.4s pre-roll so interim preview includes first syllable
				maxPreviewBytes    = VADSampleRate * 2 * 10     // rolling 10s preview window (never freezes)
				previewCadenceByte = VADSampleRate * 2 * 11 / 10
			)

			emitChunk := func(chunk SpeechChunk, bookmarked bool) {
				if len(chunk.PCM16) < (VADSampleRate/4)*2 { // skip < 250ms blips
					return
				}
				subChunks := diarizer.SplitChunkBySpeakerChange(chunk)
				for subIdx, sub := range subChunks {
					if len(sub.PCM16) < (VADSampleRate/4)*2 {
						continue
					}
					text, err := s.plugin.TranscribePCM(ctx, sub.PCM16)
					if err != nil {
						if ctx.Err() == nil {
							log.Printf("[meeting-stream] TranscribePCM track=%s bytes=%d err=%v", trackName, len(sub.PCM16), err)
						}
						continue
					}
					text = strings.TrimSpace(text)
					if text == "" {
						continue
					}
					segSec := offsetSec + int(sub.StartSeconds())
					if segSec < offsetSec {
						segSec = offsetSec + int(time.Since(startedAt).Seconds())
					}
					segID := randomAudioID("seg")
					assign := diarizer.AssignUtterance(segID, trackName, float64(segSec), sub.PCM16)
					log.Printf(
						"[meeting-stream] session=%s seg=%s track=%s dur=%.2fs sub=%d/%d cid=%s spk=%s pid=%s prof_sim=%.3f clus_sim=%.3f",
						diarizer.SessionID(), segID, trackName, assign.DurSec, subIdx+1, len(subChunks),
						assign.ClusterID, assign.Speaker, assign.ProfileID, assign.BestProfileSim, assign.BestClusterSim,
					)
					segBookmarked := bookmarked && subIdx == len(subChunks)-1
					_ = sendJSON(map[string]any{
						"type":       "segment",
						"segment_id": segID,
						"text":       text,
						"seconds":    segSec,
						"speaker":    assign.Speaker,
						"cluster_id": assign.ClusterID,
						"profile_id": assign.ProfileID,
						"track":      trackName,
						"session_id": diarizer.SessionID(),
						"bookmarked": segBookmarked,
					})
					if whisperHook := s.getMeetingWhisperHook(); whisperHook != nil {
						whisperTargetID := streamMeetingID
						if whisperTargetID == "" {
							whisperTargetID = diarizer.SessionID()
						}
						go func(mID, sID, spk, txt string, sec int, segKey string) {
							wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
							defer wCancel()
							whispers := whisperHook(wCtx, mID, spk, txt, sec)
							if len(whispers) > 0 {
								_ = sendJSON(map[string]any{
									"type":       "whisper",
									"meeting_id": mID,
									"session_id": sID,
									"segment_id": segKey,
									"whispers":   whispers,
								})
							}
						}(whisperTargetID, diarizer.SessionID(), assign.Speaker, text, segSec, segID)
					}
				}
			}

			// Dedicated ordered ASR/diarization worker so slow inference NEVER blocks
			// real-time PCM ingestion or drops incoming microphone/WASAPI frames.
			emitWg.Add(1)
			go func() {
				defer emitWg.Done()
				for item := range emitCh {
					emitInFlight.Add(1)
					emitChunk(item.chunk, item.bookmarked)
					emitInFlight.Add(-1)
				}
			}()

			enqueueEmit := func(ck SpeechChunk, bookmarked bool) {
				if len(ck.PCM16) < (VADSampleRate/4)*2 {
					return
				}
				select {
				case emitCh <- queuedSpeechChunk{chunk: ck, bookmarked: bookmarked}:
				case <-ctx.Done():
				}
			}

			for msg := range ch {
				if msg.flush {
					chunks := vad.Flush()
					previewGen.Add(1)
					previewPCM = previewPCM[:0]
					previewBytesSince = 0
					for i, ck := range chunks {
						enqueueEmit(ck, msg.bookmarked && i == len(chunks)-1)
					}
					continue
				}
				if len(msg.pcm) == 0 {
					continue
				}
				chunks := vad.AcceptPCM16(msg.pcm)
				if len(chunks) > 0 {
					previewGen.Add(1)
					previewPCM = previewPCM[:0]
					previewBytesSince = 0
					for _, ck := range chunks {
						enqueueEmit(ck, false)
					}
					continue
				}
				if vad.IsSpeech() {
					if len(previewPCM) == 0 {
						previewStart = offsetSec + int(time.Since(startedAt).Seconds())
						if len(preRollPCM) > 0 {
							previewPCM = append(previewPCM, preRollPCM...)
							preRollPCM = preRollPCM[:0]
						}
					}
					previewPCM = append(previewPCM, msg.pcm...)
					if len(previewPCM) > maxPreviewBytes {
						previewPCM = append(previewPCM[:0], previewPCM[len(previewPCM)-maxPreviewBytes:]...)
					}
					previewBytesSince += len(msg.pcm)
					if previewBytesSince >= previewCadenceByte && emitInFlight.Load() == 0 && len(emitCh) == 0 && previewInFlight.CompareAndSwap(false, true) {
						snap := append([]byte(nil), previewPCM...)
						gen := previewGen.Load()
						pStart := previewStart
						previewBytesSince = 0
						previewWg.Add(1)
						go func() {
							defer previewWg.Done()
							defer previewInFlight.Store(false)
							pCtx, pCancel := context.WithTimeout(ctx, 4*time.Second)
							defer pCancel()
							t, err := s.plugin.TranscribePCM(pCtx, snap)
							if err != nil || previewGen.Load() != gen {
								return
							}
							t = strings.TrimSpace(t)
							if t == "" {
								return
							}
							previewSpeaker := ""
							if trackName == "mic" && diarizer.IsSystemTrackActive() {
								previewSpeaker = diarizer.SelfSpeakerLabel()
							}
							_ = sendJSON(map[string]any{
								"type":    "transcript",
								"text":    t,
								"track":   trackName,
								"speaker": previewSpeaker,
								"seconds": pStart,
							})
						}()
					}
				} else {
					if len(previewPCM) > 0 {
						previewGen.Add(1)
						previewPCM = previewPCM[:0]
						previewBytesSince = 0
					}
					preRollPCM = append(preRollPCM, msg.pcm...)
					if len(preRollPCM) > maxPreRollBytes {
						preRollPCM = append(preRollPCM[:0], preRollPCM[len(preRollPCM)-maxPreRollBytes:]...)
					}
				}
			}

			// Final flush on channel close, then wait for all queued ASR chunks before returning
			previewGen.Add(1)
			for _, ck := range vad.Flush() {
				enqueueEmit(ck, false)
			}
			close(emitCh)
			emitWg.Wait()
			previewWg.Wait()
		}()

		return ch
	}

	enqueuePCM := func(ch chan diarizedTrackMsg, pcm []byte) {
		if ch == nil || len(pcm) == 0 {
			return
		}
		cp := append([]byte(nil), pcm...)
		select {
		case ch <- diarizedTrackMsg{pcm: cp}:
		default:
		}
	}

	var captureDoneChans []<-chan error

	if companionID != "" {
		var sysCh, micCh chan diarizedTrackMsg
		switch mode {
		case "system":
			sysCh = spawnTrack("system")
		case "dual":
			sysCh = spawnTrack("system")
			micCh = spawnTrack("mic")
		default: // "mic" -> single-track multi-speaker conference diarization
			micCh = spawnTrack("")
		}

		capRes, capErr := s.companions.StartCapture(captureCtx, companionID, mode, func(track byte, pcm []byte) {
			recordRMS(pcm)
			switch track {
			case CompanionTrackSystem:
				if sysCh != nil {
					enqueuePCM(sysCh, pcm)
				} else if micCh != nil {
					enqueuePCM(micCh, pcm)
				}
			default:
				if micCh != nil {
					enqueuePCM(micCh, pcm)
				} else if sysCh != nil {
					enqueuePCM(sysCh, pcm)
				}
			}
		})
		if capErr != nil {
			cancelCapture()
			tracksMu.Lock()
			tracks := append([]chan diarizedTrackMsg(nil), activeTracks...)
			activeTracks = nil
			tracksMu.Unlock()
			for _, ch := range tracks {
				close(ch)
			}
			tracksWg.Wait()
			_ = sendJSON(map[string]any{
				"type":    "error",
				"message": capErr.Error(),
			})
			_ = conn.Close(1013, "Companion Audio Unavailable")
			return
		}

		companionName = capRes.CompanionName
		effectiveMode = capRes.EffectiveMode
		notices = append(notices, capRes.Notices...)
		companionWaitDone = make(chan struct{})
		go func() {
			defer close(companionWaitDone)
			if err, ok := <-capRes.Done; ok && err != nil && captureCtx.Err() == nil {
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": err.Error(),
				})
				cancel()
			}
		}()
	} else {
		switch mode {
		case "system":
			sysCh := spawnTrack("system")
			doneCh, err := startWASAPICapture(captureCtx, true, func(pcm []byte) {
				recordRMS(pcm)
				enqueuePCM(sysCh, pcm)
			})
			if err != nil {
				cancelCapture()
				close(sysCh)
				tracksWg.Wait()
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": "无法开启系统声音采集：" + err.Error(),
				})
				_ = conn.Close(1013, "System Audio Unavailable")
				return
			}
			captureDoneChans = append(captureDoneChans, doneCh)

		case "dual":
			sysCh := spawnTrack("system")
			sysDone, err := startWASAPICapture(captureCtx, true, func(pcm []byte) {
				recordRMS(pcm)
				enqueuePCM(sysCh, pcm)
			})
			if err != nil {
				cancelCapture()
				close(sysCh)
				tracksWg.Wait()
				_ = sendJSON(map[string]any{
					"type":    "error",
					"message": "无法开启系统声音采集：" + err.Error(),
				})
				_ = conn.Close(1013, "System Audio Unavailable")
				return
			}
			captureDoneChans = append(captureDoneChans, sysDone)

			if micSource == "browser" {
				browserTrackCh = spawnTrack("mic")
			} else {
				micCh := spawnTrack("mic")
				micDone, micErr := startWASAPICapture(captureCtx, false, func(pcm []byte) {
					recordRMS(pcm)
					enqueuePCM(micCh, pcm)
				})
				if micErr != nil {
					close(micCh)
					// Remove closed micCh from activeTracks so stop doesn't double-close it
					tracksMu.Lock()
					for i, tc := range activeTracks {
						if tc == micCh {
							activeTracks = append(activeTracks[:i], activeTracks[i+1:]...)
							break
						}
					}
					tracksMu.Unlock()
					effectiveMode = "system"
					if errors.Is(micErr, ErrNoCaptureDevice) {
						notices = append(notices, "未检测到可用麦克风，已自动以「仅系统声音」模式录制")
					} else {
						notices = append(notices, "本地麦克风暂不可用，已自动以「仅系统声音」模式录制")
					}
				} else {
					captureDoneChans = append(captureDoneChans, micDone)
				}
			}

		default:
			// Single browser mic with server-side Silero/Adaptive VAD + CAM++ voiceprint diarization
			browserTrackCh = spawnTrack("")
		}
	}

	vadLabel := "adaptive"
	if usedNeuralVAD {
		vadLabel = "silero"
	}
	readyMsg := map[string]any{
		"type":             "ready",
		"sample_rate":      16000,
		"session_id":       diarizer.SessionID(),
		"capture_mode":     effectiveMode,
		"vad_engine":       vadLabel,
		"voiceprint_ready": s.voiceprint != nil && s.voiceprint.IsReady(),
	}
	if companionID != "" {
		readyMsg["companion_id"] = companionID
		readyMsg["companion_name"] = companionName
	}
	if err := sendJSON(readyMsg); err != nil {
		cancelCapture()
		if companionWaitDone != nil {
			<-companionWaitDone
		}
		for _, ch := range activeTracks {
			close(ch)
		}
		tracksWg.Wait()
		return
	}

	for _, n := range notices {
		_ = sendJSON(map[string]any{
			"type":    "notice",
			"message": n,
		})
	}

	// Emit native capture waveform RMS levels at ~15 fps so UI waveform animates cleanly.
	var levelDone chan struct{}
	if sendLevels {
		levelDone = make(chan struct{})
		go func() {
			defer close(levelDone)
			ticker := time.NewTicker(68 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-captureCtx.Done():
					return
				case <-ticker.C:
					rms := math.Float64frombits(maxRMSBits.Swap(0))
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
	}

	var closeTracksOnce sync.Once
	stopCaptureAndWaitTracks := func() {
		closeTracksOnce.Do(func() {
			cancelCapture()
			for _, d := range captureDoneChans {
				<-d
			}
			if companionWaitDone != nil {
				<-companionWaitDone
			}
			if levelDone != nil {
				<-levelDone
			}
			tracksMu.Lock()
			tracks := append([]chan diarizedTrackMsg(nil), activeTracks...)
			activeTracks = nil
			tracksMu.Unlock()
			for _, ch := range tracks {
				close(ch)
			}
			tracksWg.Wait()
		})
	}

	defer func() {
		cancel()
		stopCaptureAndWaitTracks()
	}()

	for {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			cancel()
			return
		}

		if msgType == websocket.MessageBinary {
			if browserTrackCh != nil {
				enqueuePCM(browserTrackCh, data)
			}
			continue
		}

		if msgType == websocket.MessageText {
			var ctrl wsControlMessage
			if err := json.Unmarshal(data, &ctrl); err != nil {
				continue
			}
			switch ctrl.Type {
			case "cancel":
				cancel()
				stopCaptureAndWaitTracks()
				_ = sendJSON(map[string]any{"type": "cancelled"})
				_ = conn.Close(websocket.StatusNormalClosure, "Cancelled")
				return

			case "commit":
				tracksMu.Lock()
				tracks := append([]chan diarizedTrackMsg(nil), activeTracks...)
				tracksMu.Unlock()
				for _, ch := range tracks {
					select {
					case ch <- diarizedTrackMsg{flush: true, bookmarked: ctrl.Bookmarked}:
					default:
					}
				}

			case "rename_cluster":
				name := strings.TrimSpace(ctrl.Speaker)
				if name != "" {
					if ctrl.ApplyToAll && strings.TrimSpace(ctrl.ClusterID) != "" {
						diarizer.RenameCluster(ctrl.ClusterID, name, ctrl.ProfileID)
					} else if strings.TrimSpace(ctrl.SegmentID) != "" {
						diarizer.ReassignSegment(ctrl.SegmentID, name, ctrl.ProfileID)
					}
				} else {
					diarizer.ClearSpeaker(ctrl.ClusterID, ctrl.SegmentID, ctrl.ProfileID, ctrl.ApplyToAll)
				}

			case "stop":
				stopCaptureAndWaitTracks()
				if refined := diarizer.RefineAll(); len(refined) > 0 {
					_ = sendJSON(map[string]any{
						"type":        "speakers_refined",
						"session_id":  diarizer.SessionID(),
						"assignments": refined,
					})
				}
				_ = sendJSON(map[string]any{
					"type":       "done",
					"text":       "",
					"session_id": diarizer.SessionID(),
				})
				_ = conn.Close(websocket.StatusNormalClosure, "Done")
				return
			}
		}
	}
}

func (s *Service) isNoosphereAvatarPluginEnabled(ctx context.Context) bool {
	if s == nil || s.options.Store == nil {
		return false
	}
	pref, err := s.options.Store.GetPreference(ctx, "plugins:enabled")
	if err != nil || !pref.Exists {
		return false
	}
	saved, ok := pref.Value.(map[string]any)
	if !ok {
		return false
	}
	if flag, exists := saved["workspace-noosphere"].(bool); exists && !flag {
		return false
	}
	flag, exists := saved["workspace-noosphere-avatar"].(bool)
	return exists && flag
}

func writeWSJSON(conn *websocket.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, data)
}
