package live2d

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	// MinStageWidth is the minimum chat canvas width required to mount the floating companion stage
	// (matches agentCollabStage.css `@container workbench (min-width: 1080px)` 1:1).
	MinStageWidth float32 = 1080
	// composerReserveBottom keeps companions in narrow corridors and floating cards clear of the bottom composer.
	composerReserveBottom float32 = 156
	// headerReserveTop keeps companions clear of the 60px chat header.
	headerReserveTop float32 = 72
	// actorSepPad is the minimum personal-space gap between companion bounding boxes.
	actorSepPad float32 = 12
	// dragStartThreshold is the pointer travel in DIPs before a press becomes a drag (preserves clicks).
	dragStartThreshold float64 = 4
	// treatHappyDuration controls how long a dropped treat attracts & excites companions.
	treatHappyDuration = 4 * time.Second
	// pokeQuipDuration controls how long a poke quip stays visible.
	pokeQuipDuration = 2200 * time.Millisecond
	// landQuipDuration controls how long a drag-landing quip stays visible.
	landQuipDuration = 1600 * time.Millisecond
	// spinQuipDuration controls how long a double-click spin quip stays visible.
	spinQuipDuration = 1100 * time.Millisecond
	// staleCompanionMaxAge caps ephemeral children and tasks to recent 24h activity.
	staleCompanionMaxAge = 24 * time.Hour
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
	workingQuips    = []string{"狂敲键盘中…", "思路通了⚡", "认真干活ing", "马上搞定!", "查源码中…", "编译冲呀🚀"}
	researchQuips   = []string{"翻资料ing…", "找到线索了!", "火速调研中", "拆解细节中…"}
	approvalQuips   = []string{"老板批一下🙋", "等您点头~", "快来看我!"}
	idleQuips       = []string{"伸个懒腰~", "遛个弯儿🐾", "等老板派活~", "巡逻中👀", "喝口水润喉💧", "脑洞充电中🔋"}
	pokeQuips       = []string{"别戳啦在写了!", "给加鸡腿吗🍗", "摸头效率+50%✨", "嘿嘿干嘛呀", "收到老板🫡"}
	dragQuips       = []string{"哎呀起飞啦", "老板轻点拎~", "高空巡检中", "我要降落哪呀?"}
	landQuips       = []string{"安全着陆!", "稳稳站住~", "新位置不错!"}
	spinQuips       = []string{"原地转圈圈!", "芜湖起飞!!✨", "快乐加倍!"}
	treatChaseQuips = []string{"有加餐!!", "冲鸭抢零食💨", "我的我的!", "好香呀✨"}
	treatHappyQuip  = []string{"满血复活☕", "好好吃!!✨", "动力+100%⚡", "谢谢老板❤️"}
)

// CompanionProps passes reactive chat session context and callbacks into CompanionStage.Render.
type CompanionProps struct {
	Session     api.Session
	Agent       api.Agent
	Agents      map[string]api.Agent
	Tasks       []api.Task
	Swarm       *api.SessionSwarm
	AllSessions map[string]api.Session

	AvailW   float32
	AvailH   float32
	ReadingW float32 // actual chat reading column width; falls back to theme.ReadingWidth(AvailW) when <= 0

	Collapsed bool
	Paused    bool
	Skins     map[string]string

	// Optional scroll/cache hints from the host view:
	// - DataVersion / SwarmVersion let CompanionStage reuse its computed roster across
	//   scroll & animation frames instead of rescanning AllSessions every frame.
	// - Scrolling temporarily suspends roaming timers and rig frame rates (and caches
	//   the mascot bitmaps) while the user actively scrolls the chat transcript, without
	//   changing the user-visible Paused toggle state.
	DataVersion  uint64
	SwarmVersion uint64
	Scrolling    bool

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
	Key         string
	Name        string
	Role        string
	Variant     string // "boss" | "worker" | "peer"
	AgentID     string
	AgentKind   string
	AgentLabel  string
	SessionID   string
	State       MascotState
	Summary     string
	IsCurrent   bool
	Character   CharacterID
	BtnKey      string
	BtnLabel    string
	RigKey      string
	DisplayName string
}

type stageGeometry struct {
	W            float32
	H            float32
	ContentLeft  float32
	ContentRight float32
}

type roamZone struct {
	Side  string // "right" | "left"
	MinX  float32
	MaxX  float32
	MinY  float32
	MaxY  float32
	Clear bool
}

type roamBody struct {
	X             float32
	Y             float32
	TargetX       float32
	TargetY       float32
	Speed         float32
	Facing        int // -1 faces left, 1 faces right
	Moving        bool
	WaitSec       float64
	HomeReturnSec float64
	Dragging      bool
	ZoneSide      string // "right" | "left"
	PinnedSide    string // "" | "right" | "left"
	Initialized   bool

	dragPendingX float32
	dragPendingY float32

	// Reactive MyGo 1.0 signals keeping companion figures mounted across drags & roaming ticks.
	posSig    *ui.Signal[ui.Point]
	visualRev *ui.Signal[uint64]
}

func (b *roamBody) ensureSignals() {
	if b == nil {
		return
	}
	if b.posSig == nil {
		b.posSig = ui.NewSignal(ui.Point{X: b.X, Y: b.Y}).OwnedWrite()
	}
	if b.visualRev == nil {
		b.visualRev = ui.NewSignal[uint64](0).OwnedWrite()
	}
}

func (b *roamBody) syncPos() {
	if b == nil {
		return
	}
	b.ensureSignals()
	b.posSig.Set(ui.Point{X: b.X, Y: b.Y})
}

func (b *roamBody) bumpVisual() {
	if b == nil {
		return
	}
	b.ensureSignals()
	b.visualRev.Set(b.visualRev.Peek() + 1)
}

type droppedTreat struct {
	Emoji string
	Label string
	X     float32
	Y     float32
	At    time.Time
}

type actorRectSlot struct {
	ID     string
	X      float32
	Y      float32
	W      float32
	H      float32
	Bounds roamZone
	Locked bool
}

type occupiedBox struct {
	X float32
	Y float32
	W float32
	H float32
}

// CompanionStage owns transient UI interaction and free-roaming physics state for the
// Chat floating Live2D companion stage ("工位小剧场", 1:1 with AgentCollabStage.tsx).
type CompanionStage struct {
	selectedActorKey string
	pokedActorKey    string
	pokedAt          time.Time
	pokeCounts       map[string]int

	landedActorKey   string
	landedAt         time.Time
	spinningActorKey string
	spinningAt       time.Time

	treatActorKey string
	treatAt       time.Time
	treatEmoji    string
	treatLabel    string
	droppedTreat  *droppedTreat

	bodies     map[string]*roamBody
	lastStepAt time.Time
	rngState   uint64

	localSkins     map[string]string
	localSkinsVer  uint64
	localCollapsed bool
	localPaused    bool

	// Cached roster & roam sync state to keep active chat scrolling O(1) and zero-alloc.
	rosterCacheValid   bool
	rosterCacheVer     uint64
	rosterCacheSwarm   uint64
	rosterCacheSkinVer uint64
	rosterCacheSessKey string
	rosterCacheFixed   bool
	rosterCacheBuildNo uint64
	cachedRoster       []companionActor
	cachedLiveWorking  int
	cachedLiveApproval int

	lastSyncGeom      stageGeometry
	lastSyncRosterNo  uint64
	lastSyncBodyCount int

	dockStatusWorking  int
	dockStatusApproval int
	dockStatusText     string

	// MyGo 1.0 fine-grained reactive triggers (structural stage, mini-card, dropped treat).
	rev      *state.LocalRev
	cardRev  *ui.Signal[uint64]
	treatRev *ui.Signal[uint64]
}

// NewCompanionStage constructs a CompanionStage with initialized maps.
func NewCompanionStage() *CompanionStage {
	s := &CompanionStage{
		pokeCounts: make(map[string]int),
		bodies:     make(map[string]*roamBody),
		localSkins: make(map[string]string),
		rngState:   0x9e3779b97f4a7c15,
	}
	s.ensureMaps()
	return s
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
	if s.cardRev != nil {
		s.bumpCardRev()
	}
}

func (s *CompanionStage) ensureMaps() {
	if s.pokeCounts == nil {
		s.pokeCounts = make(map[string]int)
	}
	if s.bodies == nil {
		s.bodies = make(map[string]*roamBody)
	}
	if s.localSkins == nil {
		s.localSkins = make(map[string]string)
	}
	if s.rngState == 0 {
		s.rngState = 0x9e3779b97f4a7c15
	}
	if s.rev == nil {
		s.rev = state.NewLocalRev()
	}
	if s.cardRev == nil {
		s.cardRev = ui.NewSignal[uint64](0).OwnedWrite()
	}
	if s.treatRev == nil {
		s.treatRev = ui.NewSignal[uint64](0).OwnedWrite()
	}
}

func (s *CompanionStage) bumpCardRev() {
	s.ensureMaps()
	s.cardRev.Set(s.cardRev.Peek() + 1)
}

func (s *CompanionStage) bumpTreatRev() {
	s.ensureMaps()
	s.treatRev.Set(s.treatRev.Peek() + 1)
}

func (s *CompanionStage) bumpAllBodies() {
	for _, b := range s.bodies {
		if b != nil {
			b.syncPos()
			b.bumpVisual()
		}
	}
}

func (s *CompanionStage) randFloat64() float64 {
	// Lightweight race-free xorshift64* PRNG in [0, 1).
	x := s.rngState
	if x == 0 {
		x = 0x9e3779b97f4a7c15
	}
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	s.rngState = x
	return float64((x*0x2545F4914F6CDD1D)>>11) / float64(uint64(1)<<53)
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
	s.ensureMaps()
	s.localCollapsed = next
	if next {
		s.selectedActorKey = ""
		s.lastStepAt = time.Time{}
	}
	if props.OnToggleCollapsed != nil {
		props.OnToggleCollapsed(next)
	}
	s.rev.Bump()
}

func (s *CompanionStage) setPaused(props CompanionProps, next bool) {
	s.ensureMaps()
	s.localPaused = next
	if next {
		s.lastStepAt = time.Time{}
	}
	if props.OnTogglePaused != nil {
		props.OnTogglePaused(next)
	}
	s.rev.Bump()
}

func (s *CompanionStage) pickSkin(props CompanionProps, actorKey string, charID CharacterID, now time.Time) {
	s.ensureMaps()
	s.localSkins[actorKey] = string(charID)
	s.localSkinsVer++
	s.rosterCacheValid = false
	s.pokedActorKey = actorKey
	s.pokedAt = now
	if props.OnPickSkin != nil {
		props.OnPickSkin(actorKey, string(charID))
	}
	s.rev.Bump()
}

func (s *CompanionStage) triggerTreat(c *ui.Context, actorKey string, tr CompanionTreat, geom stageGeometry, now time.Time, allowTimer bool) {
	s.ensureMaps()
	s.treatActorKey = ""
	s.treatAt = now
	s.treatEmoji = tr.Emoji
	s.treatLabel = tr.Label

	right, left := computeWhitespaceZones(geom, 56, 56)
	zone := right
	if b := s.bodies[actorKey]; b != nil && b.ZoneSide == "left" && left != nil {
		zone = *left
	} else if !right.Clear && left != nil {
		zone = *left
	}
	spanX := max(float32(1), zone.MaxX-zone.MinX)
	spanY := max(float32(1), zone.MaxY-zone.MinY-48)
	tx := zone.MinX + float32(s.randFloat64())*spanX + 28
	ty := zone.MinY + 24 + float32(s.randFloat64())*spanY + 28
	s.droppedTreat = &droppedTreat{
		Emoji: tr.Emoji,
		Label: tr.Label,
		X:     tx,
		Y:     ty,
		At:    now,
	}
	s.bumpTreatRev()
	s.bumpCardRev()
	s.bumpAllBodies()

	if allowTimer && c != nil {
		c.After(treatHappyDuration+80*time.Millisecond, func() {
			s.bumpTreatRev()
			s.bumpCardRev()
			s.bumpAllBodies()
		})
	}
}

func computeStageGeometry(availW, availH, readingW float32) stageGeometry {
	if readingW <= 0 {
		readingW = theme.ReadingWidth(availW)
	}
	if readingW > availW-24 {
		readingW = max(float32(0), availW-24)
	}
	contentLeft := max(float32(12), (availW-readingW)*0.5)
	contentRight := min(availW-12, contentLeft+readingW)
	return stageGeometry{
		W:            availW,
		H:            availH,
		ContentLeft:  contentLeft,
		ContentRight: contentRight,
	}
}

func actorFigureSize(variant string, availH float32) (figSize, boxW, boxH float32) {
	compact := availH > 0 && availH < 640
	switch variant {
	case "boss":
		figSize = 118
		if compact {
			figSize = 104
		}
		boxW = 152
		boxH = figSize + 42
	case "peer":
		figSize = 94
		if compact {
			figSize = 80
		}
		boxW = 142
		boxH = figSize + 42
	default: // worker
		figSize = 98
		if compact {
			figSize = 84
		}
		boxW = 144
		boxH = figSize + 42
	}
	return figSize, boxW, boxH
}

func computeWhitespaceZones(geom stageGeometry, boxW, boxH float32) (right roamZone, left *roamZone) {
	minY := headerReserveTop
	maxY := max(minY+18, geom.H-boxH-68)

	rightMinX := geom.ContentRight + 10
	rightMaxX := geom.W - boxW - 12
	rightClear := rightMaxX >= rightMinX

	if rightClear {
		right = roamZone{
			Side:  "right",
			MinX:  rightMinX,
			MaxX:  rightMaxX,
			MinY:  minY,
			MaxY:  maxY,
			Clear: true,
		}
	} else {
		corridorMinX := max(float32(10), geom.W-boxW-16)
		corridorMaxX := max(float32(10), geom.W-boxW-10)
		if corridorMaxX < corridorMinX {
			corridorMaxX = corridorMinX
		}
		corridorMaxY := max(minY+12, min(maxY, geom.H-composerReserveBottom-boxH-8))
		right = roamZone{
			Side:  "right",
			MinX:  corridorMinX,
			MaxX:  corridorMaxX,
			MinY:  minY,
			MaxY:  corridorMaxY,
			Clear: false,
		}
	}

	leftMinX := float32(12)
	leftMaxX := geom.ContentLeft - boxW - 10
	if leftMaxX >= leftMinX {
		lz := roamZone{
			Side:  "left",
			MinX:  leftMinX,
			MaxX:  leftMaxX,
			MinY:  minY,
			MaxY:  maxY,
			Clear: true,
		}
		left = &lz
	}
	return right, left
}

func chooseZoneForActor(geom stageGeometry, boxW, boxH float32, idx int, pinnedSide string) roamZone {
	right, left := computeWhitespaceZones(geom, boxW, boxH)
	if pinnedSide == "left" && left != nil {
		return *left
	}
	if pinnedSide == "right" && right.Clear {
		return right
	}
	if right.Clear {
		// Boss (idx 0) starts in right whitespace; balance 2nd+ odd companions into left whitespace.
		if left != nil && idx%2 == 1 {
			return *left
		}
		return right
	}
	if left != nil {
		return *left
	}
	return right
}

func isInsideZone(x, y float32, zone roamZone, pad float32) bool {
	return x >= zone.MinX-pad &&
		x <= zone.MaxX+pad &&
		y >= zone.MinY-pad &&
		y <= zone.MaxY+pad
}

func boxesOverlap(ax, ay, aw, ah, bx, by, bw, bh, pad float32) bool {
	dx := float32(math.Abs(float64((ax + aw*0.5) - (bx + bw*0.5))))
	dy := float32(math.Abs(float64((ay + ah*0.5) - (by + bh*0.5))))
	return dx < (aw+bw)*0.5+pad && dy < (ah+bh)*0.5+pad
}

// resolveActorOverlaps performs multi-pass AABB relaxation so companions never overlap
// while remaining strictly inside their allowed bounds.
func resolveActorOverlaps(slots []actorRectSlot, passes int, pad, maxStep float32) {
	for pass := 0; pass < passes; pass++ {
		movedAny := false
		for i := 0; i < len(slots); i++ {
			for j := i + 1; j < len(slots); j++ {
				a := &slots[i]
				b := &slots[j]
				if a.Locked && b.Locked {
					continue
				}
				dx := (a.X + a.W*0.5) - (b.X + b.W*0.5)
				dy := (a.Y + a.H*0.5) - (b.Y + b.H*0.5)
				reqX := (a.W+b.W)*0.5 + pad
				reqY := (a.H+b.H)*0.5 + pad
				penX := reqX - float32(math.Abs(float64(dx)))
				penY := reqY - float32(math.Abs(float64(dy)))
				if penX <= 0 || penY <= 0 {
					continue
				}
				movedAny = true

				combinedSpanX := max(a.Bounds.MaxX, b.Bounds.MaxX) - min(a.Bounds.MinX, b.Bounds.MinX)
				canFitSideBySide := combinedSpanX >= reqX*0.92
				pushVertically := !canFitSideBySide || penY <= penX

				weightA := float32(0.5)
				weightB := float32(0.5)
				if a.Locked {
					weightA, weightB = 0, 1
				} else if b.Locked {
					weightA, weightB = 1, 0
				}

				if pushVertically {
					dir := float32(1)
					if dy < 0 || (dy == 0 && i < j) {
						dir = -1
					}
					totalPush := min(penY+1, maxStep)
					nextAY := a.Y + dir*totalPush*weightA
					nextBY := b.Y - dir*totalPush*weightB
					clampedAY := clamp32(nextAY, a.Bounds.MinY, a.Bounds.MaxY)
					clampedBY := clamp32(nextBY, b.Bounds.MinY, b.Bounds.MaxY)
					remA := nextAY - clampedAY
					remB := nextBY - clampedBY
					if !a.Locked {
						a.Y = clamp32(clampedAY-remB, a.Bounds.MinY, a.Bounds.MaxY)
					} else {
						a.Y = clampedAY
					}
					if !b.Locked {
						b.Y = clamp32(clampedBY-remA, b.Bounds.MinY, b.Bounds.MaxY)
					} else {
						b.Y = clampedBY
					}
				} else {
					dir := float32(1)
					if dx < 0 || (dx == 0 && i < j) {
						dir = -1
					}
					totalPush := min(penX+1, maxStep)
					nextAX := a.X + dir*totalPush*weightA
					nextBX := b.X - dir*totalPush*weightB
					clampedAX := clamp32(nextAX, a.Bounds.MinX, a.Bounds.MaxX)
					clampedBX := clamp32(nextBX, b.Bounds.MinX, b.Bounds.MaxX)
					remA := nextAX - clampedAX
					remB := nextBX - clampedBX
					if !a.Locked {
						a.X = clamp32(clampedAX-remB, a.Bounds.MinX, a.Bounds.MaxX)
					} else {
						a.X = clampedAX
					}
					if !b.Locked {
						b.X = clamp32(clampedBX-remA, b.Bounds.MinX, b.Bounds.MaxX)
					} else {
						b.X = clampedBX
					}
				}
			}
		}
		if !movedAny {
			break
		}
	}
}

func (s *CompanionStage) pickClearWaypoint(bounds roamZone, boxW, boxH, currentX, currentY float32, obstacles []occupiedBox) (float32, float32) {
	spanX := max(float32(0), bounds.MaxX-bounds.MinX)
	spanY := max(float32(0), bounds.MaxY-bounds.MinY)
	pad := actorSepPad + 8

	bestX := bounds.MinX + spanX*0.5
	bestY := bounds.MinY + spanY*0.5
	bestScore := math.Inf(-1)

	evaluate := func(x, y float32) {
		minClearance := math.Inf(1)
		overlapsAny := false
		for _, obs := range obstacles {
			dx := math.Abs(float64((x + boxW*0.5) - (obs.X + obs.W*0.5)))
			dy := math.Abs(float64((y + boxH*0.5) - (obs.Y + obs.H*0.5)))
			gapX := dx - float64((boxW+obs.W)*0.5+pad)
			gapY := dy - float64((boxH+obs.H)*0.5+pad)
			sep := max(gapX, gapY)
			if gapX < 0 && gapY < 0 {
				overlapsAny = true
			}
			if sep < minClearance {
				minClearance = sep
			}
		}
		moveDist := math.Hypot(float64(x-currentX), float64(y-currentY))
		distBonus := moveDist * 0.35
		if moveDist >= 56 {
			distBonus = 24
		}
		clearance := minClearance
		if math.IsInf(clearance, 1) || clearance > 160 {
			clearance = 160
		}
		score := clearance + distBonus
		if overlapsAny {
			score -= 10000
		}
		if score > bestScore {
			bestScore = score
			bestX, bestY = x, y
		}
	}

	// Playful random samples across the entire X & Y span of the open whitespace zone.
	for attempt := 0; attempt < 24; attempt++ {
		evaluate(
			bounds.MinX+float32(s.randFloat64())*spanX,
			bounds.MinY+float32(s.randFloat64())*spanY,
		)
	}
	// Structured fallback grid guarantees clear slots even in tight corridors.
	const rows = 6
	cols := 1
	if spanX > 60 {
		cols = 3
	}
	for r := 0; r < rows; r++ {
		fy := float32(r) / float32(rows-1)
		for col := 0; col < cols; col++ {
			fx := float32(0.5)
			if cols > 1 {
				fx = float32(col) / float32(cols-1)
			}
			evaluate(bounds.MinX+spanX*fx, bounds.MinY+spanY*fy)
		}
	}
	return bestX, bestY
}

func (s *CompanionStage) collectOtherObstacles(roster []companionActor, geom stageGeometry, selfKey string, includeTargets bool) []occupiedBox {
	obstacles := make([]occupiedBox, 0, len(roster)*2)
	for _, a := range roster {
		if a.Key == selfKey {
			continue
		}
		other := s.bodies[a.Key]
		if other == nil || !other.Initialized {
			continue
		}
		_, w, h := actorFigureSize(a.Variant, geom.H)
		obstacles = append(obstacles, occupiedBox{X: other.X, Y: other.Y, W: w, H: h})
		if includeTargets && math.Hypot(float64(other.TargetX-other.X), float64(other.TargetY-other.Y)) > 12 {
			obstacles = append(obstacles, occupiedBox{X: other.TargetX, Y: other.TargetY, W: w, H: h})
		}
	}
	return obstacles
}

func speedForActor(actor companionActor) float32 {
	h := actorHash(actor.Key) % 9
	if actor.State == StateWorking || actor.State == StateApproval {
		return float32(46 + h) // 46..54 px/s
	}
	return float32(36 + h) // 36..44 px/s
}

func (s *CompanionStage) syncRoamBodies(roster []companionActor, geom stageGeometry) {
	s.ensureMaps()
	activeKeys := make(map[string]bool, len(roster))
	for _, a := range roster {
		activeKeys[a.Key] = true
	}
	for k := range s.bodies {
		if !activeKeys[k] {
			delete(s.bodies, k)
		}
	}

	// Precompute intended side counts so companions spread organically across each whitespace margin.
	zoneByIdx := make([]roamZone, len(roster))
	sideTotals := map[string]int{}
	sideRank := make([]int, len(roster))
	for i, a := range roster {
		_, boxW, boxH := actorFigureSize(a.Variant, geom.H)
		pinned := ""
		if b := s.bodies[a.Key]; b != nil {
			pinned = b.PinnedSide
		}
		z := chooseZoneForActor(geom, boxW, boxH, i, pinned)
		zoneByIdx[i] = z
		sideRank[i] = sideTotals[z.Side]
		sideTotals[z.Side]++
	}

	layoutSlots := make([]actorRectSlot, 0, len(roster))
	for i, a := range roster {
		_, boxW, boxH := actorFigureSize(a.Variant, geom.H)
		zone := zoneByIdx[i]
		body := s.bodies[a.Key]
		spd := speedForActor(a)

		if body == nil || !body.Initialized {
			obs := s.collectOtherObstacles(roster, geom, a.Key, false)
			totalOnSide := max(1, sideTotals[zone.Side])
			rankOnSide := sideRank[i]
			var fracY float32
			if totalOnSide == 1 {
				if zone.Side == "left" {
					fracY = 0.42
				} else {
					fracY = 0.28
				}
			} else {
				fracY = 0.10 + (float32(rankOnSide)/float32(totalOnSide-1))*0.72
			}
			// Stagger horizontally across the open whitespace rather than aligning in a rigid rail.
			var staggerX float32
			switch {
			case totalOnSide == 1 && zone.Side == "right":
				staggerX = 0.54
			case totalOnSide == 1 && zone.Side == "left":
				staggerX = 0.44
			case rankOnSide%2 == 0:
				staggerX = 0.70
			default:
				staggerX = 0.22
			}
			initX := zone.MinX + (zone.MaxX-zone.MinX)*staggerX
			initY := zone.MinY + (zone.MaxY-zone.MinY)*fracY
			for _, o := range obs {
				if boxesOverlap(initX, initY, boxW, boxH, o.X, o.Y, o.W, o.H, actorSepPad) {
					initX, initY = s.pickClearWaypoint(zone, boxW, boxH, initX, initY, obs)
					break
				}
			}
			wpX, wpY := s.pickClearWaypoint(zone, boxW, boxH, initX, initY, obs)
			facing := 1
			if zone.Side == "right" {
				facing = -1
			}
			body = &roamBody{
				X:           initX,
				Y:           initY,
				TargetX:     wpX,
				TargetY:     wpY,
				Speed:       spd,
				Facing:      facing,
				Moving:      false,
				WaitSec:     0.85 + float64(i%3)*0.65,
				ZoneSide:    zone.Side,
				Initialized: true,
			}
			s.bodies[a.Key] = body
		} else {
			body.Speed = spd
			body.ZoneSide = zone.Side
			if !body.Dragging {
				if body.HomeReturnSec == 0 && !isInsideZone(body.X, body.Y, zone, 22) {
					relY := clamp32((body.Y-zone.MinY)/max(float32(1), zone.MaxY-zone.MinY), 0, 1)
					staggerX := float32(0.5)
					if sideTotals[zone.Side] > 1 {
						if sideRank[i]%2 == 0 {
							staggerX = 0.68
						} else {
							staggerX = 0.24
						}
					}
					body.X = zone.MinX + (zone.MaxX-zone.MinX)*staggerX
					body.Y = zone.MinY + (zone.MaxY-zone.MinY)*relY
					obs := s.collectOtherObstacles(roster, geom, a.Key, false)
					body.TargetX, body.TargetY = s.pickClearWaypoint(zone, boxW, boxH, body.X, body.Y, obs)
					if zone.Side == "right" {
						body.Facing = -1
					} else {
						body.Facing = 1
					}
				} else {
					body.X = clamp32(body.X, 8, max(8, geom.W-boxW-8))
					body.Y = clamp32(body.Y, headerReserveTop, max(headerReserveTop, geom.H-boxH-12))
				}
			}
		}

		stayInsideWhitespace := body.HomeReturnSec == 0 && isInsideZone(body.X, body.Y, zone, 22)
		bounds := zone
		if !stayInsideWhitespace {
			bounds = roamZone{
				Side: zone.Side,
				MinX: 8,
				MaxX: max(8, geom.W-boxW-8),
				MinY: headerReserveTop,
				MaxY: max(headerReserveTop, geom.H-boxH-12),
			}
		}
		layoutSlots = append(layoutSlots, actorRectSlot{
			ID:     a.Key,
			X:      body.X,
			Y:      body.Y,
			W:      boxW,
			H:      boxH,
			Bounds: bounds,
			Locked: body.Dragging,
		})
	}

	resolveActorOverlaps(layoutSlots, 12, actorSepPad, 1e6)
	for _, slot := range layoutSlots {
		if b := s.bodies[slot.ID]; b != nil && !b.Dragging {
			b.X = slot.X
			b.Y = slot.Y
		}
	}
}

func (s *CompanionStage) stepRoamPhysics(roster []companionActor, geom stageGeometry, now time.Time, paused bool) time.Duration {
	if paused || len(roster) == 0 {
		s.lastStepAt = time.Time{}
		for _, a := range roster {
			if b := s.bodies[a.Key]; b != nil && !b.Dragging {
				b.Moving = false
			}
		}
		return 0
	}

	if s.droppedTreat != nil && (now.Sub(s.droppedTreat.At) < 0 || now.Sub(s.droppedTreat.At) >= treatHappyDuration) {
		s.droppedTreat = nil
	}

	treatActive := s.droppedTreat != nil && now.Sub(s.droppedTreat.At) >= 0 && now.Sub(s.droppedTreat.At) < treatHappyDuration

	if s.lastStepAt.IsZero() {
		s.lastStepAt = now
		return s.computeNextWakeDelay(roster, treatActive)
	}
	rawDt := now.Sub(s.lastStepAt).Seconds()
	s.lastStepAt = now
	if rawDt <= 0 {
		return s.computeNextWakeDelay(roster, treatActive)
	}
	// Use full elapsed time (clamped to 10s) for idle wait / home-return countdowns
	// so adaptive sleep timers advance accurately, while clamping movement integration
	// to 50ms per tick so companions never teleport after a window sleep.
	timerDt := clamp64(rawDt, 0.001, 10.0)
	dt := min(timerDt, 0.05)

	liveSlots := make([]actorRectSlot, 0, len(roster))

	for i, a := range roster {
		body := s.bodies[a.Key]
		if body == nil {
			continue
		}
		_, boxW, boxH := actorFigureSize(a.Variant, geom.H)
		zone := chooseZoneForActor(geom, boxW, boxH, i, body.PinnedSide)
		body.ZoneSide = zone.Side

		stayInsideWhitespace := body.HomeReturnSec == 0 && isInsideZone(body.X, body.Y, zone, 22)
		bounds := zone
		if !stayInsideWhitespace {
			bounds = roamZone{
				Side: zone.Side,
				MinX: 8,
				MaxX: max(8, geom.W-boxW-8),
				MinY: headerReserveTop,
				MaxY: max(headerReserveTop, geom.H-boxH-64),
			}
		}

		if body.Dragging || s.selectedActorKey == a.Key {
			body.Moving = false
			liveSlots = append(liveSlots, actorRectSlot{
				ID:     a.Key,
				X:      body.X,
				Y:      body.Y,
				W:      boxW,
				H:      boxH,
				Bounds: bounds,
				Locked: true,
			})
			continue
		}

		if treatActive {
			angle := (float64(i) / float64(max(1, len(roster)))) * math.Pi * 2
			ringR := float32(4)
			if len(roster) > 1 {
				ringR = max(float32(78), boxW*0.60)
			}
			rawGoalX := s.droppedTreat.X - boxW*0.5 + float32(math.Cos(angle))*ringR
			rawGoalY := s.droppedTreat.Y - boxH*0.54 + float32(math.Sin(angle))*ringR*0.85
			var goalX float32
			if zone.Clear && isInsideZone(s.droppedTreat.X-boxW*0.5, s.droppedTreat.Y-boxH*0.5, zone, 48) {
				goalX = clamp32(rawGoalX, zone.MinX, zone.MaxX)
			} else {
				goalX = clamp32(rawGoalX, 8, max(8, geom.W-boxW-8))
			}
			goalY := clamp32(rawGoalY, zone.MinY, zone.MaxY)
			dx := float64(goalX - body.X)
			dy := float64(goalY - body.Y)
			dist := math.Hypot(dx, dy)
			if dist > 14 {
				const chaseSpeed = 108.0
				stepDist := min(dist, chaseSpeed*dt)
				body.X += float32((dx / dist) * stepDist)
				body.Y += float32((dy / dist) * stepDist)
				body.Moving = true
				if math.Abs(dx) > 2 {
					if dx < 0 {
						body.Facing = -1
					} else {
						body.Facing = 1
					}
				}
			} else {
				body.Moving = false
			}
		} else {
			if body.HomeReturnSec > 0 {
				body.HomeReturnSec = max(0, body.HomeReturnSec-timerDt)
				if body.HomeReturnSec == 0 {
					obs := s.collectOtherObstacles(roster, geom, a.Key, true)
					body.TargetX, body.TargetY = s.pickClearWaypoint(zone, boxW, boxH, body.X, body.Y, obs)
					body.WaitSec = 0
				}
			}

			if body.WaitSec > 0 {
				body.WaitSec = max(0, body.WaitSec-timerDt)
				body.Moving = false
				if body.WaitSec == 0 {
					obs := s.collectOtherObstacles(roster, geom, a.Key, true)
					body.TargetX, body.TargetY = s.pickClearWaypoint(zone, boxW, boxH, body.X, body.Y, obs)
				}
			} else {
				currentObstacles := s.collectOtherObstacles(roster, geom, a.Key, false)
				for _, obs := range currentObstacles {
					if boxesOverlap(body.TargetX, body.TargetY, boxW, boxH, obs.X, obs.Y, obs.W, obs.H, actorSepPad) {
						allObs := s.collectOtherObstacles(roster, geom, a.Key, true)
						body.TargetX, body.TargetY = s.pickClearWaypoint(zone, boxW, boxH, body.X, body.Y, allObs)
						break
					}
				}

				// Soft personal-space repulsion steering around buddies.
				var repX, repY float64
				steerPad := actorSepPad + 20
				for _, obs := range currentObstacles {
					cx := float64((body.X + boxW*0.5) - (obs.X + obs.W*0.5))
					cy := float64((body.Y + boxH*0.5) - (obs.Y + obs.H*0.5))
					reqX := float64((boxW+obs.W)*0.5 + steerPad)
					reqY := float64((boxH+obs.H)*0.5 + steerPad)
					penX := reqX - math.Abs(cx)
					penY := reqY - math.Abs(cy)
					if penX > 0 && penY > 0 {
						strength := min(1.0, min(penX/reqX, penY/reqY)*2.4)
						push := 46.0 * strength
						if penY <= penX {
							dir := 1.0
							if cy < 0 || (cy == 0 && i%2 == 0) {
								dir = -1.0
							}
							repY += dir * push
						} else {
							dir := 1.0
							if cx < 0 || (cx == 0 && i%2 == 0) {
								dir = -1.0
							}
							repX += dir * push
						}
					}
				}

				dx := float64(body.TargetX - body.X)
				dy := float64(body.TargetY - body.Y)
				dist := math.Hypot(dx, dy)
				if dist < 10 {
					body.Moving = false
					if a.State == StateWorking {
						body.WaitSec = 1.5 + s.randFloat64()*2.0
					} else {
						body.WaitSec = 2.4 + s.randFloat64()*3.1
					}
				} else {
					vx := (dx/dist)*float64(body.Speed) + repX
					vy := (dy/dist)*float64(body.Speed) + repY
					body.X = clamp32(body.X+float32(vx*dt), bounds.MinX, bounds.MaxX)
					body.Y = clamp32(body.Y+float32(vy*dt), bounds.MinY, bounds.MaxY)
					body.Moving = true
					if math.Abs(vx) > 3 {
						if vx < 0 {
							body.Facing = -1
						} else {
							body.Facing = 1
						}
					}
				}
			}
		}

		liveSlots = append(liveSlots, actorRectSlot{
			ID:     a.Key,
			X:      body.X,
			Y:      body.Y,
			W:      boxW,
			H:      boxH,
			Bounds: bounds,
			Locked: false,
		})
	}

	resolveActorOverlaps(liveSlots, 4, actorSepPad, max(float32(10), float32(220*dt)))
	for _, slot := range liveSlots {
		body := s.bodies[slot.ID]
		if body == nil {
			continue
		}
		shifted := math.Hypot(float64(slot.X-body.X), float64(slot.Y-body.Y))
		body.X = slot.X
		body.Y = slot.Y
		if !body.Dragging && s.selectedActorKey != slot.ID && shifted > 0.4 {
			body.Moving = true
		}
	}
	return s.computeNextWakeDelay(roster, treatActive)
}

func (s *CompanionStage) computeNextWakeDelay(roster []companionActor, treatActive bool) time.Duration {
	if treatActive {
		return 33 * time.Millisecond
	}
	minWaitSec := math.MaxFloat64
	for _, a := range roster {
		b := s.bodies[a.Key]
		if b == nil || b.Dragging || s.selectedActorKey == a.Key {
			continue
		}
		if b.Moving {
			// Gentle 20Hz stroll step (~1.8-2.2 px/step at 36-44 px/s) cuts full-workbench
			// layout rebuilds by 33% while keeping companion walking smooth.
			return 50 * time.Millisecond
		}
		if b.HomeReturnSec > 0 && b.HomeReturnSec < minWaitSec {
			minWaitSec = b.HomeReturnSec
		}
		if b.WaitSec > 0 && b.WaitSec < minWaitSec {
			minWaitSec = b.WaitSec
		}
		if b.WaitSec == 0 && b.HomeReturnSec == 0 {
			// Ready to begin walking on next step.
			return 50 * time.Millisecond
		}
	}
	if minWaitSec == math.MaxFloat64 {
		return 0
	}
	delay := time.Duration(minWaitSec * float64(time.Second))
	if delay < 120*time.Millisecond {
		delay = 120 * time.Millisecond
	}
	if delay > 5*time.Second {
		delay = 5 * time.Second
	}
	return delay
}

func (s *CompanionStage) finishActorDrag(
	c *ui.Context,
	actorKey string,
	body *roamBody,
	geom stageGeometry,
	boxW, boxH float32,
	now time.Time,
	allowTimer bool,
) {
	body.Dragging = false
	body.Moving = false
	body.WaitSec = 2.2

	right, left := computeWhitespaceZones(geom, boxW, boxH)
	inLeft := left != nil && isInsideZone(body.X, body.Y, *left, 16)
	inRight := right.Clear && isInsideZone(body.X, body.Y, right, 16)
	if inLeft {
		body.ZoneSide = "left"
		body.PinnedSide = "left"
		body.HomeReturnSec = 0
	} else if inRight {
		body.ZoneSide = "right"
		body.PinnedSide = "right"
		body.HomeReturnSec = 0
	} else {
		// Dropped over chat text -> chill for 5.5s then stroll back to nearest open whitespace.
		returnSide := "right"
		if left != nil && body.X+boxW*0.5 < geom.W*0.5 {
			returnSide = "left"
		}
		body.ZoneSide = returnSide
		body.PinnedSide = returnSide
		body.HomeReturnSec = 5.5
	}
	body.TargetX = body.X
	body.TargetY = body.Y

	s.landedActorKey = actorKey
	s.landedAt = now
	if allowTimer && c != nil {
		c.After(landQuipDuration+60*time.Millisecond, func() {
			body.bumpVisual()
		})
	}
}

// Render mounts the frameless free-roaming Live2D companion stage over ALL open whitespace
// (both left and right margins) of the chat canvas.
func (s *CompanionStage) Render(p theme.Palette, props CompanionProps) {
	c := ui.Current()
	if s == nil || c == nil {
		return
	}
	s.ensureMaps()
	s.rev.BindUIContext(c)

	sizeReader := c.Size()
	stageSizeMemo := ui.NewMemo(func() ui.Size {
		availW, availH := props.AvailW, props.AvailH
		if availW <= 0 || availH <= 0 {
			sz := sizeReader.Get()
			if availW <= 0 {
				availW = sz.Width
			}
			if availH <= 0 {
				availH = sz.Height
			}
		}
		return ui.Size{Width: availW, Height: availH}
	})

	ui.Dynamic(func() {
		_ = s.rev.Sig().Get()
		sz := stageSizeMemo.Get()
		availW, availH := sz.Width, sz.Height

		// Hide cleanly on narrow viewports so we never crowd chat messages or spend animation frames.
		if availW < MinStageWidth {
			return
		}

		now := s.now(c, props)
		collapsed := s.effectiveCollapsed(props)
		paused := s.effectivePaused(props)
		scrolling := props.Scrolling
		roster, liveWorking, liveApproval := s.resolveRosterCached(props, now)
		if len(roster) == 0 {
			return
		}

		// Collapsed mode: render ONLY a sleek Braun reopen pill tab (zero animation cost!).
		geom := computeStageGeometry(availW, availH, props.ReadingW)
		if collapsed {
			s.renderCollapsedReopenTab(p, props, geom, roster, liveWorking, liveApproval)
			return
		}

		// Only re-run full overlap-relaxation sync when roster, stage geometry, or body map changed.
		if s.needsRoamSync(roster, geom) {
			s.syncRoamBodies(roster, geom)
			s.lastSyncGeom = geom
			s.lastSyncRosterNo = s.rosterCacheBuildNo
			s.lastSyncBodyCount = len(s.bodies)
		}

		// Step autonomous roaming physics ONLY when live and not actively scrolling chat
		// (never in frozen FixedNow snapshot tests, and never fighting 60/120Hz scroll frames).
		var nextWake time.Duration
		if !paused && !scrolling && props.FixedNow.IsZero() {
			nextWake = s.stepRoamPhysics(roster, geom, now, false)
		} else {
			s.lastStepAt = time.Time{}
		}
		for _, actor := range roster {
			if b := s.bodies[actor.Key]; b != nil {
				b.syncPos()
			}
		}

		// Verify selectedActorKey still exists in current roster.
		if s.selectedActorKey != "" {
			found := false
			for i := range roster {
				if roster[i].Key == s.selectedActorKey {
					found = true
					break
				}
			}
			if !found {
				s.selectedActorKey = ""
			}
		}

		// Full-canvas click-through overlay layer.
		ui.Box().
			Key("live2d-companion-stage").
			Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(availW), style.Height(availH)).
			PassThrough(true).
			Children(func() {
				// 1. Dropped floating snack/coffee treat badge in open whitespace.
				ui.Dynamic(func() {
					_ = s.treatRev.Get()
					curNow := s.now(c, props)
					if s.droppedTreat != nil && curNow.Sub(s.droppedTreat.At) >= 0 && curNow.Sub(s.droppedTreat.At) < treatHappyDuration {
						s.renderDroppedTreat(p, s.droppedTreat)
					}
				})

				// 2. Freely-roaming draggable Live2D companions across both left & right margins.
				for _, actor := range roster {
					s.renderCompanionFigure(c, p, props, geom, actor, paused, scrolling)
				}

				// 3. Smart floating Braun mini-card anchored right beside the selected companion.
				ui.Dynamic(func() {
					_ = s.cardRev.Get()
					if s.selectedActorKey == "" {
						return
					}
					var sel *companionActor
					for i := range roster {
						if roster[i].Key == s.selectedActorKey {
							sel = &roster[i]
							break
						}
					}
					if sel != nil {
						s.renderSmartMiniCard(c, p, props, geom, *sel, paused, s.now(c, props))
					}
				})

				// 4. Independent floating micro-dock anchored at Bottom(18).Right(18) (lifts above composer on narrow screens).
				s.renderMicroDock(p, props, geom, liveWorking, liveApproval, paused)
			})

		// Schedule adaptive roaming physics ticks via c.After and cancel cleanly on unmount.
		if !paused && !scrolling && !collapsed && props.FixedNow.IsZero() && nextWake > 0 {
			alive := true
			var cancelTimer func()
			var schedule func(d time.Duration)
			schedule = func(d time.Duration) {
				if !alive || d <= 0 {
					return
				}
				cancelTimer = c.After(d, func() {
					if !alive {
						return
					}
					tickNow := s.now(c, props)
					next := s.stepRoamPhysics(roster, geom, tickNow, false)
					for _, actor := range roster {
						if b := s.bodies[actor.Key]; b != nil {
							b.syncPos()
							b.bumpVisual()
						}
					}
					if next > 0 {
						schedule(next)
					}
				})
			}
			schedule(nextWake)
			ui.OnCleanup(func() {
				alive = false
				if cancelTimer != nil {
					cancelTimer()
				}
			})
		}
	})
}

func (s *CompanionStage) resolveRosterCached(props CompanionProps, now time.Time) (roster []companionActor, liveWorking, liveApproval int) {
	sessKey := api.ScopeKey(props.Session.AgentID, props.Session.ID)
	hasFixed := !props.FixedNow.IsZero()
	if props.DataVersion > 0 &&
		s.rosterCacheValid &&
		s.rosterCacheVer == props.DataVersion &&
		s.rosterCacheSwarm == props.SwarmVersion &&
		s.rosterCacheSkinVer == s.localSkinsVer &&
		s.rosterCacheSessKey == sessKey &&
		s.rosterCacheFixed == hasFixed {
		return s.cachedRoster, s.cachedLiveWorking, s.cachedLiveApproval
	}
	roster = s.buildRoster(props, now)
	for i := range roster {
		a := &roster[i]
		a.BtnKey = "l2d-companion-btn-" + a.Key
		a.BtnLabel = "小伙伴 " + a.Name
		a.RigKey = "l2d-stage-rig-" + a.Key
		if a.Variant == "boss" {
			a.DisplayName = companionShortName(a.AgentLabel, 11)
		} else {
			a.DisplayName = companionShortName(a.Name, 7)
		}
		if a.State == StateWorking {
			liveWorking++
		} else if a.State == StateApproval {
			liveApproval++
		}
	}
	s.rosterCacheBuildNo++
	if props.DataVersion > 0 {
		s.cachedRoster = roster
		s.cachedLiveWorking = liveWorking
		s.cachedLiveApproval = liveApproval
		s.rosterCacheVer = props.DataVersion
		s.rosterCacheSwarm = props.SwarmVersion
		s.rosterCacheSkinVer = s.localSkinsVer
		s.rosterCacheSessKey = sessKey
		s.rosterCacheFixed = hasFixed
		s.rosterCacheValid = true
	}
	return roster, liveWorking, liveApproval
}

func (s *CompanionStage) needsRoamSync(roster []companionActor, geom stageGeometry) bool {
	if s.lastSyncGeom != geom || s.lastSyncRosterNo != s.rosterCacheBuildNo || s.lastSyncBodyCount != len(s.bodies) {
		return true
	}
	if len(s.bodies) != len(roster) {
		return true
	}
	for _, a := range roster {
		b := s.bodies[a.Key]
		if b == nil || !b.Initialized || b.Dragging {
			return true
		}
	}
	return false
}

func (s *CompanionStage) renderDroppedTreat(p theme.Palette, tr *droppedTreat) {
	ui.Column().
		Key("l2d-dropped-treat").
		Style(style.Position(style.Absolute), style.Left(tr.X-28), style.Top(tr.Y-24), style.Width(56), style.Align(style.Center), style.Gap(2)).
		PassThrough(true).
		Children(func() {
			ui.Text(tr.Emoji).Style(style.FontSize(22), style.SingleLine(true))
			ui.Box().
				Style(style.Padding(1, 6), style.Radius(99), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange)).
				Children(func() {
					ui.Text(tr.Label).Style(style.FontSize(9.5), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
				})
		})
}

func microDockAnchor(geom stageGeometry, estW float32) (bottom, right float32) {
	if geom.W-18-estW >= geom.ContentRight+8 {
		return 18, 18
	}
	return composerReserveBottom, 14
}

func (s *CompanionStage) renderCollapsedReopenTab(
	p theme.Palette,
	props CompanionProps,
	geom stageGeometry,
	roster []companionActor,
	liveWorking, liveApproval int,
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

	pillBottom, pillRight := microDockAnchor(geom, 136)

	ui.Box().
		Key("live2d-companion-collapsed-layer").
		Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(geom.W), style.Height(geom.H)).
		PassThrough(true).
		Children(func() {
			pill := ui.ButtonBase().
				Key("live2d-companion-reopen-pill").
				Style(
					style.Position(style.Absolute),
					style.Right(pillRight),
					style.Bottom(pillBottom),
					style.Height(36),
					style.Padding(0, 11, 0, 7),
					style.Gap(6),
					style.Align(style.Center),
					style.Radius(99),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.BorderStrong),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover), style.BorderColor(p.Orange)),
					style.Pressed(style.Background(p.WellBg), style.BorderColor(p.Orange)),
				).
				Label("展开工位小剧场")
			pill.Children(func() {
				theme.StatusDot(ledCol, 7)
				ui.Box().
					Style(style.Width(24), style.Height(24), style.Radius(99), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
					PassThrough(true).
					Children(func() {
						// Paused bust icon: ZERO animation frames while collapsed!
						RenderRig(RigOptions{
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
				ui.Text("小剧场").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				countBg := p.WellBg
				countFg := p.Muted
				if liveWorking > 0 || liveApproval > 0 {
					countBg = p.OrangeSoft
					countFg = p.Orange
				}
				ui.Box().
					Style(style.Padding(1, 6), style.Radius(99), style.Background(countBg), style.NoShrink(true)).
					Children(func() {
						ui.Textf("%d", len(roster)).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(countFg), style.SingleLine(true))
					})
			})
			pill.OnClick(func() {
				s.setCollapsed(props, false)
			})
		})
}

func (s *CompanionStage) renderCompanionFigure(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	geom stageGeometry,
	actor companionActor,
	paused bool,
	scrolling bool,
) {
	body := s.bodies[actor.Key]
	if body == nil {
		return
	}
	body.ensureSignals()
	body.syncPos()
	figSize, boxW, boxH := actorFigureSize(actor.Variant, geom.H)
	allowTimer := props.FixedNow.IsZero()
	rigPaused := paused || scrolling

	btnKey := actor.BtnKey
	if btnKey == "" {
		btnKey = "l2d-companion-btn-" + actor.Key
	}
	btnLabel := actor.BtnLabel
	if btnLabel == "" {
		btnLabel = "小伙伴 " + actor.Name
	}

	var pressing bool
	var suppressNextClick bool
	var lastWin ui.Point

	btn := ui.ButtonBase().
		Key(btnKey).
		Style(
			style.Position(style.Absolute),
			style.Left(func() float32 { return body.posSig.Get().X }),
			style.Top(func() float32 { return body.posSig.Get().Y }),
			style.Width(boxW),
			style.Direction(style.Vertical),
			style.Align(style.Center),
			style.Gap(0),
			style.Padding(2, 2, 3, 2),
			style.Radius(16),
			style.Cursor(func() style.CursorShape {
				_ = body.visualRev.Get()
				if body.Dragging {
					return style.CursorGrabbing
				}
				return style.CursorGrab
			}),
		).
		Label(btnLabel)

	if rigPaused && !body.Dragging {
		// Cache the multi-layer Live2D figure + speech bubble + nameplate into a single
		// GPU bitmap while paused or actively scrolling chat.
		btn.Cache()
	}

	// Pointer drag-and-drop & double-click spin handling on the persistent button element.
	btn.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			body.dragPendingX, body.dragPendingY = 0, 0
			if ev.Clicks >= 2 {
				pressing = false
				suppressNextClick = true
				now := s.now(c, props)
				s.spinningActorKey = actor.Key
				s.spinningAt = now
				s.pokedActorKey = actor.Key
				s.pokedAt = now
				s.pokeCounts[actor.Key]++
				body.bumpVisual()
				if allowTimer && c != nil {
					c.After(spinQuipDuration+60*time.Millisecond, func() {
						body.bumpVisual()
					})
				}
				return
			}
			pressing = true
			suppressNextClick = false
			lastWin = ev.Window

		case ui.PointerMove:
			if !pressing {
				return
			}
			dx := ev.Window.X - lastWin.X
			dy := ev.Window.Y - lastWin.Y
			lastWin = ev.Window
			if dx == 0 && dy == 0 {
				return
			}
			if !body.Dragging {
				body.dragPendingX += dx
				body.dragPendingY += dy
				if math.Hypot(float64(body.dragPendingX), float64(body.dragPendingY)) >= dragStartThreshold {
					body.Dragging = true
					body.Moving = false
					if s.selectedActorKey == actor.Key {
						s.selectedActorKey = ""
						s.bumpCardRev()
					}
					dx, dy = body.dragPendingX, body.dragPendingY
					body.dragPendingX, body.dragPendingY = 0, 0
				}
			}
			if body.Dragging {
				body.Moving = false
				body.X = clamp32(body.X+dx, 8, max(8, geom.W-boxW-8))
				body.Y = clamp32(body.Y+dy, headerReserveTop, max(headerReserveTop, geom.H-boxH-12))
				if math.Abs(float64(dx)) > 1 {
					if dx < 0 {
						body.Facing = -1
					} else {
						body.Facing = 1
					}
				}
				body.syncPos()
				body.bumpVisual()
			}

		case ui.PointerRelease:
			pressing = false
			body.dragPendingX, body.dragPendingY = 0, 0
			if body.Dragging {
				suppressNextClick = true
				s.finishActorDrag(c, actor.Key, body, geom, boxW, boxH, s.now(c, props), allowTimer)
				body.syncPos()
				body.bumpVisual()
			}

		case ui.PointerCancel:
			pressing = false
			body.dragPendingX, body.dragPendingY = 0, 0
			if body.Dragging {
				body.Dragging = false
				suppressNextClick = true
				body.bumpVisual()
			}
		}
	})

	btn.OnClick(func() {
		if suppressNextClick || body.Dragging {
			suppressNextClick = false
			return
		}
		now := s.now(c, props)
		s.pokedActorKey = actor.Key
		s.pokedAt = now
		s.pokeCounts[actor.Key]++
		if s.selectedActorKey == actor.Key {
			s.selectedActorKey = ""
		} else {
			s.selectedActorKey = actor.Key
		}
		s.bumpCardRev()
		s.bumpAllBodies()
		if allowTimer && c != nil {
			c.After(pokeQuipDuration+60*time.Millisecond, func() {
				body.bumpVisual()
			})
		}
	})

	spec := SpecFor(actor.Character)
	rigKey := actor.RigKey
	if rigKey == "" {
		rigKey = "l2d-stage-rig-" + actor.Key
	}

	btn.Children(func() {
		ui.Dynamic(func() {
			_ = body.visualRev.Get()
			now := s.now(c, props)

			isSelected := s.selectedActorKey == actor.Key
			isDragging := body.Dragging
			isPoked := s.pokedActorKey == actor.Key && !s.pokedAt.IsZero() && now.Sub(s.pokedAt) >= 0 && now.Sub(s.pokedAt) < pokeQuipDuration
			isLanded := s.landedActorKey == actor.Key && !s.landedAt.IsZero() && now.Sub(s.landedAt) >= 0 && now.Sub(s.landedAt) < landQuipDuration
			isSpinning := s.spinningActorKey == actor.Key && !s.spinningAt.IsZero() && now.Sub(s.spinningAt) >= 0 && now.Sub(s.spinningAt) < spinQuipDuration
			isTreated := !s.treatAt.IsZero() && now.Sub(s.treatAt) >= 0 && now.Sub(s.treatAt) < treatHappyDuration &&
				(s.treatActorKey == "" || s.treatActorKey == actor.Key)

			spriteState := actor.State
			if isTreated || isDragging || isLanded || isSpinning {
				spriteState = StateHappy
			}

			// Latest impulse timestamp for spring hop (poke, treat, landing, or double-click spin).
			var impulseAt time.Time
			if s.pokedActorKey == actor.Key && !s.pokedAt.IsZero() {
				impulseAt = s.pokedAt
			}
			if s.landedActorKey == actor.Key && s.landedAt.After(impulseAt) {
				impulseAt = s.landedAt
			}
			if s.spinningActorKey == actor.Key && s.spinningAt.After(impulseAt) {
				impulseAt = s.spinningAt
			}
			if (s.treatActorKey == "" || s.treatActorKey == actor.Key) && s.treatAt.After(impulseAt) {
				impulseAt = s.treatAt
			}

			bubbleText, bubbleFg, bubbleBg, bubbleBorder := s.pickBubble(p, actor, body, isDragging, isSpinning, isLanded, isPoked, isTreated)

			// 1. Floating speech bubble pill above mascot head.
			ui.Row().
				Style(style.MaxWidth(boxW), style.Padding(3, 9), style.Gap(4), style.Align(style.Center), style.Radius(99), style.Background(bubbleBg), style.BorderWidth(1), style.BorderColor(bubbleBorder), style.Margin(0, 0, -4, 0)).
				Children(func() {
					if isTreated && !isDragging && !isSpinning && !isLanded && s.treatEmoji != "" {
						ui.Text(s.treatEmoji).Style(style.FontSize(11), style.SingleLine(true))
					}
					ui.Text(bubbleText).
						Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(bubbleFg), style.SingleLine(true), style.Ellipsis("…"))
				})

			// 2. Articulated Live2D GPU Character Rig with facing, walk gait & drag dangle pose.
			RenderRig(RigOptions{
				Key:        rigKey,
				ActorKey:   actor.Key,
				Character:  actor.Character,
				State:      spriteState,
				Framing:    FramingFull,
				Size:       figSize,
				Paused:     rigPaused,
				ImpulseAt:  impulseAt,
				Talking:    !rigPaused && (isPoked || isTreated || isDragging || isLanded || isSpinning),
				DropShadow: true,
				Facing:     body.Facing,
				Moving:     body.Moving && !rigPaused,
				Dragging:   body.Dragging,
				FixedNow:   props.FixedNow,
			})

			// 3. Compact translucent Braun nameplate pill right beneath feet.
			ledCol := companionStateColor(spriteState, p)
			plateBorder := p.Border
			plateBg := p.CardBg
			plateBorderW := float32(1)
			if isSelected || isDragging {
				plateBorder = p.Orange
				plateBorderW = 1.5
			}
			ui.Row().
				Style(style.MaxWidth(boxW), style.Padding(3, 8), style.Gap(4), style.Align(style.Center), style.Radius(99), style.Background(plateBg), style.BorderWidth(plateBorderW), style.BorderColor(plateBorder), style.Margin(-4, 0, 0, 0)).
				Children(func() {
					theme.StatusDot(ledCol, 6.5)
					displayName := actor.DisplayName
					if displayName == "" {
						if actor.Variant == "boss" {
							displayName = companionShortName(actor.AgentLabel, 11)
						} else {
							displayName = companionShortName(actor.Name, 7)
						}
					}
					ui.Text(displayName).
						Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Ink), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

					tagCol := ledCol
					var dotTag string
					if spriteState == StateIdle && actor.Variant == "boss" {
						dotTag = "· " + spec.ShortLabel
						tagCol = p.Muted
					} else {
						switch spriteState {
						case StateWorking:
							dotTag = "· 干活中"
						case StateApproval:
							dotTag = "· 待审批"
						case StateHappy:
							dotTag = "· 开心"
						default:
							dotTag = "· 待命"
						}
					}
					ui.Text(dotTag).
						Style(style.FontSize(10), style.FontWeight(650), style.TextColor(tagCol), style.NoShrink(true), style.SingleLine(true))
				})
		})
	})
}

func (s *CompanionStage) renderSmartMiniCard(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	geom stageGeometry,
	actor companionActor,
	paused bool,
	now time.Time,
) {
	body := s.bodies[actor.Key]
	_, boxW, boxH := actorFigureSize(actor.Variant, geom.H)
	cardW := float32(276)
	cardEstH := float32(264)

	bx := geom.W - boxW - 14
	by := headerReserveTop + 20
	if body != nil {
		bx, by = body.X, body.Y
	}

	var cardLeft float32
	if bx+boxW*0.5 < geom.W*0.5 {
		cardLeft = bx + boxW + 10
	} else {
		cardLeft = bx - cardW - 10
	}
	cardLeft = clamp32(cardLeft, 12, max(12, geom.W-cardW-12))

	maxCardTop := max(headerReserveTop, geom.H-composerReserveBottom-cardEstH)
	cardTop := clamp32(by+boxH*0.08, headerReserveTop, maxCardTop)

	s.renderMiniCard(c, p, props, geom, actor, paused, now, cardW, cardLeft, cardTop)
}

func (s *CompanionStage) renderMicroDock(
	p theme.Palette,
	props CompanionProps,
	geom stageGeometry,
	liveWorking, liveApproval int,
	paused bool,
) {
	ledCol := p.Emerald
	statusText := "小憩中"
	if liveApproval > 0 || liveWorking > 0 {
		if s.dockStatusText == "" || s.dockStatusWorking != liveWorking || s.dockStatusApproval != liveApproval {
			s.dockStatusWorking = liveWorking
			s.dockStatusApproval = liveApproval
			if liveApproval > 0 {
				s.dockStatusText = fmt.Sprintf("%d 待审批", liveApproval)
			} else {
				s.dockStatusText = fmt.Sprintf("%d 干活中", liveWorking)
			}
		}
		if liveApproval > 0 {
			ledCol = p.Amber
		} else {
			ledCol = p.Orange
		}
		statusText = s.dockStatusText
	}

	dockBottom, dockRight := microDockAnchor(geom, 204)

	ui.Row().
		Key("l2d-companion-micro-dock").
		Style(style.Position(style.Absolute), style.Right(dockRight), style.Bottom(dockBottom), style.Height(28), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(99), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
		Cache().
		Children(func() {
			theme.StatusDot(ledCol, 6.5)
			ui.Text(statusText).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))

			if props.OnOpenStudio != nil {
				stBtn := ui.ButtonBase().
					Key("l2d-dock-studio").
					Style(
						style.Height(20),
						style.Padding(0, 6),
						style.Radius(99),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Background(p.WellBg),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.OrangeSoft)),
					).
					Label("打开工位大厅")
				stBtn.Children(func() {
					ui.Text("大厅").Style(style.FontSize(10), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
				})
				stBtn.OnClick(func() {
					props.OnOpenStudio()
				})
			}

			pauseLbl := "暂停"
			pauseTip := "暂停小剧场动效"
			if paused {
				pauseLbl = "恢复"
				pauseTip = "恢复小剧场动效"
			}
			pBtn := ui.ButtonBase().
				Key("l2d-dock-pause").
				Style(
					style.Height(20),
					style.Padding(0, 6),
					style.Radius(99),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Background(p.WellBg),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
				).
				Label(pauseTip)
			pBtn.Children(func() {
				ui.Text(pauseLbl).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
			})
			pBtn.OnClick(func() {
				s.setPaused(props, !paused)
			})

			colBtn := ui.ButtonBase().
				Key("l2d-dock-collapse").
				Style(
					style.Width(20),
					style.Height(20),
					style.Radius(99),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
				).
				Label("收起小剧场")
			colBtn.Children(func() {
				drawThemeIcon("x", 11, p.Muted)
			})
			colBtn.OnClick(func() {
				s.setCollapsed(props, true)
			})
		})
}

func (s *CompanionStage) renderMiniCard(
	c *ui.Context,
	p theme.Palette,
	props CompanionProps,
	geom stageGeometry,
	actor companionActor,
	paused bool,
	now time.Time,
	cardW, cardLeft, cardTop float32,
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

	card := ui.Column().
		Key("l2d-companion-mini-card").
		Style(style.Position(style.Absolute), style.Left(cardLeft), style.Top(cardTop), style.Width(cardW), style.Padding(11, 12), style.Gap(8), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(p.Orange))

	card.Children(func() {
		// 1. Header: Bust Avatar + Name + Status Pill + Close
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().
				Style(style.Width(36), style.Height(36), style.Radius(10), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					RenderRig(RigOptions{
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

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(actor.Name).
					Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
					ui.Row().
						Style(style.Padding(1, 6), style.Gap(4), style.Align(style.Center), style.Radius(99), style.Background(stBg), style.NoShrink(true)).
						Children(func() {
							theme.StatusDot(stFg, 5.5)
							ui.Text(companionStateLabel(effState)).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(stFg), style.SingleLine(true))
						})
					ui.Text(actor.AgentLabel+" · "+spec.ShortLabel).
						Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
			})

			closeBtn := ui.ButtonBase().
				Key("l2d-card-close").
				Style(
					style.Width(24),
					style.Height(24),
					style.Radius(7),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
				).
				Label("收起小伙伴名片")
			closeBtn.Children(func() {
				drawThemeIcon("x", 12, p.Muted)
			})
			closeBtn.OnClick(func() {
				s.selectedActorKey = ""
				s.bumpCardRev()
				s.bumpAllBodies()
			})
		})

		// Optional summary / role subtitle
		if actor.Summary != "" {
			ui.Text(actor.Summary).Style(style.FontSize(11), style.TextColor(p.Muted))
		}

		// 2. Quick Jump Actions Row (打开会话 / 查看工位大厅 / 查看子代理)
		hasJump := (!actor.IsCurrent && actor.SessionID != "" && actor.AgentID != "" && props.OnOpenSession != nil) ||
			props.OnOpenStudio != nil ||
			props.OnOpenSwarmPanel != nil
		if hasJump {
			ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
				if !actor.IsCurrent && actor.SessionID != "" && actor.AgentID != "" && props.OnOpenSession != nil {
					openBtn := cardPillBtn(p, "l2d-card-open-session", "external-link", "打开会话", true)
					openBtn.OnClick(func() {
						props.OnOpenSession(actor.AgentID, actor.SessionID)
					})
				}
				if props.OnOpenStudio != nil {
					studioBtn := cardPillBtn(p, "l2d-card-open-studio", "layout-dashboard", "查看工位大厅", false)
					studioBtn.OnClick(func() {
						props.OnOpenStudio()
					})
				}
				if props.OnOpenSwarmPanel != nil {
					swarmBtn := cardPillBtn(p, "l2d-card-open-swarm", "git-branch", "查看子代理", false)
					swarmBtn.OnClick(func() {
						props.OnOpenSwarmPanel()
					})
				}
			})
		}

		// 3. 5-Character Skin Selector ("天降翼 / 小墨 / 云雀 / 柴宝 / 暖白")
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(7, 0, 0, 0), style.Gap(5), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
					drawThemeIcon("palette", 11.5, p.Muted)
					ui.Text("切换 Live2D 形象").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Wrap(true)).Children(func() {
					for _, cid := range AllCharacters {
						cid := cid
						sp := SpecFor(cid)
						active := actor.Character == cid
						chipAttrs := []style.Attr{
							style.Height(24),
							style.Padding(0, 8),
							style.Radius(99),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.BorderWidth(1),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						}
						fg := p.Muted
						weight := style.Weight(500)
						if active {
							chipAttrs = append(chipAttrs, style.Background(p.OrangeSoft), style.BorderColor(p.Orange))
							fg = p.Orange
							weight = 700
						} else {
							chipAttrs = append(chipAttrs,
								style.Background(p.CanvasBg),
								style.BorderColor(p.Border),
								style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							)
						}
						chip := ui.ButtonBase().
							Key("l2d-skin-" + string(cid)).
							Style(chipAttrs...).
							Label("切换形象 " + sp.ShortLabel).
							Checked(active)
						chip.Children(func() {
							ui.Text(sp.ShortLabel).Style(style.FontSize(10.5), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
						})
						chip.OnClick(func() {
							s.pickSkin(props, actor.Key, cid, s.now(c, props))
						})
					}
				})
			})

		// 4. 1-Click 投喂加餐 Row (5 treats dropping a snack badge & switching sprite to happy VFX for 4s)
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(7, 0, 0, 0), style.Gap(5), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
					drawThemeIcon("coffee", 11.5, p.Muted)
					ui.Text("投喂加餐").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Wrap(true)).Children(func() {
					for i, tr := range CompanionTreats {
						i, tr := i, tr
						tBtn := ui.ButtonBase().
							Key(fmt.Sprintf("l2d-treat-%d", i)).
							Style(
								style.Height(24),
								style.Padding(0, 7),
								style.Radius(8),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Background(p.CanvasBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(p.AmberSoft), style.BorderColor(p.Amber)),
								style.Pressed(style.Background(p.AmberSoft)),
							).
							Label("投喂 " + tr.Label)
						tBtn.Children(func() {
							ui.Text(tr.Emoji+" "+tr.Label).Style(style.FontSize(10.5), style.TextColor(p.Ink), style.SingleLine(true))
						})
						tBtn.OnClick(func() {
							s.triggerTreat(c, actor.Key, tr, geom, s.now(c, props), props.FixedNow.IsZero())
						})
					}
				})
			})

		// 5. Mini Toolbar Footer: Pause/Resume, Enter 2.5D Studio Floor, Collapse stage
		ui.Row().
			Style(style.Width(style.Fill), style.Padding(7, 0, 0, 0), style.Gap(5), style.BorderColor(p.Border), style.Wrap(true), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				pauseTxt := "暂停动效"
				if paused {
					pauseTxt = "恢复动效"
				}
				pBtn := cardPillBtn(p, "l2d-card-pause", "clock", pauseTxt, false)
				pBtn.OnClick(func() {
					s.setPaused(props, !paused)
				})

				if props.OnOpenStudio != nil {
					entBtn := cardPillBtn(p, "l2d-card-enter-studio", "sparkles", "进入工位大厅", true)
					entBtn.OnClick(func() {
						props.OnOpenStudio()
					})
				}

				colBtn := cardPillBtn(p, "l2d-card-collapse", "panel-right-close", "收起小剧场", false)
				colBtn.OnClick(func() {
					s.setCollapsed(props, true)
				})
			})
	})
}

func cardPillBtn(p theme.Palette, key, iconName, label string, accent bool) ui.Element {
	attrs := []style.Attr{
		style.Height(25),
		style.Padding(0, 8),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(99),
		style.BorderWidth(1),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	fg := p.Ink
	if accent {
		attrs = append(attrs,
			style.Background(p.OrangeSoft),
			style.BorderColor(p.Orange),
			style.Hover(style.Background(p.OrangeSoft)),
		)
		fg = p.Orange
	} else {
		attrs = append(attrs,
			style.Background(p.CanvasBg),
			style.BorderColor(p.Border),
			style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
			style.Pressed(style.Background(p.WellBg)),
		)
	}
	btn := ui.ButtonBase().
		Key(key).
		Style(attrs...).
		Label(label)
	btn.Children(func() {
		drawThemeIcon(iconName, 11.5, fg)
		ui.Text(label).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
	})
	return btn
}

func drawThemeIcon(name string, size float32, col style.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Image(svg).Style(style.Width(size), style.Height(size), style.TextColor(col), style.NoShrink(true))
	}
}

func (s *CompanionStage) pickBubble(
	p theme.Palette,
	actor companionActor,
	body *roamBody,
	isDragging, isSpinning, isLanded, isPoked, isTreated bool,
) (text string, fg, bg, border style.Color) {
	idx := actorHash(actor.Key)
	if isDragging {
		return dragQuips[idx%len(dragQuips)], p.Orange, p.OrangeSoft, p.Orange
	}
	if isSpinning {
		cnt := s.pokeCounts[actor.Key]
		return spinQuips[(idx+cnt)%len(spinQuips)], p.Orange, p.OrangeSoft, p.Orange
	}
	if isLanded {
		return landQuips[idx%len(landQuips)], p.Orange, p.OrangeSoft, p.Orange
	}
	if isTreated {
		if s.droppedTreat != nil && body != nil && body.Moving {
			return treatChaseQuips[idx%len(treatChaseQuips)], p.Orange, p.OrangeSoft, p.Orange
		}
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
		if body != nil && body.Moving {
			return "遛个弯儿🐾", p.Ink, p.CardBg, p.Border
		}
		return idleQuips[idx%len(idleQuips)], p.Ink, p.CardBg, p.Border
	}
}

func (s *CompanionStage) buildRoster(props CompanionProps, now time.Time) []companionActor {
	if now.IsZero() {
		now = time.Now()
	}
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

	// 1. Actively working / waiting_approval Swarm members (never duplicate coordinator!).
	if props.Swarm != nil && props.Swarm.Active {
		for idx, m := range props.Swarm.Members {
			mName := strings.TrimSpace(m.Name)
			if strings.EqualFold(mName, "coordinator") {
				continue
			}
			st, active := mapActiveSwarmState(m.State)
			if !active {
				continue
			}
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

	// 2. Actively working / waiting_approval subagent tasks (skip finished or stale >24h).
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
		ts := strings.TrimSpace(tk.UpdatedAt)
		if ts == "" {
			ts = strings.TrimSpace(tk.CreatedAt)
		}
		if isStaleTimestamp(ts, now, staleCompanionMaxAge) {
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

	// 3. Actively working / waiting_approval child sessions or same-project non-hidden peer sessions.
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
		cs := strings.ToLower(strings.TrimSpace(other.ControlState))
		if cs == "unbound" || cs == "readonly" {
			continue
		}
		isChild := sess.ID != "" && other.ParentSessionID == sess.ID
		if isChild {
			if other.Ephemeral {
				ts := strings.TrimSpace(other.UpdatedAt)
				if ts == "" {
					ts = strings.TrimSpace(other.CreatedAt)
				}
				if isStaleTimestamp(ts, now, staleCompanionMaxAge) {
					continue
				}
			}
		} else {
			// Peers must NEVER include hidden/ephemeral rail sessions (@research, @self, @swarm worker, [侧边聊天], etc.)
			// or subagent children belonging to some other session.
			if state.IsHiddenRailSession(other) {
				continue
			}
			if strings.TrimSpace(other.ParentSessionID) != "" {
				continue
			}
			otherWS := normWorkspace(other.WorktreeRootWorkspace)
			if otherWS == "" {
				otherWS = normWorkspace(other.Workspace)
			}
			otherProj := strings.ToLower(strings.TrimSpace(other.ProjectName))
			sameProject := (curWS != "" && otherWS == curWS) || (curProj != "" && otherProj == curProj)
			if !sameProject {
				continue
			}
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

func parseTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func isStaleTimestamp(raw string, now time.Time, maxAge time.Duration) bool {
	if now.IsZero() || strings.TrimSpace(raw) == "" {
		return false
	}
	t, ok := parseTimestamp(raw)
	if !ok {
		return false
	}
	return now.Sub(t) > maxAge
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
	case "waiting_approval":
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

func companionStateColor(st MascotState, p theme.Palette) style.Color {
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

func companionStateSoftBg(st MascotState, p theme.Palette) style.Color {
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

func clamp32(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
