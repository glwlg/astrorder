package noosphere

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

type selfCachedImg struct {
	status string // loading | ready | error
	src    ui.ImageSource
	w      float32
	h      float32
	errMsg string
}

type selfImagePreview struct {
	url      string
	title    string
	day      string
	subtitle string
	whisper  string
}

func (p *Page) ensureSelfImage(rawURL string, snap pageSnapshot) *selfCachedImg {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	if existing, ok := snap.selfImages[rawURL]; ok && existing != nil {
		return existing
	}
	if !canFetchClient(p.client) {
		return nil
	}
	p.mu.Lock()
	if p.selfImages == nil {
		p.selfImages = make(map[string]*selfCachedImg)
	}
	if existing, ok := p.selfImages[rawURL]; ok && existing != nil {
		cp := *existing
		p.mu.Unlock()
		return &cp
	}
	loading := &selfCachedImg{status: "loading"}
	p.selfImages[rawURL] = loading
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		raw, err := p.client.FetchBytes(ctx, rawURL)
		var entry *selfCachedImg
		if err != nil {
			entry = &selfCachedImg{status: "error", errMsg: err.Error()}
		} else if bmp, decErr := ui.DecodeBitmap(raw); decErr == nil && bmp != nil {
			w, h := ui.ImageSize(bmp)
			entry = &selfCachedImg{status: "ready", src: bmp, w: w, h: h}
		} else if imgSrc, imgErr := ui.DecodeImage(raw); imgErr == nil && imgSrc != nil {
			w, h := ui.ImageSize(imgSrc)
			entry = &selfCachedImg{status: "ready", src: imgSrc, w: w, h: h}
		} else {
			msg := "无法解码图片"
			if decErr != nil {
				msg = decErr.Error()
			}
			entry = &selfCachedImg{status: "error", errMsg: msg}
		}
		p.mu.Lock()
		if p.selfImages == nil {
			p.selfImages = make(map[string]*selfCachedImg)
		}
		p.selfImages[rawURL] = entry
		p.mu.Unlock()
		p.notifyUI()
	}()

	return loading
}

// --- Sub-Tab 2: 梦境与游历 (1:1 SelfChamber.tsx section === 'life') ---

func (p *Page) renderSelfLifeSection(_ theme.Palette, ns nsPalette, snap pageSnapshot) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""

	ui.Column().Key("ns-life-page").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(ns, snap.selfActionErr, "error")
		}
		if act == nil {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(18, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text("请先在「自我认识」或「边界设置」中启用本机心室。").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
				})
			return
		}

		allPostcards := []api.NoosphereSelfPostcard(nil)
		if act.Travel != nil {
			allPostcards = act.Travel.Postcards
		}
		visiblePostcards := allPostcards
		if p.lifeOnlyBookmarked {
			filtered := make([]api.NoosphereSelfPostcard, 0, len(allPostcards))
			for _, card := range allPostcards {
				if card.Bookmarked {
					filtered = append(filtered, card)
				}
			}
			visiblePostcards = filtered
		}
		allDreams := []api.NoosphereSelfDream(nil)
		if act.Sleep != nil {
			allDreams = act.Sleep.Dreams
		}

		travelRunning := act.Travel != nil && act.Travel.Running
		sleepRunning := act.Sleep != nil && act.Sleep.Running

		triggerTravel := func() {
			if busy || selfData.Paused || act.Running || sleepRunning || travelRunning {
				return
			}
			payload := map[string]any{
				"action":   "travel_now",
				"revision": selfData.Revision,
			}
			if dest := strings.TrimSpace(p.textVal(sigTravelDest)); dest != "" {
				payload["destination"] = dest
			}
			p.dispatchSelfAction(payload, "分身已带着 35mm 胶卷出门放风", snap.activeRealmID, true)
		}

		// 01 游历明信片册
		ui.Column().Key("ns-life-postcards-sec").Style(s.Width(s.Fill), s.Padding(4, 0, 8, 0), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Baseline)).Children(func() {
					ui.Text("01").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.gold), s.SingleLine(true))
					ui.Text("游历明信片册").Style(s.FontSize(18), s.FontWeight(630), s.TextColor(ns.ink), s.SingleLine(true))
					nsPill(ns, fmt.Sprintf("%d", len(allPostcards)), nsPillDefault, true)
				})
				ui.Box().Style(s.Grow(1))
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					if len(allPostcards) > 0 {
						bmStyle := nsBtnGhost
						bmLbl := "筛选收藏"
						if p.lifeOnlyBookmarked {
							bmStyle = nsBtnPrimary
							bmLbl = "仅看收藏 ★"
						}
						bmBtn := nsButton(ns, "ns-life-filter-bookmarked", "", bmLbl, bmStyle, true, false)
						bmBtn.OnClick(func() {
							p.lifeOnlyBookmarked = !p.lifeOnlyBookmarked
							p.bump()
						})
					}
					destInp := nsInput(ns, "ns-life-travel-dest", p.textSig(sigTravelDest), "想去哪？留空随机凑热闹")
					destInp.Style(s.Width(196), s.Height(28), s.FontSize(12))
					destInp.OnSubmit(func() {
						triggerTravel()
					})
					travelLbl := "出门放风"
					if travelRunning {
						travelLbl = "在路上…"
					}
					canTravel := !(busy || selfData.Paused || act.Running || sleepRunning || travelRunning)
					travelBtn := nsButton(ns, "ns-life-travel-now", "", travelLbl, nsBtnPrimary, true, !canTravel)
					travelBtn.OnClick(func() {
						if canTravel {
							triggerTravel()
						}
					})
				})
			})

			if travelRunning {
				st := "分身正在外头放风拍胶片，稍后寄回明信片…"
				if act.Travel != nil && strings.TrimSpace(act.Travel.Status) != "" {
					st = act.Travel.Status
				}
				nsBanner(ns, st, "status")
			}

			if len(visiblePostcards) == 0 {
				emptyMsg := "还没寄回过明信片——输入一座城市或留空点「出门放风」，让分身带着 35mm 胶卷出去逛逛。"
				if p.lifeOnlyBookmarked {
					emptyMsg = "还没有收藏的明信片。"
				}
				ui.Box().
					Style(s.Width(s.Fill), s.Padding(18, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						ui.Text(emptyMsg).Style(s.FontSize(13), s.TextColor(ns.inkSoft))
					})
			} else {
				ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
					for _, card := range visiblePostcards {
						p.renderPostcardCard(ns, snap, card, selfData.Revision, false, busy, selfData.Paused)
					}
				})
			}
		})

		// 02 梦境手记画卷
		ui.Column().Key("ns-life-dreams-sec").
			Style(s.Width(s.Fill), s.Margin(20, 0, 0, 0), s.Padding(24, 0, 8, 0), s.BorderColor(ns.hairline), s.Gap(16), s.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
					ui.Row().Style(s.Gap(10), s.Align(s.Baseline)).Children(func() {
						ui.Text("02").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.gold), s.SingleLine(true))
						ui.Text("梦境手记画卷").Style(s.FontSize(18), s.FontWeight(630), s.TextColor(ns.ink), s.SingleLine(true))
						nsPill(ns, fmt.Sprintf("%d", len(allDreams)), nsPillDefault, true)
					})
					ui.Box().Style(s.Grow(1))
					ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text("仅私人回味，不入正式记忆，满 7 场自然淡忘").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
						dreamLbl := "立即做个梦"
						if sleepRunning {
							dreamLbl = "入梦中…"
						}
						canDream := !(busy || selfData.Paused || act.Running || sleepRunning || travelRunning)
						dreamBtn := nsButton(ns, "ns-life-dream-now", "", dreamLbl, nsBtnNeutral, true, !canDream)
						dreamBtn.OnClick(func() {
							if canDream {
								p.dispatchSelfAction(map[string]any{
									"action":   "dream_now",
									"revision": selfData.Revision,
								}, "正在编织新梦境并绘制画卷", snap.activeRealmID, false)
							}
						})
					})
				})

				if sleepRunning {
					st := "正在编织梦境并绘制画卷…"
					if act.Sleep != nil && strings.TrimSpace(act.Sleep.Status) != "" {
						st = act.Sleep.Status
					}
					nsBanner(ns, st, "status")
				}

				if len(allDreams) == 0 {
					ui.Box().
						Style(s.Width(s.Fill), s.Padding(18, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
						Children(func() {
							ui.Text("还没有留存的梦境手记——夜间整理记忆后会自动入梦，也可以点右上角「立即做个梦」。").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
						})
				} else {
					ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
						for _, drm := range allDreams {
							p.renderDreamCard(ns, snap, drm, selfData.Revision, false, busy, selfData.Paused)
						}
					})
				}
			})
	})
}

// --- Shared 35mm Postcard & Dream Artwork Cards (used in both 心流与惦记 and 梦境与游历) ---

func (p *Page) renderPostcardCard(
	ns nsPalette,
	snap pageSnapshot,
	card api.NoosphereSelfPostcard,
	revision int,
	inFlow, busy, paused bool,
) {
	hasArt := strings.TrimSpace(card.ImageURL) != "" && card.ImageStatus == "ready"
	var img *selfCachedImg
	if hasArt {
		img = p.ensureSelfImage(card.ImageURL, snap)
	}
	keyPrefix := "life-pc-"
	if inFlow {
		keyPrefix = "flow-pc-"
	}

	ui.Row().Key(keyPrefix+card.ID).
		Style(s.Width(s.Fill), s.Padding(16, 16), s.Gap(18), s.Radius(10), s.Background(ns.canvas), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Align(s.Start)).
		Children(func() {
			if hasArt {
				subtitle := "35mm 明信片 · " + card.Destination
				if strings.TrimSpace(card.Weather) != "" {
					subtitle += " · " + card.Weather
				}
				whisper := card.Note
				if strings.TrimSpace(card.Souvenir) != "" {
					whisper = "带回的小手信：" + card.Souvenir
				}
				frame := ui.ButtonBase().Key(keyPrefix+"art-"+card.ID).
					Style(
						s.Width(272),
						s.Height(170),
						s.Radius(8),
						s.Background(ns.subtle),
						s.BorderWidth(1),
						s.BorderColor(ns.hairline),
						s.Hover(s.BorderColor(ns.gold)),
						s.Overflow(s.Clip),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
					).Role(ui.RoleButton).
					Label("查看完整胶片明信片 " + card.Title).
					Tooltip("点击查看完整胶片明信片")

				frame.Children(func() {
					if img != nil && img.status == "ready" && img.src != nil {
						src := img.src
						ui.Image(func() ui.ImageSource { return src }).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
							if ic := theme.Icon("camera"); ic != nil {
								ui.Icon(ic).Style(s.FontSize(20), s.TextColor(ns.inkSoft))
							}
							lbl := "35mm 胶片显影中…"
							if img != nil && img.status == "error" {
								lbl = "点击预览明信片"
							}
							ui.Text(lbl).Style(s.FontSize(11), s.TextColor(ns.inkSoft))
						})
					}
					if strings.TrimSpace(card.Weather) != "" || strings.TrimSpace(card.LocalTime) != "" {
						badgeTxt := card.Weather
						if badgeTxt == "" {
							badgeTxt = card.Destination
						}
						if strings.TrimSpace(card.LocalTime) != "" {
							badgeTxt = card.LocalTime + " · " + badgeTxt
						}
						ui.Box().
							Style(s.Position(s.Absolute), s.Left(8), s.Bottom(8), s.Padding(2, 7), s.Radius(4), s.Background(s.RGBA(0, 0, 0, 0.68))).
							Children(func() {
								ui.Text(badgeTxt).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(s.Hex("#F6E7C1")), s.SingleLine(true))
							})
					}
				})
				frame.OnClick(func() {
					p.selfPreviewImg = &selfImagePreview{
						url:      card.ImageURL,
						title:    card.Title,
						day:      card.Day,
						subtitle: subtitle,
						whisper:  whisper,
					}
					p.bump()
				})
			}

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					kicker := fmt.Sprintf("POSTCARD · %s · %s", card.Destination, card.Day)
					ui.Text(kicker).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(620), s.TextColor(ns.gold), s.SingleLine(true))
					ui.Box().Style(s.Grow(1))
					if strings.TrimSpace(card.Weather) != "" {
						ui.Text(card.Weather).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
					}
				})

				titleTxt := fmt.Sprintf("《%s》", card.Title)
				if !inFlow && card.Bookmarked {
					titleTxt += " ★"
				}
				ui.Text(titleTxt).Style(s.FontSize(16), s.FontWeight(640), s.LineHeight(1.35), s.TextColor(ns.ink))

				if strings.TrimSpace(card.Happening) != "" {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.Box().
							Style(s.Padding(2, 9), s.Radius(99), s.Background(ns.canvas), s.BorderWidth(1), s.BorderColor(ns.goldBorder), s.NoShrink(true)).
							Children(func() {
								ui.Text("凑热闹："+card.Happening).Style(s.FontSize(11), s.TextColor(ns.goldInk), s.SingleLine(true))
							})
					})
				}

				ui.Text(card.Note).Style(s.FontSize(13.5), s.LineHeight(1.72), s.TextColor(ns.inkBody))

				if strings.TrimSpace(card.Souvenir) != "" {
					ui.Box().
						Style(s.Width(s.Fill), s.Padding(6, 0, 6, 12), s.BorderColor(ns.gold), s.BorderWidth(0, 0, 0, 2)).
						Children(func() {
							ui.Text("小手信："+card.Souvenir).Style(s.FontSize(12.5), s.LineHeight(1.65), s.TextColor(ns.inkMuted))
						})
				}

				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					bmLbl := "收藏明信片"
					if card.Bookmarked {
						if inFlow {
							bmLbl = "已收藏"
						} else {
							bmLbl = "已收藏 ★"
						}
					}
					bmBtn := nsButton(ns, keyPrefix+"bm-"+card.ID, "", bmLbl, nsBtnGhost, true, busy)
					bmBtn.OnClick(func() {
						if busy {
							return
						}
						payload := map[string]any{"action": "travel_bookmark", "revision": revision, "postcard_id": card.ID}
						if inFlow {
							p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已更新明信片收藏状态。")
						} else {
							p.dispatchSelfAction(payload, "已更新明信片收藏状态", snap.activeRealmID, false)
						}
					})

					if card.KeptAsTopic {
						ui.Text("已记入心流惦记").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
					} else {
						keepBtn := nsButton(ns, keyPrefix+"keep-"+card.ID, "", "想去逛逛（记入惦记）", nsBtnNeutral, true, busy || paused)
						keepBtn.OnClick(func() {
							if busy || paused {
								return
							}
							payload := map[string]any{"action": "travel_keep", "revision": revision, "postcard_id": card.ID}
							if inFlow {
								p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已把明信片里的地方记入心流惦记。")
							} else {
								p.dispatchSelfAction(payload, "已把明信片里的地方记入心流惦记", snap.activeRealmID, false)
							}
						})
					}

					if inFlow {
						disBtn := nsButton(ns, keyPrefix+"dismiss-"+card.ID, "", "已阅收起", nsBtnGhost, true, busy)
						disBtn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
								"action":      "travel_dismiss",
								"revision":    revision,
								"postcard_id": card.ID,
							}, "已阅收起，仍保存在「梦境与游历」明信片册中。")
						})
					} else {
						delBtn := nsButton(ns, keyPrefix+"delete-"+card.ID, "", "移除", nsBtnGhost, true, busy)
						delBtn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":      "travel_delete",
								"revision":    revision,
								"postcard_id": card.ID,
							}, "已移除这张明信片", snap.activeRealmID, false)
						})
					}
				})
			})
		})
}

func (p *Page) renderDreamCard(
	ns nsPalette,
	snap pageSnapshot,
	drm api.NoosphereSelfDream,
	revision int,
	inFlow, busy, paused bool,
) {
	hasArt := strings.TrimSpace(drm.ImageURL) != "" && drm.ImageStatus == "ready"
	var img *selfCachedImg
	if hasArt {
		img = p.ensureSelfImage(drm.ImageURL, snap)
	}
	keyPrefix := "life-drm-"
	if inFlow {
		keyPrefix = "flow-drm-"
	}

	ui.Row().Key(keyPrefix+drm.ID).
		Style(s.Width(s.Fill), s.Padding(16, 16), s.Gap(18), s.Radius(10), s.Background(ns.canvas), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Align(s.Start)).
		Children(func() {
			if hasArt {
				subtitle := drm.Day + " · 梦境画卷"
				if inFlow {
					subtitle = drm.Day + " · 昨夜一梦"
				}
				frame := ui.ButtonBase().Key(keyPrefix+"art-"+drm.ID).
					Style(
						s.Width(272),
						s.Height(170),
						s.Radius(8),
						s.Background(ns.subtle),
						s.BorderWidth(1),
						s.BorderColor(ns.hairline),
						s.Hover(s.BorderColor(ns.gold)),
						s.Overflow(s.Clip),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
					).Role(ui.RoleButton).
					Label("查看完整梦境画面 " + drm.Title).
					Tooltip("点击查看大图")

				frame.Children(func() {
					if img != nil && img.status == "ready" && img.src != nil {
						src := img.src
						ui.Image(func() ui.ImageSource { return src }).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
							if ic := theme.Icon("sparkles"); ic != nil {
								ui.Icon(ic).Style(s.FontSize(20), s.TextColor(ns.gold))
							}
							lbl := "梦境画卷加载中…"
							if img != nil && img.status == "error" {
								lbl = "点击预览画卷"
							}
							ui.Text(lbl).Style(s.FontSize(11), s.TextColor(ns.inkSoft))
						})
					}
				})
				frame.OnClick(func() {
					p.selfPreviewImg = &selfImagePreview{
						url:      drm.ImageURL,
						title:    drm.Title,
						day:      drm.Day,
						subtitle: subtitle,
						whisper:  drm.Whisper,
					}
					p.bump()
				})
			}

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					kicker := fmt.Sprintf("梦境手记 · %s", drm.Day)
					rightMeta := drm.ImageModel
					if inFlow {
						kicker = fmt.Sprintf("昨夜一梦 · %s", drm.Day)
						rightMeta = "仅私人回味，不入正式记忆"
					}
					ui.Text(kicker).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(620), s.TextColor(ns.gold), s.SingleLine(true))
					ui.Box().Style(s.Grow(1))
					if rightMeta != "" {
						ui.Text(rightMeta).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.SingleLine(true))
					}
				})

				ui.Textf("《%s》", drm.Title).Style(s.FontSize(16), s.FontWeight(640), s.LineHeight(1.35), s.TextColor(ns.ink))
				ui.Text(drm.Scene).Style(s.FontSize(13.5), s.LineHeight(1.72), s.TextColor(ns.inkBody))

				if strings.TrimSpace(drm.Whisper) != "" {
					ui.Box().
						Style(s.Width(s.Fill), s.Padding(6, 0, 6, 12), s.BorderColor(ns.gold), s.BorderWidth(0, 0, 0, 2)).
						Children(func() {
							ui.Text(drm.Whisper).Style(s.FontSize(12.5), s.LineHeight(1.65), s.TextColor(ns.inkMuted))
						})
				}

				if !inFlow && len(drm.Seeds) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
						for _, sd := range drm.Seeds {
							ui.Box().
								Style(s.Padding(2, 8), s.Radius(99), s.Background(ns.canvas), s.BorderWidth(1), s.BorderColor(ns.hairline), s.NoShrink(true)).
								Children(func() {
									ui.Text(sd).Style(s.FontSize(11), s.TextColor(ns.inkMuted), s.SingleLine(true))
								})
						}
					})
				}

				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					if drm.KeptAsTopic {
						ui.Text("已醒来记入心流惦记").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
					} else {
						keepBtn := nsButton(ns, keyPrefix+"keep-"+drm.ID, "", "醒来记下（转入惦记）", nsBtnNeutral, true, busy || paused)
						keepBtn.OnClick(func() {
							if busy || paused {
								return
							}
							payload := map[string]any{"action": "dream_keep", "revision": revision, "dream_id": drm.ID}
							if inFlow {
								p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已把梦境灵感记入心流惦记。")
							} else {
								p.dispatchSelfAction(payload, "已把梦境灵感记入心流惦记", snap.activeRealmID, false)
							}
						})
					}

					if inFlow {
						disBtn := nsButton(ns, keyPrefix+"dismiss-"+drm.ID, "", "已阅收起", nsBtnGhost, true, busy)
						disBtn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
								"action":   "dream_dismiss",
								"revision": revision,
								"dream_id": drm.ID,
							}, "已阅收起，仍保存在「梦境与游历」画卷中。")
						})
					} else {
						fgtBtn := nsButton(ns, keyPrefix+"forget-"+drm.ID, "", "忘掉这场梦", nsBtnGhost, true, busy)
						fgtBtn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "dream_forget",
								"revision": revision,
								"dream_id": drm.ID,
							}, "已淡忘这场梦", snap.activeRealmID, false)
						})
					}
				})
			})
		})
}

// --- Full-Screen Dream / 35mm Postcard Lightbox Modal (1:1 ns-dream-lightbox) ---

func (p *Page) renderSelfImageLightbox(_ theme.Palette, ns nsPalette, snap pageSnapshot) {
	prev := p.selfPreviewImg
	if prev == nil {
		return
	}
	img := p.ensureSelfImage(prev.url, snap)

	closeLightbox := func() {
		p.selfPreviewImg = nil
		p.bump()
	}

	ui.Overlay(func() {
		backdrop := ui.Box().Key("ns-dream-lightbox-backdrop").
			Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Background(s.RGBA(0, 0, 0, 0.58)), s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).
			Modal().
			Role(ui.RoleDialog).
			Label(prev.title).
			OverlayShortcut(0, ui.KeyEscape, closeLightbox).
			OverlayShortcut(0, ui.KeyBack, closeLightbox).
			OnClick(closeLightbox)

		backdrop.Children(func() {
			card := ui.Column().Key("ns-dream-lightbox-card").
				Style(s.Width(860), s.MaxWidth(900), s.Padding(18, 20), s.Gap(12), s.Radius(12), s.Background(ns.canvas), s.BorderWidth(1), s.BorderColor(ns.hairline)).
				OnClick(func() {}) // absorb clicks inside modal card

			card.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						sub := prev.subtitle
						if sub == "" {
							sub = prev.day + " · 昨夜一梦"
						}
						ui.Text(sub).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(620), s.TextColor(ns.gold), s.SingleLine(true))
						ui.Textf("《%s》", prev.title).Style(s.FontSize(16.5), s.FontWeight(640), s.TextColor(ns.ink))
					})
					closeBtn := nsButton(ns, "ns-lightbox-close", "", "关闭", nsBtnGhost, true, false)
					closeBtn.OnClick(closeLightbox)
				})

				ui.Box().
					Style(s.Width(s.Fill), s.Height(460), s.Radius(8), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip)).
					Children(func() {
						switch {
						case img != nil && img.status == "ready" && img.src != nil:
							src := img.src
							ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
						case img != nil && img.status == "error":
							ui.Text("图片加载失败："+img.errMsg).Style(s.FontSize(12.5), s.TextColor(ns.danger))
						default:
							ui.Text("正在加载高清画卷…").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
						}
					})

				if strings.TrimSpace(prev.whisper) != "" {
					ui.Box().
						Style(s.Width(s.Fill), s.Padding(8, 12), s.BorderColor(ns.gold), s.BorderWidth(0, 0, 0, 2)).
						Children(func() {
							ui.Text(prev.whisper).Style(s.FontSize(13), s.LineHeight(1.65), s.TextColor(ns.inkMuted))
						})
				}
			})
		})
	})
}
