package meetings

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	for _, part := range parseParticipantsCSV(p.editParticipantsSig.Peek()) {
		add(part)
	}
	add(snap.Settings.OwnerName)
	return out
}

func (p *Page) renderTranscriptTab(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	c := ui.Current()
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

	liveText := ""
	liveStartSec := 0
	if showLive {
		liveText = snap.Recording.LiveText
		liveStartSec = snap.Recording.LiveStartSec
	}

	filterForQuery := func(rawQuery string) (filtered []api.MeetingTranscriptSegment, plainText string, charCount int) {
		q := strings.ToLower(strings.TrimSpace(rawQuery))
		filtered = make([]api.MeetingTranscriptSegment, 0, len(segs))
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
		plainText = segmentsToPlainTranscript(filtered, liveText)
		if plainText == "" {
			plainText = rawFallback
		}
		return filtered, plainText, countVisibleChars(plainText)
	}

	// 1. Toolbar Card: search + segment/char counts + format switch + copy + re-transcribe + speaker filter/batch bar
	ui.Column().Key("meetings-transcript-toolbar").
		Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(10), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				// Stably mounted search box so typing never loses focus
				ui.Row().Key("transcript-search-box").
					Style(style.Grow(1), style.MinWidth(200), style.Height(32), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Radius(7), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border)).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(13), style.TextColor(pal.Subtle), style.NoShrink(true))
						}
						ui.TextInput(p.transcriptSearchSig).
							Placeholder("搜索转写内容或发言人…").
							Key("transcript-search-input").
							Style(style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Grow(1), style.MinWidth(0))
						ui.Show(func() bool { return p.transcriptSearchSig.Get() != "" }, func() {
							clr := smallGhostButton(pal, "transcript-search-clear", "x", "清空").Style(style.Height(22), style.Padding(0, 6))
							clr.OnClick(func() {
								p.transcriptSearchSig.Set("")
							})
						})
					})

				ui.Dynamic(func() {
					filtered, _, charCount := filterForQuery(p.transcriptSearchSig.Get())
					badgePill(pal, fmt.Sprintf("共 %d 段 · %d 字", len(filtered), charCount), pal.WellBg, pal.Muted)
				})

				// View mode switch: 带时间戳 / 连续纯文本 (1:1 MeetingsPage.tsx:2135)
				tsModeBtn := segmentedChip(pal, "transcript-mode-ts", "带时间戳", p.transcriptViewMode != "plain")
				tsModeBtn.OnClick(func() {
					p.transcriptViewMode = "timestamped"
					p.bump()
				})
				plainModeBtn := segmentedChip(pal, "transcript-mode-plain", "连续纯文本", p.transcriptViewMode == "plain")
				plainModeBtn.OnClick(func() {
					p.transcriptViewMode = "plain"
					p.bump()
				})

				if showLive {
					followChip := segmentedChip(pal, "transcript-follow-toggle", "跟随最新", p.followScroll)
					followChip.OnClick(func() {
						p.followScroll = !p.followScroll
						p.bump()
					})
				}

				copyBtn := smallGhostButton(pal, "transcript-copy-btn", "copy", "复制转写")
				copyBtn.OnClick(func() {
					filtered, plainText, _ := filterForQuery(p.transcriptSearchSig.Peek())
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
				})

				if selected != nil {
					selCopy := *selected
					audioAtts := audioAttachmentsOf(selCopy)
					if len(audioAtts) > 0 {
						idx := p.selectedAudioIdx
						if idx < 0 || idx >= len(audioAtts) {
							idx = 0
						}
						targetAtt := audioAtts[idx]
						reLabel := "重新转写"
						if snap.TranscribingFile {
							reLabel = "转写中…"
						}
						reBtn := smallGhostButton(pal, "transcript-retranscribe-btn", "refresh", reLabel).
							Disabled(snap.TranscribingFile)
						reBtn.OnClick(func() {
							if !snap.TranscribingFile {
								p.retranscribeAttachmentAsync(selCopy, targetAtt)
							}
						})
					} else {
						impBtn := smallGhostButton(pal, "transcript-import-audio-btn", "upload", "导入音频").
							Disabled(snap.TranscribingFile)
						impBtn.OnClick(func() {
							if !snap.TranscribingFile {
								p.importAudioFileAsync(&selCopy)
							}
						})
					}
				}
			})

			// Speaker Filter & Batch Rename/Anonymize Bar (1:1 MeetingsPage.tsx:1093-1207)
			if len(buckets) > 0 {
				ui.Column().Key("transcript-speaker-bar").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Row().Key("transcript-speaker-filters").Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true), style.Align(style.Center)).Children(func() {
						ui.Text("发言人：").Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
						allChip := segmentedChip(pal, "spk-filter-all", fmt.Sprintf("全部 · %d", len(segs)), p.transcriptSpeakerFilt == "")
						allChip.OnClick(func() {
							p.transcriptSpeakerFilt = ""
							p.speakerBatchRenameSig.Set("")
							p.bump()
						})
						for i, b := range visibleBuckets {
							b := b
							isActive := p.transcriptSpeakerFilt == b.Key
							lbl := fmt.Sprintf("%s · %d", b.Label, b.Count)
							if b.HasVP {
								lbl = "● " + lbl
							}
							chip := segmentedChip(pal, fmt.Sprintf("spk-filter-%d", i), lbl, isActive).
								Tooltip("点击仅看该发言人内容，或批量改名/转为匿名说话人")
							chip.OnClick(func() {
								if isActive {
									p.transcriptSpeakerFilt = ""
									p.speakerBatchRenameSig.Set("")
								} else {
									p.transcriptSpeakerFilt = b.Key
									if b.IsEmpty {
										p.speakerBatchRenameSig.Set("")
									} else {
										p.speakerBatchRenameSig.Set(b.Label)
									}
								}
								p.bump()
							})
						}
						if hiddenSingletons > 0 || p.showAllSingletons {
							toggleLbl := fmt.Sprintf("+%d 个单句匿名", hiddenSingletons)
							if p.showAllSingletons {
								toggleLbl = "收起零散片段"
							}
							singBtn := segmentedChip(pal, "spk-toggle-singletons", toggleLbl, p.showAllSingletons)
							singBtn.OnClick(func() {
								p.showAllSingletons = !p.showAllSingletons
								p.bump()
							})
						}
					})

					// Inline Batch Rename & Anonymize Bar when a speaker filter is active
					if activeBucket != nil && (selected != nil || showLive) {
						bucketCopy := *activeBucket
						vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
						firstSegID, hasNonMic := p.bucketHasNonMicSegment(segs, bucketCopy)
						canBatchVp := snap.DiarizationSessionID != "" && vpReady && hasNonMic
						submitBatch := func() {
							nextName := strings.TrimSpace(p.speakerBatchRenameSig.Peek())
							if nextName == "" || nextName == bucketCopy.Label {
								return
							}
							saveVp := canBatchVp && p.speakerBatchSaveVpSig.Peek()
							p.batchReplaceSpeakerInMeeting(selected, bucketCopy, nextName, saveVp, firstSegID)
							p.transcriptSpeakerFilt = nextName
							p.speakerBatchSaveVpSig.Set(false)
							p.bump()
						}
						ui.Row().Key("transcript-speaker-batch-bar").
							Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
							Children(func() {
								ui.Textf("批量纠错「%s」:", bucketCopy.Label).
									Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoWrap(true))
								ui.TextInput(p.speakerBatchRenameSig).
									Placeholder("输入新发言人名称…").
									OnSubmit(submitBatch).
									Key("transcript-batch-rename-input").
									Style(style.FontSize(12), style.Height(28), style.Grow(1), style.MinWidth(140))

								if canBatchVp {
									ui.Checkbox(p.speakerBatchSaveVpSig, "记住声纹").Key("transcript-batch-savevp")
								}

								renBtn := primaryAccentButtonReactive(
									pal,
									"transcript-batch-rename-btn",
									"check",
									fmt.Sprintf("改名 (%d)", bucketCopy.Count),
									func() bool {
										v := strings.TrimSpace(p.speakerBatchRenameSig.Get())
										return v == "" || v == bucketCopy.Label
									},
								).Style(style.Height(28))
								renBtn.OnClick(submitBatch)

								if !bucketCopy.IsEmpty && !bucketCopy.IsGeneric {
									anonLabel := fmt.Sprintf("转为匿名说话人 (%d)", bucketCopy.Count)
									if bucketCopy.HasVP {
										anonLabel = fmt.Sprintf("改匿名并本场屏蔽 (%d)", bucketCopy.Count)
									}
									anonBtn := smallGhostButton(pal, "transcript-batch-anon-btn", "x", anonLabel).Style(style.Height(28))
									anonBtn.OnClick(func() {
										p.batchReplaceSpeakerInMeeting(selected, bucketCopy, "", false, "")
										p.transcriptSpeakerFilt = ""
										p.speakerBatchRenameSig.Set("")
										p.speakerBatchSaveVpSig.Set(false)
										p.bump()
									})
								}
							})
					}
				})
			}
		})

	// 2. Live Noosphere Redline Co-Pilot Whispers (if any)
	if len(snap.Whispers) > 0 {
		p.renderWhispersCard(pal, snap.Whispers, selected)
	}

	// 3. Transcript Segments Timeline OR Plain Text View Card
	suggestions := p.speakerSuggestionsFor(snap, selected, segs)
	ui.Column().Key("meetings-transcript-list").
		Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Dynamic(func() {
				q := strings.ToLower(strings.TrimSpace(p.transcriptSearchSig.Get()))
				filtered, plainText, _ := filterForQuery(q)

				if len(filtered) == 0 && (!showLive || strings.TrimSpace(snap.Recording.LiveText) == "") {
					if rawFallback != "" && (q == "" || strings.Contains(strings.ToLower(rawFallback), q)) {
						ui.Text(rawFallback).Style(style.FontSize(13), style.LineHeight(1.65), style.TextColor(pal.Ink)).Selectable()
					} else {
						emptyMsg := "暂无转写片段。开始录音、导入音频或选择包含转写记录的会议后，点击任意片段即可定位音频播放进度。"
						if q != "" || p.transcriptSpeakerFilt != "" {
							emptyMsg = "未找到匹配的转写片段。"
						}
						ui.Column().Style(style.Width(style.Fill), style.Padding(20, 12), style.Align(style.Center)).Children(func() {
							ui.Text(emptyMsg).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
						})
					}
				} else if p.transcriptViewMode == "plain" {
					// Continuous plain text selectable pane (1:1 MeetingsPage.tsx:2166)
					ui.Column().Key("transcript-plain-view").
						Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Selectable().
						Children(func() {
							ui.Text(plainText).Style(style.FontSize(13), style.LineHeight(1.75), style.TextColor(pal.Ink))
						})
				} else {
					for idx, seg := range filtered {
						seg := seg
						p.renderTranscriptSegmentRow(pal, snap, selected, suggestions, idx, seg)
					}
				}
			})

			// Live partial utterance row while recording
			if showLive && strings.TrimSpace(snap.Recording.LiveText) != "" {
				ui.Row().Key("transcript-live-row").
					Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(10), style.Align(style.Start), style.Radius(8), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange)).
					Children(func() {
						ui.Text(formatClock(snap.Recording.LiveStartSec)).
							Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Orange), style.NoWrap(true))
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							badgePill(pal, "实时识别中…", pal.Orange, style.Hex("#FFFFFF"))
							ui.Text(snap.Recording.LiveText).Style(style.FontSize(13), style.LineHeight(1.55), style.TextColor(pal.Ink))
						})
					})
			}

			// Quick inline note composer when a meeting is selected
			if selected != nil {
				ui.Divider().Style(style.Background(pal.Border))
				p.renderQuickNoteComposer(pal, snap, *selected, "transcript")
			}
		})
}

func (p *Page) renderQuickNoteComposer(pal theme.Palette, snap pageSnapshot, selected api.MeetingRecord, keyPrefix string) {
	submitNote := func() {
		noteText := strings.TrimSpace(p.quickNoteDraftSig.Peek())
		if noteText == "" {
			return
		}
		p.quickNoteDraftSig.Set("")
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

	ui.Row().Key(keyPrefix+"-quick-note-row").
		Style(style.Width(style.Fill), style.Height(34), style.Padding(0, 6, 0, 10), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.TextInput(p.quickNoteDraftSig).
				Placeholder("记一句会议笔记，按 Enter 插入时间轴…").
				OnSubmit(submitNote).
				Key(keyPrefix+"-quick-note-input").
				Style(style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Grow(1), style.MinWidth(0))

			isEmpty := func() bool { return strings.TrimSpace(p.quickNoteDraftSig.Get()) == "" }
			addNoteBtn := ui.Row().Key(keyPrefix+"-add-note-btn").
				Style(
					style.Height(24), style.Padding(0, 8), style.Align(style.Center), style.Radius(5),
					style.Background(func() style.Color {
						if isEmpty() {
							return style.Transparent
						}
						return pal.Orange
					}),
					style.Cursor(func() style.CursorShape {
						if isEmpty() {
							return style.CursorDefault
						}
						return style.CursorPointer
					}),
					style.NoShrink(true),
				).
				Disabled(isEmpty).
				Label("添加笔记")
			addNoteBtn.Children(func() {
				ui.Text("添加").Style(
					style.FontSize(11), style.FontWeight(style.Bold),
					style.TextColor(func() style.Color {
						if isEmpty() {
							return pal.Subtle
						}
						return style.Hex("#FFFFFF")
					}),
					style.NoWrap(true),
				)
			})
			addNoteBtn.OnClick(submitNote)
		})
}

func (p *Page) renderTranscriptSegmentRow(
	pal theme.Palette,
	snap pageSnapshot,
	selected *api.MeetingRecord,
	suggestions []string,
	idx int,
	seg api.MeetingTranscriptSegment,
) {
	c := ui.Current()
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
	rowAttrs := []style.Attr{
		style.Width(style.Fill), style.Padding(9, 12), style.Gap(10), style.Align(style.Start),
		style.Radius(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
	}
	if !highlighted && !isEditingSpeaker && !isEditingText {
		rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
	}
	row := ui.Row().Key("transcript-seg-" + key).Style(rowAttrs...)
	row.Children(func() {
		// Clickable timestamp pill -> seeks audio & highlights segment (preserves "定位到 00:45" label!)
		tsHit := ui.Row().Key("transcript-ts-"+key).
			Style(style.Height(24), style.Padding(0, 7), style.Gap(4), style.Align(style.Center), style.Radius(5), style.Background(pal.LCDBg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
			Label("定位到 " + ts).
			Tooltip("点击定位音频进度至 " + ts)
		tsHit.Children(func() {
			ui.Text(ts).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.LCDInk), style.NoWrap(true))
			if seg.Bookmarked {
				ui.Text("★").Style(style.FontSize(10), style.TextColor(pal.Orange), style.NoWrap(true))
			}
		})
		hasAudio := selected != nil && len(audioAttachmentsOf(*selected)) > 0
		tsHit.OnClick(func() {
			p.highlightedSegmentID = seg.ID
			if hasAudio {
				p.player.seekSeconds(seg.Seconds)
				p.waveLocalRev().Notify()
				p.pushToast("已定位音频至 "+ts, state.ToastInfo)
			}
			p.bump()
		})

		// Segment body: speaker badge / inline speaker editor + text / inline text editor
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			// Header row: speaker badge or inline speaker editor
			if isEditingSpeaker && (selected != nil || isRecordingState(snap.Recording.State)) {
				p.renderInlineSpeakerEditor(pal, snap, selected, seg, suggestions, vpReady, key)
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if seg.Kind == "note" {
						badgePill(pal, "笔记", pal.VioletSoft, pal.Violet)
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
						spkHover := ui.NewSignal(false).OwnedWrite()
						spkBtn := ui.Row().Key("seg-spk-btn-"+key).
							Style(
								style.Height(22), style.Padding(0, 7), style.Gap(4), style.Align(style.Center),
								style.Radius(5), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
								style.Hover(style.BorderColor(pal.Orange)),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
							).
							Label("修改发言人 " + displaySpk).
							Tooltip(spkTip).
							OnHover(func(in bool) { spkHover.Set(in) })
						spkBtn.Children(func() {
							if seg.ProfileID != "" {
								theme.StatusDot(pal.Emerald, 6)
							}
							ui.Text(displaySpk).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(spkCol), style.NoWrap(true))
							ui.Show(spkHover.Get, func() {
								if svg := theme.Icon("edit"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(10), style.TextColor(pal.Orange))
								}
							})
						})
						canEditSpk := selected != nil || isRecordingState(snap.Recording.State)
						spkBtn.OnClick(func() {
							if canEditSpk {
								p.startEditingSpeaker(seg)
								p.bump()
							}
						})
					}
					if seg.Bookmarked {
						badgePill(pal, "重点标记", pal.AmberSoft, pal.Amber)
					}
					if seg.Track == "mic" {
						badgePill(pal, "本机麦", pal.WellBg, pal.Subtle)
					}
					ui.Spacer()

					// Segment quick actions: Edit text, Toggle Bookmark, Copy
					if selected != nil && !isEditingText {
						selCopy := *selected
						editTxtBtn := ui.Box().Key("seg-edit-txt-"+key).
							Style(
								style.Width(24), style.Height(22), style.Radius(5),
								style.Align(style.Center), style.Justify(style.Center),
								style.Hover(style.Background(pal.WellBg)),
								style.Cursor(style.CursorPointer),
							).
							Label("编辑片段 " + ts).
							Tooltip("修正转写错字")
						editTxtBtn.Children(func() {
							if svg := theme.Icon("edit"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							}
						})
						editTxtBtn.OnClick(func() {
							p.editingSegID = seg.ID
							p.editingSegTextSig.Set(seg.Text)
							p.editingSpeakerSegID = ""
							p.bump()
						})

						bmLabel := "标记片段重点 " + ts
						if seg.Bookmarked {
							bmLabel = "取消片段重点 " + ts
						}
						bmBtn := ui.Box().Key("seg-bm-btn-"+key).
							Style(
								style.Width(24), style.Height(22), style.Radius(5),
								style.Align(style.Center), style.Justify(style.Center),
								style.Hover(style.Background(pal.AmberSoft)),
								style.Cursor(style.CursorPointer),
							).
							Label(bmLabel).
							Tooltip(bmLabel)
						bmBtn.Children(func() {
							icCol := pal.Muted
							if seg.Bookmarked {
								icCol = pal.Amber
							}
							if svg := theme.Icon("pin"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(icCol))
							}
						})
						bmBtn.OnClick(func() {
							p.toggleSegmentBookmark(selCopy, seg.ID)
						})

						cpBtn := ui.Box().Key("seg-copy-btn-"+key).
							Style(
								style.Width(24), style.Height(22), style.Radius(5),
								style.Align(style.Center), style.Justify(style.Center),
								style.Hover(style.Background(pal.WellBg)),
								style.Cursor(style.CursorPointer),
							).
							Label("复制片段 " + ts).
							Tooltip("复制该段文字")
						cpBtn.Children(func() {
							if svg := theme.Icon("copy"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							}
						})
						cpBtn.OnClick(func() {
							c.WriteClipboard(seg.Text)
							p.pushToast("已复制该片段转写", state.ToastSuccess)
						})
					}
				})
			}

			// Text body or inline text correction editor
			if isEditingText && selected != nil {
				selCopy := *selected
				ui.Column().Key("seg-edit-box-"+key).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					ui.TextArea(p.editingSegTextSig).
						Lines(2, 5).
						Key("seg-edit-input-"+key).
						Style(style.FontSize(12.5), style.Width(style.Fill))
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Justify(style.End)).Children(func() {
						cancelBtn := smallGhostButton(pal, "seg-edit-cancel-"+key, "", "取消").Style(style.Height(26))
						cancelBtn.OnClick(func() {
							p.editingSegID = ""
							p.bump()
						})
						saveBtn := primaryAccentButtonReactive(pal, "seg-edit-save-"+key, "check", "保存转写", func() bool {
							return strings.TrimSpace(p.editingSegTextSig.Get()) == ""
						}).Style(style.Height(26))
						saveBtn.OnClick(func() {
							nextTxt := strings.TrimSpace(p.editingSegTextSig.Peek())
							if nextTxt == "" {
								return
							}
							p.editingSegID = ""
							p.bump()
							p.updateSegmentText(selCopy, seg.ID, nextTxt)
						})
					})
				})
			} else {
				ui.Text(seg.Text).Style(style.FontSize(13), style.LineHeight(1.55), style.TextColor(pal.Ink))
			}
		})
	})
}

func (p *Page) startEditingSpeaker(seg api.MeetingTranscriptSegment) {
	p.initFormSignals()
	spk := strings.TrimSpace(seg.Speaker)
	p.editingSpeakerSegID = seg.ID
	p.editingSpeakerOrig = spk
	p.editingSpeakerTextSig.Set(spk)
	p.editingSpeakerBatchSig.Set(seg.ClusterID != "" || spk != "")
	p.editingSpeakerSaveVpSig.Set(false)
	p.editingSegID = ""
}

func (p *Page) renderInlineSpeakerEditor(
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

	ui.Shortcut(0, ui.KeyEscape, func() {
		p.editingSpeakerSegID = ""
		p.bump()
	})

	commit := func(name string) {
		batch := p.editingSpeakerBatchSig.Peek()
		saveVp := canSessionEnroll && p.editingSpeakerSaveVpSig.Peek()
		p.editingSpeakerSegID = ""
		p.bump()
		p.renameSpeakerInMeetingAsync(selected, seg, name, batch, saveVp)
	}

	ui.Column().Key("seg-spk-editor-"+key).
		Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(7), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Orange)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.TextInput(p.editingSpeakerTextSig).
					Placeholder("输入或选择发言人姓名…").
					OnSubmit(func() {
						commit(strings.TrimSpace(p.editingSpeakerTextSig.Peek()))
					}).
					Key("seg-spk-input-"+key).
					Style(style.FontSize(12), style.Height(28), style.Grow(1), style.MinWidth(120))
				okBtn := primaryAccentButton(pal, "seg-spk-ok-"+key, "check", "确定发言人", false).Style(style.Height(28))
				okBtn.OnClick(func() {
					commit(strings.TrimSpace(p.editingSpeakerTextSig.Peek()))
				})
				if p.editingSpeakerOrig != "" && !isGenericSpeakerLabel(p.editingSpeakerOrig) {
					anonBtn := smallGhostButton(pal, "seg-spk-anon-"+key, "", "改匿名").Style(style.Height(28))
					anonBtn.OnClick(func() {
						batch := p.editingSpeakerBatchSig.Peek()
						p.editingSpeakerSegID = ""
						p.bump()
						p.renameSpeakerInMeetingAsync(selected, seg, "", batch, false)
					})
				}
				cancelBtn := smallGhostButton(pal, "seg-spk-cancel-"+key, "", "取消").Style(style.Height(28))
				cancelBtn.OnClick(func() {
					p.editingSpeakerSegID = ""
					p.bump()
				})
			})

			// Options: batch replace + save to voiceprint (or clear discoverable action when voiceprint session isn't active)
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
				if seg.ClusterID != "" || strings.TrimSpace(seg.Speaker) != "" {
					ui.Checkbox(p.editingSpeakerBatchSig, "同步替换同发言人").Key("seg-spk-batch-" + key)
				}
				switch {
				case canSessionEnroll:
					ui.Checkbox(p.editingSpeakerSaveVpSig, "记住声纹").
						Key("seg-spk-savevp-" + key).
						Tooltip("将此发言人的声纹特征存入本地声纹库，本次及后续开会自动认出")
				case !vpReady && p.client != nil:
					vpState := strings.ToLower(strings.TrimSpace(snap.VoiceprintPlugin.State))
					if vpState == "installing" || vpState == "starting" {
						badgePill(pal, "声纹引擎加载中…", pal.AmberSoft, pal.Amber)
					} else {
						enBtn := smallGhostButton(pal, "seg-spk-enable-vp-"+key, "mic", "启用声纹以记住发言人").
							Style(style.Height(22), style.Padding(0, 7)).
							Tooltip("开启本地声纹分离插件后，即可在转写中一键「记住声纹」")
						enBtn.OnClick(func() {
							p.togglePluginAsync("voiceprint", true)
						})
					}
				case vpReady && seg.Track == "mic":
					badgePill(pal, "本机麦 · 自动归属「我」", pal.WellBg, pal.Muted)
				case vpReady && snap.DiarizationSessionID == "":
					// Historical meeting without active ephemeral diarization session: offer direct audio enrollment or re-diarize
					if p.client != nil {
						upBtn := smallGhostButton(pal, "seg-spk-upload-vp-"+key, "upload", "上传样本记声纹").
							Style(style.Height(22), style.Padding(0, 7)).
							Tooltip("历史会议实时声纹缓存已过期，可上传 3~15 秒人声样本直接录入声纹库")
						upBtn.OnClick(func() {
							sampleName := strings.TrimSpace(p.editingSpeakerTextSig.Peek())
							if sampleName == "" || isGenericSpeakerLabel(sampleName) {
								sampleName = strings.TrimSpace(seg.Speaker)
							}
							if sampleName != "" && !isGenericSpeakerLabel(sampleName) {
								p.enrollSpeakerAudioAsync(sampleName)
							} else {
								p.editingSpeakerSegID = ""
								p.SetTab(TabSettings)
							}
						})
						if selected != nil {
							selCopy := *selected
							if audioAtts := audioAttachmentsOf(selCopy); len(audioAtts) > 0 && !snap.TranscribingFile {
								reBtn := smallGhostButton(pal, "seg-spk-rediarize-"+key, "refresh", "重转写提声纹").
									Style(style.Height(22), style.Padding(0, 7)).
									Tooltip("重新转写会议音频以提取说话人声纹特征并支持一键「记住声纹」")
								reBtn.OnClick(func() {
									idx := p.selectedAudioIdx
									if idx < 0 || idx >= len(audioAtts) {
										idx = 0
									}
									p.retranscribeAttachmentAsync(selCopy, audioAtts[idx])
								})
							}
						}
					}
				}
			})

			// Candidate suggestions chips (from meeting speakers, voiceprint profiles, participants)
			if len(suggestions) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Wrap(true), style.Align(style.Center)).Children(func() {
					ui.Text("候选：").Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
					for i, cand := range suggestions {
						cand := cand
						if i >= 10 {
							break
						}
						lbl := cand
						if _, hasVp := vpNames[cand]; hasVp {
							lbl = "● " + cand
						}
						chip := segmentedChipReactive(pal, fmt.Sprintf("seg-spk-cand-%s-%d", key, i), lbl, func() bool {
							return strings.TrimSpace(p.editingSpeakerTextSig.Get()) == cand
						}).Style(style.Height(22))
						chip.OnClick(func() {
							commit(cand)
						})
					}
				})
			}
		})
}

// renderWhispersCard renders V4 Engine 1 Live Noosphere Redline Co-Pilot whispers (1:1 MeetingsPage.tsx:1524-1611).
func (p *Page) renderWhispersCard(pal theme.Palette, whispers []api.NoosphereMeetingWhisper, selected *api.MeetingRecord) {
	if len(whispers) == 0 {
		return
	}
	ui.Column().Key("meetings-noosphere-whispers").
		Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Radius(10), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				if svg := theme.Icon("sparkle"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(13), style.TextColor(pal.Orange), style.NoShrink(true))
				}
				ui.Textf("识海实时提示 (%d)", len(whispers)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Orange), style.Grow(1))
				clrBtn := smallGhostButton(pal, "whispers-clear-all", "x", "清空提示").Style(style.Height(22), style.Padding(0, 7))
				clrBtn.OnClick(func() {
					p.mu.Lock()
					p.whispers = nil
					p.mu.Unlock()
					p.bump()
				})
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
				ui.Column().Key("whisper-card-"+w.ID).
					Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(4), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(borderCol)).
					Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(w.Headline).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(headCol), style.Grow(1), style.MinWidth(0))
							disBtn := ui.Box().Key("whisper-dismiss-"+w.ID).
								Style(
									style.Width(20), style.Height(20), style.Radius(4),
									style.Align(style.Center), style.Justify(style.Center),
									style.Hover(style.Background(pal.CardHover)),
									style.Cursor(style.CursorPointer),
								).
								Label("忽略提示 " + w.Headline)
							disBtn.Children(func() {
								if svg := theme.Icon("x"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Muted))
								}
							})
							disBtn.OnClick(func() {
								p.dismissWhisper(w.ID)
							})
						})
						if strings.TrimSpace(w.Detail) != "" {
							ui.Text(w.Detail).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
						}
						if w.Kind == "commitment_detected" && strings.TrimSpace(w.DetectedCommitment) != "" {
							ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								recBtn := primaryAccentButton(pal, "whisper-record-commit-"+w.ID, "check", "记录为承诺", false).Style(style.Height(24), style.Padding(0, 10))
								recBtn.OnClick(func() {
									p.recordWhisperCommitmentAsync(w, selected)
								})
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
		sameGroup := applyToAll && ((target.ProfileID != "" && seg.ProfileID == target.ProfileID) ||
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
			sameGroup := applyToAll && ((target.ProfileID != "" && seg.ProfileID == target.ProfileID) ||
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
