package noosphere

import (
	"fmt"
	"strings"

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

func (p *Page) ensureSelfImage(rawURL string, snap pageSnapshot, svc ui.Services) *selfCachedImg {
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
		p.notifyUI(svc)
	}()

	return loading
}

// --- Sub-Tab 2: 梦境与游历 (1:1 SelfChamber.tsx section === 'life') ---

func (p *Page) renderSelfLifeSection(c *ui.Context, _ theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""

	ui.Column(c.Key("ns-life-page")).FillWidth().Gap(8).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(c, ns, snap.selfActionErr, "error")
		}
		if act == nil {
			ui.Box(c).
				FillWidth().
				Padding(18, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Children(func() {
					ui.Text(c, "请先在「自我认识」或「边界设置」中启用本机心室。").FontSize(13).TextColor(ns.inkSoft)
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
			if dest := strings.TrimSpace(p.travelDestBuf); dest != "" {
				payload["destination"] = dest
			}
			p.dispatchSelfAction(payload, "分身已带着 35mm 胶卷出门放风", snap.activeRealmID, true, svc)
		}

		// 01 游历明信片册
		ui.Column(c.Key("ns-life-postcards-sec")).FillWidth().Padding(4, 0, 8, 0).Gap(16).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, "01").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
					ui.Text(c, "游历明信片册").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
					nsPill(c, ns, fmt.Sprintf("%d", len(allPostcards)), nsPillDefault, true)
				})
				ui.Box(c).Grow(1)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if len(allPostcards) > 0 {
						bmStyle := nsBtnGhost
						bmLbl := "筛选收藏"
						if p.lifeOnlyBookmarked {
							bmStyle = nsBtnPrimary
							bmLbl = "仅看收藏 ★"
						}
						bmBtn := nsButton(c, ns, "ns-life-filter-bookmarked", "", bmLbl, bmStyle, true, false)
						if bmBtn.Clicked() {
							p.lifeOnlyBookmarked = !p.lifeOnlyBookmarked
						}
					}
					destInp := nsInput(c, ns, "ns-life-travel-dest", &p.travelDestBuf, "想去哪？留空随机凑热闹")
					destInp.Width(196).Height(28).FontSize(12)
					if destInp.Submitted() {
						triggerTravel()
					}
					travelLbl := "出门放风"
					if travelRunning {
						travelLbl = "在路上…"
					}
					canTravel := !(busy || selfData.Paused || act.Running || sleepRunning || travelRunning)
					travelBtn := nsButton(c, ns, "ns-life-travel-now", "", travelLbl, nsBtnPrimary, true, !canTravel)
					if canTravel && travelBtn.Clicked() {
						triggerTravel()
					}
				})
			})

			if travelRunning {
				st := "分身正在外头放风拍胶片，稍后寄回明信片…"
				if act.Travel != nil && strings.TrimSpace(act.Travel.Status) != "" {
					st = act.Travel.Status
				}
				nsBanner(c, ns, st, "status")
			}

			if len(visiblePostcards) == 0 {
				emptyMsg := "还没寄回过明信片——输入一座城市或留空点「出门放风」，让分身带着 35mm 胶卷出去逛逛。"
				if p.lifeOnlyBookmarked {
					emptyMsg = "还没有收藏的明信片。"
				}
				ui.Box(c).
					FillWidth().
					Padding(18, 0).
					BorderWidth(1, 0, 0, 0).
					BorderColor(ns.hairlineSoft).
					Children(func() {
						ui.Text(c, emptyMsg).FontSize(13).TextColor(ns.inkSoft)
					})
			} else {
				ui.Column(c).FillWidth().Gap(14).Children(func() {
					for _, card := range visiblePostcards {
						p.renderPostcardCard(c, ns, snap, card, selfData.Revision, false, busy, selfData.Paused, svc)
					}
				})
			}
		})

		// 02 梦境手记画卷
		ui.Column(c.Key("ns-life-dreams-sec")).
			FillWidth().
			Margin(20, 0, 0, 0).
			Padding(24, 0, 8, 0).
			BorderWidth(1, 0, 0, 0).
			BorderColor(ns.hairline).
			Gap(16).
			Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
					ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
						ui.Text(c, "02").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
						ui.Text(c, "梦境手记画卷").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
						nsPill(c, ns, fmt.Sprintf("%d", len(allDreams)), nsPillDefault, true)
					})
					ui.Box(c).Grow(1)
					ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, "仅私人回味，不入正式记忆，满 7 场自然淡忘").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
						dreamLbl := "立即做个梦"
						if sleepRunning {
							dreamLbl = "入梦中…"
						}
						canDream := !(busy || selfData.Paused || act.Running || sleepRunning || travelRunning)
						dreamBtn := nsButton(c, ns, "ns-life-dream-now", "", dreamLbl, nsBtnNeutral, true, !canDream)
						if canDream && dreamBtn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "dream_now",
								"revision": selfData.Revision,
							}, "正在编织新梦境并绘制画卷", snap.activeRealmID, false, svc)
						}
					})
				})

				if sleepRunning {
					st := "正在编织梦境并绘制画卷…"
					if act.Sleep != nil && strings.TrimSpace(act.Sleep.Status) != "" {
						st = act.Sleep.Status
					}
					nsBanner(c, ns, st, "status")
				}

				if len(allDreams) == 0 {
					ui.Box(c).
						FillWidth().
						Padding(18, 0).
						BorderWidth(1, 0, 0, 0).
						BorderColor(ns.hairlineSoft).
						Children(func() {
							ui.Text(c, "还没有留存的梦境手记——夜间整理记忆后会自动入梦，也可以点右上角「立即做个梦」。").FontSize(13).TextColor(ns.inkSoft)
						})
				} else {
					ui.Column(c).FillWidth().Gap(14).Children(func() {
						for _, drm := range allDreams {
							p.renderDreamCard(c, ns, snap, drm, selfData.Revision, false, busy, selfData.Paused, svc)
						}
					})
				}
			})
	})
}

// --- Shared 35mm Postcard & Dream Artwork Cards (used in both 心流与惦记 and 梦境与游历) ---

func (p *Page) renderPostcardCard(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	card api.NoosphereSelfPostcard,
	revision int,
	inFlow, busy, paused bool,
	svc ui.Services,
) {
	hasArt := strings.TrimSpace(card.ImageURL) != "" && card.ImageStatus == "ready"
	var img *selfCachedImg
	if hasArt {
		img = p.ensureSelfImage(card.ImageURL, snap, svc)
	}
	keyPrefix := "life-pc-"
	if inFlow {
		keyPrefix = "flow-pc-"
	}

	ui.Row(c.Key(keyPrefix+card.ID)).
		FillWidth().
		Padding(16, 16).
		Gap(18).
		Radius(10).
		Background(ns.canvas).
		Border(1, ns.hairline).
		AlignItems(ui.Start).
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
				frame := ui.ButtonBase(c.Key(keyPrefix+"art-"+card.ID)).
					Size(272, 170).
					Radius(8).
					Background(ns.subtle).
					Border(1, ns.hairline).
					Clip().
					Cursor(ui.CursorPointer).
					Role(ui.RoleButton).
					Label("查看完整胶片明信片 " + card.Title).
					Tooltip("点击查看完整胶片明信片").
					Shrink(0)
				if frame.Hovered() {
					frame.Border(1, ns.gold)
				}
				frame.Children(func() {
					if img != nil && img.status == "ready" && img.src != nil {
						ui.Image(c, img.src).Fill().Fit(ui.Cover)
					} else {
						ui.Column(c).Fill().Center().Gap(6).Children(func() {
							if ic := theme.Icon("camera"); ic != nil {
								ui.Icon(c, ic).FontSize(20).TextColor(ns.inkSoft)
							}
							lbl := "35mm 胶片显影中…"
							if img != nil && img.status == "error" {
								lbl = "点击预览明信片"
							}
							ui.Text(c, lbl).FontSize(11).TextColor(ns.inkSoft)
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
						ui.Box(c).
							Absolute().
							Left(8).
							Bottom(8).
							Padding(2, 7).
							Radius(4).
							Background(ui.RGBA(0, 0, 0, 0.68)).
							Children(func() {
								ui.Text(c, badgeTxt).Font("monospace").FontSize(10.5).TextColor(ui.Hex("#F6E7C1")).SingleLine()
							})
					}
				})
				if frame.Clicked() {
					p.selfPreviewImg = &selfImagePreview{
						url:      card.ImageURL,
						title:    card.Title,
						day:      card.Day,
						subtitle: subtitle,
						whisper:  whisper,
					}
				}
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					kicker := fmt.Sprintf("POSTCARD · %s · %s", card.Destination, card.Day)
					ui.Text(c, kicker).Font("monospace").FontSize(11.5).FontWeight(620).TextColor(ns.gold).SingleLine()
					ui.Box(c).Grow(1)
					if strings.TrimSpace(card.Weather) != "" {
						ui.Text(c, card.Weather).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
					}
				})

				titleTxt := fmt.Sprintf("《%s》", card.Title)
				if !inFlow && card.Bookmarked {
					titleTxt += " ★"
				}
				ui.Text(c, titleTxt).FontSize(16).FontWeight(640).LineHeight(1.35).TextColor(ns.ink)

				if strings.TrimSpace(card.Happening) != "" {
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						ui.Box(c).
							Padding(2, 9).
							Radius(99).
							Background(ns.canvas).
							Border(1, ns.goldBorder).
							Shrink(0).
							Children(func() {
								ui.Text(c, "凑热闹："+card.Happening).FontSize(11).TextColor(ns.goldInk).SingleLine()
							})
					})
				}

				ui.Text(c, card.Note).FontSize(13.5).LineHeight(1.72).TextColor(ns.inkBody)

				if strings.TrimSpace(card.Souvenir) != "" {
					ui.Box(c).
						FillWidth().
						Padding(6, 0, 6, 12).
						BorderWidth(0, 0, 0, 2).
						BorderColor(ns.gold).
						Children(func() {
							ui.Text(c, "小手信："+card.Souvenir).FontSize(12.5).LineHeight(1.65).TextColor(ns.inkMuted)
						})
				}

				ui.Row(c).FillWidth().Padding(4, 0, 0, 0).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					bmLbl := "收藏明信片"
					if card.Bookmarked {
						if inFlow {
							bmLbl = "已收藏"
						} else {
							bmLbl = "已收藏 ★"
						}
					}
					bmBtn := nsButton(c, ns, keyPrefix+"bm-"+card.ID, "", bmLbl, nsBtnGhost, true, busy)
					if !busy && bmBtn.Clicked() {
						payload := map[string]any{"action": "travel_bookmark", "revision": revision, "postcard_id": card.ID}
						if inFlow {
							p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已更新明信片收藏状态。", svc)
						} else {
							p.dispatchSelfAction(payload, "已更新明信片收藏状态", snap.activeRealmID, false, svc)
						}
					}

					if card.KeptAsTopic {
						ui.Text(c, "已记入心流惦记").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
					} else {
						keepBtn := nsButton(c, ns, keyPrefix+"keep-"+card.ID, "", "想去逛逛（记入惦记）", nsBtnNeutral, true, busy || paused)
						if !busy && !paused && keepBtn.Clicked() {
							payload := map[string]any{"action": "travel_keep", "revision": revision, "postcard_id": card.ID}
							if inFlow {
								p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已把明信片里的地方记入心流惦记。", svc)
							} else {
								p.dispatchSelfAction(payload, "已把明信片里的地方记入心流惦记", snap.activeRealmID, false, svc)
							}
						}
					}

					if inFlow {
						disBtn := nsButton(c, ns, keyPrefix+"dismiss-"+card.ID, "", "已阅收起", nsBtnGhost, true, busy)
						if !busy && disBtn.Clicked() {
							p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
								"action":      "travel_dismiss",
								"revision":    revision,
								"postcard_id": card.ID,
							}, "已阅收起，仍保存在「梦境与游历」明信片册中。", svc)
						}
					} else {
						delBtn := nsButton(c, ns, keyPrefix+"delete-"+card.ID, "", "移除", nsBtnGhost, true, busy)
						if !busy && delBtn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":      "travel_delete",
								"revision":    revision,
								"postcard_id": card.ID,
							}, "已移除这张明信片", snap.activeRealmID, false, svc)
						}
					}
				})
			})
		})
}

func (p *Page) renderDreamCard(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	drm api.NoosphereSelfDream,
	revision int,
	inFlow, busy, paused bool,
	svc ui.Services,
) {
	hasArt := strings.TrimSpace(drm.ImageURL) != "" && drm.ImageStatus == "ready"
	var img *selfCachedImg
	if hasArt {
		img = p.ensureSelfImage(drm.ImageURL, snap, svc)
	}
	keyPrefix := "life-drm-"
	if inFlow {
		keyPrefix = "flow-drm-"
	}

	ui.Row(c.Key(keyPrefix+drm.ID)).
		FillWidth().
		Padding(16, 16).
		Gap(18).
		Radius(10).
		Background(ns.canvas).
		Border(1, ns.hairline).
		AlignItems(ui.Start).
		Children(func() {
			if hasArt {
				subtitle := drm.Day + " · 梦境画卷"
				if inFlow {
					subtitle = drm.Day + " · 昨夜一梦"
				}
				frame := ui.ButtonBase(c.Key(keyPrefix+"art-"+drm.ID)).
					Size(272, 170).
					Radius(8).
					Background(ns.subtle).
					Border(1, ns.hairline).
					Clip().
					Cursor(ui.CursorPointer).
					Role(ui.RoleButton).
					Label("查看完整梦境画面 " + drm.Title).
					Tooltip("点击查看大图").
					Shrink(0)
				if frame.Hovered() {
					frame.Border(1, ns.gold)
				}
				frame.Children(func() {
					if img != nil && img.status == "ready" && img.src != nil {
						ui.Image(c, img.src).Fill().Fit(ui.Cover)
					} else {
						ui.Column(c).Fill().Center().Gap(6).Children(func() {
							if ic := theme.Icon("sparkles"); ic != nil {
								ui.Icon(c, ic).FontSize(20).TextColor(ns.gold)
							}
							lbl := "梦境画卷加载中…"
							if img != nil && img.status == "error" {
								lbl = "点击预览画卷"
							}
							ui.Text(c, lbl).FontSize(11).TextColor(ns.inkSoft)
						})
					}
				})
				if frame.Clicked() {
					p.selfPreviewImg = &selfImagePreview{
						url:      drm.ImageURL,
						title:    drm.Title,
						day:      drm.Day,
						subtitle: subtitle,
						whisper:  drm.Whisper,
					}
				}
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					kicker := fmt.Sprintf("梦境手记 · %s", drm.Day)
					rightMeta := drm.ImageModel
					if inFlow {
						kicker = fmt.Sprintf("昨夜一梦 · %s", drm.Day)
						rightMeta = "仅私人回味，不入正式记忆"
					}
					ui.Text(c, kicker).Font("monospace").FontSize(11.5).FontWeight(620).TextColor(ns.gold).SingleLine()
					ui.Box(c).Grow(1)
					if rightMeta != "" {
						ui.Text(c, rightMeta).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
					}
				})

				ui.Text(c, fmt.Sprintf("《%s》", drm.Title)).FontSize(16).FontWeight(640).LineHeight(1.35).TextColor(ns.ink)
				ui.Text(c, drm.Scene).FontSize(13.5).LineHeight(1.72).TextColor(ns.inkBody)

				if strings.TrimSpace(drm.Whisper) != "" {
					ui.Box(c).
						FillWidth().
						Padding(6, 0, 6, 12).
						BorderWidth(0, 0, 0, 2).
						BorderColor(ns.gold).
						Children(func() {
							ui.Text(c, drm.Whisper).FontSize(12.5).LineHeight(1.65).TextColor(ns.inkMuted)
						})
				}

				if !inFlow && len(drm.Seeds) > 0 {
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						for _, sd := range drm.Seeds {
							ui.Box(c).
								Padding(2, 8).
								Radius(99).
								Background(ns.canvas).
								Border(1, ns.hairline).
								Shrink(0).
								Children(func() {
									ui.Text(c, sd).FontSize(11).TextColor(ns.inkMuted).SingleLine()
								})
						}
					})
				}

				ui.Row(c).FillWidth().Padding(4, 0, 0, 0).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if drm.KeptAsTopic {
						ui.Text(c, "已醒来记入心流惦记").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
					} else {
						keepBtn := nsButton(c, ns, keyPrefix+"keep-"+drm.ID, "", "醒来记下（转入惦记）", nsBtnNeutral, true, busy || paused)
						if !busy && !paused && keepBtn.Clicked() {
							payload := map[string]any{"action": "dream_keep", "revision": revision, "dream_id": drm.ID}
							if inFlow {
								p.dispatchSelfFlowAction(snap.activeRealmID, payload, "已把梦境灵感记入心流惦记。", svc)
							} else {
								p.dispatchSelfAction(payload, "已把梦境灵感记入心流惦记", snap.activeRealmID, false, svc)
							}
						}
					}

					if inFlow {
						disBtn := nsButton(c, ns, keyPrefix+"dismiss-"+drm.ID, "", "已阅收起", nsBtnGhost, true, busy)
						if !busy && disBtn.Clicked() {
							p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
								"action":   "dream_dismiss",
								"revision": revision,
								"dream_id": drm.ID,
							}, "已阅收起，仍保存在「梦境与游历」画卷中。", svc)
						}
					} else {
						fgtBtn := nsButton(c, ns, keyPrefix+"forget-"+drm.ID, "", "忘掉这场梦", nsBtnGhost, true, busy)
						if !busy && fgtBtn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "dream_forget",
								"revision": revision,
								"dream_id": drm.ID,
							}, "已淡忘这场梦", snap.activeRealmID, false, svc)
						}
					}
				})
			})
		})
}

// --- Full-Screen Dream / 35mm Postcard Lightbox Modal (1:1 ns-dream-lightbox) ---

func (p *Page) renderSelfImageLightbox(c *ui.Context, _ theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
	prev := p.selfPreviewImg
	if prev == nil {
		return
	}
	img := p.ensureSelfImage(prev.url, snap, svc)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("ns-dream-lightbox-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.58)).
			Center().
			Padding(24).
			Modal().
			Role(ui.RoleDialog).
			Label(prev.title)

		if backdrop.OverlayShortcut(0, ui.KeyEscape) || backdrop.OverlayShortcut(0, ui.KeyBack) {
			p.selfPreviewImg = nil
			return
		}
		if backdrop.Clicked() {
			p.selfPreviewImg = nil
			return
		}

		backdrop.Children(func() {
			card := ui.Column(c.Key("ns-dream-lightbox-card")).
				Width(860).
				MaxWidth(900).
				Padding(18, 20).
				Gap(12).
				Radius(12).
				Background(ns.canvas).
				Border(1, ns.hairline)
			_ = card.Clicked() // absorb clicks inside modal card

			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						sub := prev.subtitle
						if sub == "" {
							sub = prev.day + " · 昨夜一梦"
						}
						ui.Text(c, sub).Font("monospace").FontSize(11.5).FontWeight(620).TextColor(ns.gold).SingleLine()
						ui.Text(c, fmt.Sprintf("《%s》", prev.title)).FontSize(16.5).FontWeight(640).TextColor(ns.ink)
					})
					closeBtn := nsButton(c, ns, "ns-lightbox-close", "", "关闭", nsBtnGhost, true, false)
					if closeBtn.Clicked() {
						p.selfPreviewImg = nil
					}
				})

				ui.Box(c).
					FillWidth().
					Height(460).
					Radius(8).
					Background(ns.subtle).
					Border(1, ns.hairline).
					Center().
					Clip().
					Children(func() {
						switch {
						case img != nil && img.status == "ready" && img.src != nil:
							ui.Image(c, img.src).Fill().Fit(ui.Contain)
						case img != nil && img.status == "error":
							ui.Text(c, "图片加载失败："+img.errMsg).FontSize(12.5).TextColor(ns.danger)
						default:
							ui.Text(c, "正在加载高清画卷…").FontSize(13).TextColor(ns.inkSoft)
						}
					})

				if strings.TrimSpace(prev.whisper) != "" {
					ui.Box(c).
						FillWidth().
						Padding(8, 12).
						BorderWidth(0, 0, 0, 2).
						BorderColor(ns.gold).
						Children(func() {
							ui.Text(c, prev.whisper).FontSize(13).LineHeight(1.65).TextColor(ns.inkMuted)
						})
				}
			})
		})
	})
}
