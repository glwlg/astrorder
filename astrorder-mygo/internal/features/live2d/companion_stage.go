package live2d

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

const (
	// MinStageWidth is the minimum chat canvas width required to mount the floating right-side stage
	// (matches agentCollabStage.css `@container workbench (min-width: 1080px)` 1:1).
	MinStageWidth float32 = 1080
	// composerReserveBottom keeps companions and floating cards clear of the bottom composer.
	composerReserveBottom float32 = 156
	// headerReserveTop keeps companions clear of the 60px chat header.
	headerReserveTop float32 = 72
	// treatHappyDuration controls how long a fed companion stays in joyful happy VFX mode.
	treatHappyDuration = 4 * time.Second
	// pokeQuipDuration controls how long a poke quip stays visible.
	pokeQuipDuration = 2200 * time.Millisecond
)

// CompanionTreat defines one clickable snack/beverage in the 投喂加餐 bar.
type CompanionTreat struct {
	Emoji string
	Label string
}

// CompanionTreats lists the 5 treats available in the companion mini-card.
var CompanionTreats = []CompanionTreat{
	{Emoji: "☕", Label: "冰美式"},
	{Emoji: "🧋", Label: "奶茶"},
	{Emoji: "🍗", Label: "鸡腿"},
	{Emoji: "🍩", Label: "甜甜圈"},
	{Emoji: "🍰", Label: "蛋糕"},
}

var (
	workingQuips   = []string{"狂敲键盘中…", "思路通了⚡", "认真干活ing", "马上搞定!", "查源码中…", "编译冲呀🚀"}
	researchQuips  = []string{"翻资料ing…", "找到线索了!", "火速调研中", "拆解细节中…"}
	approvalQuips  = []string{"老板批一下🙋", "等您点头~", "快来看我!"}
	idleQuips      = []string{"伸个懒腰~", "等老板派活~", "巡逻中👀", "喝口水润喉💧", "脑洞充电中🔋"}
	pokeQuips      = []string{"别戳啦在写了!", "给加鸡腿吗🍗", "摸头效率+50%✨", "嘿嘿干嘛呀", "收到老板🫡"}
	treatHappyQuip = []string{"满血复活☕", "好好吃!!✨", "动力+100%⚡", "谢谢老板❤️"}
)

// CompanionProps passes reactive chat session context and callbacks into CompanionStage.Render.
type CompanionProps struct {
	Session     api.Session
	Agent       api.Agent
	Agents      map[string]api.Agent
	Tasks       []api.Task
	Swarm       *api.SessionSwarm
	AllSessions map[string]api.Session

	AvailW float32
	AvailH float32

	Collapsed bool
	Paused    bool
	Skins     map[string]string

	OnToggleCollapsed func(bool)
	OnTogglePaused    func(bool)
	OnPickSkin        func(actorKey, charID string)
	OnOpenStudio      func()
	OnOpenSession     func(agentID, sessionID string)
	OnOpenSwarmPanel  func()

	// Optional deterministic timestamp for headless visual snapshot tests.
	FixedNow time.Time
}

type companionActor struct {
	Key        string
	Name       string
	Role       string
	Variant    string // "boss" | "worker" | "peer"
	AgentID    string
	AgentKind  string
	AgentLabel string
	SessionID  string
	State      MascotState
	Summary    string
	IsCurrent  bool
	Character  CharacterID
}

// CompanionStage owns transient UI interaction state for the Chat right-side
// floating Live2D companion stage ("工位小剧场", 1:1 with AgentCollabStage.tsx).
type CompanionStage struct {
	selectedActorKey string
	pokedActorKey    string
	pokedAt          time.Time
	pokeCounts       map[string]int

	treatActorKey string
	treatAt       time.Time
	treatEmoji    string
	treatLabel    string

	localSkins     map[string]string
	localCollapsed bool
	localPaused    bool
}

// NewCompanionStage constructs a CompanionStage with initialized maps.
func NewCompanionStage() *CompanionStage {
	return &CompanionStage{
		pokeCounts: make(map[string]int),
		localSkins: make(map[string]string),
	}
}

// SelectedActorKey returns the currently inspected companion key (or "" if none).
func (s *CompanionStage) SelectedActorKey() string {
	if s == nil {
		return ""
	}
	return s.selectedActorKey
}

// SelectActor opens or closes the floating mini-card for actorKey.
func (s *CompanionStage) SelectActor(actorKey string) {
	if s == nil {
		return
	}
	s.selectedActorKey = actorKey
}

func (s *CompanionStage) ensureMaps() {
	if s.pokeCounts == nil {
		s.pokeCounts = make(map[string]int)
	}
	if s.localSkins == nil {
		s.localSkins = make(map[string]string)
	}
}

func (s *CompanionStage) now(c *ui.Context, props CompanionProps) time.Time {
	if !props.FixedNow.IsZero() {
		return props.FixedNow
	}
	if c != nil {
		if n := c.Now(); !n.IsZero() {
			return n
		}
	}
	return time.Now()
}

func (s *CompanionStage) effectiveCollapsed(props CompanionProps) bool {
	if props.OnToggleCollapsed != nil {
		return props.Collapsed
	}
	return props.Collapsed || s.localCollapsed
}

func (s *CompanionStage) effectivePaused(props CompanionProps) bool {
	if props.OnTogglePaused != nil {
		return props.Paused
	}
	return props.Paused || s.localPaused
}

func (s *CompanionStage) mergedSkins(props CompanionProps) map[string]string {
	if len(props.Skins) == 0 && len(s.localSkins) == 0 {
		return nil
	}
	out := make(map[string]string, len(props.Skins)+len(s.localSkins))
	for k, v := range props.Skins {
		out[k] = v
	}
	for k, v := range s.localSkins {
		out[k] = v
	}
	return out
}

func (s *CompanionStage) setCollapsed(props CompanionProps, next bool) {
	s.localCollapsed = next
	if next {
		s.selectedActorKey = ""
	}
	if props.OnToggleCollapsed != nil {
		props.OnToggleCollapsed(next)
	}
}

func (s *CompanionStage) setPaused(props CompanionProps, next bool) {
	s.localPaused = next
	if props.OnTogglePaused != nil {
		props.OnTogglePaused(next)
	}
}

func (s *CompanionStage) pickSkin(props CompanionProps, actorKey string, charID CharacterID, now time.Time) {
	s.ensureMaps()
	s.localSkins[actorKey] = string(charID)
	s.pokedActorKey = actorKey
	s.pokedAt = now
	if props.OnPickSkin != nil {
		props.OnPickSkin(actorKey, string(charID))
	}
}

func (s *CompanionStage) triggerTreat(c *ui.Context, actorKey string, tr CompanionTreat, now time.Time) {
	s.treatActorKey = actorKey
	s.treatAt = now
	s.treatEmoji = tr.Emoji
	s.treatLabel = tr.Label
	if c != nil {
		c.After(treatHappyDuration + 80*time.Millisecond)
	}
}

// Render mounts the frameless floating right-side Live2D companion stage over the chat canvas.
// Mount cleanly inside chat.View after the message stream & composer so overlays stay click-through.
func (s *CompanionStage) Render(c *ui.Context, p theme.Palette, props CompanionProps) {
	if s == nil || c == nil {
		return
	}
	s.ensureMaps()

	availW, availH := props.AvailW, props.AvailH
	if availW <= 0 || availH <= 0 {
		w, h := c.Size()
		if availW <= 0 {
			availW = w
		}
		if availH <= 0 {
			availH = h
		}
	}

	// Hide cleanly on narrow viewports so we never crowd chat messages or spend animation frames.
	if availW < MinStageWidth {
		return
	}

	now := s.now(c, props)
	collapsed := s.effectiveCollapsed(props)
	paused := s.effectivePaused(props)
	roster := s.buildRoster(props)
	if len(roster) == 0 {
		return
	}

	// Count live working/approval actors for status indicator LEDs.
	liveWorking := 0
	liveApproval := 0
	for _, a := range roster {
		if a.State == StateWorking {
			liveWorking++
		} else if a.State == StateApproval {
			liveApproval++
		}
	}

	// Collapsed mode: render ONLY a sleek Braun reopen pill tab on the right edge (zero animation cost!).
	if collapsed {
		s.renderCollapsedReopenTab(c, p, props, roster, liveWorking, liveApproval, availW, availH)
		return
	}

	// Verify selectedActorKey still exists in current roster.
	var selectedActor *companionActor
	selectedIdx := -1
	if s.selectedActorKey != "" {
		for i := range roster {
			if roster[i].Key == s.selectedActorKey {
				selectedActor = &roster[i]
				selectedIdx = i
				break
			}
		}
		if selectedActor == nil {
			s.selectedActorKey = ""
		}
	}

	// Dynamic sizing so 1..4 companions ALWAYS stay safely above the composer and below the 60px header.
	bossSize := float32(118)
	subSize := float32(96)
	railGap := float32(8)
	usableH := max(float32(220), availH-headerReserveTop-composerReserveBottom)
	estActorH := func(idx int) float32 {
		if idx == 0 {
			return bossSize + 44
		}
		return subSize + 42
	}
	estTotalH := float32(34) // micro-dock strip
	for i := range roster {
		estTotalH += estActorH(i) + railGap
	}
	if estTotalH > usableH && len(roster) > 1 {
		// Compact subagent figurines gently on shorter windows so zero items overlap the composer.
		subSize = 80
		railGap = 5
		if estTotalH-float32(len(roster)-1)*19 > usableH {
			bossSize = 104
		}
		estTotalH = 34
		for i := range roster {
			estTotalH += estActorH(i) + railGap
		}
	}

	railTop := headerReserveTop + max(float32(0), (usableH-estTotalH)*0.45)
	if railTop+estTotalH > availH-composerReserveBottom {
		railTop = max(headerReserveTop, availH-composerReserveBottom-estTotalH)
	}

	// Full-canvas click-through overlay layer.
	ui.Box(c).
		Key("live2d-companion-stage").
		Absolute().
		Top(0).
		Left(0).
		Size(availW, availH).
		PassThrough().
		Children(func() {
			// Right-side frameless floating companions rail (PassThrough on container; buttons capture clicks).
			ui.Column(c).
				Key("live2d-companion-rail").
				Absolute().
				Right(14).
				Top(railTop).
				Gap(railGap).
				AlignItems(ui.End).
				PassThrough().
				Children(func() {
					for i := range roster {
						actor := roster[i]
						figSize := subSize
						if actor.Variant == "boss" {
							figSize = bossSize
						}
						s.renderCompanionFigure(c, p, props, actor, figSize, paused, now)
					}

					// Subtle compact micro-dock status + quick controls right beneath the companions.
					s.renderMicroDock(c, p, props, liveWorking, liveApproval, paused)
				})

			// Floating Braun mini-card anchored cleanly to the left of the selected companion.
			if selectedActor != nil {
				cardW := float32(276)
				cardEstH := float32(252)
				anchorY := railTop
				for i := 0; i < selectedIdx; i++ {
					anchorY += estActorH(i) + railGap
				}
				cardTop := anchorY + 8
				maxCardTop := max(headerReserveTop, availH-composerReserveBottom-cardEstH)
				if cardTop > maxCardTop {
					cardTop = maxCardTop
				}
				if cardTop < headerReserveTop {
					cardTop = headerReserveTop
				}
				s.renderMiniCard(c, p, props, *selectedActor, paused, now, cardW, cardTop)
			}
		})
}

func (s *CompanionStage) renderCollapsedReopenTab(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	roster []companionActor,
	liveWorking, liveApproval int,
	availW, availH float32,
) {
	ledCol := p.Muted
	if liveApproval > 0 {
		ledCol = p.Amber
	} else if liveWorking > 0 {
		ledCol = p.Orange
	} else {
		ledCol = p.Emerald
	}

	bossChar := CharStella
	if len(roster) > 0 {
		bossChar = roster[0].Character
	}

	ui.Box(c).
		Key("live2d-companion-collapsed-layer").
		Absolute().
		Top(0).
		Left(0).
		Size(availW, availH).
		PassThrough().
		Children(func() {
			pill := ui.ButtonBase(c).
				Key("live2d-companion-reopen-pill").
				Absolute().
				Right(14).
				Bottom(composerReserveBottom).
				Height(36).
				Padding(0, 11, 0, 7).
				Gap(6).
				AlignItems(ui.Center).
				Radius(99).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Cursor(ui.CursorPointer).
				Label("展开工位小剧场")
			if pill.Hovered() {
				pill.Background(p.CardHover).Border(1, p.Orange)
			}
			pill.Children(func() {
				theme.StatusDot(c, ledCol, 7)
				ui.Box(c).
					Size(24, 24).
					Radius(99).
					Background(p.WellBg).
					Border(1, p.Border).
					Center().
					Shrink(0).
					PassThrough().
					Children(func() {
						// Paused bust icon: ZERO animation frames while collapsed!
						RenderRig(c, RigOptions{
							Key:       "l2d-reopen-bust",
							ActorKey:  "reopen",
							Character: bossChar,
							State:     StateIdle,
							Framing:   FramingBust,
							Size:      22,
							Paused:    true,
							FixedNow:  props.FixedNow,
						})
					})
				ui.Text(c, "小剧场").FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
				countBg := p.WellBg
				countFg := p.Muted
				if liveWorking > 0 || liveApproval > 0 {
					countBg = p.OrangeSoft
					countFg = p.Orange
				}
				ui.Box(c).
					Padding(1, 6).
					Radius(99).
					Background(countBg).
					Shrink(0).
					Children(func() {
						ui.Text(c, fmt.Sprintf("%d", len(roster))).
							Font("monospace").
							FontSize(10.5).
							FontWeight(700).
							TextColor(countFg).
							SingleLine()
					})
			})
			if pill.Clicked() {
				s.setCollapsed(props, false)
			}
		})
}

func (s *CompanionStage) renderCompanionFigure(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	actor companionActor,
	figSize float32,
	paused bool,
	now time.Time,
) {
	isSelected := s.selectedActorKey == actor.Key
	isPoked := s.pokedActorKey == actor.Key && !s.pokedAt.IsZero() && now.Sub(s.pokedAt) >= 0 && now.Sub(s.pokedAt) < pokeQuipDuration
	isTreated := !s.treatAt.IsZero() && now.Sub(s.treatAt) >= 0 && now.Sub(s.treatAt) < treatHappyDuration &&
		(s.treatActorKey == "" || s.treatActorKey == actor.Key)

	spriteState := actor.State
	if isTreated {
		spriteState = StateHappy
	}

	// Latest impulse timestamp for spring hop (poke or treat).
	var impulseAt time.Time
	if s.pokedActorKey == actor.Key && !s.pokedAt.IsZero() {
		impulseAt = s.pokedAt
	}
	if (s.treatActorKey == "" || s.treatActorKey == actor.Key) && s.treatAt.After(impulseAt) {
		impulseAt = s.treatAt
	}

	bubbleText, bubbleFg, bubbleBg, bubbleBorder := s.pickBubble(p, actor, isPoked, isTreated)
	spec := SpecFor(actor.Character)

	boxW := figSize + 34
	if boxW < 148 {
		boxW = 148
	}

	btn := ui.ButtonBase(c).
		Key("l2d-companion-btn-" + actor.Key).
		Width(boxW).
		Column().
		AlignItems(ui.Center).
		Gap(0).
		Padding(2, 2, 3, 2).
		Radius(16).
		Cursor(ui.CursorPointer).
		Label("小伙伴 " + actor.Name)

	btn.Children(func() {
		// 1. Floating speech bubble pill above mascot head.
		ui.Row(c).
			MaxWidth(boxW).
			Padding(3, 9).
			Gap(4).
			AlignItems(ui.Center).
			Radius(99).
			Background(bubbleBg).
			Border(1, bubbleBorder).
			MarginBottom(-4).
			Children(func() {
				if isTreated && s.treatEmoji != "" {
					ui.Text(c, s.treatEmoji).FontSize(11).SingleLine()
				}
				ui.Text(c, bubbleText).
					FontSize(10.5).
					FontWeight(650).
					TextColor(bubbleFg).
					SingleLine().
					Ellipsis("…")
			})

		// 2. Articulated Live2D GPU Character Rig.
		RenderRig(c, RigOptions{
			Key:        "l2d-stage-rig-" + actor.Key,
			ActorKey:   actor.Key,
			Character:  actor.Character,
			State:      spriteState,
			Framing:    FramingFull,
			Size:       figSize,
			Paused:     paused,
			ImpulseAt:  impulseAt,
			Talking:    isPoked || isTreated,
			DropShadow: true,
			FixedNow:   props.FixedNow,
		})

		// 3. Compact translucent Braun nameplate pill right beneath feet.
		ledCol := companionStateColor(spriteState, p)
		plateBorder := p.Border
		plateBg := p.CardBg
		plateBorderW := float32(1)
		if isSelected {
			plateBorder = p.Orange
			plateBorderW = 1.5
		}
		ui.Row(c).
			MaxWidth(boxW).
			Padding(3, 8).
			Gap(4).
			AlignItems(ui.Center).
			Radius(99).
			Background(plateBg).
			Border(plateBorderW, plateBorder).
			MarginTop(-4).
			Children(func() {
				theme.StatusDot(c, ledCol, 6.5)
				displayName := companionShortName(actor.Name, 7)
				if actor.Variant == "boss" {
					displayName = companionShortName(actor.AgentLabel, 11)
				}
				ui.Text(c, displayName).
					FontSize(10.5).
					FontWeight(650).
					TextColor(p.Ink).
					MinWidth(0).
					SingleLine().
					Ellipsis("…")

				tagText := companionStateLabel(spriteState)
				tagCol := ledCol
				if spriteState == StateIdle && actor.Variant == "boss" {
					tagText = spec.ShortLabel
					tagCol = p.Muted
				}
				ui.Text(c, "· "+tagText).
					FontSize(10).
					FontWeight(650).
					TextColor(tagCol).
					Shrink(0).
					SingleLine()
			})
	})

	if btn.Clicked() {
		s.pokedActorKey = actor.Key
		s.pokedAt = now
		s.pokeCounts[actor.Key]++
		if s.selectedActorKey == actor.Key {
			s.selectedActorKey = ""
		} else {
			s.selectedActorKey = actor.Key
		}
		c.After(pokeQuipDuration + 60*time.Millisecond)
	}
}

func (s *CompanionStage) renderMicroDock(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	liveWorking, liveApproval int,
	paused bool,
) {
	ledCol := p.Emerald
	statusText := "小憩中"
	if liveApproval > 0 {
		ledCol = p.Amber
		statusText = fmt.Sprintf("%d 待审批", liveApproval)
	} else if liveWorking > 0 {
		ledCol = p.Orange
		statusText = fmt.Sprintf("%d 干活中", liveWorking)
	}

	ui.Row(c).
		Key("l2d-companion-micro-dock").
		Height(28).
		Padding(0, 8).
		Gap(5).
		AlignItems(ui.Center).
		Radius(99).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Children(func() {
			theme.StatusDot(c, ledCol, 6.5)
			ui.Text(c, statusText).FontSize(10.5).FontWeight(650).TextColor(p.Ink).SingleLine()

			if props.OnOpenStudio != nil {
				stBtn := ui.ButtonBase(c).
					Key("l2d-dock-studio").
					Height(20).
					Padding(0, 6).
					Radius(99).
					Center().
					Background(p.WellBg).
					Cursor(ui.CursorPointer).
					Label("打开工位大厅")
				if stBtn.Hovered() {
					stBtn.Background(p.OrangeSoft)
				}
				stBtn.Children(func() {
					ui.Text(c, "大厅").FontSize(10).FontWeight(650).TextColor(p.Orange).SingleLine()
				})
				if stBtn.Clicked() {
					props.OnOpenStudio()
				}
			}

			pauseLbl := "暂停"
			if paused {
				pauseLbl = "恢复"
			}
			pBtn := ui.ButtonBase(c).
				Key("l2d-dock-pause").
				Height(20).
				Padding(0, 6).
				Radius(99).
				Center().
				Background(p.WellBg).
				Cursor(ui.CursorPointer).
				Label(pauseLbl + "小剧场动效")
			if pBtn.Hovered() {
				pBtn.Background(p.CardHover)
			}
			pBtn.Children(func() {
				ui.Text(c, pauseLbl).FontSize(10).FontWeight(600).TextColor(p.Muted).SingleLine()
			})
			if pBtn.Clicked() {
				s.setPaused(props, !paused)
			}

			colBtn := ui.ButtonBase(c).
				Key("l2d-dock-collapse").
				Size(20, 20).
				Radius(99).
				Center().
				Cursor(ui.CursorPointer).
				Label("收起小剧场")
			if colBtn.Hovered() {
				colBtn.Background(p.CardHover)
			}
			colBtn.Children(func() {
				drawThemeIcon(c, "x", 11, p.Muted)
			})
			if colBtn.Clicked() {
				s.setCollapsed(props, true)
			}
		})
}

func (s *CompanionStage) renderMiniCard(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	actor companionActor,
	paused bool,
	now time.Time,
	cardW, cardTop float32,
) {
	isTreated := !s.treatAt.IsZero() && now.Sub(s.treatAt) >= 0 && now.Sub(s.treatAt) < treatHappyDuration &&
		(s.treatActorKey == "" || s.treatActorKey == actor.Key)
	effState := actor.State
	if isTreated {
		effState = StateHappy
	}
	stFg := companionStateColor(effState, p)
	stBg := companionStateSoftBg(effState, p)
	spec := SpecFor(actor.Character)

	card := ui.Column(c).
		Key("l2d-companion-mini-card").
		Absolute().
		Right(176).
		Top(cardTop).
		Width(cardW).
		Padding(11, 12).
		Gap(8).
		Radius(14).
		Background(p.CardBg).
		Border(1.5, p.Orange)

	card.Children(func() {
		// 1. Header: Bust Avatar + Name + Status Pill + Close
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).
				Size(36, 36).
				Radius(10).
				Background(p.WellBg).
				Border(1, p.Border).
				Center().
				Shrink(0).
				Children(func() {
					RenderRig(c, RigOptions{
						Key:       "l2d-card-bust-" + actor.Key,
						ActorKey:  actor.Key,
						Character: actor.Character,
						State:     effState,
						Framing:   FramingBust,
						Size:      34,
						Paused:    paused,
						FixedNow:  props.FixedNow,
					})
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, actor.Name).
					FontSize(12.5).
					FontWeight(700).
					TextColor(p.Ink).
					SingleLine().
					Ellipsis("…")
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Row(c).
						Padding(1, 6).
						Gap(4).
						AlignItems(ui.Center).
						Radius(99).
						Background(stBg).
						Shrink(0).
						Children(func() {
							theme.StatusDot(c, stFg, 5.5)
							ui.Text(c, companionStateLabel(effState)).FontSize(10).FontWeight(650).TextColor(stFg).SingleLine()
						})
					ui.Text(c, actor.AgentLabel+" · "+spec.ShortLabel).
						FontSize(10.5).
						TextColor(p.Muted).
						SingleLine().
						Ellipsis("…")
				})
			})

			closeBtn := ui.ButtonBase(c).
				Key("l2d-card-close").
				Size(24, 24).
				Radius(7).
				Center().
				Cursor(ui.CursorPointer).
				Label("收起小伙伴名片")
			if closeBtn.Hovered() {
				closeBtn.Background(p.CardHover)
			}
			closeBtn.Children(func() {
				drawThemeIcon(c, "x", 12, p.Muted)
			})
			if closeBtn.Clicked() {
				s.selectedActorKey = ""
			}
		})

		// Optional summary / role subtitle
		if actor.Summary != "" {
			ui.Text(c, actor.Summary).FontSize(11).TextColor(p.Muted).Wrap()
		}

		// 2. Quick Jump Actions Row (打开会话 / 查看工位大厅 / 查看子代理)
		hasJump := (!actor.IsCurrent && actor.SessionID != "" && actor.AgentID != "" && props.OnOpenSession != nil) ||
			props.OnOpenStudio != nil ||
			props.OnOpenSwarmPanel != nil
		if hasJump {
			ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
				if !actor.IsCurrent && actor.SessionID != "" && actor.AgentID != "" && props.OnOpenSession != nil {
					openBtn := cardPillBtn(c, p, "l2d-card-open-session", "external-link", "打开会话", true)
					if openBtn.Clicked() {
						props.OnOpenSession(actor.AgentID, actor.SessionID)
					}
				}
				if props.OnOpenStudio != nil {
					studioBtn := cardPillBtn(c, p, "l2d-card-open-studio", "layout-dashboard", "查看工位大厅", false)
					if studioBtn.Clicked() {
						props.OnOpenStudio()
					}
				}
				if props.OnOpenSwarmPanel != nil {
					swarmBtn := cardPillBtn(c, p, "l2d-card-open-swarm", "git-branch", "查看子代理", false)
					if swarmBtn.Clicked() {
						props.OnOpenSwarmPanel()
					}
				}
			})
		}

		// 3. 5-Character Skin Selector ("天降翼 / 小墨 / 云雀 / 柴宝 / 暖白")
		ui.Column(c).
			FillWidth().
			Padding(7, 0, 0, 0).
			Gap(5).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.Border).
			Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					drawThemeIcon(c, "palette", 11.5, p.Muted)
					ui.Text(c, "切换 Live2D 形象").FontSize(10.5).FontWeight(650).TextColor(p.Muted).SingleLine()
				})
				ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
					for _, cid := range AllCharacters {
						cid := cid
						sp := SpecFor(cid)
						active := actor.Character == cid
						chip := ui.ButtonBase(c).
							Key("l2d-skin-"+string(cid)).
							Height(24).
							Padding(0, 8).
							Radius(99).
							Center().
							Cursor(ui.CursorPointer).
							Label("切换形象 " + sp.ShortLabel).
							Checked(active).
							Shrink(0)
						if active {
							chip.Background(p.OrangeSoft).Border(1, p.Orange)
						} else if chip.Hovered() {
							chip.Background(p.CardHover).Border(1, p.BorderStrong)
						} else {
							chip.Background(p.CanvasBg).Border(1, p.Border)
						}
						chip.Children(func() {
							fg := p.Muted
							if active {
								fg = p.Orange
							}
							t := ui.Text(c, sp.ShortLabel).FontSize(10.5).TextColor(fg).SingleLine()
							if active {
								t.FontWeight(700)
							}
						})
						if chip.Clicked() {
							s.pickSkin(props, actor.Key, cid, now)
						}
					}
				})
			})

		// 4. 1-Click 投喂加餐 Row (5 treats switching sprite to happy + VFX for 4s)
		ui.Column(c).
			FillWidth().
			Padding(7, 0, 0, 0).
			Gap(5).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.Border).
			Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					drawThemeIcon(c, "coffee", 11.5, p.Muted)
					ui.Text(c, "投喂加餐").FontSize(10.5).FontWeight(650).TextColor(p.Muted).SingleLine()
				})
				ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
					for i, tr := range CompanionTreats {
						i, tr := i, tr
						tBtn := ui.ButtonBase(c).
							Key(fmt.Sprintf("l2d-treat-%d", i)).
							Height(24).
							Padding(0, 7).
							Radius(8).
							Center().
							Background(p.CanvasBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Label("投喂 " + tr.Label).
							Shrink(0)
						if tBtn.Hovered() {
							tBtn.Background(p.AmberSoft).Border(1, p.Amber)
						}
						tBtn.Children(func() {
							ui.Text(c, tr.Emoji+" "+tr.Label).FontSize(10.5).TextColor(p.Ink).SingleLine()
						})
						if tBtn.Clicked() {
							s.triggerTreat(c, actor.Key, tr, now)
						}
					}
				})
			})

		// 5. Mini Toolbar Footer: Pause/Resume, Enter 2.5D Studio Floor, Collapse stage
		ui.Row(c).
			FillWidth().
			Padding(7, 0, 0, 0).
			Gap(5).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.Border).
			Wrap().
			Children(func() {
				pauseTxt := "暂停动效"
				if paused {
					pauseTxt = "恢复动效"
				}
				pBtn := cardPillBtn(c, p, "l2d-card-pause", "clock", pauseTxt, false)
				if pBtn.Clicked() {
					s.setPaused(props, !paused)
				}

				if props.OnOpenStudio != nil {
					entBtn := cardPillBtn(c, p, "l2d-card-enter-studio", "sparkles", "进入工位大厅", true)
					if entBtn.Clicked() {
						props.OnOpenStudio()
					}
				}

				colBtn := cardPillBtn(c, p, "l2d-card-collapse", "panel-right-close", "收起小剧场", false)
				if colBtn.Clicked() {
					s.setCollapsed(props, true)
				}
			})
	})
}

func cardPillBtn(c *ui.Context, p theme.Palette, key, iconName, label string, accent bool) ui.Element {
	btn := ui.ButtonBase(c).
		Key(key).
		Height(25).
		Padding(0, 8).
		Gap(4).
		AlignItems(ui.Center).
		Radius(99).
		Cursor(ui.CursorPointer).
		Label(label).
		Shrink(0)
	if accent {
		btn.Background(p.OrangeSoft).Border(1, p.Orange)
	} else {
		btn.Background(p.CanvasBg).Border(1, p.Border)
	}
	if btn.Hovered() {
		if accent {
			btn.Background(p.OrangeSoft)
		} else {
			btn.Background(p.CardHover).Border(1, p.BorderStrong)
		}
	}
	fg := p.Ink
	if accent {
		fg = p.Orange
	}
	btn.Children(func() {
		drawThemeIcon(c, iconName, 11.5, fg)
		ui.Text(c, label).FontSize(10.5).FontWeight(650).TextColor(fg).SingleLine()
	})
	return btn
}

func drawThemeIcon(c *ui.Context, name string, size float32, col ui.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Image(c, svg).Size(size, size).TextColor(col).Shrink(0)
	}
}

func (s *CompanionStage) pickBubble(p theme.Palette, actor companionActor, isPoked, isTreated bool) (text string, fg, bg, border ui.Color) {
	idx := actorHash(actor.Key)
	if isTreated {
		return treatHappyQuip[idx%len(treatHappyQuip)], p.Orange, p.CardBg, p.Orange
	}
	if isPoked {
		cnt := s.pokeCounts[actor.Key]
		return pokeQuips[(idx+cnt)%len(pokeQuips)], p.Orange, p.CardBg, p.Orange
	}
	switch actor.State {
	case StateApproval:
		return approvalQuips[idx%len(approvalQuips)], p.Amber, p.CardBg, p.Amber
	case StateWorking:
		hint := strings.ToLower(actor.Role + " " + actor.Name)
		if strings.Contains(hint, "research") || strings.Contains(hint, "audit") || strings.Contains(hint, "review") || strings.Contains(hint, "调研") || strings.Contains(hint, "审查") {
			return researchQuips[idx%len(researchQuips)], p.Orange, p.CardBg, p.Orange
		}
		return workingQuips[idx%len(workingQuips)], p.Orange, p.CardBg, p.Orange
	default:
		return idleQuips[idx%len(idleQuips)], p.Ink, p.CardBg, p.Border
	}
}

func (s *CompanionStage) buildRoster(props CompanionProps) []companionActor {
	sess := props.Session
	curKey := "session:main"
	if sess.AgentID != "" || sess.ID != "" {
		curKey = "session:" + api.ScopeKey(sess.AgentID, sess.ID)
	}
	bossKind := resolveCompanionAgentKind(sess.AgentID, props.Agent, props.Agents)
	bossLabel := formatCompanionAgentLabel(bossKind, props.Agent)
	bossName := strings.TrimSpace(sess.Title)
	if bossName == "" {
		bossName = bossLabel
	}
	bossState := mapSessionStatusToMascot(sess.Status)

	boss := companionActor{
		Key:        curKey,
		Name:       bossName,
		Role:       "主控会话",
		Variant:    "boss",
		AgentID:    sess.AgentID,
		AgentKind:  bossKind,
		AgentLabel: bossLabel,
		SessionID:  sess.ID,
		State:      bossState,
		Summary:    strings.TrimSpace(sess.SelectedModel),
		IsCurrent:  true,
	}

	var extras []companionActor
	seenKeys := map[string]bool{curKey: true}
	seenSessionIDs := map[string]bool{}
	if sess.ID != "" {
		seenSessionIDs[sess.ID] = true
	}

	// 1. Actively working / waiting_approval Swarm members.
	if props.Swarm != nil && props.Swarm.Active {
		for idx, m := range props.Swarm.Members {
			st, active := mapActiveSwarmState(m.State)
			if !active {
				continue
			}
			mName := strings.TrimSpace(m.Name)
			if mName == "" {
				mName = fmt.Sprintf("Worker %d", idx+1)
			}
			mKey := fmt.Sprintf("swarm:%s:%d", mName, idx)
			if seenKeys[mKey] {
				continue
			}
			seenKeys[mKey] = true
			role := strings.TrimSpace(m.Role)
			if role == "" {
				role = "蜂群协作者"
			}
			extras = append(extras, companionActor{
				Key:        mKey,
				Name:       mName,
				Role:       role,
				Variant:    "worker",
				AgentID:    sess.AgentID,
				AgentKind:  bossKind,
				AgentLabel: bossLabel,
				State:      st,
				Summary:    strings.TrimSpace(m.Model),
			})
		}
	}

	// 2. Actively working / waiting_approval subagent tasks.
	for _, tk := range props.Tasks {
		st, active := mapActiveTaskState(tk.Status)
		if !active {
			continue
		}
		if tk.Kind != "subagent" && tk.Status != "running" && tk.Status != "waiting_approval" {
			continue
		}
		if sess.ID != "" && tk.SessionID != "" && tk.SessionID != sess.ID {
			continue
		}
		tKey := "task:" + tk.ID
		if seenKeys[tKey] {
			continue
		}
		seenKeys[tKey] = true
		agID := tk.AgentID
		if agID == "" {
			agID = sess.AgentID
		}
		kind := resolveCompanionAgentKind(agID, props.Agents[agID], props.Agents)
		name := strings.TrimSpace(tk.Title)
		if name == "" {
			name = "子代理"
		}
		summary := ""
		if len(tk.Logs) > 0 {
			summary = strings.TrimSpace(tk.Logs[len(tk.Logs)-1].Text)
		}
		extras = append(extras, companionActor{
			Key:        tKey,
			Name:       name,
			Role:       "子代理",
			Variant:    "worker",
			AgentID:    agID,
			AgentKind:  kind,
			AgentLabel: formatCompanionAgentLabel(kind, props.Agents[agID]),
			SessionID:  tk.TargetID,
			State:      st,
			Summary:    companionShortName(summary, 52),
		})
	}

	// 3. Actively working / waiting_approval child sessions or same-project peer sessions.
	curWS := normWorkspace(sess.WorktreeRootWorkspace)
	if curWS == "" {
		curWS = normWorkspace(sess.Workspace)
	}
	curProj := strings.ToLower(strings.TrimSpace(sess.ProjectName))

	var peerSessions []api.Session
	for _, other := range props.AllSessions {
		if other.Archived {
			continue
		}
		if other.ID != "" && seenSessionIDs[other.ID] {
			continue
		}
		if other.Status != "running" && other.Status != "waiting_approval" {
			continue
		}
		isChild := sess.ID != "" && other.ParentSessionID == sess.ID
		otherWS := normWorkspace(other.WorktreeRootWorkspace)
		if otherWS == "" {
			otherWS = normWorkspace(other.Workspace)
		}
		otherProj := strings.ToLower(strings.TrimSpace(other.ProjectName))
		sameProject := (curWS != "" && otherWS == curWS) || (curProj != "" && otherProj == curProj)
		if !isChild && !sameProject {
			continue
		}
		peerSessions = append(peerSessions, other)
	}
	sort.Slice(peerSessions, func(i, j int) bool {
		if peerSessions[i].Status != peerSessions[j].Status {
			return peerSessions[i].Status == "waiting_approval"
		}
		if peerSessions[i].UpdatedAt != peerSessions[j].UpdatedAt {
			return peerSessions[i].UpdatedAt > peerSessions[j].UpdatedAt
		}
		return peerSessions[i].ID < peerSessions[j].ID
	})
	for _, other := range peerSessions {
		oKey := "session:" + api.ScopeKey(other.AgentID, other.ID)
		if seenKeys[oKey] {
			continue
		}
		seenKeys[oKey] = true
		seenSessionIDs[other.ID] = true
		kind := resolveCompanionAgentKind(other.AgentID, props.Agents[other.AgentID], props.Agents)
		variant := "peer"
		role := "同项目会话"
		if sess.ID != "" && other.ParentSessionID == sess.ID {
			variant = "worker"
			role = "子会话"
		}
		name := strings.TrimSpace(other.Title)
		if name == "" {
			name = other.ID
		}
		extras = append(extras, companionActor{
			Key:        oKey,
			Name:       name,
			Role:       role,
			Variant:    variant,
			AgentID:    other.AgentID,
			AgentKind:  kind,
			AgentLabel: formatCompanionAgentLabel(kind, props.Agents[other.AgentID]),
			SessionID:  other.ID,
			State:      mapSessionStatusToMascot(other.Status),
			Summary:    strings.TrimSpace(other.SelectedModel),
		})
	}

	// Prioritize waiting_approval before working, then cap active extras to 3 (max 4 total).
	sort.SliceStable(extras, func(i, j int) bool {
		pi := companionStateRank(extras[i].State)
		pj := companionStateRank(extras[j].State)
		return pi < pj
	})
	if len(extras) > 3 {
		extras = extras[:3]
	}

	roster := make([]companionActor, 0, 1+len(extras))
	roster = append(roster, boss)
	roster = append(roster, extras...)

	// Assign distinct Live2D characters across the active roster while respecting skin overrides.
	seeds := make([]ActorSeed, len(roster))
	for i, a := range roster {
		seeds[i] = ActorSeed{
			Key:       a.Key,
			Name:      a.Name,
			Role:      a.Role,
			AgentKind: a.AgentKind,
			IsBoss:    a.Variant == "boss",
		}
	}
	assigned := AssignDistinctCharacters(seeds, s.mergedSkins(props))
	for i := range roster {
		roster[i].Character = assigned[roster[i].Key]
	}
	return roster
}

func mapSessionStatusToMascot(status string) MascotState {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "waiting_approval":
		return StateApproval
	case "running":
		return StateWorking
	default:
		return StateIdle
	}
}

func mapActiveSwarmState(st string) (MascotState, bool) {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "waiting_approval", "approval":
		return StateApproval, true
	case "working", "running":
		return StateWorking, true
	default:
		return StateIdle, false
	}
}

func mapActiveTaskState(st string) (MascotState, bool) {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "waiting_approval":
		return StateApproval, true
	case "running", "pending":
		return StateWorking, true
	default:
		return StateIdle, false
	}
}

func companionStateRank(st MascotState) int {
	switch st {
	case StateApproval:
		return 0
	case StateWorking:
		return 1
	default:
		return 2
	}
}

func companionStateLabel(st MascotState) string {
	switch st {
	case StateWorking:
		return "干活中"
	case StateApproval:
		return "待审批"
	case StateHappy:
		return "开心ing"
	default:
		return "待命"
	}
}

func companionStateColor(st MascotState, p theme.Palette) ui.Color {
	switch st {
	case StateWorking:
		return p.Orange
	case StateApproval:
		return p.Amber
	case StateHappy:
		return p.Orange
	default:
		return p.Emerald
	}
}

func companionStateSoftBg(st MascotState, p theme.Palette) ui.Color {
	switch st {
	case StateWorking, StateHappy:
		return p.OrangeSoft
	case StateApproval:
		return p.AmberSoft
	default:
		return p.EmeraldSoft
	}
}

func resolveCompanionAgentKind(agentID string, ag api.Agent, agents map[string]api.Agent) string {
	if strings.TrimSpace(ag.Kind) != "" {
		return strings.ToLower(strings.TrimSpace(ag.Kind))
	}
	if a2, ok := agents[agentID]; ok && strings.TrimSpace(a2.Kind) != "" {
		return strings.ToLower(strings.TrimSpace(a2.Kind))
	}
	low := strings.ToLower(strings.TrimSpace(agentID))
	switch {
	case strings.Contains(low, "antigravity") || strings.Contains(low, "agy"):
		return "antigravity"
	case strings.Contains(low, "codex"):
		return "codex"
	case strings.Contains(low, "hermes"):
		return "hermes"
	case strings.Contains(low, "grok"):
		return "grok"
	case strings.Contains(low, "claude"):
		return "claude"
	default:
		return "antigravity"
	}
}

func formatCompanionAgentLabel(kind string, ag api.Agent) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity", "antigravity-ssh":
		return "Antigravity"
	case "codex", "codex-ssh":
		return "Codex"
	case "hermes":
		return "Hermes"
	case "grok":
		return "Grok"
	case "claude":
		return "Claude"
	}
	if name := strings.TrimSpace(ag.Name); name != "" {
		return name
	}
	return "Agent"
}

func normWorkspace(raw string) string {
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/"))
}

func companionShortName(raw string, maxRunes int) string {
	r := []rune(strings.TrimSpace(raw))
	if len(r) <= maxRunes || maxRunes <= 1 {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}
