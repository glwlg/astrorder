package meetings

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderTranscriptTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	// Combine persisted segments with live recording segments when relevant.
	var segs []api.MeetingTranscriptSegment
	rawFallback := ""
	if selected != nil {
		segs = append(segs, selected.Segments...)
		rawFallback = strings.TrimSpace(selected.Transcript)
	}
	showLive := isRecordingState(snap.Recording.State) &&
		(selected == nil || snap.Recording.MeetingID == "" || snap.Recording.MeetingID == selected.ID)
	if showLive && len(snap.Recording.Segments) > 0 {
		existing := make(map[string]struct{}, len(segs))
		for _, s := range segs {
			existing[s.ID] = struct{}{}
		}
		for _, ls := range snap.Recording.Segments {
			if _, ok := existing[ls.ID]; ok {
				continue
			}
			sec := int(ls.StartSec)
			segs = append(segs, api.MeetingTranscriptSegment{
				ID:         ls.ID,
				Timestamp:  formatClock(sec),
				Seconds:    sec,
				Speaker:    ls.Speaker,
				ClusterID:  ls.ClusterID,
				ProfileID:  ls.ProfileID,
				Track:      ls.Track,
				Text:       ls.Text,
				Kind:       "speech",
				Bookmarked: ls.Bookmarked,
			})
		}
	}

	// Collect unique speakers for quick filtering
	var speakers []string
	seenSpeaker := make(map[string]struct{})
	for _, s := range segs {
		if sp := strings.TrimSpace(s.Speaker); sp != "" {
			if _, ok := seenSpeaker[sp]; !ok {
				seenSpeaker[sp] = struct{}{}
				speakers = append(speakers, sp)
			}
		}
	}

	// Filter segments by search & speaker
	q := strings.ToLower(strings.TrimSpace(p.transcriptSearch))
	filtered := make([]api.MeetingTranscriptSegment, 0, len(segs))
	for _, s := range segs {
		if p.transcriptSpeakerFilt != "" && strings.TrimSpace(s.Speaker) != p.transcriptSpeakerFilt {
			continue
		}
		if q != "" {
			hay := strings.ToLower(s.Text + " " + s.Speaker + " " + s.Timestamp)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, s)
	}

	// Toolbar card: search input + speaker filter chips + copy transcript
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

				badgePill(c, pal, fmt.Sprintf("共 %d 段", len(filtered)), pal.WellBg, pal.Muted)

				copyBtn := smallGhostButton(c, pal, "transcript-copy-btn", "copy", "复制转写")
				if copyBtn.Clicked() {
					txt := segmentsToTimestampedTranscript(filtered, snap.Recording.LiveText, snap.Recording.LiveStartSec)
					if txt == "" {
						txt = rawFallback
					}
					if txt != "" {
						c.WriteClipboard(txt)
						p.pushToast("已复制带时间戳的转写文本", state.ToastSuccess)
					}
				}
			})

			if len(speakers) > 0 {
				ui.Row(c.Key("transcript-speaker-filters")).FillWidth().Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "发言人：").FontSize(11).TextColor(pal.Muted).NoWrap()
					allChip := segmentedChip(c, pal, "spk-filter-all", "全部发言人", p.transcriptSpeakerFilt == "")
					if allChip.Clicked() {
						p.transcriptSpeakerFilt = ""
					}
					for i, sp := range speakers {
						sp := sp
						chip := segmentedChip(c, pal, fmt.Sprintf("spk-filter-%d", i), sp, p.transcriptSpeakerFilt == sp)
						if chip.Clicked() {
							if p.transcriptSpeakerFilt == sp {
								p.transcriptSpeakerFilt = ""
							} else {
								p.transcriptSpeakerFilt = sp
							}
						}
					}
				})
			}
		})

	// Transcript Segments Timeline Card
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
					emptyMsg := "暂无转写片段。开始录音或选择包含转写记录的会议后，点击任意片段即可定位音频播放进度。"
					if q != "" || p.transcriptSpeakerFilt != "" {
						emptyMsg = "未找到匹配的转写片段。"
					}
					ui.Column(c).FillWidth().Padding(20, 12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, emptyMsg).FontSize(12.5).TextColor(pal.Muted)
					})
				}
			} else {
				for idx, seg := range filtered {
					seg := seg
					p.renderTranscriptSegmentRow(c, pal, snap.Settings.OwnerName, idx, seg)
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
				ui.Row(c.Key("transcript-quick-note-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("transcript-quick-note-input"), &p.quickNoteDraft).
						Placeholder("补充时间戳笔记…").
						FontSize(12.5).
						Height(32).
						Grow(1).
						MinWidth(0)
					addNoteBtn := primaryAccentButton(c, pal, "transcript-add-note-btn", "plus", "添加笔记", strings.TrimSpace(p.quickNoteDraft) == "").Height(32)
					if strings.TrimSpace(p.quickNoteDraft) != "" && addNoteBtn.Clicked() {
						noteText := strings.TrimSpace(p.quickNoteDraft)
						p.quickNoteDraft = ""
						sec := int(p.player.snapshot().Position / time.Second)
						if isRecordingState(snap.Recording.State) && snap.Recording.ElapsedSeconds > sec {
							sec = snap.Recording.ElapsedSeconds
						}
						next := *selected
						next.Segments = append(append([]api.MeetingTranscriptSegment(nil), next.Segments...), api.MeetingTranscriptSegment{
							ID:        fmt.Sprintf("note-%d", time.Now().UnixNano()),
							Timestamp: formatClock(sec),
							Seconds:   sec,
							Speaker:   "笔记",
							Text:      noteText,
							Kind:      "note",
						})
						p.saveCurrentMeetingAsync(next)
					}
				})
			}
		})
}

func (p *Page) renderTranscriptSegmentRow(c *ui.Context, pal theme.Palette, ownerName string, idx int, seg api.MeetingTranscriptSegment) {
	ts := strings.TrimSpace(seg.Timestamp)
	if ts == "" {
		ts = formatClock(seg.Seconds)
	}
	highlighted := p.highlightedSegmentID != "" && p.highlightedSegmentID == seg.ID
	bg := pal.CardActive
	border := pal.Border
	if highlighted {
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
		Border(1, border).
		Cursor(ui.CursorPointer).
		Label("定位到 " + ts)
	if !highlighted && row.Hovered() {
		row.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	row.Children(func() {
		// Timestamp pill (click seeks audio)
		ui.Row(c).
			Height(22).
			Padding(0, 7).
			AlignItems(ui.Center).
			Radius(5).
			Background(pal.LCDBg).
			Shrink(0).
			Children(func() {
				ui.Text(c, ts).Font("monospace").FontSize(11).Bold().TextColor(pal.LCDInk).NoWrap()
			})

		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				if seg.Kind == "note" {
					badgePill(c, pal, "笔记", pal.VioletSoft, pal.Violet)
				} else {
					spk := strings.TrimSpace(seg.Speaker)
					if spk == "" {
						spk = "未标记发言人"
					}
					spkCol := speakerToneColor(spk, ownerName, pal)
					ui.Text(c, spk).FontSize(12).Bold().TextColor(spkCol).NoWrap()
				}
				if seg.Bookmarked {
					badgePill(c, pal, "重点标记", pal.AmberSoft, pal.Amber)
				}
				if seg.Track == "mic" {
					badgePill(c, pal, "本机麦", pal.WellBg, pal.Subtle)
				}
			})
			ui.Text(c, seg.Text).FontSize(13).LineHeight(1.55).TextColor(pal.Ink)
		})
	})

	if row.Clicked() {
		p.highlightedSegmentID = seg.ID
		p.player.seekSeconds(seg.Seconds)
		p.pushToast("已定位音频至 "+ts, state.ToastInfo)
	}
}
