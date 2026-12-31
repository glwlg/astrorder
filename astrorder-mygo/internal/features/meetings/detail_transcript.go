package meetings

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) combinedSegmentsFor(snap pageSnapshot, selected *api.MeetingRecord) (segs []api.MeetingTranscriptSegment, rawFallback string, showLive bool) {
	if selected != nil {
		segs = append(segs, selected.Segments...)
		rawFallback = strings.TrimSpace(selected.Transcript)
	}
	showLive = isRecordingState(snap.Recording.State) &&
		(selected == nil || (snap.Recording.MeetingID != "" && snap.Recording.MeetingID == selected.ID))
	if showLive && len(snap.Recording.Segments) > 0 {
		liveSegs := nativeRecordingToSegments(snap.Recording.Segments)
		segs = mergeTranscriptSegments(segs, liveSegs)
	}
	return segs, rawFallback, showLive
}

func (p *Page) voiceprintNameSet(snap pageSnapshot) map[string]string {
	if len(snap.SpeakerProfiles) == 0 {
		return nil
	}
	m := make(map[string]string, len(snap.SpeakerProfiles))
	for _, prof := range snap.SpeakerProfiles {
		if n := strings.TrimSpace(prof.Name); n != "" {
			m[n] = prof.ID
		}
	}
	return m
}

func (p *Page) bucketHasNonMicSegment(segs []api.MeetingTranscriptSegment, bucket speakerBucket) (firstSegID string, ok bool) {
	for _, s := range segs {
		if s.Kind == "note" || s.Track == "mic" {
			continue
		}
		curSpk := strings.TrimSpace(s.Speaker)
		hit := (bucket.ProfileID != "" && s.ProfileID == bucket.ProfileID) ||
			(!bucket.IsEmpty && curSpk == bucket.Label) ||
			(bucket.IsEmpty && curSpk == "") ||
			(bucket.ClusterID != "" && s.ClusterID == bucket.ClusterID)
		if hit {
			return s.ID, true
		}
	}
	return "", false
}

func (p *Page) speakerSuggestionsFor(snap pageSnapshot, selected *api.MeetingRecord, segs []api.MeetingTranscriptSegment) []string {
	freq := make(map[string]int)
	for _, seg := range segs {
		sp := strings.TrimSpace(seg.Speaker)
		if sp == "" || isGenericSpeakerLabel(sp) || seg.Kind == "note" {
			continue
		}
		freq[sp]++
	}
	named := make([]string, 0, len(freq))
	for name := range freq {
		named = append(named, name)
	}
	sort.Slice(named, func(i, j int) bool {
		if freq[named[i]] != freq[named[j]] {
			return freq[named[i]] > freq[named[j]]
		}
		return named[i] < named[j]
	})

	seen := make(map[string]struct{})
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, n := range named {
		add(n)
	}
	for _, prof := range snap.SpeakerProfiles {
		add(prof.Name)
	}
	if selected != nil {
		for _, part := range selected.Participants {
			add(part)
		}
	}
	for _, part := range parseParticipantsCSV(p.editParticipants) {
		add(part)
	}
	add(snap.Settings.OwnerName)
	return out
}

func (p *Page) renderTranscriptTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	segs, rawFallback, showLive := p.combinedSegmentsFor(snap, selected)
	buckets := buildSpeakerBuckets(segs)

	// Collapse excess single-segment anonymous speakers when > 6 (1:1 MeetingsPage.tsx)
	var visibleBuckets []speakerBucket
	hiddenSingletons := 0
	anonSingletons := 0
	for _, b := range buckets {
		if b.IsGeneric && b.Count == 1 && b.Key != p.transcriptSpeakerFilt {
			anonSingletons++
		}
	}
	for _, b := range buckets {
		if !p.showAllSingletons && anonSingletons > 6 && b.IsGeneric && b.Count == 1 && b.Key != p.transcriptSpeakerFilt {
			hiddenSingletons++
			continue
		}
		visibleBuckets = append(visibleBuckets, b)
	}

	var activeBucket *speakerBucket
	if p.transcriptSpeakerFilt != "" {
		for i := range buckets {
			if buckets[i].Key == p.transcriptSpeakerFilt {
				cp := buckets[i]
				activeBucket = &cp
				break
			}
		}
	}

	// Filter segments by search & active speaker bucket
	q := strings.ToLower(strings.TrimSpace(p.transcriptSearch))
	filtered := make([]api.MeetingTranscriptSegment, 0, len(segs))
	for _, s := range segs {
		if activeBucket != nil {
			if s.Kind == "note" {
				continue
			}
			spk := strings.TrimSpace(s.Speaker)
			if activeBucket.IsEmpty && spk != "" {
				continue
			}
			if !activeBucket.IsEmpty && spk != activeBucket.Key {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(s.Text + " " + s.Speaker + " " + s.Timestamp)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, s)
	}

	liveText := ""
	liveStartSec := 0
	if showLive {
		liveText = snap.Recording.LiveText
		liveStartSec = snap.Recording.LiveStartSec
	}
	plainText := segmentsToPlainTranscript(filtered, liveText)
	if plainText == "" {
		plainText = rawFallback
	}
	charCount := countVisibleChars(plainText)

	// 1. Toolbar Card: search + segment/char counts + format switch + copy + re-transcribe + speaker filter/batch bar
	ui.Column(c.Key("meetings-transcript-toolbar")).
		FillWidth().
		Padding(12, 14).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				// Search box
				ui.Row(c.Key("transcript-search-box")).
					Grow(1).
					MinWidth(200).
					Height(32).
					Padding(0, 10).
					Gap(6).
					AlignItems(ui.Center).
					Radius(7).
					Background(pal.CardActive).
					Border(1, pal.Border).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(c, svg).FontSize(13).TextColor(pal.Subtle).Shrink(0)
						}
						ui.TextInput(c.Key("transcript-search-input"), &p.transcriptSearch).
							Placeholder("搜索转写内容或发言人…").
							FontSize(12).
							TextColor(pal.Ink).
							PlaceholderColor(pal.Subtle).
							Background(ui.Transparent).
							Border(0, ui.Transparent).
							Grow(1).
							MinWidth(0)
						if p.transcriptSearch != "" {
							clr := smallGhostButton(c, pal, "transcript-search-clear", "x", "清空").Height(22).Padding(0, 6)
							if clr.Clicked() {
								p.transcriptSearch = ""
							}
						}
					})

				badgePill(c, pal, fmt.Sprintf("共 %d 段 · %d 字", len(filtered), charCount), pal.WellBg, pal.Muted)

				// View mode switch: 带时间戳 / 连续纯文本 (1:1 MeetingsPage.tsx:2135)
				tsModeBtn := segmentedChip(c, pal, "transcript-mode-ts", "带时间戳", p.transcriptViewMode != "plain")
				if tsModeBtn.Clicked() {
					p.transcriptViewMode = "timestamped"
				}
				plainModeBtn := segmentedChip(c, pal, "transcript-mode-plain", "连续纯文本", p.transcriptViewMode == "plain")
				if plainModeBtn.Clicked() {
					p.transcriptViewMode = "plain"
				}

				if showLive {
					followChip := segmentedChip(c, pal, "transcript-follow-toggle", "跟随最新", p.followScroll)
					if followChip.Clicked() {
						p.followScroll = !p.followScroll
					}
				}

				copyBtn := smallGhostButton(c, pal, "transcript-copy-btn", "copy", "复制转写")
				if copyBtn.Clicked() {
					var txt string
					if p.transcriptViewMode == "plain" {
						txt = plainText
					} else {
						txt = segmentsToTimestampedTranscript(filtered, liveText, liveStartSec)
						if txt == "" {
							txt = rawFallback
						}
					}
					if txt != "" {
						c.WriteClipboard(txt)
						p.pushToast("已复制转写原文到剪贴板", state.ToastSuccess)
					}
				}

				if selected != nil {
					audioAtts := audioAttachmentsOf(*selected)
					if len(audioAtts) > 0 {
						idx := p.selectedAudioIdx
						if idx < 0 || idx >= len(audioAtts) {
							idx = 0
						}
						reLabel := "重新转写"
						if snap.TranscribingFile {
							reLabel = "转写中…"
						}
						reBtn := smallGhostButton(c, pal, "transcript-retranscribe-btn", "refresh", reLabel).
							Disabled(snap.TranscribingFile)
						if !snap.TranscribingFile && reBtn.Clicked() {
							p.retranscribeAttachmentAsync(*selected, audioAtts[idx])
						}
					} else {
						impBtn := smallGhostButton(c, pal, "transcript-import-audio-btn", "upload", "导入音频").
							Disabled(snap.TranscribingFile)
						if !snap.TranscribingFile && impBtn.Clicked() {
							p.importAudioFileAsync(selected)
						}
					}
				}
			})

			// Speaker Filter & Batch Rename/Anonymize Bar (1:1 MeetingsPage.tsx:1093-1207)
			if len(buckets) > 0 {
				ui.Column(c.Key("transcript-speaker-bar")).FillWidth().Gap(8).Children(func() {
					ui.Row(c.Key("transcript-speaker-filters")).FillWidth().Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
						ui.Text(c, "发言人：").FontSize(11).TextColor(pal.Muted).NoWrap()
						allChip := segmentedChip(c, pal, "spk-filter-all", fmt.Sprintf("全部 · %d", len(segs)), p.transcriptSpeakerFilt == "")
						if allChip.Clicked() {
							p.transcriptSpeakerFilt = ""
							p.speakerBatchRename = ""
						}
						for i, b := range visibleBuckets {
							b := b
							isActive := p.transcriptSpeakerFilt == b.Key
							lbl := fmt.Sprintf("%s · %d", b.Label, b.Count)
							if b.HasVP {
								lbl = "● " + lbl
							}
							chip := segmentedChip(c, pal, fmt.Sprintf("spk-filter-%d", i), lbl, isActive).
								Tooltip("点击仅看该发言人内容，或批量改名/转为匿名说话人")
							if chip.Clicked() {
								if isActive {
									p.transcriptSpeakerFilt = ""
									p.speakerBatchRename = ""
								} else {
									p.transcriptSpeakerFilt = b.Key
									if b.IsEmpty {
										p.speakerBatchRename = ""
									} else {
										p.speakerBatchRename = b.Label
									}
								}
							}
						}
						if hiddenSingletons > 0 || p.showAllSingletons {
							toggleLbl := fmt.Sprintf("+%d 个单句匿名", hiddenSingletons)
							if p.showAllSingletons {
								toggleLbl = "收起零散片段"
							}
							singBtn := segmentedChip(c, pal, "spk-toggle-singletons", toggleLbl, p.showAllSingletons)
							if singBtn.Clicked() {
								p.showAllSingletons = !p.showAllSingletons
							}
						}
					})

					// Inline Batch Rename & Anonymize Bar when a speaker filter is active
					if activeBucket != nil && (selected != nil || showLive) {
						vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
						firstSegID, hasNonMic := p.bucketHasNonMicSegment(segs, *activeBucket)
						canBatchVp := snap.DiarizationSessionID != "" && vpReady && hasNonMic
						ui.Row(c.Key("transcript-speaker-batch-bar")).
							FillWidth().
							Padding(8, 10).
							Gap(8).
							AlignItems(ui.Center).
							Wrap().
							Radius(8).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Children(func() {
								ui.Text(c, fmt.Sprintf("批量纠错「%s」:", activeBucket.Label)).
									FontSize(11.5).Bold().TextColor(pal.Ink).NoWrap()
								batchIn := ui.TextInput(c.Key("transcript-batch-rename-input"), &p.speakerBatchRename).
									Placeholder("输入新发言人名称…").
									FontSize(12).
									Height(28).
									Grow(1).
									MinWidth(140)

								if canBatchVp {
									ui.Checkbox(c.Key("transcript-batch-savevp"), &p.speakerBatchSaveVp, "记住声纹")
								}

								canRename := strings.TrimSpace(p.speakerBatchRename) != "" &&
									strings.TrimSpace(p.speakerBatchRename) != activeBucket.Label
								renBtn := primaryAccentButton(
									c,
									pal,
									"transcript-batch-rename-btn",
									"check",
									fmt.Sprintf("改名 (%d)", activeBucket.Count),
									!canRename,
								).Height(28)
								if canRename && (renBtn.Clicked() || batchIn.Submitted()) {
									nextName := strings.TrimSpace(p.speakerBatchRename)
									saveVp := canBatchVp && p.speakerBatchSaveVp
									p.batchReplaceSpeakerInMeeting(selected, *activeBucket, nextName, saveVp, firstSegID)
									p.transcriptSpeakerFilt = nextName
									p.speakerBatchSaveVp = false
								}

								if !activeBucket.IsEmpty && !activeBucket.IsGeneric {
									anonLabel := fmt.Sprintf("转为匿名说话人 (%d)", activeBucket.Count)
									if activeBucket.HasVP {
										anonLabel = fmt.Sprintf("改匿名并本场屏蔽 (%d)", activeBucket.Count)
									}
									anonBtn := smallGhostButton(c, pal, "transcript-batch-anon-btn", "x", anonLabel).Height(28)
									if anonBtn.Clicked() {
										p.batchReplaceSpeakerInMeeting(selected, *activeBucket, "", false, "")
										p.transcriptSpeakerFilt = ""
										p.speakerBatchRename = ""
										p.speakerBatchSaveVp = false
									}
								}
							})
					}
				})
			}
		})

	// 2. Live Noosphere Redline Co-Pilot Whispers (if any)
	if len(snap.Whispers) > 0 {
		p.renderWhispersCard(c, pal, snap.Whispers, selected)
	}

	// 3. Transcript Segments Timeline OR Plain Text View Card
	suggestions := p.speakerSuggestionsFor(snap, selected, segs)
	ui.Column(c.Key("meetings-transcript-list")).
		FillWidth().
		Padding(14, 16).
		Gap(8).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			if len(filtered) == 0 && (!showLive || strings.TrimSpace(snap.Recording.LiveText) == "") {
				if rawFallback != "" && (q == "" || strings.Contains(strings.ToLower(rawFallback), q)) {
					ui.Text(c, rawFallback).FontSize(13).LineHeight(1.65).TextColor(pal.Ink).Selectable()
				} else {
					emptyMsg := "暂无转写片段。开始录音、导入音频或选择包含转写记录的会议后，点击任意片段即可定位音频播放进度。"
					if q != "" || p.transcriptSpeakerFilt != "" {
						emptyMsg = "未找到匹配的转写片段。"
					}
					ui.Column(c).FillWidth().Padding(20, 12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, emptyMsg).FontSize(12.5).TextColor(pal.Muted)
					})
				}
			} else if p.transcriptViewMode == "plain" {
				// Continuous plain text selectable pane (1:1 MeetingsPage.tsx:2166)
				ui.Column(c.Key("transcript-plain-view")).
					FillWidth().
					Padding(10, 12).
					Radius(8).
					Background(pal.CardActive).
					Border(1, pal.Border).
					Selectable().
					Children(func() {
						ui.Text(c, plainText).FontSize(13).LineHeight(1.75).TextColor(pal.Ink).Wrap()
					})
			} else {
				for idx, seg := range filtered {
					seg := seg
					p.renderTranscriptSegmentRow(c, pal, snap, selected, suggestions, idx, seg)
				}
			}

			// Live partial utterance row while recording
			if showLive && strings.TrimSpace(snap.Recording.LiveText) != "" {
				ui.Row(c.Key("transcript-live-row")).
					FillWidth().
					Padding(9, 12).
					Gap(10).
					AlignItems(ui.Start).
					Radius(8).
					Background(pal.OrangeSoft).
					Border(1, pal.Orange).
					Children(func() {
						ui.Text(c, formatClock(snap.Recording.LiveStartSec)).
							Font("monospace").
							FontSize(11.5).
							Bold().
							TextColor(pal.Orange).
							NoWrap()
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							badgePill(c, pal, "实时识别中…", pal.Orange, ui.Hex("#FFFFFF"))
							ui.Text(c, snap.Recording.LiveText).FontSize(13).LineHeight(1.55).TextColor(pal.Ink)
						})
					})
			}

			// Quick inline note composer when a meeting is selected
			if selected != nil {
				ui.Divider(c).Background(pal.Border)
				p.renderQuickNoteComposer(c, pal, snap, *selected, "transcript")
			}
		})
}

func (p *Page) renderQuickNoteComposer(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected api.MeetingRecord, keyPrefix string) {
	submitNote := func() {
		noteText := strings.TrimSpace(p.quickNoteDraft)
		if noteText == "" {
			return
		}
		p.quickNoteDraft = ""
		sec := int(p.player.snapshot().Position / time.Second)
		if isRecordingState(snap.Recording.State) && snap.Recording.ElapsedSeconds > sec {
			sec = snap.Recording.ElapsedSeconds
		}
		next := p.mergedRecordForSave(selected)
		next.Segments = append(append([]api.MeetingTranscriptSegment(nil), next.Segments...), api.MeetingTranscriptSegment{
			ID:         fmt.Sprintf("note-%d", time.Now().UnixNano()),
			Timestamp:  formatClock(sec),
			Seconds:    sec,
			Speaker:    "笔记",
			Text:       noteText,
			Kind:       "note",
			Bookmarked: true,
		})
		next.Transcript = segmentsToTimestampedTranscript(next.Segments, "", 0)
		p.saveCurrentMeetingAsync(next)
	}

	ui.Row(c.Key(keyPrefix+"-quick-note-row")).
		FillWidth().
		Height(34).
		Padding(0, 6, 0, 10).
		Gap(6).
		AlignItems(ui.Center).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			noteIn := ui.TextInput(c.Key(keyPrefix+"-quick-note-input"), &p.quickNoteDraft).
				Placeholder("记一句会议笔记，按 Enter 插入时间轴…").
				FontSize(12).
				TextColor(pal.Ink).
				PlaceholderColor(pal.Subtle).
				Background(ui.Transparent).
				Border(0, ui.Transparent).
				Grow(1).
				MinWidth(0)
			if noteIn.Submitted() {
				submitNote()
				return
			}
			empty := strings.TrimSpace(p.quickNoteDraft) == ""
			addNoteBtn := ui.Row(c.Key(keyPrefix+"-add-note-btn")).
				Height(24).
				Padding(0, 8).
				AlignItems(ui.Center).
				Radius(5).
				Background(func() ui.Color {
					if empty {
						return ui.Transparent
					}
					return pal.Orange
				}()).
				Cursor(ui.CursorPointer).
				Disabled(empty).
				Label("添加笔记").
				Shrink(0)
			addNoteBtn.Children(func() {
				fg := pal.Subtle
				if !empty {
					fg = ui.Hex("#FFFFFF")
				}
				ui.Text(c, "添加").FontSize(11).Bold().TextColor(fg).NoWrap()
			})
			if !empty && addNoteBtn.Clicked() {
				submitNote()
			}
		})
}

func (p *Page) renderTranscriptSegmentRow(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	selected *api.MeetingRecord,
	suggestions []string,
	idx int,
	seg api.MeetingTranscriptSegment,
) {
	ts := strings.TrimSpace(seg.Timestamp)
	if ts == "" {
		ts = formatClock(seg.Seconds)
	}
	highlighted := p.highlightedSegmentID != "" && p.highlightedSegmentID == seg.ID
	isEditingText := p.editingSegID != "" && p.editingSegID == seg.ID
	isEditingSpeaker := p.editingSpeakerSegID != "" && p.editingSpeakerSegID == seg.ID
	vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")

	bg := pal.CardActive
	border := pal.Border
	if highlighted || isEditingSpeaker || isEditingText {
		bg = pal.OrangeSoft
		border = pal.Orange
	} else if seg.Bookmarked {
		bg = pal.AmberSoft
		border = pal.Amber
	}

	key := seg.ID
	if key == "" {
		key = fmt.Sprintf("seg-%d", idx)
	}
	row := ui.Row(c.Key("transcript-seg-"+key)).
		FillWidth().
		Padding(9, 12).
		Gap(10).
		AlignItems(ui.Start).
		Radius(8).
		Background(bg).
		Border(1, border)
	if !highlighted && !isEditingSpeaker && !isEditingText && row.Hovered() {
		row.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	row.Children(func() {
		// Clickable timestamp pill -> seeks audio & highlights segment (preserves "定位到 00:45" label!)
		tsHit := ui.Row(c.Key("transcript-ts-"+key)).
			Height(24).
			Padding(0, 7).
			Gap(4).
			AlignItems(ui.Center).
			Radius(5).
			Background(pal.LCDBg).
			Cursor(ui.CursorPointer).
			Label("定位到 " + ts).
			Tooltip("点击定位音频进度至 " + ts).
			Shrink(0)
		tsHit.Children(func() {
			ui.Text(c, ts).Font("monospace").FontSize(11).Bold().TextColor(pal.LCDInk).NoWrap()
			if seg.Bookmarked {
				ui.Text(c, "★").FontSize(10).TextColor(pal.Orange).NoWrap()
			}
		})
		hasAudio := selected != nil && len(audioAttachmentsOf(*selected)) > 0
		if tsHit.Clicked() {
			p.highlightedSegmentID = seg.ID
			if hasAudio {
				p.player.seekSeconds(seg.Seconds)
				p.pushToast("已定位音频至 "+ts, state.ToastInfo)
			}
		}

		// Segment body: speaker badge / inline speaker editor + text / inline text editor
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			// Header row: speaker badge or inline speaker editor
			if isEditingSpeaker && (selected != nil || isRecordingState(snap.Recording.State)) {
				p.renderInlineSpeakerEditor(c, pal, snap, selected, seg, suggestions, vpReady, key)
			} else {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if seg.Kind == "note" {
						badgePill(c, pal, "笔记", pal.VioletSoft, pal.Violet)
					} else {
						spk := strings.TrimSpace(seg.Speaker)
						displaySpk := spk
						if displaySpk == "" {
							displaySpk = "标记发言人"
						}
						spkCol := speakerToneColor(spk, snap.Settings.OwnerName, pal)
						if spk == "" {
							spkCol = pal.Muted
						}
						spkTip := "点击修改发言人、批量替换或记住声纹"
						if seg.ProfileID != "" {
							spkTip = "已匹配本地声纹库 · 点击可修改发言人或批量替换"
						}
						spkBtn := ui.Row(c.Key("seg-spk-btn-"+key)).
							Height(22).
							Padding(0, 7).
							Gap(4).
							AlignItems(ui.Center).
							Radius(5).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Cursor(ui.CursorPointer).
							Label("修改发言人 " + displaySpk).
							Tooltip(spkTip).
							Shrink(0)
						if spkBtn.Hovered() {
							spkBtn.Border(1, pal.Orange)
						}
						spkBtn.Children(func() {
							if seg.ProfileID != "" {
								theme.StatusDot(c, pal.Emerald, 6)
							}
							ui.Text(c, displaySpk).FontSize(11.5).Bold().TextColor(spkCol).NoWrap()
							if spkBtn.Hovered() {
								if svg := theme.Icon("edit"); svg != nil {
									ui.Icon(c, svg).FontSize(10).TextColor(pal.Orange)
								}
							}
						})
						if spkBtn.Clicked() && (selected != nil || isRecordingState(snap.Recording.State)) {
							p.startEditingSpeaker(seg)
						}
					}
					if seg.Bookmarked {
						badgePill(c, pal, "重点标记", pal.AmberSoft, pal.Amber)
					}
					if seg.Track == "mic" {
						badgePill(c, pal, "本机麦", pal.WellBg, pal.Subtle)
					}
					ui.Spacer(c)

					// Segment quick actions: Edit text, Toggle Bookmark, Copy
					if selected != nil && !isEditingText {
						editTxtBtn := ui.Box(c.Key("seg-edit-txt-"+key)).
							Size(24, 22).
							Radius(5).
							Center().
							Cursor(ui.CursorPointer).
							Label("编辑片段 " + ts).
							Tooltip("修正转写错字")
						if editTxtBtn.Hovered() {
							editTxtBtn.Background(pal.WellBg)
						}
						editTxtBtn.Children(func() {
							if svg := theme.Icon("edit"); svg != nil {
								ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
							}
						})
						if editTxtBtn.Clicked() {
							p.editingSegID = seg.ID
							p.editingSegText = seg.Text
							p.editingSpeakerSegID = ""
						}

						bmLabel := "标记片段重点 " + ts
						if seg.Bookmarked {
							bmLabel = "取消片段重点 " + ts
						}
						bmBtn := ui.Box(c.Key("seg-bm-btn-"+key)).
							Size(24, 22).
							Radius(5).
							Center().
							Cursor(ui.CursorPointer).
							Label(bmLabel).
							Tooltip(bmLabel)
						if bmBtn.Hovered() {
							bmBtn.Background(pal.AmberSoft)
						}
						bmBtn.Children(func() {
							icCol := pal.Muted
							if seg.Bookmarked {
								icCol = pal.Amber
							}
							if svg := theme.Icon("pin"); svg != nil {
								ui.Icon(c, svg).FontSize(11.5).TextColor(icCol)
							}
						})
						if bmBtn.Clicked() {
							p.toggleSegmentBookmark(*selected, seg.ID)
						}

						cpBtn := ui.Box(c.Key("seg-copy-btn-"+key)).
							Size(24, 22).
							Radius(5).
							Center().
							Cursor(ui.CursorPointer).
							Label("复制片段 " + ts).
							Tooltip("复制该段文字")
						if cpBtn.Hovered() {
							cpBtn.Background(pal.WellBg)
						}
						cpBtn.Children(func() {
							if svg := theme.Icon("copy"); svg != nil {
								ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
							}
						})
						if cpBtn.Clicked() {
							c.WriteClipboard(seg.Text)
							p.pushToast("已复制该片段转写", state.ToastSuccess)
						}
					}
				})
			}

			// Text body or inline text correction editor
			if isEditingText && selected != nil {
				ui.Column(c.Key("seg-edit-box-"+key)).FillWidth().Gap(6).Children(func() {
					ui.TextArea(c.Key("seg-edit-input-"+key), &p.editingSegText).
						Lines(2, 5).
						FontSize(12.5).
						FillWidth()
					ui.Row(c).FillWidth().Gap(6).Justify(ui.End).Children(func() {
						cancelBtn := smallGhostButton(c, pal, "seg-edit-cancel-"+key, "", "取消").Height(26)
						if cancelBtn.Clicked() {
							p.editingSegID = ""
						}
						saveBtn := primaryAccentButton(c, pal, "seg-edit-save-"+key, "check", "保存转写", strings.TrimSpace(p.editingSegText) == "").Height(26)
						if strings.TrimSpace(p.editingSegText) != "" && saveBtn.Clicked() {
							nextTxt := strings.TrimSpace(p.editingSegText)
							p.editingSegID = ""
							p.updateSegmentText(*selected, seg.ID, nextTxt)
						}
					})
				})
			} else {
				ui.Text(c, seg.Text).FontSize(13).LineHeight(1.55).TextColor(pal.Ink).Wrap()
			}
		})
	})
}

func (p *Page) startEditingSpeaker(seg api.MeetingTranscriptSegment) {
	spk := strings.TrimSpace(seg.Speaker)
	p.editingSpeakerSegID = seg.ID
	p.editingSpeakerOrig = spk
	p.editingSpeakerText = spk
	p.editingSpeakerBatch = seg.ClusterID != "" || spk != ""
	p.editingSpeakerSaveVp = false
	p.editingSegID = ""
}

func (p *Page) renderInlineSpeakerEditor(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	selected *api.MeetingRecord,
	seg api.MeetingTranscriptSegment,
	suggestions []string,
	vpReady bool,
	key string,
) {
	canSessionEnroll := snap.DiarizationSessionID != "" && vpReady && seg.Track != "mic"
	vpNames := p.voiceprintNameSet(snap)

	if c.Shortcut(0, ui.KeyEscape) {
		p.editingSpeakerSegID = ""
		return
	}

	commit := func(name string) {
		batch := p.editingSpeakerBatch
		saveVp := canSessionEnroll && p.editingSpeakerSaveVp
		p.editingSpeakerSegID = ""
		p.renameSpeakerInMeetingAsync(selected, seg, name, batch, saveVp)
	}

	ui.Column(c.Key("seg-spk-editor-"+key)).
		FillWidth().
		Padding(8, 10).
		Gap(7).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.Orange).
		Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				spkIn := ui.TextInput(c.Key("seg-spk-input-"+key), &p.editingSpeakerText).
					Placeholder("输入或选择发言人姓名…").
					FontSize(12).
					Height(28).
					Grow(1).
					MinWidth(120)
				if spkIn.Submitted() {
					commit(strings.TrimSpace(p.editingSpeakerText))
					return
				}
				okBtn := primaryAccentButton(c, pal, "seg-spk-ok-"+key, "check", "确定发言人", false).Height(28)
				if okBtn.Clicked() {
					commit(strings.TrimSpace(p.editingSpeakerText))
					return
				}
				if p.editingSpeakerOrig != "" && !isGenericSpeakerLabel(p.editingSpeakerOrig) {
					anonBtn := smallGhostButton(c, pal, "seg-spk-anon-"+key, "", "改匿名").Height(28)
					if anonBtn.Clicked() {
						batch := p.editingSpeakerBatch
						p.editingSpeakerSegID = ""
						p.renameSpeakerInMeetingAsync(selected, seg, "", batch, false)
						return
					}
				}
				cancelBtn := smallGhostButton(c, pal, "seg-spk-cancel-"+key, "", "取消").Height(28)
				if cancelBtn.Clicked() {
					p.editingSpeakerSegID = ""
					return
				}
			})

			// Options: batch replace + save to voiceprint (or clear discoverable action when voiceprint session isn't active)
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				if seg.ClusterID != "" || strings.TrimSpace(seg.Speaker) != "" {
					ui.Checkbox(c.Key("seg-spk-batch-"+key), &p.editingSpeakerBatch, "同步替换同发言人")
				}
				switch {
				case canSessionEnroll:
					ui.Checkbox(c.Key("seg-spk-savevp-"+key), &p.editingSpeakerSaveVp, "记住声纹").
						Tooltip("将此发言人的声纹特征存入本地声纹库，本次及后续开会自动认出")
				case !vpReady && p.client != nil:
					vpState := strings.ToLower(strings.TrimSpace(snap.VoiceprintPlugin.State))
					if vpState == "installing" || vpState == "starting" {
						badgePill(c, pal, "声纹引擎加载中…", pal.AmberSoft, pal.Amber)
					} else {
						enBtn := smallGhostButton(c, pal, "seg-spk-enable-vp-"+key, "mic", "启用声纹以记住发言人").
							Height(22).
							Padding(0, 7).
							Tooltip("开启本地声纹分离插件后，即可在转写中一键「记住声纹」")
						if enBtn.Clicked() {
							p.togglePluginAsync("voiceprint", true)
						}
					}
				case vpReady && seg.Track == "mic":
					badgePill(c, pal, "本机麦 · 自动归属「我」", pal.WellBg, pal.Muted)
				case vpReady && snap.DiarizationSessionID == "":
					// Historical meeting without active ephemeral diarization session: offer direct audio enrollment or re-diarize
					sampleName := strings.TrimSpace(p.editingSpeakerText)
					if sampleName == "" || isGenericSpeakerLabel(sampleName) {
						sampleName = strings.TrimSpace(seg.Speaker)
					}
					if p.client != nil {
						upBtn := smallGhostButton(c, pal, "seg-spk-upload-vp-"+key, "upload", "上传样本记声纹").
							Height(22).
							Padding(0, 7).
							Tooltip("历史会议实时声纹缓存已过期，可上传 3~15 秒人声样本直接录入声纹库")
						if upBtn.Clicked() {
							if sampleName != "" && !isGenericSpeakerLabel(sampleName) {
								p.enrollSpeakerAudioAsync(sampleName)
							} else {
								p.editingSpeakerSegID = ""
								p.SetTab(TabSettings)
							}
						}
						if selected != nil {
							if audioAtts := audioAttachmentsOf(*selected); len(audioAtts) > 0 && !snap.TranscribingFile {
								reBtn := smallGhostButton(c, pal, "seg-spk-rediarize-"+key, "refresh", "重转写提声纹").
									Height(22).
									Padding(0, 7).
									Tooltip("重新转写会议音频以提取说话人声纹特征并支持一键「记住声纹」")
								if reBtn.Clicked() {
									idx := p.selectedAudioIdx
									if idx < 0 || idx >= len(audioAtts) {
										idx = 0
									}
									p.retranscribeAttachmentAsync(*selected, audioAtts[idx])
								}
							}
						}
					}
				}
			})

			// Candidate suggestions chips (from meeting speakers, voiceprint profiles, participants)
			if len(suggestions) > 0 {
				ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "候选：").FontSize(11).TextColor(pal.Muted).NoWrap()
					for i, cand := range suggestions {
						cand := cand
						if i >= 10 {
							break
						}
						lbl := cand
						if _, hasVp := vpNames[cand]; hasVp {
							lbl = "● " + cand
						}
						chip := segmentedChip(c, pal, fmt.Sprintf("seg-spk-cand-%s-%d", key, i), lbl, strings.TrimSpace(p.editingSpeakerText) == cand).Height(22)
						if chip.Clicked() {
							commit(cand)
							return
						}
					}
				})
			}
		})
}

// renderWhispersCard renders V4 Engine 1 Live Noosphere Redline Co-Pilot whispers (1:1 MeetingsPage.tsx:1524-1611).
func (p *Page) renderWhispersCard(c *ui.Context, pal theme.Palette, whispers []api.NoosphereMeetingWhisper, selected *api.MeetingRecord) {
	if len(whispers) == 0 {
		return
	}
	ui.Column(c.Key("meetings-noosphere-whispers")).
		FillWidth().
		Padding(10, 14).
		Gap(8).
		Radius(10).
		Background(pal.OrangeSoft).
		Border(1, pal.Orange).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if svg := theme.Icon("sparkle"); svg != nil {
					ui.Icon(c, svg).FontSize(13).TextColor(pal.Orange).Shrink(0)
				}
				ui.Text(c, fmt.Sprintf("识海实时提示 (%d)", len(whispers))).FontSize(12).Bold().TextColor(pal.Orange).Grow(1)
				clrBtn := smallGhostButton(c, pal, "whispers-clear-all", "x", "清空提示").Height(22).Padding(0, 7)
				if clrBtn.Clicked() {
					p.mu.Lock()
					p.whispers = nil
					p.mu.Unlock()
				}
			})

			limit := len(whispers)
			if limit > 4 {
				limit = 4
			}
			for _, w := range whispers[:limit] {
				w := w
				borderCol := pal.Blue
				headCol := pal.Ink
				if w.Kind == "redline_alert" {
					borderCol = pal.Orange
					headCol = pal.Orange
				}
				ui.Column(c.Key("whisper-card-"+w.ID)).
					FillWidth().
					Padding(8, 10).
					Gap(4).
					Radius(8).
					Background(pal.CardBg).
					Border(1, borderCol).
					Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, w.Headline).FontSize(12).Bold().TextColor(headCol).Grow(1).MinWidth(0)
							disBtn := ui.Box(c.Key("whisper-dismiss-"+w.ID)).
								Size(20, 20).
								Radius(4).
								Center().
								Cursor(ui.CursorPointer).
								Label("忽略提示 " + w.Headline)
							disBtn.Children(func() {
								if svg := theme.Icon("x"); svg != nil {
									ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
								}
							})
							if disBtn.Clicked() {
								p.dismissWhisper(w.ID)
							}
						})
						if strings.TrimSpace(w.Detail) != "" {
							ui.Text(c, w.Detail).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted).Wrap()
						}
						if w.Kind == "commitment_detected" && strings.TrimSpace(w.DetectedCommitment) != "" {
							ui.Row(c).FillWidth().Gap(6).Children(func() {
								recBtn := primaryAccentButton(c, pal, "whisper-record-commit-"+w.ID, "check", "记录为承诺", false).Height(24).Padding(0, 10)
								if recBtn.Clicked() {
									p.recordWhisperCommitmentAsync(w, selected)
								}
							})
						}
					})
			}
		})
}

func (p *Page) dismissWhisper(id string) {
	p.mu.Lock()
	next := make([]api.NoosphereMeetingWhisper, 0, len(p.whispers))
	for _, w := range p.whispers {
		if w.ID != id {
			next = append(next, w)
		}
	}
	p.whispers = next
	p.mu.Unlock()
	p.invalidate()
}

func (p *Page) recordWhisperCommitmentAsync(w api.NoosphereMeetingWhisper, selected *api.MeetingRecord) {
	commitText := strings.TrimSpace(w.DetectedCommitment)
	if commitText == "" {
		return
	}
	p.dismissWhisper(w.ID)
	if selected != nil {
		next := p.mergedRecordForSave(*selected)
		track := true
		next.ActionItems = append(append([]api.MeetingActionItem(nil), next.ActionItems...), api.MeetingActionItem{
			ID:           fmt.Sprintf("act-%d", time.Now().UnixNano()),
			MeetingID:    selected.ID,
			MeetingTitle: selected.Title,
			Text:         commitText,
			Owner:        strings.TrimSpace(w.Speaker),
			Priority:     "high",
			Status:       "open",
			Ownership:    "mine",
			TrackInInbox: &track,
		})
		p.saveCurrentMeetingAsync(next)
	}
	if p.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_, _ = p.client.CaptureNoosphereMemory(ctx, api.NoosphereCaptureRequest{
				RealmID: "realm_work",
				Kind:    "commitment",
				Content: commitText,
			})
		}()
	}
	p.pushToast("已记录到会议行动项与识海承诺", state.ToastSuccess)
}

func (p *Page) toggleSegmentBookmark(rec api.MeetingRecord, segID string) {
	next := p.mergedRecordForSave(rec)
	nextSegs := append([]api.MeetingTranscriptSegment(nil), next.Segments...)
	for i := range nextSegs {
		if nextSegs[i].ID == segID {
			nextSegs[i].Bookmarked = !nextSegs[i].Bookmarked
			break
		}
	}
	next.Segments = nextSegs
	next.Transcript = segmentsToTimestampedTranscript(nextSegs, "", 0)
	p.saveCurrentMeetingAsync(next)
}

func (p *Page) updateSegmentText(rec api.MeetingRecord, segID, text string) {
	next := p.mergedRecordForSave(rec)
	nextSegs := append([]api.MeetingTranscriptSegment(nil), next.Segments...)
	for i := range nextSegs {
		if nextSegs[i].ID == segID {
			nextSegs[i].Text = text
			break
		}
	}
	next.Segments = nextSegs
	next.Transcript = segmentsToTimestampedTranscript(nextSegs, "", 0)
	p.saveCurrentMeetingAsync(next)
}

func (p *Page) lookupProfileIDByNameLocked(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	for _, prof := range p.speakerProfiles {
		if strings.TrimSpace(prof.Name) == trimmed {
			return prof.ID
		}
	}
	return ""
}

func (p *Page) upsertSpeakerProfileLocked(saved api.SpeakerProfile) {
	if saved.ID == "" {
		return
	}
	for i := range p.speakerProfiles {
		if p.speakerProfiles[i].ID == saved.ID {
			p.speakerProfiles[i] = saved
			return
		}
	}
	p.speakerProfiles = append([]api.SpeakerProfile{saved}, p.speakerProfiles...)
}

func (p *Page) applyLiveRecordingSpeakerMutationLocked(
	target api.MeetingTranscriptSegment,
	trimmed string,
	isClearing bool,
	applyToAll bool,
	enrolledProfileID string,
	anonLabel, anonCluster string,
) {
	matchCluster := strings.TrimSpace(target.ClusterID)
	matchOld := strings.TrimSpace(target.Speaker)
	resolvedLabel := trimmed
	if isClearing {
		resolvedLabel = anonLabel
	}

	if p.segmentSpeakerOverrides == nil {
		p.segmentSpeakerOverrides = make(map[string]speakerOverride)
	}
	if p.clusterSpeakerOverrides == nil {
		p.clusterSpeakerOverrides = make(map[string]speakerOverride)
	}

	if applyToAll && matchCluster != "" {
		p.clusterSpeakerOverrides[matchCluster] = speakerOverride{
			Speaker:   resolvedLabel,
			ProfileID: enrolledProfileID,
			ClusterID: anonCluster,
			Cleared:   isClearing,
		}
	}
	if target.ID != "" {
		nextCluster := ""
		if isClearing {
			nextCluster = anonCluster
		} else if !applyToAll {
			if enrolledProfileID != "" {
				nextCluster = "profile:" + enrolledProfileID
			} else {
				nextCluster = "manual:" + target.ID
			}
		}
		p.segmentSpeakerOverrides[target.ID] = speakerOverride{
			Speaker:   resolvedLabel,
			ProfileID: enrolledProfileID,
			ClusterID: nextCluster,
			Cleared:   isClearing,
		}
	}

	for i := range p.recording.Segments {
		seg := &p.recording.Segments[i]
		isTarget := seg.ID != "" && seg.ID == target.ID
		sameGroup := applyToAll && (
			(target.ProfileID != "" && seg.ProfileID == target.ProfileID) ||
				(matchCluster != "" && seg.ClusterID == matchCluster) ||
				(matchCluster == "" && matchOld != "" && strings.TrimSpace(seg.Speaker) == matchOld))
		if !isTarget && !sameGroup {
			continue
		}
		if isClearing {
			seg.Speaker = anonLabel
			seg.ClusterID = anonCluster
			seg.ProfileID = ""
		} else {
			seg.Speaker = trimmed
			if enrolledProfileID != "" {
				seg.ProfileID = enrolledProfileID
			} else if trimmed != matchOld {
				seg.ProfileID = ""
			}
			if !applyToAll && isTarget {
				if enrolledProfileID != "" {
					seg.ClusterID = "profile:" + enrolledProfileID
				} else {
					seg.ClusterID = "manual:" + seg.ID
				}
			}
		}
		if seg.ID != "" {
			p.segmentSpeakerOverrides[seg.ID] = speakerOverride{
				Speaker:   seg.Speaker,
				ProfileID: seg.ProfileID,
				ClusterID: seg.ClusterID,
				Cleared:   isClearing,
			}
		}
	}
}

func (p *Page) renameSpeakerInMeetingAsync(rec *api.MeetingRecord, target api.MeetingTranscriptSegment, nextName string, applyToAll, saveToVoiceprint bool) {
	trimmed := strings.TrimSpace(nextName)
	isClearing := trimmed == ""
	matchCluster := strings.TrimSpace(target.ClusterID)
	matchOld := strings.TrimSpace(target.Speaker)

	// Capture merged form values synchronously on the UI thread to remain 100% race-free.
	var (
		hasBase    bool
		baseRecord api.MeetingRecord
	)
	if rec != nil {
		baseRecord = p.mergedRecordForSave(*rec)
		hasBase = true
	}

	applyMutation := func(enrolledProfileID string) {
		p.mu.Lock()
		resolvedProfileID := enrolledProfileID
		if !isClearing && resolvedProfileID == "" {
			if trimmed == matchOld {
				resolvedProfileID = target.ProfileID
			} else {
				resolvedProfileID = p.lookupProfileIDByNameLocked(trimmed)
			}
		}
		anonLabel, anonCluster := "", ""
		if isClearing {
			var allSegs []api.MeetingTranscriptSegment
			if hasBase {
				allSegs = append(allSegs, baseRecord.Segments...)
			}
			if len(p.recording.Segments) > 0 {
				allSegs = mergeTranscriptSegments(allSegs, nativeRecordingToSegments(p.recording.Segments))
			}
			anonLabel, anonCluster = nextAnonymousSpeaker(allSegs)
		}
		p.applyLiveRecordingSpeakerMutationLocked(target, trimmed, isClearing, applyToAll, resolvedProfileID, anonLabel, anonCluster)
		p.mu.Unlock()

		if !hasBase {
			p.invalidate()
			return
		}

		updated := cloneMeetingRecord(baseRecord)
		nextSegs := append([]api.MeetingTranscriptSegment(nil), updated.Segments...)
		for i := range nextSegs {
			seg := nextSegs[i]
			isTarget := seg.ID == target.ID
			sameGroup := applyToAll && (
				(target.ProfileID != "" && seg.ProfileID == target.ProfileID) ||
					(matchCluster != "" && seg.ClusterID == matchCluster) ||
					(matchCluster == "" && matchOld != "" && strings.TrimSpace(seg.Speaker) == matchOld))
			if !isTarget && !sameGroup {
				continue
			}
			if isClearing {
				nextSegs[i].Speaker = anonLabel
				nextSegs[i].ClusterID = anonCluster
				nextSegs[i].ProfileID = ""
				continue
			}
			nextSegs[i].Speaker = trimmed
			if resolvedProfileID != "" {
				nextSegs[i].ProfileID = resolvedProfileID
			} else if trimmed != matchOld {
				nextSegs[i].ProfileID = ""
			}
			if !applyToAll && isTarget {
				if resolvedProfileID != "" {
					nextSegs[i].ClusterID = "profile:" + resolvedProfileID
				} else {
					nextSegs[i].ClusterID = "manual:" + seg.ID
				}
			}
		}
		updated.Segments = nextSegs
		updated.Transcript = segmentsToTimestampedTranscript(nextSegs, "", 0)
		// Sync participants list cleanly
		parts := append([]string(nil), updated.Participants...)
		if trimmed != "" && !isGenericSpeakerLabel(trimmed) && trimmed != "我" {
			found := false
			for _, pt := range parts {
				if pt == trimmed {
					found = true
					break
				}
			}
			if !found {
				parts = append(parts, trimmed)
			}
		} else if isClearing && matchOld != "" {
			stillExists := false
			for _, s := range nextSegs {
				if strings.TrimSpace(s.Speaker) == matchOld {
					stillExists = true
					break
				}
			}
			if !stillExists {
				filteredParts := parts[:0]
				for _, pt := range parts {
					if pt != matchOld {
						filteredParts = append(filteredParts, pt)
					}
				}
				parts = filteredParts
			}
		}
		updated.Participants = parts
		p.persistMeetingRecordAsync(updated)
	}

	p.mu.RLock()
	sessID := p.diarizationSessionID
	p.mu.RUnlock()

	if saveToVoiceprint && trimmed != "" && sessID != "" && p.client != nil {
		enrollCluster := ""
		if applyToAll && matchCluster != "" && matchCluster != "track:mic" {
			enrollCluster = matchCluster
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			saved, err := p.client.EnrollSpeakerProfileFromSession(ctx, api.SpeakerEnrollSessionRequest{
				Name:      trimmed,
				SessionID: sessID,
				ClusterID: enrollCluster,
				SegmentID: target.ID,
			})
			if err != nil {
				p.pushToast("声纹入库失败（已仅更新当前名称）："+err.Error(), state.ToastWarning)
				applyMutation("")
				return
			}
			p.mu.Lock()
			p.upsertSpeakerProfileLocked(saved)
			p.mu.Unlock()
			p.pushToast("已记住「"+saved.Name+"」的声纹，本次及后续开会将自动识别", state.ToastSuccess)
			p.refreshSettingsAndPluginsAsync()
			applyMutation(saved.ID)
		}()
		return
	}

	applyMutation("")
}

func (p *Page) batchReplaceSpeakerInMeeting(rec *api.MeetingRecord, bucket speakerBucket, nextName string, saveToVoiceprint bool, enrollSegmentID string) {
	trimmed := strings.TrimSpace(nextName)
	isClearing := trimmed == ""

	var (
		hasBase    bool
		baseRecord api.MeetingRecord
	)
	if rec != nil {
		baseRecord = p.mergedRecordForSave(*rec)
		hasBase = true
	}

	applyBatch := func(enrolledProfileID string) {
		p.mu.Lock()
		resolvedProfileID := enrolledProfileID
		if !isClearing && resolvedProfileID == "" {
			resolvedProfileID = p.lookupProfileIDByNameLocked(trimmed)
		}
		anonLabel, anonCluster := "", ""
		if isClearing {
			var allSegs []api.MeetingTranscriptSegment
			if hasBase {
				allSegs = append(allSegs, baseRecord.Segments...)
			}
			if len(p.recording.Segments) > 0 {
				allSegs = mergeTranscriptSegments(allSegs, nativeRecordingToSegments(p.recording.Segments))
			}
			anonLabel, anonCluster = nextAnonymousSpeaker(allSegs)
		}
		matchOld := ""
		if !bucket.IsEmpty {
			matchOld = bucket.Label
		}
		if p.segmentSpeakerOverrides == nil {
			p.segmentSpeakerOverrides = make(map[string]speakerOverride)
		}
		if p.clusterSpeakerOverrides == nil {
			p.clusterSpeakerOverrides = make(map[string]speakerOverride)
		}
		if bucket.ClusterID != "" {
			p.clusterSpeakerOverrides[bucket.ClusterID] = speakerOverride{
				Speaker:   trimmed,
				ProfileID: resolvedProfileID,
				ClusterID: anonCluster,
				Cleared:   isClearing,
			}
			if isClearing {
				p.clusterSpeakerOverrides[bucket.ClusterID] = speakerOverride{
					Speaker:   anonLabel,
					ClusterID: anonCluster,
					Cleared:   true,
				}
			}
		}
		for i := range p.recording.Segments {
			curSpk := strings.TrimSpace(p.recording.Segments[i].Speaker)
			hit := (bucket.ProfileID != "" && p.recording.Segments[i].ProfileID == bucket.ProfileID) ||
				(matchOld != "" && curSpk == matchOld) ||
				(bucket.IsEmpty && curSpk == "") ||
				(bucket.ClusterID != "" && p.recording.Segments[i].ClusterID == bucket.ClusterID)
			if !hit {
				continue
			}
			if isClearing {
				p.recording.Segments[i].Speaker = anonLabel
				p.recording.Segments[i].ClusterID = anonCluster
				p.recording.Segments[i].ProfileID = ""
			} else {
				p.recording.Segments[i].Speaker = trimmed
				p.recording.Segments[i].ProfileID = resolvedProfileID
			}
			if p.recording.Segments[i].ID != "" {
				p.segmentSpeakerOverrides[p.recording.Segments[i].ID] = speakerOverride{
					Speaker:   p.recording.Segments[i].Speaker,
					ProfileID: p.recording.Segments[i].ProfileID,
					ClusterID: p.recording.Segments[i].ClusterID,
					Cleared:   isClearing,
				}
			}
		}
		p.mu.Unlock()

		if !hasBase {
			p.invalidate()
			return
		}

		updated := cloneMeetingRecord(baseRecord)
		nextSegs := append([]api.MeetingTranscriptSegment(nil), updated.Segments...)
		for i := range nextSegs {
			curSpk := strings.TrimSpace(nextSegs[i].Speaker)
			hit := (bucket.ProfileID != "" && nextSegs[i].ProfileID == bucket.ProfileID) ||
				(matchOld != "" && curSpk == matchOld) ||
				(bucket.IsEmpty && curSpk == "" && nextSegs[i].Kind != "note") ||
				(bucket.ClusterID != "" && nextSegs[i].ClusterID == bucket.ClusterID)
			if !hit {
				continue
			}
			if isClearing {
				nextSegs[i].Speaker = anonLabel
				nextSegs[i].ClusterID = anonCluster
				nextSegs[i].ProfileID = ""
			} else {
				nextSegs[i].Speaker = trimmed
				if resolvedProfileID != "" {
					nextSegs[i].ProfileID = resolvedProfileID
				} else if trimmed != matchOld {
					nextSegs[i].ProfileID = ""
				}
			}
		}
		updated.Segments = nextSegs
		updated.Transcript = segmentsToTimestampedTranscript(nextSegs, "", 0)

		// Sync participants list
		parts := append([]string(nil), updated.Participants...)
		if matchOld != "" && matchOld != trimmed {
			stillExists := false
			for _, s := range nextSegs {
				if strings.TrimSpace(s.Speaker) == matchOld {
					stillExists = true
					break
				}
			}
			if !stillExists {
				filteredParts := parts[:0]
				for _, pt := range parts {
					if pt != matchOld {
						filteredParts = append(filteredParts, pt)
					}
				}
				parts = filteredParts
			}
		}
		if trimmed != "" && !isGenericSpeakerLabel(trimmed) && trimmed != "我" {
			exists := false
			for _, pt := range parts {
				if pt == trimmed {
					exists = true
					break
				}
			}
			if !exists {
				parts = append(parts, trimmed)
			}
		}
		updated.Participants = parts
		p.persistMeetingRecordAsync(updated)
	}

	p.mu.RLock()
	sessID := p.diarizationSessionID
	p.mu.RUnlock()

	if saveToVoiceprint && trimmed != "" && sessID != "" && p.client != nil {
		enrollCluster := ""
		if bucket.ClusterID != "" && bucket.ClusterID != "track:mic" {
			enrollCluster = bucket.ClusterID
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			saved, err := p.client.EnrollSpeakerProfileFromSession(ctx, api.SpeakerEnrollSessionRequest{
				Name:      trimmed,
				SessionID: sessID,
				ClusterID: enrollCluster,
				SegmentID: enrollSegmentID,
			})
			if err != nil {
				p.pushToast("声纹入库失败（已仅批量更新名称）："+err.Error(), state.ToastWarning)
				applyBatch("")
				return
			}
			p.mu.Lock()
			p.upsertSpeakerProfileLocked(saved)
			p.mu.Unlock()
			p.pushToast("已记住「"+saved.Name+"」的声纹并完成批量更名", state.ToastSuccess)
			p.refreshSettingsAndPluginsAsync()
			applyBatch(saved.ID)
		}()
		return
	}

	applyBatch("")
}
