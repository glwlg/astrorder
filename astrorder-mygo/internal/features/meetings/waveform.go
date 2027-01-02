package meetings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp4" // Built-in pure-Go MP4/ALAC container support
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type waveformSnapshot struct {
	SourceKey      string
	SourceName     string
	SourceURL      string
	FormatLabel    string
	Loading        bool
	ErrorMessage   string
	Peaks          []audio.Peak
	Duration       time.Duration
	Position       time.Duration
	Playing        bool
	Speed          float64
	PreservesPitch bool
	HasPlayer      bool
}

// waveformPlayer manages off-UI-thread audio decoding, waveform peak analysis,
// pitch-preserved playback speed (WSOLA via SetPreservesPitch(true)), and safe
// fallback behavior across Desktop & WASM.
type waveformPlayer struct {
	mu             sync.RWMutex
	sourceKey      string
	sourceName     string
	sourceURL      string
	formatLabel    string
	loading        bool
	errMsg         string
	peaks          []audio.Peak
	frameCount     int64
	sampleRate     int
	duration       time.Duration
	fallbackDur    time.Duration
	fallbackPos    time.Duration
	player         *audio.Player
	speed          float64
	preservesPitch bool
	loadSeq        uint64
}

func newWaveformPlayer() *waveformPlayer {
	return &waveformPlayer{
		speed:          1.0,
		preservesPitch: true,
	}
}

func (w *waveformPlayer) close() {
	w.mu.Lock()
	pl := w.player
	w.player = nil
	w.loadSeq++
	w.mu.Unlock()
	if pl != nil {
		pl.Close()
	}
}

func (w *waveformPlayer) clear(fallbackDurSec int) {
	w.mu.Lock()
	pl := w.player
	w.player = nil
	w.sourceKey = ""
	w.sourceName = ""
	w.sourceURL = ""
	w.formatLabel = ""
	w.loading = false
	w.errMsg = ""
	w.peaks = nil
	w.frameCount = 0
	w.sampleRate = 0
	w.duration = 0
	w.fallbackPos = 0
	if fallbackDurSec > 0 {
		w.fallbackDur = time.Duration(fallbackDurSec) * time.Second
	} else {
		w.fallbackDur = 0
	}
	w.loadSeq++
	w.mu.Unlock()
	if pl != nil {
		pl.Close()
	}
}

func (w *waveformPlayer) currentSourceKey() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.sourceKey
}

type decodedAudioResult struct {
	peaks      []audio.Peak
	frameCount int64
	sampleRate int
	duration   time.Duration
	formatName string
	player     *audio.Player
	err        error
}

// decodeAudioAndPeaks decodes peaks and opens a streaming audio.Player from raw bytes.
// Safe to run off the UI thread; recovers from any unexpected decoder panic.
func decodeAudioAndPeaks(raw []byte, speed float64, preservesPitch bool) (res decodedAudioResult) {
	defer func() {
		if r := recover(); r != nil {
			if res.player != nil {
				res.player.Close()
				res.player = nil
			}
			res.err = fmt.Errorf("音频解码异常: %v", r)
		}
	}()
	if len(raw) == 0 {
		res.err = errors.New("音频文件为空")
		return res
	}
	dec, fmtName, err := audio.NewDecoder(bytes.NewReader(raw))
	if err != nil {
		res.err = err
		return res
	}
	sr := dec.SampleRate()
	if sr <= 0 {
		sr = 44100
	}
	framesPerPeak := max(1, sr/40)
	if total := dec.Len(); total > 0 {
		if adaptive := int(total / 160); adaptive > framesPerPeak {
			framesPerPeak = adaptive
		}
	}
	peaks, frameCount, err := audio.ReadPeaks(dec, framesPerPeak)
	if err != nil {
		res.err = err
		return res
	}
	// Downsample peaks to at most 240 bins for ultra-fast GPU bar rendering.
	peaks = downsamplePeaks(peaks, 240)

	pl, err := audio.OpenStream(bytes.NewReader(raw))
	if err != nil {
		res.err = err
		return res
	}
	pl.SetPreservesPitch(preservesPitch).SetSpeed(normalizeSpeed(speed))

	dur := pl.Duration()
	if dur <= 0 && frameCount > 0 && sr > 0 {
		dur = time.Duration(float64(frameCount) / float64(sr) * float64(time.Second))
	}
	return decodedAudioResult{
		peaks:      peaks,
		frameCount: frameCount,
		sampleRate: sr,
		duration:   dur,
		formatName: strings.ToUpper(fmtName),
		player:     pl,
	}
}

func downsamplePeaks(peaks []audio.Peak, maxBins int) []audio.Peak {
	if maxBins <= 0 || len(peaks) <= maxBins {
		return peaks
	}
	out := make([]audio.Peak, maxBins)
	n := len(peaks)
	for i := 0; i < maxBins; i++ {
		start := i * n / maxBins
		end := (i + 1) * n / maxBins
		if end <= start {
			end = min(start+1, n)
		}
		lo, hi := float32(1), float32(-1)
		for j := start; j < end; j++ {
			if peaks[j].Min < lo {
				lo = peaks[j].Min
			}
			if peaks[j].Max > hi {
				hi = peaks[j].Max
			}
		}
		out[i] = audio.Peak{Min: lo, Max: hi}
	}
	return out
}

func shouldRetryWithWAVTranscode(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, audio.ErrFormat) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(lower, "unknown codec") ||
		strings.Contains(lower, "no codec registered") ||
		strings.Contains(lower, "other than pcm or float") ||
		strings.Contains(lower, "unsupported") ||
		strings.Contains(lower, "unknown format") ||
		strings.Contains(lower, "mp4:")
}

// buildWAVTranscodeURL appends format=wav to Astrorder backend audio attachment or
// meeting audio URLs so non-WAV formats (MP3/AAC/M4A/OGG/Opus/FLAC/WebM) can be
// seamlessly transcoded server-side via ffmpeg when native pure-Go decoding fails.
func buildWAVTranscodeURL(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	cleanPath := u.Path
	isAttachmentAudio := strings.HasPrefix(cleanPath, "/api/v1/attachments/") && len(cleanPath) > len("/api/v1/attachments/")
	isMeetingAudio := strings.HasPrefix(cleanPath, "/api/v1/meetings/") && strings.HasSuffix(cleanPath, "/audio")
	if !isAttachmentAudio && !isMeetingAudio {
		return "", false
	}
	q := u.Query()
	if strings.EqualFold(strings.TrimSpace(q.Get("format")), "wav") {
		return "", false
	}
	q.Set("format", "wav")
	u.RawQuery = q.Encode()
	return u.String(), true
}

func friendlyAudioError(formatLabel string, err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "ffmpeg") {
		if formatLabel != "" {
			return fmt.Sprintf("服务端未启用 ffmpeg，暂无法自动转码 %s 音频，可点击外部播放", formatLabel)
		}
		return "服务端未启用 ffmpeg，暂无法自动转码该音频格式，可点击外部播放"
	}
	if errors.Is(err, audio.ErrFormat) {
		if formatLabel != "" {
			return fmt.Sprintf("未能内置解码或自动转码 %s 音频（原生支持 WAV / MP4-ALAC，其余格式需服务端 ffmpeg），可点击外部播放", formatLabel)
		}
		return "音频格式未能内置解码或自动转码，可点击外部播放"
	}
	if strings.Contains(lower, "unknown codec") || strings.Contains(lower, "unsupported") {
		if formatLabel != "" {
			return fmt.Sprintf("该 %s 编码未能内置解码或自动转码，可点击外部播放", formatLabel)
		}
		return "该音频编码未能内置解码或自动转码，可点击外部播放"
	}
	return "音频加载失败：" + msg
}

// loadFromBytes decodes raw audio bytes off the UI thread and updates the player.
func (w *waveformPlayer) loadFromBytes(sourceKey, sourceName, sourceURL, formatLabel string, raw []byte, fallbackDurSec int, onChange func()) {
	w.mu.Lock()
	oldPl := w.player
	w.player = nil
	w.loadSeq++
	seq := w.loadSeq
	w.sourceKey = sourceKey
	w.sourceName = sourceName
	w.sourceURL = sourceURL
	w.formatLabel = formatLabel
	w.loading = true
	w.errMsg = ""
	w.peaks = nil
	w.duration = 0
	w.fallbackPos = 0
	if fallbackDurSec > 0 {
		w.fallbackDur = time.Duration(fallbackDurSec) * time.Second
	} else {
		w.fallbackDur = 0
	}
	speed := w.speed
	preserve := w.preservesPitch
	w.mu.Unlock()

	if oldPl != nil {
		oldPl.Close()
	}

	go func() {
		res := decodeAudioAndPeaks(raw, speed, preserve)
		w.applyDecoded(seq, formatLabel, res, onChange)
	}()
}

// loadFromAttachment fetches audio bytes from the backend client and decodes peaks off the UI thread.
func (w *waveformPlayer) loadFromAttachment(client *api.Client, att api.MeetingAttachment, fallbackDurSec int, onChange func()) {
	sourceURL := ""
	if client != nil {
		sourceURL = client.MeetingAudioURL(att.URL)
	} else {
		sourceURL = strings.TrimSpace(att.URL)
	}
	fmtLabel := audioFormatLabel(att)
	key := att.ID + "|" + sourceURL

	w.mu.Lock()
	oldPl := w.player
	w.player = nil
	w.loadSeq++
	seq := w.loadSeq
	w.sourceKey = key
	w.sourceName = att.Name
	w.sourceURL = sourceURL
	w.formatLabel = fmtLabel
	w.loading = true
	w.errMsg = ""
	w.peaks = nil
	w.duration = 0
	w.fallbackPos = 0
	if fallbackDurSec > 0 {
		w.fallbackDur = time.Duration(fallbackDurSec) * time.Second
	} else {
		w.fallbackDur = 0
	}
	speed := w.speed
	preserve := w.preservesPitch
	w.mu.Unlock()

	if oldPl != nil {
		oldPl.Close()
	}

	if client == nil || strings.TrimSpace(att.URL) == "" {
		w.applyDecoded(seq, fmtLabel, decodedAudioResult{err: errors.New("未找到可用的音频链接")}, onChange)
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		raw, err := client.FetchMeetingAudio(ctx, att.URL)
		cancel()
		if err != nil {
			w.applyDecoded(seq, fmtLabel, decodedAudioResult{err: err}, onChange)
			return
		}
		res := decodeAudioAndPeaks(raw, speed, preserve)
		if res.err != nil && shouldRetryWithWAVTranscode(res.err) {
			if transcodeURL, ok := buildWAVTranscodeURL(att.URL); ok && w.isLoadSeqCurrent(seq) {
				tCtx, tCancel := context.WithTimeout(context.Background(), 60*time.Second)
				wavRaw, tErr := client.FetchMeetingAudio(tCtx, transcodeURL)
				tCancel()
				if tErr == nil {
					wavRes := decodeAudioAndPeaks(wavRaw, speed, preserve)
					if wavRes.err == nil {
						if fmtLabel != "" && !strings.EqualFold(fmtLabel, "WAV") {
							wavRes.formatName = fmtLabel + " · WAV"
						}
						res = wavRes
					}
				} else if strings.Contains(strings.ToLower(tErr.Error()), "ffmpeg") {
					res.err = tErr
				}
			}
		}
		w.applyDecoded(seq, fmtLabel, res, onChange)
	}()
}

func (w *waveformPlayer) isLoadSeqCurrent(seq uint64) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.loadSeq == seq
}

func (w *waveformPlayer) applyDecoded(seq uint64, fmtLabel string, res decodedAudioResult, onChange func()) {
	w.mu.Lock()
	if w.loadSeq != seq {
		w.mu.Unlock()
		if res.player != nil {
			res.player.Close()
		}
		return
	}
	w.loading = false
	if res.err != nil {
		w.errMsg = friendlyAudioError(fmtLabel, res.err)
		w.peaks = nil
		w.player = nil
		w.mu.Unlock()
		if onChange != nil {
			onChange()
		}
		return
	}
	w.errMsg = ""
	w.peaks = res.peaks
	w.frameCount = res.frameCount
	w.sampleRate = res.sampleRate
	w.duration = res.duration
	if res.formatName != "" {
		w.formatLabel = res.formatName
	}
	w.player = res.player
	if res.player != nil && onChange != nil {
		res.player.OnEnd(onChange)
	}
	w.mu.Unlock()
	if onChange != nil {
		onChange()
	}
}

func (w *waveformPlayer) togglePlay() bool {
	w.mu.Lock()
	pl := w.player
	speed := w.speed
	preserve := w.preservesPitch
	w.mu.Unlock()
	if pl == nil {
		return false
	}
	if pl.Playing() {
		pl.Pause()
		return false
	}
	pl.SetPreservesPitch(preserve).SetSpeed(speed).Play()
	return true
}

func (w *waveformPlayer) setSpeed(speed float64) {
	speed = normalizeSpeed(speed)
	w.mu.Lock()
	w.speed = speed
	w.preservesPitch = true
	pl := w.player
	w.mu.Unlock()
	if pl != nil {
		pl.SetPreservesPitch(true).SetSpeed(speed)
	}
}

func (w *waveformPlayer) seekDelta(deltaSec int) {
	cur := w.snapshot()
	nextSec := int(cur.Position/time.Second) + deltaSec
	if nextSec < 0 {
		nextSec = 0
	}
	w.seekSeconds(nextSec)
}

func (w *waveformPlayer) seekFraction(frac float64) {
	frac = clampFloat64(frac, 0, 1)
	w.mu.Lock()
	pl := w.player
	dur := w.duration
	if dur <= 0 {
		dur = w.fallbackDur
	}
	target := time.Duration(frac * float64(dur))
	if pl == nil {
		w.fallbackPos = target
	}
	w.mu.Unlock()
	if pl != nil && dur > 0 {
		pl.Seek(target)
	}
}

func (w *waveformPlayer) seekSeconds(sec int) {
	if sec < 0 {
		sec = 0
	}
	target := time.Duration(sec) * time.Second
	w.mu.Lock()
	pl := w.player
	dur := w.duration
	if dur <= 0 {
		dur = w.fallbackDur
	}
	if dur > 0 && target > dur {
		target = dur
	}
	if pl == nil {
		w.fallbackPos = target
	}
	w.mu.Unlock()
	if pl != nil {
		pl.Seek(target)
	}
}

func (w *waveformPlayer) snapshot() waveformSnapshot {
	w.mu.RLock()
	pl := w.player
	snap := waveformSnapshot{
		SourceKey:      w.sourceKey,
		SourceName:     w.sourceName,
		SourceURL:      w.sourceURL,
		FormatLabel:    w.formatLabel,
		Loading:        w.loading,
		ErrorMessage:   w.errMsg,
		Peaks:          w.peaks,
		Duration:       w.duration,
		Position:       w.fallbackPos,
		Speed:          w.speed,
		PreservesPitch: w.preservesPitch,
		HasPlayer:      pl != nil,
	}
	if snap.Duration <= 0 {
		snap.Duration = w.fallbackDur
	}
	w.mu.RUnlock()

	if pl != nil {
		snap.Playing = pl.Playing()
		snap.Position = pl.Position()
		if d := pl.Duration(); d > 0 {
			snap.Duration = d
		}
	}
	return snap
}

func (p *Page) syncMeetingAudio(rec *api.MeetingRecord) {
	if rec == nil {
		if p.player.currentSourceKey() != "" {
			p.player.clear(0)
			p.waveLocalRev().Notify()
		}
		return
	}
	atts := audioAttachmentsOf(*rec)
	if len(atts) == 0 {
		p.player.mu.Lock()
		hasKey := p.player.sourceKey != ""
		wantDur := time.Duration(max(0, rec.DurationSeconds)) * time.Second
		if !hasKey && p.player.fallbackDur != wantDur {
			p.player.fallbackDur = wantDur
		}
		p.player.mu.Unlock()
		if hasKey {
			p.player.clear(rec.DurationSeconds)
			p.waveLocalRev().Notify()
		}
		return
	}
	idx := p.selectedAudioIdx
	if idx < 0 || idx >= len(atts) {
		idx = 0
		p.selectedAudioIdx = 0
	}
	att := atts[idx]
	resolvedURL := att.URL
	if p.client != nil {
		resolvedURL = p.client.MeetingAudioURL(att.URL)
	}
	wantKey := att.ID + "|" + resolvedURL
	if p.player.currentSourceKey() == wantKey {
		return
	}
	p.player.loadFromAttachment(p.client, att, rec.DurationSeconds, func() {
		p.waveLocalRev().Notify()
	})
}

func (p *Page) downloadAudioAttachmentAsync(att api.MeetingAttachment, c *ui.Context) {
	if p.client == nil || strings.TrimSpace(att.URL) == "" {
		return
	}
	saveFn := p.saveFileFn
	if saveFn == nil {
		saveFn = defaultSaveFile
	}
	resolved := p.client.MeetingAudioURL(att.URL)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		raw, err := p.client.FetchMeetingAudio(ctx, att.URL)
		if err != nil {
			p.openExternal(resolved, c)
			return
		}
		name := strings.TrimSpace(att.Name)
		if name == "" {
			name = "meeting-audio.wav"
		}
		ext := strings.TrimPrefix(path.Ext(name), ".")
		saved, _, saveErr := saveFn("保存会议录音文件", name, ext, raw)
		if saveErr != nil {
			p.pushToast("保存音频失败："+saveErr.Error(), state.ToastError)
			return
		}
		if saved {
			p.pushToast("已保存录音文件："+name, state.ToastSuccess)
			return
		}
		// Fallback when headless or WASM
		p.openExternal(resolved, c)
	}()
}

func (p *Page) renderWaveformPlayer(pal theme.Palette, rec *api.MeetingRecord) {
	c := ui.Current()
	p.syncMeetingAudio(rec)
	waveRev := p.waveLocalRev()

	var recCopy *api.MeetingRecord
	if rec != nil {
		cp := *rec
		recCopy = &cp
	}

	// 120ms playhead clock & active transcript segment highlight tick while audio is playing.
	var playTimerCancel func()
	stopPlayTimer := func() {
		if playTimerCancel != nil {
			playTimerCancel()
			playTimerCancel = nil
		}
	}
	ui.OnCleanup(stopPlayTimer)

	var schedulePlayTick func()
	schedulePlayTick = func() {
		stopPlayTimer()
		playTimerCancel = c.After(120*time.Millisecond, func() {
			playTimerCancel = nil
			ws := p.player.snapshot()
			if !ws.Playing {
				waveRev.Bump()
				return
			}
			if recCopy != nil && len(recCopy.Segments) > 0 {
				posSec := int(ws.Position / time.Second)
				var activeSegID string
				for _, seg := range recCopy.Segments {
					if seg.Seconds <= posSec {
						activeSegID = seg.ID
					} else {
						break
					}
				}
				if activeSegID != "" && activeSegID != p.highlightedSegmentID {
					p.highlightedSegmentID = activeSegID
					p.bump()
				}
			}
			waveRev.Bump()
			schedulePlayTick()
		})
	}

	ui.Effect(func() {
		waveRev.Track()
		ws := p.player.snapshot()
		if ws.Playing {
			if playTimerCancel == nil {
				schedulePlayTick()
			}
		} else {
			stopPlayTimer()
		}
	})

	type waveHeaderKey struct {
		sourceKey      string
		sourceName     string
		sourceURL      string
		formatLabel    string
		preservesPitch bool
		speed          float64
		selectedIdx    int
	}
	headerMemo := ui.NewMemo(func() waveHeaderKey {
		waveRev.Track()
		ws := p.player.snapshot()
		return waveHeaderKey{
			sourceKey:      ws.SourceKey,
			sourceName:     ws.SourceName,
			sourceURL:      ws.SourceURL,
			formatLabel:    ws.FormatLabel,
			preservesPitch: ws.PreservesPitch,
			speed:          normalizeSpeed(ws.Speed),
			selectedIdx:    p.selectedAudioIdx,
		}
	})

	type wavePlayKey struct {
		hasPlayer bool
		playing   bool
	}
	playMemo := ui.NewMemo(func() wavePlayKey {
		waveRev.Track()
		ws := p.player.snapshot()
		return wavePlayKey{hasPlayer: ws.HasPlayer, playing: ws.Playing}
	})

	type waveFooterKey struct {
		loading bool
		errMsg  string
	}
	footerMemo := ui.NewMemo(func() waveFooterKey {
		waveRev.Track()
		ws := p.player.snapshot()
		return waveFooterKey{loading: ws.Loading, errMsg: ws.ErrorMessage}
	})

	ui.Column().Key("meetings-waveform-deck").
		Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
		Children(func() {
			// Header Rows 1 & 2 rebuild only when source/speed/track changes (NOT on 120ms playhead ticks).
			ui.Dynamic(func() {
				hk := headerMemo.Get()

				var audioAtts []api.MeetingAttachment
				var activeAtt *api.MeetingAttachment
				if recCopy != nil {
					audioAtts = audioAttachmentsOf(*recCopy)
					if len(audioAtts) > 0 {
						idx := hk.selectedIdx
						if idx < 0 || idx >= len(audioAtts) {
							idx = 0
						}
						a := audioAtts[idx]
						activeAtt = &a
					}
				}

				// Header Row 1: track title + format & pitch badges + file actions
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Grow(1), s.MinWidth(200)).Children(func() {
						if svg := theme.Icon("mic"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Orange), s.NoShrink(true))
						}
						trackTitle := hk.sourceName
						if trackTitle == "" {
							if recCopy != nil && strings.TrimSpace(recCopy.Title) != "" {
								trackTitle = recCopy.Title + " · 音频时间轴"
							} else {
								trackTitle = "会议音频播放器"
							}
						}
						ui.Text(trackTitle).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
						if hk.formatLabel != "" {
							badgePill(pal, hk.formatLabel, pal.WellBg, pal.Muted)
						} else if len(audioAtts) == 0 {
							badgePill(pal, "无录音文件", pal.WellBg, pal.Subtle)
						}
						if hk.preservesPitch {
							badgePill(pal, "原声变速", pal.EmeraldSoft, pal.Emerald)
						}
					})

					if activeAtt != nil && recCopy != nil {
						attCopy := *activeAtt
						recVal := *recCopy
						reBtn := smallGhostButton(pal, "waveform-retranscribe", "refresh", "重新转写").
							Style(s.Height(25), s.Padding(0, 8)).
							Tooltip("使用本地引擎重新对当前录音附件执行分段与声纹转写")
						reBtn.OnClick(func() {
							p.retranscribeAttachmentAsync(recVal, attCopy)
						})
						dlBtn := smallGhostButton(pal, "waveform-download", "download", "下载音频").
							Style(s.Height(25), s.Padding(0, 8))
						dlBtn.OnClick(func() {
							p.downloadAudioAttachmentAsync(attCopy, c)
						})
					}

					if hk.sourceURL != "" {
						srcURL := hk.sourceURL
						extBtn := smallGhostButton(pal, "waveform-open-ext", "external-link", "外部播放").Style(s.Height(25), s.Padding(0, 8))
						extBtn.OnClick(func() {
							p.openExternal(srcURL, c)
						})
					}
				})

				// Header Row 2: multi-track selector (if >1) + pitch-preserved playback speed strip
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					if len(audioAtts) > 1 {
						ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							for i, att := range audioAtts {
								i := i
								active := i == hk.selectedIdx
								label := fmt.Sprintf("音轨 %d", i+1)
								if att.Name != "" && len([]rune(att.Name)) <= 12 {
									label = att.Name
								}
								btn := segmentedChip(pal, fmt.Sprintf("audio-track-%d", i), label, active).Style(s.Height(22))
								btn.OnClick(func() {
									p.selectedAudioIdx = i
									p.syncMeetingAudio(recCopy)
									waveRev.Bump()
								})
							}
						})
					}

					ui.Text("倍速").Style(s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true))
					ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						for _, spd := range playbackSpeeds {
							spd := spd
							lbl := formatSpeedLabel(spd)
							active := hk.speed == spd
							btn := segmentedChip(pal, "speed-"+lbl, lbl, active).Style(s.Height(22), s.Padding(0, 7))
							btn.OnClick(func() {
								p.player.setSpeed(spd)
								waveRev.Bump()
							})
						}
					})
				})
			})

			// Main controls + stably mounted interactive waveform canvas (never remounted mid-drag!)
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				// Quick -15s skip button
				backBtn := smallGhostButton(pal, "meetings-waveform-back15", "", "-15s").
					Style(s.Height(36), s.Padding(0, 8)).
					Tooltip("后退 15 秒")
				backBtn.OnClick(func() {
					p.player.seekDelta(-15)
					waveRev.Bump()
				})

				// Play / Pause button
				ui.Dynamic(func() {
					pk := playMemo.Get()
					playLabel := "播放"
					if pk.playing {
						playLabel = "暂停"
					}
					canPlay := pk.hasPlayer
					playBg := pal.Orange
					playInk := s.Hex("#FFFFFF")
					playCur := s.CursorPointer
					if !canPlay {
						playBg = pal.WellBg
						playInk = pal.Subtle
						playCur = s.CursorDefault
					}
					playBtn := ui.Row().Key("meetings-waveform-play").
						Style(s.Height(36), s.Padding(0, 12), s.Gap(5), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Background(playBg), s.Cursor(playCur), s.NoShrink(true)).
						Label(playLabel).
						Disabled(!canPlay)
					playBtn.Children(func() {
						glyph := "▶"
						if pk.playing {
							glyph = "⏸"
						}
						ui.Text(glyph).Style(s.FontSize(12), s.TextColor(playInk), s.NoWrap(true))
						ui.Text(playLabel).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(playInk), s.NoWrap(true))
					})
					playBtn.OnClick(func() {
						if !canPlay {
							return
						}
						p.player.togglePlay()
						waveRev.Bump()
					})
				})

				// Quick +15s skip button
				fwdBtn := smallGhostButton(pal, "meetings-waveform-fwd15", "", "+15s").
					Style(s.Height(36), s.Padding(0, 8)).
					Tooltip("快进 15 秒")
				fwdBtn.OnClick(func() {
					p.player.seekDelta(15)
					waveRev.Bump()
				})

				// Braun LCD time readout (fine-grained reactive text, zero remounts)
				ui.Row().Key("meetings-waveform-lcd").
					Style(s.Height(36), s.Padding(0, 10), s.Align(s.Center), s.Radius(7), s.Background(pal.LCDBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
					Children(func() {
						ui.Text(func() string {
							waveRev.Track()
							ws := p.player.snapshot()
							return formatDurationClock(ws.Position) + " / " + formatDurationClock(ws.Duration)
						}).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.LCDInk), s.NoWrap(true))
					})

				// Interactive clickable & scrubbable waveform canvas drawn via ui.Box.Draw
				var waveEl ui.Element
				hoverFracSig := ui.NewSignal(float32(-1)).OwnedWrite()
				dragging := false
				ui.Effect(func() {
					waveRev.Track()
					waveEl.Repaint()
				})

				scrubAt := func(x float32) {
					b := waveEl.Bounds()
					if b.W <= 0 {
						return
					}
					f := clampFloat32(x/b.W, 0, 1)
					hoverFracSig.Set(f)
					p.player.seekFraction(float64(f))
					waveEl.Repaint()
					waveRev.Bump()
				}

				wave := ui.Box().Key("meetings-waveform-canvas").
					Ref(&waveEl).
					Style(s.Grow(1), s.MinWidth(120), s.Height(44), s.Radius(8), s.Background(pal.LCDBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Cursor(s.CursorPointer)).
					Label("音频波形进度条").
					OnHover(func(in bool) {
						if !in && !dragging {
							hoverFracSig.Set(-1)
							waveEl.Repaint()
						}
					}).
					OnPointerMove(func(x, _ float32) {
						b := waveEl.Bounds()
						if b.W > 0 {
							hoverFracSig.Set(clampFloat32(x/b.W, 0, 1))
							waveEl.Repaint()
						}
					}).
					OnPointer(func(ev ui.PointerEvent) {
						switch ev.Kind {
						case ui.PointerPress:
							if ev.Button == 0 {
								dragging = true
								scrubAt(ev.X)
							}
						case ui.PointerMove:
							if dragging {
								scrubAt(ev.X)
							}
						case ui.PointerRelease, ui.PointerCancel:
							dragging = false
						}
					})

				// Draw reads live snapshot + hoverFrac via .Peek() (never .Get() inside Draw!).
				wave.Draw(func(painter *ui.Painter, r ui.Rect) {
					cur := p.player.snapshot()
					frac := float32(0)
					if cur.Duration > 0 {
						frac = clampFloat32(float32(cur.Position)/float32(cur.Duration), 0, 1)
					}
					drawPal := theme.For(p.isDarkPeek())
					drawWaveformCanvas(painter, r, drawPal, cur.Peaks, frac, hoverFracSig.Peek(), cur.Loading)
					if cur.Playing {
						painter.AnimationFrameRate(20)
					}
				})
			})

			// Footer status (loading spinner or graceful error banner)
			ui.Dynamic(func() {
				fk := footerMemo.Get()
				if fk.loading {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						theme.LiveSpinner(pal, 14)
						ui.Text("正在后台解码音频并计算波形峰值…").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
					})
				} else if fk.errMsg != "" {
					ui.Row().
						Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(6), s.Align(s.Center), s.Radius(7), s.Background(pal.AmberSoft), s.BorderWidth(1), s.BorderColor(pal.Amber)).
						Children(func() {
							if svg := theme.Icon("alert-triangle"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Amber), s.NoShrink(true))
							}
							ui.Text(fk.errMsg).Style(s.FontSize(11.5), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
						})
				}
			})
		})
}

func drawWaveformCanvas(painter *ui.Painter, r ui.Rect, pal theme.Palette, peaks []audio.Peak, progress, hoverFrac float32, loading bool) {
	if r.W <= 4 || r.H <= 4 {
		return
	}
	padX := float32(8)
	padY := float32(6)
	innerW := r.W - padX*2
	innerH := r.H - padY*2
	if innerW <= 4 || innerH <= 4 {
		return
	}
	cy := r.Y + r.H/2
	// Subtle Braun center calibration line
	painter.Line(r.X+padX, cy, r.X+r.W-padX, cy, 1, s.RGBA(255, 255, 255, 0.12))

	const barW = float32(3)
	const barGap = float32(2)
	step := barW + barGap
	bars := int(innerW / step)
	if bars < 8 {
		bars = 8
	}
	if bars > 180 {
		bars = 180
	}
	actualStep := innerW / float32(bars)
	drawBarW := min(barW, max(1.5, actualStep-1.5))

	for i := 0; i < bars; i++ {
		t := float32(i) / float32(max(1, bars-1))
		amp := float32(0.14)
		if len(peaks) > 0 {
			idx := int(t * float32(len(peaks)-1))
			if idx < 0 {
				idx = 0
			}
			if idx >= len(peaks) {
				idx = len(peaks) - 1
			}
			pk := peaks[idx]
			mag := max(float32(math.Abs(float64(pk.Min))), float32(math.Abs(float64(pk.Max))))
			amp = clampFloat32(mag, 0.08, 1.0)
		} else {
			// Subtle deterministic silhouette bars when audio is absent or loading
			amp = 0.12 + 0.14*float32(math.Abs(math.Sin(float64(i)*0.42)))
			if loading {
				amp *= 0.7
			}
		}
		barH := max(3, amp*innerH)
		bx := r.X + padX + float32(i)*actualStep
		by := cy - barH/2

		col := pal.LCDMuted
		if len(peaks) == 0 {
			col = s.RGBA(158, 166, 182, 0.35)
		}
		if t <= progress {
			col = pal.Orange
		}
		painter.Fill(ui.Rect{X: bx, Y: by, W: drawBarW, H: barH}, col, drawBarW/2)
	}

	// Hover scrub guide line
	if hoverFrac >= 0 && hoverFrac <= 1 {
		hx := r.X + padX + hoverFrac*innerW
		painter.Line(hx, r.Y+4, hx, r.Y+r.H-4, 1, s.RGBA(255, 255, 255, 0.35))
	}

	// Playhead indicator needle
	playX := r.X + padX + clampFloat32(progress, 0, 1)*innerW
	painter.Line(playX, r.Y+3, playX, r.Y+r.H-3, 2, pal.Orange)
	painter.Fill(ui.Rect{X: playX - 3, Y: r.Y + 2, W: 6, H: 6}, pal.Orange, 3)
}
