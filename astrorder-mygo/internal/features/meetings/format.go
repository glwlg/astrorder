package meetings

import (
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// Detail sub-tab identifiers for the right-hand Meetings workbench pane.
const (
	TabMinutes    = "minutes"
	TabTranscript = "transcript"
	TabActions    = "actions"
	TabSettings   = "settings"
)

// Sidebar status filter values.
const (
	FilterAll       = "all"
	FilterRecording = "recording"
	FilterPending   = "pending"
	FilterCompleted = "completed"
)

// Capture mode identifiers matching backend NativeRecordingStartRequest.Mode.
const (
	CaptureDual   = "dual"
	CaptureSystem = "system"
	CaptureMic    = "mic"
)

var playbackSpeeds = []float64{1.0, 1.25, 1.5, 2.0}

func todayDateString() string {
	return time.Now().Format("2006-01-02")
}

func formatClock(totalSec int) string {
	if totalSec < 0 {
		totalSec = 0
	}
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatDurationClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return formatClock(int(d / time.Second))
}

func formatShortDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := (sec + 30) / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dh%dm", mins/60, mins%60)
}

func formatReadableDate(isoDate string) string {
	isoDate = strings.TrimSpace(isoDate)
	parts := strings.Split(isoDate, "-")
	if len(parts) != 3 {
		return isoDate
	}
	return fmt.Sprintf("%s年%s月%s日", parts[0], strings.TrimLeft(parts[1], "0"), strings.TrimLeft(parts[2], "0"))
}

func shortDateLabel(isoDate string) string {
	isoDate = strings.TrimSpace(isoDate)
	if len(isoDate) >= 10 && isoDate[4] == '-' && isoDate[7] == '-' {
		return isoDate[5:10]
	}
	return isoDate
}

func isRecordingState(st string) bool {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "recording", "paused", "stopping":
		return true
	default:
		return false
	}
}

func meetingStatus(rec api.MeetingRecord, recStatus api.NativeRecordingStatus) string {
	if isRecordingState(recStatus.State) && recStatus.MeetingID != "" && recStatus.MeetingID == rec.ID {
		return FilterRecording
	}
	if rec.Completed != nil && *rec.Completed {
		return FilterCompleted
	}
	if strings.TrimSpace(rec.MinutesMarkdown) != "" || strings.TrimSpace(rec.Summary) != "" {
		return FilterCompleted
	}
	return FilterPending
}

func meetingStatusLabel(st string) string {
	switch st {
	case FilterRecording:
		return "录音中"
	case FilterCompleted:
		return "已完成"
	default:
		return "待整理"
	}
}

func captureModeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case CaptureSystem:
		return "系统声"
	case CaptureMic:
		return "麦克风"
	default:
		return "双轨采音"
	}
}

func uniqueSpeakerCount(rec api.MeetingRecord) int {
	seen := make(map[string]struct{})
	for _, p := range rec.Participants {
		if sp := strings.TrimSpace(p); sp != "" {
			seen[sp] = struct{}{}
		}
	}
	for _, seg := range rec.Segments {
		if seg.Kind == "note" {
			continue
		}
		if sp := strings.TrimSpace(seg.Speaker); sp != "" {
			seen[sp] = struct{}{}
		}
	}
	return len(seen)
}

func openActionCount(rec api.MeetingRecord) int {
	n := 0
	for _, item := range rec.ActionItems {
		if strings.ToLower(strings.TrimSpace(item.Status)) != "done" {
			n++
		}
	}
	return n
}

func segmentsToPlainTranscript(segs []api.MeetingTranscriptSegment, liveText string) string {
	var b strings.Builder
	for _, seg := range segs {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		if sp := strings.TrimSpace(seg.Speaker); sp != "" {
			b.WriteString(sp)
			b.WriteString("：")
		}
		b.WriteString(txt)
	}
	if lt := strings.TrimSpace(liveText); lt != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(lt)
	}
	return b.String()
}

func segmentsToTimestampedTranscript(segs []api.MeetingTranscriptSegment, liveText string, liveStartSec int) string {
	var b strings.Builder
	for _, seg := range segs {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		ts := strings.TrimSpace(seg.Timestamp)
		if ts == "" {
			ts = formatClock(seg.Seconds)
		}
		b.WriteString("[")
		b.WriteString(ts)
		b.WriteString("] ")
		if seg.Kind == "note" {
			b.WriteString("[笔记] ")
		} else if sp := strings.TrimSpace(seg.Speaker); sp != "" {
			b.WriteString(sp)
			b.WriteString("：")
		}
		b.WriteString(txt)
	}
	if lt := strings.TrimSpace(liveText); lt != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("[")
		b.WriteString(formatClock(liveStartSec))
		b.WriteString("] ")
		b.WriteString(lt)
	}
	return b.String()
}

func effectiveTranscript(rec api.MeetingRecord) string {
	if len(rec.Segments) > 0 {
		return segmentsToTimestampedTranscript(rec.Segments, "", 0)
	}
	return strings.TrimSpace(rec.Transcript)
}

func buildExportMarkdown(rec api.MeetingRecord) string {
	title := strings.TrimSpace(rec.Title)
	if title == "" {
		title = "未命名会议"
	}
	if md := strings.TrimSpace(rec.MinutesMarkdown); md != "" {
		return md
	}
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteByte('\n')
	if rec.MeetingDate != "" {
		b.WriteString("\n- 日期：")
		b.WriteString(rec.MeetingDate)
	}
	if rec.DurationSeconds > 0 {
		b.WriteString("\n- 时长：")
		b.WriteString(formatClock(rec.DurationSeconds))
	}
	if len(rec.Participants) > 0 {
		b.WriteString("\n- 参会人：")
		b.WriteString(strings.Join(rec.Participants, "、"))
	}
	if s := strings.TrimSpace(rec.Summary); s != "" {
		b.WriteString("\n\n## 核心摘要\n\n")
		b.WriteString(s)
	}
	if len(rec.Topics) > 0 {
		b.WriteString("\n\n## 议题脉络\n")
		for _, t := range rec.Topics {
			b.WriteString("\n- **")
			b.WriteString(t.Title)
			b.WriteString("**")
			if t.Timestamp != "" {
				b.WriteString(" (`")
				b.WriteString(t.Timestamp)
				b.WriteString("`)")
			}
			if t.Detail != "" {
				b.WriteString("：")
				b.WriteString(t.Detail)
			}
		}
	}
	if len(rec.Decisions) > 0 {
		b.WriteString("\n\n## 关键决策\n")
		for _, d := range rec.Decisions {
			b.WriteString("\n- ")
			b.WriteString(d)
		}
	}
	if len(rec.Risks) > 0 {
		b.WriteString("\n\n## 风险与待确认\n")
		for _, r := range rec.Risks {
			b.WriteString("\n- ")
			b.WriteString(r)
		}
	}
	if len(rec.ActionItems) > 0 {
		b.WriteString("\n\n## 待办事项\n")
		for _, item := range rec.ActionItems {
			mark := " "
			if item.Status == "done" {
				mark = "x"
			}
			b.WriteString(fmt.Sprintf("\n- [%s] %s", mark, item.Text))
			if item.Owner != "" {
				b.WriteString("（负责人：" + item.Owner + "）")
			}
			if item.DueDate != "" {
				b.WriteString("（截止：" + item.DueDate + "）")
			}
		}
	}
	if tr := effectiveTranscript(rec); tr != "" {
		b.WriteString("\n\n## 转写原文\n\n")
		b.WriteString(tr)
	}
	b.WriteByte('\n')
	return b.String()
}

func buildCompanionPairingCode(serverURL, token, deviceName string) string {
	cleanURL := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	cleanToken := strings.TrimSpace(token)
	if cleanURL == "" || cleanToken == "" {
		return ""
	}
	q := url.Values{}
	q.Set("url", cleanURL)
	q.Set("token", cleanToken)
	if dn := strings.TrimSpace(deviceName); dn != "" {
		q.Set("name", dn)
	}
	return "astrorder-companion://pair?" + q.Encode()
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func isAudioAttachment(att api.MeetingAttachment) bool {
	mt := strings.ToLower(strings.TrimSpace(att.MediaType))
	if strings.HasPrefix(mt, "audio/") {
		return true
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(att.Name)))
	if ext == "" {
		if parsed, err := url.Parse(att.URL); err == nil {
			ext = strings.ToLower(path.Ext(parsed.Path))
		}
	}
	switch ext {
	case ".wav", ".wave", ".mp3", ".ogg", ".oga", ".opus", ".m4a", ".m4s", ".aac", ".flac", ".webm", ".mp4":
		return true
	default:
		return false
	}
}

func audioFormatLabel(att api.MeetingAttachment) string {
	ext := strings.ToUpper(strings.TrimPrefix(path.Ext(strings.TrimSpace(att.Name)), "."))
	if ext != "" {
		return ext
	}
	if parsed, err := url.Parse(att.URL); err == nil {
		if uext := strings.ToUpper(strings.TrimPrefix(path.Ext(parsed.Path), ".")); uext != "" {
			return uext
		}
	}
	mt := strings.ToLower(strings.TrimSpace(att.MediaType))
	if strings.HasPrefix(mt, "audio/") {
		sub := strings.TrimPrefix(mt, "audio/")
		if idx := strings.Index(sub, ";"); idx > 0 {
			sub = sub[:idx]
		}
		return strings.ToUpper(strings.TrimPrefix(sub, "x-"))
	}
	return "AUDIO"
}

func audioAttachmentsOf(rec api.MeetingRecord) []api.MeetingAttachment {
	var out []api.MeetingAttachment
	for _, att := range rec.Attachments {
		if isAudioAttachment(att) {
			out = append(out, att)
		}
	}
	return out
}

func parseParticipantsCSV(s string) []string {
	replacer := strings.NewReplacer("，", ",", "、", ",", ";", ",", "；", ",")
	parts := strings.Split(replacer.Replace(s), ",")
	var out []string
	seen := make(map[string]struct{})
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func speakerToneColor(speaker, owner string, pal theme.Palette) ui.Color {
	sp := strings.TrimSpace(speaker)
	if sp == "" {
		return pal.Muted
	}
	if sp == "我" || (strings.TrimSpace(owner) != "" && sp == strings.TrimSpace(owner)) {
		return pal.Orange
	}
	tones := []ui.Color{pal.Blue, pal.Emerald, pal.Violet, pal.Amber, pal.Red}
	var h uint32
	for i := 0; i < len(sp); i++ {
		h = h*31 + uint32(sp[i])
	}
	return tones[int(h)%len(tones)]
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func normalizeSpeed(s float64) float64 {
	for _, cand := range playbackSpeeds {
		if s == cand {
			return cand
		}
	}
	return 1.0
}

func formatSpeedLabel(s float64) string {
	switch normalizeSpeed(s) {
	case 1.25:
		return "1.25x"
	case 1.5:
		return "1.5x"
	case 2.0:
		return "2.0x"
	default:
		return "1.0x"
	}
}

func formatPriorityLabel(prio string) string {
	switch strings.ToLower(strings.TrimSpace(prio)) {
	case "high":
		return "高"
	case "low":
		return "低"
	default:
		return "中"
	}
}

func pluginStateLabel(st api.AudioPluginStatus) string {
	switch strings.ToLower(strings.TrimSpace(st.State)) {
	case "ready", "running":
		return "已就绪"
	case "installing", "starting":
		if st.Progress != nil && *st.Progress > 0 {
			return fmt.Sprintf("加载中 %.0f%%", *st.Progress*100)
		}
		return "加载中…"
	case "error":
		return "异常"
	default:
		if st.Enabled {
			return "已启用"
		}
		return "未启用"
	}
}

func companionLatencyText(comp api.AudioCompanionInfo) string {
	raw := strings.TrimSpace(comp.LastSeenAt)
	if raw == "" {
		return "在线"
	}
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		ts, err = time.Parse(time.RFC3339Nano, raw)
	}
	if err != nil {
		return raw
	}
	ago := time.Since(ts)
	if ago < 0 {
		ago = 0
	}
	if ago < 2*time.Second {
		return "心率正常 · <1s"
	}
	if ago < time.Minute {
		return fmt.Sprintf("最近心跳 %ds 前", int(ago.Seconds()))
	}
	return fmt.Sprintf("最近心跳 %dm 前", int(ago.Minutes()))
}
