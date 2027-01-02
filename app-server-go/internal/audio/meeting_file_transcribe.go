package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	MaxMeetingAudioBytes = 100 * 1024 * 1024 // 100 MB for imported meeting recordings
)

type DiarizedMeetingSegment struct {
	ID         string `json:"id"`
	Timestamp  string `json:"timestamp"`
	Seconds    int    `json:"seconds"`
	Speaker    string `json:"speaker,omitempty"`
	ClusterID  string `json:"cluster_id,omitempty"`
	ProfileID  string `json:"profile_id,omitempty"`
	Text       string `json:"text"`
	Kind       string `json:"kind"`
	Bookmarked bool   `json:"bookmarked,omitempty"`
}

type MeetingTranscribeResponse struct {
	SessionID       string                     `json:"session_id"`
	Text            string                     `json:"text"`
	DurationSeconds int                        `json:"duration_seconds"`
	VADEngine       string                     `json:"vad_engine"`
	VoiceprintReady bool                       `json:"voiceprint_ready"`
	Segments        []DiarizedMeetingSegment   `json:"segments"`
	AudioAttachment *NativeRecordingAttachment `json:"audio_attachment,omitempty"`
}

func formatMeetingClock(sec int) string {
	if sec < 0 {
		sec = 0
	}
	m := sec / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d", m, s)
}

func (s *Service) handleTranscribeMeeting(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	fileData, fileName, fileMime, status, errMsg := readUploadedAudioMultipart(r, MaxMeetingAudioBytes)
	if errMsg != "" {
		writeJSONError(w, status, errMsg)
		return
	}

	if s.plugin == nil || !s.plugin.IsRunning() {
		writeJSONError(w, http.StatusServiceUnavailable, "请先启用本地 R2T2 语音转写引擎后再使用分段声纹转写。")
		return
	}

	skipAttachment := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("skip_attachment")), "1") ||
		strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("skip_attachment")), "true")
	saveAttachmentIfNeeded := func() *NativeRecordingAttachment {
		if skipAttachment {
			return nil
		}
		att, _ := s.saveUploadedAudioAttachment(r.Context(), fileName, fileMime, fileData)
		return att
	}

	pcm16, decErr := decodeAudioFileTo16kMonoPCM16(r.Context(), fileData, fileName, fileMime)
	if decErr != nil {
		// Graceful fallback for non-WAV files when ffmpeg is unavailable on host.
		if localFmt := r2t2FormatForMime(fileMime); localFmt != "" {
			text, err := s.plugin.TranscribeAudio(r.Context(), fileData, localFmt)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "音频转写失败: "+err.Error())
				return
			}
			seg := DiarizedMeetingSegment{
				ID:        randomAudioID("seg"),
				Timestamp: "00:00",
				Seconds:   0,
				Text:      strings.TrimSpace(text),
				Kind:      "speech",
			}
			segs := []DiarizedMeetingSegment{}
			if seg.Text != "" {
				segs = append(segs, seg)
			}
			writeJSON(w, http.StatusOK, MeetingTranscribeResponse{
				SessionID:       randomAudioID("dsess"),
				Text:            seg.Text,
				DurationSeconds: 0,
				VADEngine:       "fallback",
				VoiceprintReady: s.voiceprint != nil && s.voiceprint.IsReady(),
				Segments:        segs,
				AudioAttachment: saveAttachmentIfNeeded(),
			})
			return
		}
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("暂无法解码该音频格式（%s）。建议上传 WAV 文件或在本机安装 ffmpeg。", decErr.Error()))
		return
	}

	resp, err := s.transcribeMeetingPCM16(r.Context(), pcm16)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "会议录音分段转写失败: "+err.Error())
		return
	}
	resp.AudioAttachment = saveAttachmentIfNeeded()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) transcribeMeetingPCM16(ctx context.Context, pcm16 []byte) (MeetingTranscribeResponse, error) {
	if s == nil || s.plugin == nil {
		return MeetingTranscribeResponse{}, errors.New("本地语音转写引擎未初始化")
	}
	durationSec := len(pcm16) / (VADSampleRate * 2)

	vadCfg := VADConfig{
		Threshold:          0.48,
		MinSilenceDuration: 0.35,
		MinSpeechDuration:  0.35,
		MaxSpeechDuration:  8.0,
		WindowSize:         vadFrameSize,
	}
	var (
		vad    VADSession
		neural bool
	)
	if s.voiceprint != nil {
		vad, neural = s.voiceprint.NewVAD(vadCfg)
	} else {
		vad = NewAdaptiveVAD(vadCfg)
	}
	defer vad.Close()

	vadEngine := "adaptive"
	if neural {
		vadEngine = "silero"
	}

	var chunks []SpeechChunk
	const feedStep = VADSampleRate * 2 // 1 second at a time
	for off := 0; off < len(pcm16); off += feedStep {
		end := off + feedStep
		if end > len(pcm16) {
			end = len(pcm16)
		}
		chunks = append(chunks, vad.AcceptPCM16(pcm16[off:end])...)
	}
	chunks = append(chunks, vad.Flush()...)

	// If VAD found nothing on a short quiet clip, fall back to a single chunk.
	if len(chunks) == 0 && len(pcm16) > 0 {
		maxFallback := VADSampleRate * 2 * 30
		if len(pcm16) > maxFallback {
			for off := 0; off < len(pcm16); off += maxFallback {
				end := off + maxFallback
				if end > len(pcm16) {
					end = len(pcm16)
				}
				chunks = append(chunks, SpeechChunk{
					StartSample: int64(off / 2),
					PCM16:       pcm16[off:end],
				})
			}
		} else {
			chunks = append(chunks, SpeechChunk{StartSample: 0, PCM16: pcm16})
		}
	}

	var profiles []SpeakerProfile
	if s.speakerProfiles != nil {
		profiles, _ = s.speakerProfiles.List(ctx)
	}
	diarizer := newMeetingDiarizer("", s.voiceprint, s.sessionCache, profiles)

	segments := make([]DiarizedMeetingSegment, 0, len(chunks))
	segIndex := make(map[string]int, len(chunks))

	for _, rawChunk := range chunks {
		for _, ck := range diarizer.SplitChunkBySpeakerChange(rawChunk) {
			if ctx.Err() != nil {
				return MeetingTranscribeResponse{}, ctx.Err()
			}
			text, err := s.plugin.TranscribePCM(ctx, ck.PCM16)
			if err != nil {
				return MeetingTranscribeResponse{}, err
			}
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			sec := int(ck.StartSeconds())
			segID := randomAudioID("seg")
			assign := diarizer.AssignUtterance(segID, "", ck.StartSeconds(), ck.PCM16)
			segIndex[segID] = len(segments)
			segments = append(segments, DiarizedMeetingSegment{
				ID:        segID,
				Timestamp: formatMeetingClock(sec),
				Seconds:   sec,
				Speaker:   assign.Speaker,
				ClusterID: assign.ClusterID,
				ProfileID: assign.ProfileID,
				Text:      text,
				Kind:      "speech",
			})
		}
	}

	// Stage 2: Global AHC voiceprint refinement across all utterances.
	if refined := diarizer.RefineAll(); len(refined) > 0 {
		for _, r := range refined {
			if idx, ok := segIndex[r.SegmentID]; ok {
				segments[idx].Speaker = r.Speaker
				segments[idx].ClusterID = r.ClusterID
				segments[idx].ProfileID = r.ProfileID
			}
		}
	}

	lines := make([]string, 0, len(segments))
	for _, seg := range segments {
		if seg.Speaker != "" {
			lines = append(lines, fmt.Sprintf("[%s] %s：%s", seg.Timestamp, seg.Speaker, seg.Text))
		} else {
			lines = append(lines, fmt.Sprintf("[%s] %s", seg.Timestamp, seg.Text))
		}
	}

	return MeetingTranscribeResponse{
		SessionID:       diarizer.SessionID(),
		Text:            strings.Join(lines, "\n"),
		DurationSeconds: durationSec,
		VADEngine:       vadEngine,
		VoiceprintReady: s.voiceprint != nil && s.voiceprint.IsReady(),
		Segments:        segments,
	}, nil
}

func (s *Service) handleVoiceprintPluginGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if s.voiceprint == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "本地声纹识别引擎未初始化")
		return
	}
	count := 0
	if s.speakerProfiles != nil {
		count = s.speakerProfiles.Count(r.Context())
	}
	writeJSON(w, http.StatusOK, s.voiceprint.Status(count))
}

func (s *Service) handleVoiceprintPluginPut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if s.voiceprint == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "本地声纹识别引擎未初始化")
		return
	}
	var req localPluginUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Enabled {
		if err := s.voiceprint.Enable(false, true); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		if err := s.voiceprint.Disable(); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	count := 0
	if s.speakerProfiles != nil {
		count = s.speakerProfiles.Count(r.Context())
	}
	writeJSON(w, http.StatusOK, s.voiceprint.Status(count))
}

func (s *Service) handleSpeakerProfiles(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	switch r.Method {
	case http.MethodGet:
		items, err := s.speakerProfiles.ListSummaries(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "读取本地声纹库失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})

	case http.MethodPost:
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(ct, "multipart/form-data") {
			s.handleEnrollSpeakerFromAudio(w, r)
			return
		}
		var req struct {
			Name      string `json:"name"`
			SessionID string `json:"session_id"`
			ClusterID string `json:"cluster_id"`
			SegmentID string `json:"segment_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的声纹注册请求")
			return
		}
		emb, sampleCount, ok := s.sessionCache.Lookup(req.SessionID, req.ClusterID, req.SegmentID)
		if !ok || len(emb) == 0 {
			writeJSONError(w, http.StatusNotFound, "当前会话的声纹特征已过期或不可用，请重新录制一段或上传语音样本录入。")
			return
		}
		profile, err := s.speakerProfiles.UpsertByName(r.Context(), req.Name, emb, sampleCount)
		if err != nil {
			var collisionErr *SpeakerProfileCollisionError
			if errors.As(err, &collisionErr) {
				writeJSONError(w, http.StatusConflict, err.Error())
				return
			}
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.notifySpeakerProfilesUpdated(r.Context(), req.SessionID, req.ClusterID, req.SegmentID, profile.Name, profile.ID)
		writeJSON(w, http.StatusOK, profile)

	case http.MethodPatch:
		var req struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的重命名请求")
			return
		}
		updated, err := s.speakerProfiles.Rename(r.Context(), req.ID, req.Name)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.notifySpeakerProfilesUpdated(r.Context(), "", "", "", updated.Name, updated.ID)
		writeJSON(w, http.StatusOK, updated)

	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if err := s.speakerProfiles.Delete(r.Context(), id); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.notifySpeakerProfilesUpdated(r.Context(), "", "", "", "", "")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})

	default:
		w.Header().Set("Allow", "GET, POST, PATCH, DELETE")
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	}
}

func (s *Service) handleEnrollSpeakerFromAudio(w http.ResponseWriter, r *http.Request) {
	if s.voiceprint == nil || !s.voiceprint.IsReady() {
		writeJSONError(w, http.StatusServiceUnavailable, "请先在会议设置中启用本地声纹识别引擎。")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的表单请求")
		return
	}
	var (
		name     string
		fileData []byte
		fileName string
		fileMime string
	)
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "读取上传内容失败")
			return
		}
		switch part.FormName() {
		case "name":
			b, _ := io.ReadAll(io.LimitReader(part, 1024))
			name = strings.TrimSpace(string(b))
		case "file":
			fileName = part.FileName()
			rawMime := part.Header.Get("Content-Type")
			fileMime = strings.ToLower(strings.TrimSpace(strings.Split(rawMime, ";")[0]))
			data, err := io.ReadAll(io.LimitReader(part, int64(MaxAudioBytes+1)))
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, "读取音频样本失败")
				return
			}
			fileData = data
		}
	}

	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写发言人姓名。")
		return
	}
	if len(fileData) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请上传或录制一段清晰人声样本（建议 3~15 秒）。")
		return
	}
	if len(fileData) > MaxAudioBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "音频样本不能超过 25 MB。")
		return
	}

	pcm16, err := decodeAudioFileTo16kMonoPCM16(r.Context(), fileData, fileName, fileMime)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "解码音频样本失败: "+err.Error())
		return
	}

	// Trim silence with VAD so background noise does not dilute the enrolled voiceprint.
	vad, _ := s.voiceprint.NewVAD(VADConfig{MinSilenceDuration: 0.4, MinSpeechDuration: 0.3, MaxSpeechDuration: 30.0})
	defer vad.Close()
	var speechPCM []byte
	for _, ck := range vad.AcceptPCM16(pcm16) {
		speechPCM = append(speechPCM, ck.PCM16...)
	}
	for _, ck := range vad.Flush() {
		speechPCM = append(speechPCM, ck.PCM16...)
	}
	if len(speechPCM) < VADSampleRate { // < 0.5s detected -> fall back to full sample
		speechPCM = pcm16
	}
	// Cap enrollment extraction to 30s of clean speech
	if maxBytes := VADSampleRate * 2 * 30; len(speechPCM) > maxBytes {
		speechPCM = speechPCM[:maxBytes]
	}

	emb, err := s.voiceprint.ExtractEmbedding(speechPCM)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "声纹提取失败（请确保样本包含至少 1 秒清晰人声）: "+err.Error())
		return
	}

	profile, err := s.speakerProfiles.UpsertByName(r.Context(), name, emb, 1)
	if err != nil {
		var collisionErr *SpeakerProfileCollisionError
		if errors.As(err, &collisionErr) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifySpeakerProfilesUpdated(r.Context(), "", "", "", profile.Name, profile.ID)
	writeJSON(w, http.StatusOK, profile)
}

func readUploadedAudioMultipart(r *http.Request, maxBytes int) ([]byte, string, string, int, string) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, "", "", http.StatusBadRequest, "Invalid multipart form"
	}
	var fileData []byte
	var fileName string
	var fileMime string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", "", http.StatusBadRequest, "Error reading multipart form"
		}
		if part.FormName() == "file" {
			fileName = part.FileName()
			rawMime := part.Header.Get("Content-Type")
			fileMime = strings.ToLower(strings.TrimSpace(strings.Split(rawMime, ";")[0]))
			if fileMime == "" || fileMime == "application/octet-stream" {
				fileMime = guessAudioMimeFromExt(fileName)
			}
			if !allowedAudioTypes[fileMime] {
				return nil, "", "", http.StatusUnsupportedMediaType, "不支持此音频格式。"
			}
			data, err := io.ReadAll(io.LimitReader(part, int64(maxBytes+1)))
			if err != nil {
				return nil, "", "", http.StatusBadRequest, "Error reading audio file"
			}
			fileData = data
			break
		}
	}
	if len(fileData) == 0 {
		return nil, "", "", http.StatusBadRequest, "录音为空，请重新选择音频。"
	}
	if len(fileData) > maxBytes {
		return nil, "", "", http.StatusRequestEntityTooLarge, fmt.Sprintf("音频不能超过 %d MB。", maxBytes/(1024*1024))
	}
	return fileData, fileName, fileMime, 0, ""
}

func guessAudioMimeFromExt(name string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".webm":
		return "audio/webm"
	case ".ogg":
		return "audio/ogg"
	case ".aac":
		return "audio/aac"
	case ".flac":
		return "audio/flac"
	default:
		return ""
	}
}

func decodeAudioFileTo16kMonoPCM16(ctx context.Context, data []byte, fileName, mimeType string) ([]byte, error) {
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		if pcm, err := parseWAVTo16kMonoPCM16(data); err == nil {
			return pcm, nil
		}
	}
	return decodeViaFFmpeg(ctx, data, fileName)
}

// parseWAVTo16kMonoPCM16 parses RIFF/WAVE containers (PCM 8/16/24/32 or IEEE Float 32/64)
// and resamples to 16kHz mono 16-bit signed PCM without external tools.
func parseWAVTo16kMonoPCM16(data []byte) ([]byte, error) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, errors.New("not a valid RIFF/WAVE file")
	}

	var (
		hasFmt        bool
		audioFormat   uint16
		channels      int
		sampleRate    int
		bitsPerSample int
		isFloat       bool
		rawAudio      []byte
	)

	off := 12
	for off+8 <= len(data) {
		chunkID := string(data[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(data) {
			if chunkID == "data" && off < len(data) {
				rawAudio = data[off:]
				break
			}
			break
		}
		chunkData := data[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(chunkData) < 16 {
				return nil, errors.New("truncated WAV fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(chunkData[0:2])
			channels = int(binary.LittleEndian.Uint16(chunkData[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(chunkData[4:8]))
			bitsPerSample = int(binary.LittleEndian.Uint16(chunkData[14:16]))
			if audioFormat == 3 {
				isFloat = true
			} else if audioFormat == 0xFFFE && len(chunkData) >= 40 {
				subTag := binary.LittleEndian.Uint16(chunkData[24:26])
				isFloat = subTag == 3
			} else if audioFormat != 1 {
				return nil, fmt.Errorf("unsupported WAV format tag: 0x%x", audioFormat)
			}
			hasFmt = true
		case "data":
			rawAudio = chunkData
		}
		off += chunkSize
		if chunkSize%2 == 1 {
			off++ // RIFF word alignment pad byte
		}
	}

	if !hasFmt || len(rawAudio) == 0 || channels <= 0 || sampleRate <= 0 || bitsPerSample <= 0 {
		return nil, errors.New("incomplete WAV header or empty audio data")
	}

	frameBytes := channels * (bitsPerSample / 8)
	if frameBytes <= 0 {
		return nil, errors.New("invalid WAV frame size")
	}
	numFrames := len(rawAudio) / frameBytes
	mono := decodeInterleavedToMonoFloat(rawAudio, numFrames, channels, bitsPerSample, isFloat, false)
	resampler := newLinearResampler(sampleRate, VADSampleRate)
	return resampler.Process(mono), nil
}

func decodeViaFFmpeg(ctx context.Context, data []byte, fileName string) ([]byte, error) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("未找到 ffmpeg")
	}
	ext := filepath.Ext(fileName)
	if ext == "" {
		ext = ".audio"
	}
	tmpFile, err := os.CreateTemp("", "astrorder-audio-*"+ext)
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	_ = tmpFile.Close()

	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpegBin,
		"-hide_banner", "-loglevel", "error",
		"-i", tmpPath,
		"-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1",
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("ffmpeg decode: %s", detail)
		}
		return nil, err
	}
	if outBuf.Len() == 0 {
		return nil, errors.New("ffmpeg 未输出有效音频数据")
	}
	return outBuf.Bytes(), nil
}
