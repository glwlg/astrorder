// Package live2d implements the native GPU articulated 60fps Live2D mascot rig
// for all 5 Astrorder characters (stella, kuro, sora, mochi, stella_classic)
// and the Chat right-side floating companion stage ("工位小剧场").
package live2d

import (
	"math"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	live2dres "astrorder.dev/mygo/resources/live2d"
)

// CharacterID identifies one of the 5 articulated Live2D mascot characters.
type CharacterID string

const (
	CharStella        CharacterID = "stella"
	CharKuro          CharacterID = "kuro"
	CharSora          CharacterID = "sora"
	CharMochi         CharacterID = "mochi"
	CharStellaClassic CharacterID = "stella_classic"
)

// AllCharacters lists all 5 supported Live2D character IDs in canonical UI order.
var AllCharacters = []CharacterID{
	CharStella,
	CharKuro,
	CharSora,
	CharMochi,
	CharStellaClassic,
}

// MascotState represents the articulated character's live behavioral mood.
type MascotState string

const (
	StateWorking  MascotState = "working"
	StateIdle     MascotState = "idle"
	StateApproval MascotState = "approval"
	StateHappy    MascotState = "happy"
)

// Framing controls full-body standing vs zoomed head-and-shoulders bust framing.
type Framing string

const (
	FramingFull Framing = "full"
	FramingBust Framing = "bust"
)

// CharacterLayers holds relative paths inside resources/live2d for every organ layer.
type CharacterLayers struct {
	Legs          string
	Skirt         string
	Jacket        string
	ArmLeft       string
	ArmRight      string
	BackHair      string
	BackHairLeft  string
	BackHairRight string
	WingLeft      string
	WingRight     string
	Tail          string
	EarLeft       string
	EarRight      string
	Antenna       string
	HeadSclera    string
	EyesIris      string
	EyeMask       string
	EyesBlink     string
	EyesHappy     string
	EyesApproval  string
	MouthClosed   string
	VFXWorking    string
	VFXHappy      string
}

// AllPaths returns all non-empty embedded WebP layer paths for this character.
func (l CharacterLayers) AllPaths() []string {
	raw := []string{
		l.Legs, l.Skirt, l.Jacket, l.ArmLeft, l.ArmRight,
		l.BackHair, l.BackHairLeft, l.BackHairRight,
		l.WingLeft, l.WingRight, l.Tail,
		l.EarLeft, l.EarRight, l.Antenna,
		l.HeadSclera, l.EyesIris, l.EyeMask,
		l.EyesBlink, l.EyesHappy, l.EyesApproval,
		l.MouthClosed, l.VFXWorking, l.VFXHappy,
	}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// CharacterPivots stores normalized (0..1, 0..1) anatomical bone pivots matching
// frontend/src/features/chat/Live2DMascotRig.tsx.
type CharacterPivots struct {
	Neck       [2]float32
	Waist      [2]float32
	Skirt      [2]float32
	Jacket     [2]float32
	ArmL       [2]float32
	ArmR       [2]float32
	BackHair   [2]float32
	HairL      [2]float32
	HairR      [2]float32
	WingL      [2]float32
	WingR      [2]float32
	Tail       [2]float32
	EarL       [2]float32
	EarR       [2]float32
	Antenna    [2]float32
	BustOrigin [2]float32
	BustY      float32
	BustScale  float32
}

// CharacterSpec describes one Live2D character's metadata, layers, pivots, and sclera sockets.
type CharacterSpec struct {
	ID              CharacterID
	Label           string
	ShortLabel      string
	EyeCenterYRatio float32
	WingStyle       string // "" | "angel" | "messenger"
	TailStyle       string // "" | "cat" | "shiba"
	// Normalized [x0, y0, x1, y1] sclera clip boxes derived from each character's layer_eye_mask.webp.
	EyeSocketL [4]float32
	EyeSocketR [4]float32
	Layers     CharacterLayers
	Pivots     CharacterPivots
}

func commonLayers(id CharacterID) CharacterLayers {
	base := string(id)
	return CharacterLayers{
		Legs:         base + "/layer_legs.webp",
		Jacket:       base + "/layer_jacket.webp",
		ArmLeft:      base + "/layer_arm_left.webp",
		ArmRight:     base + "/layer_arm_right.webp",
		HeadSclera:   base + "/layer_head_sclera.webp",
		EyesIris:     base + "/layer_eyes_iris.webp",
		EyeMask:      base + "/layer_eye_mask.webp",
		EyesBlink:    base + "/layer_eyes_blink.webp",
		EyesHappy:    base + "/layer_eyes_happy.webp",
		EyesApproval: base + "/layer_eyes_approval.webp",
		MouthClosed:  base + "/layer_mouth_closed.webp",
		VFXWorking:   base + "/layer_vfx_working.webp",
		VFXHappy:     base + "/layer_vfx_happy.webp",
	}
}

func buildCharacterSpecs() map[CharacterID]CharacterSpec {
	stellaLayers := commonLayers(CharStella)
	stellaLayers.BackHair = "stella/layer_back_hair.webp"
	stellaLayers.WingLeft = "stella/layer_wing_left.webp"
	stellaLayers.WingRight = "stella/layer_wing_right.webp"

	classicLayers := commonLayers(CharStellaClassic)
	classicLayers.Skirt = "stella_classic/layer_skirt.webp"
	classicLayers.BackHairLeft = "stella_classic/layer_back_hair_left.webp"
	classicLayers.BackHairRight = "stella_classic/layer_back_hair_right.webp"
	classicLayers.Antenna = "stella_classic/layer_antenna.webp"

	kuroLayers := commonLayers(CharKuro)
	kuroLayers.Skirt = "kuro/layer_skirt.webp"
	kuroLayers.Tail = "kuro/layer_tail.webp"
	kuroLayers.EarLeft = "kuro/layer_ear_left.webp"
	kuroLayers.EarRight = "kuro/layer_ear_right.webp"

	soraLayers := commonLayers(CharSora)
	soraLayers.Skirt = "sora/layer_skirt.webp"
	soraLayers.WingLeft = "sora/layer_wing_left.webp"
	soraLayers.WingRight = "sora/layer_wing_right.webp"

	mochiLayers := commonLayers(CharMochi)
	mochiLayers.Tail = "mochi/layer_tail.webp"
	mochiLayers.EarLeft = "mochi/layer_ear_left.webp"
	mochiLayers.EarRight = "mochi/layer_ear_right.webp"

	return map[CharacterID]CharacterSpec{
		CharStella: {
			ID:              CharStella,
			Label:           "星序酱 · 天降翼",
			ShortLabel:      "天降翼",
			EyeCenterYRatio: 0.31,
			WingStyle:       "angel",
			EyeSocketL:      [4]float32{0.4094, 0.2781, 0.4719, 0.3313},
			EyeSocketR:      [4]float32{0.5250, 0.2781, 0.5875, 0.3313},
			Layers:          stellaLayers,
			Pivots: CharacterPivots{
				Neck:       [2]float32{0.500, 0.385},
				Waist:      [2]float32{0.500, 0.580},
				Skirt:      [2]float32{0.500, 0.580},
				Jacket:     [2]float32{0.500, 0.580},
				ArmL:       [2]float32{0.429, 0.444},
				ArmR:       [2]float32{0.570, 0.444},
				BackHair:   [2]float32{0.500, 0.360},
				WingL:      [2]float32{0.395, 0.448},
				WingR:      [2]float32{0.604, 0.448},
				BustOrigin: [2]float32{0.500, 0.250},
				BustY:      0.17,
				BustScale:  2.05,
			},
		},
		CharStellaClassic: {
			ID:              CharStellaClassic,
			Label:           "星序酱 · 暖白",
			ShortLabel:      "暖白",
			EyeCenterYRatio: 0.31,
			EyeSocketL:      [4]float32{0.4089, 0.2786, 0.4714, 0.3307},
			EyeSocketR:      [4]float32{0.5260, 0.2786, 0.5885, 0.3307},
			Layers:          classicLayers,
			Pivots: CharacterPivots{
				Neck:       [2]float32{0.500, 0.387},
				Waist:      [2]float32{0.500, 0.575},
				Skirt:      [2]float32{0.500, 0.576},
				Jacket:     [2]float32{0.500, 0.570},
				ArmL:       [2]float32{0.434, 0.446},
				ArmR:       [2]float32{0.573, 0.447},
				HairL:      [2]float32{0.370, 0.388},
				HairR:      [2]float32{0.629, 0.388},
				Antenna:    [2]float32{0.673, 0.246},
				BustOrigin: [2]float32{0.500, 0.250},
				BustY:      0.17,
				BustScale:  2.05,
			},
		},
		CharKuro: {
			ID:              CharKuro,
			Label:           "小墨 · 极客猫娘",
			ShortLabel:      "小墨",
			EyeCenterYRatio: 0.31,
			TailStyle:       "cat",
			EyeSocketL:      [4]float32{0.4094, 0.2781, 0.4719, 0.3313},
			EyeSocketR:      [4]float32{0.5250, 0.2781, 0.5875, 0.3313},
			Layers:          kuroLayers,
			Pivots: CharacterPivots{
				Neck:       [2]float32{0.500, 0.386},
				Waist:      [2]float32{0.500, 0.578},
				Skirt:      [2]float32{0.500, 0.580},
				Jacket:     [2]float32{0.500, 0.572},
				ArmL:       [2]float32{0.431, 0.448},
				ArmR:       [2]float32{0.567, 0.448},
				Tail:       [2]float32{0.519, 0.607},
				EarL:       [2]float32{0.401, 0.133},
				EarR:       [2]float32{0.598, 0.133},
				BustOrigin: [2]float32{0.500, 0.240},
				BustY:      0.18,
				BustScale:  1.98,
			},
		},
		CharSora: {
			ID:              CharSora,
			Label:           "云雀 · 飞翼信使",
			ShortLabel:      "云雀",
			EyeCenterYRatio: 0.31,
			WingStyle:       "messenger",
			EyeSocketL:      [4]float32{0.4094, 0.2781, 0.4719, 0.3313},
			EyeSocketR:      [4]float32{0.5250, 0.2781, 0.5875, 0.3313},
			Layers:          soraLayers,
			Pivots: CharacterPivots{
				Neck:       [2]float32{0.499, 0.399},
				Waist:      [2]float32{0.500, 0.580},
				Skirt:      [2]float32{0.500, 0.582},
				Jacket:     [2]float32{0.500, 0.575},
				ArmL:       [2]float32{0.421, 0.447},
				ArmR:       [2]float32{0.578, 0.447},
				WingL:      [2]float32{0.408, 0.478},
				WingR:      [2]float32{0.591, 0.478},
				BustOrigin: [2]float32{0.500, 0.250},
				BustY:      0.17,
				BustScale:  2.02,
			},
		},
		CharMochi: {
			ID:              CharMochi,
			Label:           "柴宝 · 工装柴犬",
			ShortLabel:      "柴宝",
			EyeCenterYRatio: 0.38,
			TailStyle:       "shiba",
			EyeSocketL:      [4]float32{0.3656, 0.3406, 0.4500, 0.4125},
			EyeSocketR:      [4]float32{0.5469, 0.3406, 0.6313, 0.4125},
			Layers:          mochiLayers,
			Pivots: CharacterPivots{
				Neck:       [2]float32{0.500, 0.500},
				Waist:      [2]float32{0.500, 0.685},
				Skirt:      [2]float32{0.500, 0.685},
				Jacket:     [2]float32{0.500, 0.680},
				ArmL:       [2]float32{0.390, 0.564},
				ArmR:       [2]float32{0.609, 0.564},
				Tail:       [2]float32{0.641, 0.745},
				EarL:       [2]float32{0.380, 0.221},
				EarR:       [2]float32{0.619, 0.220},
				BustOrigin: [2]float32{0.500, 0.350},
				BustY:      0.10,
				BustScale:  1.72,
			},
		},
	}
}

// CharacterSpecs maps every valid CharacterID to its full articulated rig specification.
var CharacterSpecs = buildCharacterSpecs()

var characterSpecPtrs = buildCharacterSpecPtrs(CharacterSpecs)

func buildCharacterSpecPtrs(specs map[CharacterID]CharacterSpec) map[CharacterID]*CharacterSpec {
	out := make(map[CharacterID]*CharacterSpec, len(specs))
	for k, v := range specs {
		cp := v
		out[k] = &cp
	}
	return out
}

func specPtrFor(id CharacterID) *CharacterSpec {
	if s, ok := characterSpecPtrs[id]; ok {
		return s
	}
	return characterSpecPtrs[CharStella]
}

// SpecFor returns the CharacterSpec for id, falling back safely to CharStella.
func SpecFor(id CharacterID) CharacterSpec {
	return *specPtrFor(id)
}

// ParseCharacterID validates raw string as a known CharacterID.
func ParseCharacterID(raw string) (CharacterID, bool) {
	id := CharacterID(strings.ToLower(strings.TrimSpace(raw)))
	_, ok := CharacterSpecs[id]
	return id, ok
}

// --- Lazy thread-safe layer bitmap cache ---

var (
	layerCacheMu   sync.RWMutex
	layerCache     = make(map[string]*ui.Bitmap, 96)
	layerGPUSeenMu sync.Mutex
	layerGPUSeen   = make(map[*ui.Bitmap]uint8, 96)
)

// maybeReleaseLayerPixels drops the CPU RGBA pixel copy of a decoded Live2D layer
// once it has been submitted to an accelerated GPU renderer, cutting ~35–45 MB of
// steady-state heap while MyGo retains only the tiny compressed WebP bytes for
// transparent reload if the GPU ever evicts the texture.
func maybeReleaseLayerPixels(painter *ui.Painter, bmp *ui.Bitmap) {
	if painter == nil || bmp == nil || !painter.Accelerated() {
		return
	}
	layerGPUSeenMu.Lock()
	seen := layerGPUSeen[bmp]
	if seen < 2 {
		seen++
		layerGPUSeen[bmp] = seen
	}
	layerGPUSeenMu.Unlock()
	if seen == 2 {
		bmp.ReleasePixels()
	}
}

// DecodeLayer lazily decodes and caches an embedded Live2D WebP layer bitmap.
// Returns nil if path is empty or fails to decode.
func DecodeLayer(path string) *ui.Bitmap {
	if path == "" {
		return nil
	}
	layerCacheMu.RLock()
	if bmp, ok := layerCache[path]; ok {
		layerCacheMu.RUnlock()
		return bmp
	}
	layerCacheMu.RUnlock()

	raw, err := live2dres.FS.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}

	layerCacheMu.Lock()
	if existing, ok := layerCache[path]; ok {
		layerCacheMu.Unlock()
		return existing
	}
	layerCache[path] = bmp
	layerCacheMu.Unlock()
	return bmp
}

// --- Deterministic character assignment (1:1 with AgentCollabStage.tsx) ---

// ResolveAgentDefaultCharacter maps an agent backend kind to its default Live2D mascot.
func ResolveAgentDefaultCharacter(agentKind string) CharacterID {
	k := strings.ToLower(strings.TrimSpace(agentKind))
	switch {
	case k == "antigravity" || k == "antigravity-ssh" || strings.Contains(k, "agy"):
		return CharStella
	case k == "codex" || strings.Contains(k, "codex"):
		return CharKuro
	case k == "hermes" || strings.Contains(k, "hermes"):
		return CharSora
	default:
		return CharMochi
	}
}

func preferredRoleCharacter(hint string) (CharacterID, bool) {
	low := strings.ToLower(hint)
	for _, kw := range []string{"image", "design", "ui", "art", "css", "stitch", "video", "blender", "3d", "生图", "设计", "美工", "视频", "剧场", "画"} {
		if strings.Contains(low, kw) {
			return CharStellaClassic, true
		}
	}
	for _, kw := range []string{"research", "explore", "search", "scout", "investigat", "调研", "检索", "分析", "侦察"} {
		if strings.Contains(low, kw) {
			return CharSora, true
		}
	}
	for _, kw := range []string{"review", "audit", "doc", "plan", "write", "digest", "meeting", "审查", "文档", "复盘", "写作", "会议"} {
		if strings.Contains(low, kw) {
			return CharMochi, true
		}
	}
	for _, kw := range []string{"build", "test", "code", "fix", "debug", "dev", "backend", "frontend", "runner", "monitor", "watch", "guard", "ci", "ops", "deploy", "alert", "编译", "测试", "开发", "工程", "单测", "巡检", "监控", "部署", "值守"} {
		if strings.Contains(low, kw) {
			return CharKuro, true
		}
	}
	return "", false
}

func actorHash(seed string) int {
	h := 0
	for i := 0; i < len(seed); i++ {
		h = h*31 + int(seed[i])
	}
	if h < 0 {
		h = -h
	}
	return h
}

// CharacterForKey deterministically selects a Live2D character for a single actor key,
// respecting explicit skinOverrides first, then agentKind / role hint / deterministic hash.
func CharacterForKey(key string, agentKind string, skinOverrides map[string]string) CharacterID {
	if skinOverrides != nil {
		if raw, ok := skinOverrides[key]; ok {
			if id, valid := ParseCharacterID(raw); valid {
				return id
			}
		}
	}
	k := strings.ToLower(strings.TrimSpace(agentKind))
	if k != "" && k != "agent" {
		// Subagents/tasks sharing the coordinator's agentKind get role/hash diversity when key marks a worker.
		lowKey := strings.ToLower(key)
		isWorker := strings.HasPrefix(lowKey, "task:") || strings.HasPrefix(lowKey, "swarm:") || strings.HasPrefix(lowKey, "member:")
		if isWorker {
			if roleChar, ok := preferredRoleCharacter(key); ok {
				return roleChar
			}
			return AllCharacters[actorHash(key)%len(AllCharacters)]
		}
		return ResolveAgentDefaultCharacter(k)
	}
	if roleChar, ok := preferredRoleCharacter(key); ok {
		return roleChar
	}
	if key != "" {
		return AllCharacters[actorHash(key)%len(AllCharacters)]
	}
	return CharStella
}

// ActorSeed provides identity metadata for multi-actor distinct character assignment.
type ActorSeed struct {
	Key       string
	Name      string
	Role      string
	AgentKind string
	IsBoss    bool
}

// AssignDistinctCharacters assigns unique adorable Live2D characters across a squad
// (matching assignRoomRobotModels in AgentCollabStage.tsx) while honoring skinOverrides.
func AssignDistinctCharacters(seeds []ActorSeed, skinOverrides map[string]string) map[string]CharacterID {
	assigned := make(map[string]CharacterID, len(seeds))
	used := make(map[CharacterID]bool, len(AllCharacters))

	// 1. Honor explicit user skin overrides first.
	for _, s := range seeds {
		if skinOverrides == nil {
			continue
		}
		if raw, ok := skinOverrides[s.Key]; ok {
			if id, valid := ParseCharacterID(raw); valid {
				assigned[s.Key] = id
				used[id] = true
			}
		}
	}

	// 2. Boss / primary actor takes its canonical agent kind default if not overridden.
	for i, s := range seeds {
		if !s.IsBoss && i != 0 {
			continue
		}
		if _, ok := assigned[s.Key]; !ok {
			base := ResolveAgentDefaultCharacter(s.AgentKind)
			assigned[s.Key] = base
			used[base] = true
		}
		break
	}

	// 3. Remaining actors pick unused agentKind default -> unused role hint -> unused pool slot.
	for _, s := range seeds {
		if _, ok := assigned[s.Key]; ok {
			continue
		}
		if strings.TrimSpace(s.AgentKind) != "" && strings.ToLower(strings.TrimSpace(s.AgentKind)) != "agent" {
			base := ResolveAgentDefaultCharacter(s.AgentKind)
			if !used[base] {
				assigned[s.Key] = base
				used[base] = true
				continue
			}
		}
		if roleChar, ok := preferredRoleCharacter(s.Role + " " + s.Name + " " + s.Key); ok && !used[roleChar] {
			assigned[s.Key] = roleChar
			used[roleChar] = true
			continue
		}
		start := actorHash(s.Key) % len(AllCharacters)
		chosen := AllCharacters[start]
		for offset := 0; offset < len(AllCharacters); offset++ {
			cand := AllCharacters[(start+offset)%len(AllCharacters)]
			if !used[cand] {
				chosen = cand
				break
			}
		}
		assigned[s.Key] = chosen
		used[chosen] = true
	}
	return assigned
}

// --- Native GPU Articulated Live2D Renderer ---

// RigOptions configures one rendered Live2D character box.
type RigOptions struct {
	Key        string      // optional explicit UI key
	ActorKey   string      // deterministic blink & sway phase seed
	Character  CharacterID // defaults to CharStella
	State      MascotState // working | idle | approval | happy
	Framing    Framing     // FramingFull (default) | FramingBust
	Size       float32     // square width & height in DIPs (defaults to 112)
	Paused     bool        // freezes ambient motion and stops requesting animation frames
	ImpulseAt  time.Time   // timestamp of last poke/treat/skin-switch for analytic spring bounce
	Talking    bool        // enables natural mouth lip-sync chatter
	DropShadow bool        // renders a subtle ground contact shadow under feet (FramingFull only)
	// Optional pointer coords in local [0..Size] space (when parent tracks pointer).
	HasPointer bool
	PointerX   float32
	PointerY   float32
	// Optional motion & posture overrides driven by free-roaming & drag-and-drop stage.
	Facing   int  // -1 faces left, 1 or 0 faces right
	Moving   bool // gentle rhythmic walking bounce & leg/arm stride swing while strolling
	Dragging bool // cute lifted hover pose with slight dangle tilt while user drags
	// Optional deterministic timestamp for visual snapshot tests (zero uses painter.Now()).
	FixedNow time.Time
}

// RenderRig renders an articulated Live2D mascot character directly onto the MyGo GPU scene graph.
// The returned Element is PassThrough so it never intercepts clicks from a parent button/card.
func RenderRig(opts RigOptions) ui.Element {
	c := ui.Current()
	if c == nil {
		return ui.Element{}
	}
	size := opts.Size
	if size <= 0 {
		size = 112
	}
	spec := specPtrFor(opts.Character)
	if opts.Framing == "" {
		opts.Framing = FramingFull
	}
	if opts.State == "" {
		opts.State = StateIdle
	}
	key := opts.Key
	if key == "" {
		if opts.ActorKey != "" {
			key = "l2d-" + opts.ActorKey + "-" + string(spec.ID)
		} else {
			key = "l2d-" + string(spec.ID)
		}
	}

	box := ui.Box().
		Key(key).
		Style(style.Width(size), style.Height(size), style.NoShrink(true)).
		PassThrough(true)

	// Gaze pointer target supplied explicitly via opts (box stays PassThrough so it
	// never intercepts clicks from parent companion buttons or triggers pointer rebuilds).
	hasPtr := opts.HasPointer
	ptrX, ptrY := opts.PointerX, opts.PointerY

	actorSeed := opts.ActorKey
	if actorSeed == "" {
		actorSeed = string(spec.ID)
	}
	phaseHash := actorHash(actorSeed)

	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		now := opts.FixedNow
		if now.IsZero() {
			now = painter.Now()
		}
		drawRig(painter, r, spec, opts, phaseHash, now, hasPtr, ptrX, ptrY)

		// Performance guard: NEVER schedule animation frames when paused or frozen!
		// Cap GPU animation cadence so D3D11/Metal stay silky without saturating frame submission.
		if !opts.Paused && opts.FixedNow.IsZero() {
			impActive := !opts.ImpulseAt.IsZero() && now.Sub(opts.ImpulseAt) >= 0 && now.Sub(opts.ImpulseAt) < 1500*time.Millisecond
			switch {
			case opts.State == StateWorking || opts.State == StateApproval || opts.State == StateHappy || opts.Moving || opts.Dragging || impActive:
				painter.AnimationFrameRate(30)
			case opts.Framing == FramingBust:
				painter.AnimationFrameRate(12)
			default:
				painter.AnimationFrameRate(15)
			}
		}
	})

	return box
}

func drawRig(
	painter *ui.Painter,
	r ui.Rect,
	spec *CharacterSpec,
	opts RigOptions,
	phaseHash int,
	now time.Time,
	hasPtr bool,
	ptrX, ptrY float32,
) {
	s := min(r.W, r.H)
	if s <= 1 {
		return
	}
	dst := ui.Rect{
		X: r.X + (r.W-s)*0.5,
		Y: r.Y + (r.H-s)*0.5,
		W: s,
		H: s,
	}

	phaseOff := float64(phaseHash%628) / 100.0
	t := float64(now.UnixNano())/1e9 + phaseOff
	ambient := 1.0
	if opts.Paused {
		ambient = 0.0
	}

	// Analytic damped spring impulse from poke / treat / skin-switch (zero mutable state, race-free).
	var hopY, squashScale, impHeadRoll, impWing, impEar, impTail, impArm float64
	squashScale = 1.0
	impTalking := false
	if !opts.ImpulseAt.IsZero() {
		elapsed := now.Sub(opts.ImpulseAt).Seconds()
		if elapsed >= 0 && elapsed < 1.45 {
			env := math.Exp(-5.2 * elapsed)
			dir := 1.0
			if phaseHash%2 == 1 {
				dir = -1.0
			}
			hopY = -math.Abs(math.Sin(elapsed*9.6)) * 0.062 * env
			squashScale = 1.0 + math.Sin(elapsed*14.0)*0.052*env
			impHeadRoll = dir * math.Sin(elapsed*13.0) * 11.5 * env
			impWing = math.Sin(elapsed*18.0) * 15.0 * env
			impEar = math.Sin(elapsed*20.0) * 13.0 * env
			impTail = dir * math.Sin(elapsed*16.0) * 18.0 * env
			impArm = math.Sin(elapsed*12.5) * 17.0 * env
			impTalking = elapsed < 1.2
		}
	}

	facingLeft := opts.Facing < 0 && opts.Framing == FramingFull
	isDragging := opts.Dragging && opts.Framing == FramingFull
	isWalking := opts.Moving && !opts.Paused && !isDragging && opts.Framing == FramingFull

	// Cursor gaze targeting in [-1, 1].
	var lookX, lookY float64
	if hasPtr {
		eyeCX := s * 0.5
		eyeCY := s * spec.EyeCenterYRatio
		dx := float64(ptrX - eyeCX)
		dy := float64(ptrY - eyeCY)
		dist := math.Hypot(dx, dy)
		att := 1.0
		if opts.State == StateWorking {
			att = clamp64(1.25-dist/820.0, 0.42, 1.0)
		}
		lookX = math.Tanh(dx/190.0) * att
		lookY = math.Tanh(dy/170.0) * att
		if facingLeft {
			lookX = -lookX
		}
	} else if !opts.Paused {
		switch opts.State {
		case StateWorking:
			lookX = math.Sin(t*1.8) * 0.55
			lookY = 0.48 + math.Sin(t*3.6)*0.12
		case StateIdle:
			lookX = math.Sin(t*0.75)*0.52 + math.Sin(t*1.9)*0.12
			lookY = math.Sin(t*0.52+0.8) * 0.24
		}
	}

	// Core breathing & state kinematics.
	breath := math.Sin(t*2.2) * ambient
	upperY := breath * -0.011 * float64(s)
	upperRot := lookX*3.2 + math.Sin(t*1.1)*1.3*ambient
	chestScaleY := 1.0 + breath*0.025
	skirtRot := -upperRot*0.55 + math.Sin(t*2.2-0.6)*2.2*ambient

	headX := lookX * 0.017 * float64(s)
	headY := lookY*0.011*float64(s) + breath*0.006*float64(s)
	headRoll := lookX*9.5 + math.Sin(t*1.35)*3.6*ambient + impHeadRoll
	headYaw := lookX * 11.0
	headPitch := -lookY*6.5 + breath*1.4
	if opts.Framing == FramingBust {
		headX *= 0.38
		headY *= 0.45
		headRoll *= 0.48
		headYaw *= 0.45
		upperRot *= 0.35
	}

	armL := (5.0+math.Sin(t*2.2+0.4)*9.5)*ambient + impArm
	armR := (-5.0-math.Sin(t*2.2+0.4)*9.5)*ambient - impArm

	switch opts.State {
	case StateWorking:
		if !opts.Paused {
			tapL := math.Sin(t * 13.5)
			tapR := math.Sin(t*13.5 + math.Pi*0.85)
			armL = 21.0 + tapL*13.5 + impArm
			armR = -21.0 - tapR*13.5 - impArm
			headRoll = lookX*6.5 + math.Sin(t*6.75)*3.8 + impHeadRoll
			headPitch = -5.5 + math.Sin(t*6.75)*2.5
			headY = (0.008 + math.Abs(math.Sin(t*6.75))*0.007) * float64(s)
			upperY = math.Sin(t*6.75) * -0.008 * float64(s)
		} else {
			armL = 18.0
			armR = -18.0
		}
	case StateApproval:
		wave := math.Sin(t*8.4) * ambient
		armL = 35.0 + wave*15.0 + impArm
		armR = -35.0 - wave*15.0 - impArm
		headRoll = -4.0 + math.Sin(t*4.2)*7.5*ambient + lookX*4.5 + impHeadRoll
		headY = (-0.008 + math.Sin(t*8.4)*0.006) * float64(s) * ambient
		upperY = -math.Abs(math.Sin(t*4.2)) * 0.020 * float64(s) * ambient
		chestScaleY = 1.0 + math.Sin(t*8.4)*0.030*ambient
		skirtRot = math.Sin(t*4.2-0.5) * 4.8 * ambient
	case StateHappy:
		cheer := math.Sin(t*9.2) * ambient
		armL = 33.0 + cheer*16.0 + impArm
		armR = -33.0 + cheer*16.0 - impArm
		headRoll = math.Sin(t*4.6)*9.0*ambient + lookX*4.5 + impHeadRoll
		headY = (-0.009 + math.Sin(t*9.2)*0.007) * float64(s) * ambient
		upperY = -math.Abs(math.Sin(t*4.6)) * 0.024 * float64(s) * ambient
		chestScaleY = 1.0 + math.Sin(t*9.2)*0.032*ambient
		skirtRot = math.Sin(t*4.6-0.5) * 5.5 * ambient
	}

	// Walking gait & lifted drag dangle kinematics.
	var bodyRot, legSkew, legRot, walkBounce float64
	bodyScale := float32(1.0)
	if isDragging {
		danglePhase := t * 13.5
		bodyScale = 1.06
		bodyRot = -4.5 + math.Sin(danglePhase)*6.5*ambient
		hopY -= 0.064
		armL = 30.0 + math.Sin(danglePhase)*12.0*ambient + impArm
		armR = -30.0 - math.Sin(danglePhase)*12.0*ambient - impArm
		headRoll += math.Sin(danglePhase+0.6) * 5.0 * ambient
		legSkew = math.Sin(danglePhase+0.8) * 5.5 * ambient
		legRot = math.Sin(danglePhase+0.8) * 4.8 * ambient
		impWing += math.Sin(danglePhase) * 10.0 * ambient
		impTail += math.Sin(danglePhase+0.4) * 12.0 * ambient
	} else if isWalking {
		walkSin := math.Sin(t * 12.0)
		walkBounce = -math.Abs(math.Sin(t*6.0)) * 0.032
		hopY += walkBounce
		bodyRot = walkSin * 4.0
		upperRot += 2.6 + walkSin*1.8
		skirtRot += walkSin * 4.5
		if opts.State != StateApproval && opts.State != StateHappy {
			armL += walkSin * 13.5
			armR += walkSin * 13.5
		}
		legSkew = walkSin * 4.2
		legRot = walkSin * 2.6
	}

	// Deterministic periodic natural blink (every 3.6..4.9s for ~130ms, occasional double blink).
	blinking := false
	if !opts.Paused && opts.State != StateHappy && opts.State != StateApproval {
		period := 3.6 + float64(phaseHash%14)*0.1
		cycleIdx := int(math.Floor((t + phaseOff*0.37) / period))
		cy := math.Mod(t+phaseOff*0.37, period)
		if cy < 0 {
			cy += period
		}
		if cy < 0.13 {
			blinking = true
		} else if cycleIdx%3 == 0 && cy >= 0.22 && cy < 0.34 {
			blinking = true
		}
	}

	// Mouth open vs closed (open during happy, approval, or active speech chatter).
	mouthOpen := opts.State == StateHappy || opts.State == StateApproval
	if !mouthOpen && !opts.Paused && (opts.Talking || impTalking) {
		syllable := math.Sin(t*16.5) + 0.55*math.Sin(t*27.3)
		mouthOpen = syllable > -0.15
	} else if !mouthOpen && opts.State == StateWorking && !opts.Paused {
		mouthOpen = math.Sin(t*1.6) > 0.76
	}

	pivotPt := func(p [2]float32) (float32, float32) {
		return dst.X + p[0]*s, dst.Y + p[1]*s
	}

	drawLayers := func() {
		// Subtle ground contact shadow beneath feet (FramingFull only).
		if opts.DropShadow && opts.Framing == FramingFull {
			shScale := float32(1.0)
			shAlphaOuter := float32(0.10)
			shAlphaInner := float32(0.14)
			shBaseY := dst.Y + s*0.915
			if isDragging {
				shScale = 0.68
				shAlphaOuter = 0.05
				shAlphaInner = 0.07
				shBaseY = dst.Y + s*0.955
			} else if isWalking {
				shScale = float32(clamp64(1.0+walkBounce*4.2, 0.84, 1.0))
			}
			shW := s * 0.52 * shScale
			shH := max(float32(4), s*0.068*shScale)
			shX := dst.X + (s-shW)*0.5
			shY := shBaseY - shH*0.5
			painter.Fill(ui.Rect{X: shX, Y: shY, W: shW, H: shH}, style.RGBA(24, 23, 19, shAlphaOuter), shH*0.5)
			inW := shW * 0.68
			inH := shH * 0.68
			painter.Fill(ui.Rect{X: dst.X + (s-inW)*0.5, Y: shY + (shH-inH)*0.5, W: inW, H: inH}, style.RGBA(24, 23, 19, shAlphaInner), inH*0.5)
		}

		// Spring hop / squash / facing mirror / walking waddle / drag dangle transform.
		facingScaleX := float32(1.0)
		if facingLeft {
			facingScaleX = -1.0
		}
		pivotY := dst.Y + s*0.92
		if isDragging {
			pivotY = dst.Y + s*0.50
		}
		hopTx := ui.Scaling(facingScaleX*bodyScale*float32(2.0-squashScale), bodyScale*float32(squashScale)).
			Then(ui.Rotation(float32(bodyRot))).
			Then(ui.Translation(0, float32(hopY)*s))
		painter.Transform(hopTx.Around(dst.X+s*0.5, pivotY), func() {
			// 1. Tail (Kuro feline swish / Mochi shiba wag) — sits cleanly behind legs & torso.
			if spec.Layers.Tail != "" {
				if bmp := DecodeLayer(spec.Layers.Tail); bmp != nil {
					isShiba := spec.TailStyle == "shiba"
					tailFreq, tailAmp := 2.3, 13.0
					if isShiba {
						tailFreq, tailAmp = 4.8, 12.5
					}
					switch opts.State {
					case StateHappy, StateApproval:
						if isShiba {
							tailFreq, tailAmp = 12.0, 19.0
						} else {
							tailFreq, tailAmp = 6.2, 18.0
						}
					case StateWorking:
						if isShiba {
							tailFreq, tailAmp = 7.4, 10.5
						} else {
							tailFreq, tailAmp = 4.2, 11.5
						}
					}
					tailRot := clamp64(math.Sin(t*tailFreq)*tailAmp*ambient+upperRot*0.8+impTail, -24, 24)
					skew := clamp64(-tailRot*0.28, -9, 9)
					tx, ty := pivotPt(spec.Pivots.Tail)
					painter.Transform(ui.Skewing(float32(skew), 0).Then(ui.Rotation(float32(tailRot))).Around(tx, ty), func() {
						drawLayer(painter, bmp, dst)
					})
				}
			}

			// 2. Planted or striding/dangling legs.
			if bmp := DecodeLayer(spec.Layers.Legs); bmp != nil {
				if legRot != 0 || legSkew != 0 {
					lx, ly := pivotPt(spec.Pivots.Waist)
					painter.Transform(ui.Skewing(float32(legSkew), 0).Then(ui.Rotation(float32(legRot))).Around(lx, ly), func() {
						drawLayer(painter, bmp, dst)
					})
				} else {
					drawLayer(painter, bmp, dst)
				}
			}

			// 3. Waist-pivoted skirt (Stella Classic, Kuro, Sora).
			if spec.Layers.Skirt != "" {
				if bmp := DecodeLayer(spec.Layers.Skirt); bmp != nil {
					sx, sy := pivotPt(spec.Pivots.Skirt)
					sk := clamp64(-skirtRot*0.65, -8, 8)
					painter.Transform(ui.Skewing(float32(sk), 0).Then(ui.Rotation(float32(skirtRot*0.45))).Around(sx, sy), func() {
						drawLayer(painter, bmp, dst)
					})
				}
			}

			// 4. Upper Body Group (pivots at Waist, carries wings, back hair, arms, jacket, head & VFX).
			wx, wy := pivotPt(spec.Pivots.Waist)
			upperTx := ui.Rotation(float32(upperRot)).
				Then(ui.Translation(0, float32(upperY)))
			painter.Transform(upperTx.Around(wx, wy), func() {
				// 4a. Wings (Stella angel wings & Sora messenger wings) — behind hair & jacket.
				if spec.Layers.WingLeft != "" || spec.Layers.WingRight != "" {
					isMessenger := spec.WingStyle == "messenger"
					wFreq, wAmp, wLift := 2.35, 8.5, 2.0
					if isMessenger {
						wFreq, wAmp, wLift = 3.8, 11.0, 3.2
					}
					switch opts.State {
					case StateHappy, StateApproval:
						if isMessenger {
							wFreq, wAmp, wLift = 11.0, 15.5, 7.5
						} else {
							wFreq, wAmp, wLift = 7.2, 13.5, 7.0
						}
					case StateWorking:
						if isMessenger {
							wFreq, wAmp, wLift = 6.4, 9.0, 4.2
						} else {
							wFreq, wAmp, wLift = 4.1, 7.2, 4.0
						}
					}
					flap := clamp64(wLift*ambient+math.Sin(t*wFreq)*wAmp*ambient+impWing, -14, 24)
					scaleX := float32(1.0 - math.Abs(flap)*0.004)
					if bmp := DecodeLayer(spec.Layers.WingLeft); bmp != nil {
						px, py := pivotPt(spec.Pivots.WingL)
						// Positive rotation lifts left wingtip upward cleanly.
						painter.Transform(ui.Scaling(scaleX, 1).Then(ui.Rotation(float32(flap))).Around(px, py), func() {
							drawLayer(painter, bmp, dst)
						})
					}
					if bmp := DecodeLayer(spec.Layers.WingRight); bmp != nil {
						px, py := pivotPt(spec.Pivots.WingR)
						// Negative rotation lifts right wingtip upward cleanly.
						painter.Transform(ui.Scaling(scaleX, 1).Then(ui.Rotation(float32(-flap))).Around(px, py), func() {
							drawLayer(painter, bmp, dst)
						})
					}
				}

				// 4b. Back hair curtain (Stella) or twin-tails (Stella Classic).
				if spec.Layers.BackHair != "" {
					if bmp := DecodeLayer(spec.Layers.BackHair); bmp != nil {
						bh := clamp64(-headRoll*0.68+math.Sin(t*1.85)*4.5*ambient, -13, 13)
						bhx := float32(clamp64(-headX*0.9, -0.022*float64(s), 0.022*float64(s)))
						px, py := pivotPt(spec.Pivots.BackHair)
						painter.Transform(
							ui.Skewing(float32(clamp64(-bh*0.35, -6, 6)), 0).
								Then(ui.Rotation(float32(bh))).
								Then(ui.Translation(bhx, float32(headY*0.42))).
								Around(px, py), func() {
								drawLayer(painter, bmp, dst)
							},
						)
					}
				}
				if spec.Layers.BackHairLeft != "" || spec.Layers.BackHairRight != "" {
					breeze := math.Sin(t*2.0) * 5.8 * ambient
					spread := 2.4 * ambient
					if opts.State == StateHappy || opts.State == StateApproval {
						spread = 9.5 + math.Sin(t*6.8)*7.5*ambient
					}
					hx := float32(clamp64(-headX*0.9, -0.022*float64(s), 0.022*float64(s)))
					if bmp := DecodeLayer(spec.Layers.BackHairLeft); bmp != nil {
						hl := clamp64(-headRoll*1.1+breeze+spread, -22, 26)
						px, py := pivotPt(spec.Pivots.HairL)
						painter.Transform(ui.Rotation(float32(hl)).Then(ui.Translation(hx, float32(headY*0.5))).Around(px, py), func() {
							drawLayer(painter, bmp, dst)
						})
					}
					if bmp := DecodeLayer(spec.Layers.BackHairRight); bmp != nil {
						hr := clamp64(-headRoll*1.1+breeze-spread, -26, 22)
						px, py := pivotPt(spec.Pivots.HairR)
						painter.Transform(ui.Rotation(float32(hr)).Then(ui.Translation(hx, float32(headY*0.5))).Around(px, py), func() {
							drawLayer(painter, bmp, dst)
						})
					}
				}

				// 4c. Arms (pivoted cleanly behind jacket shoulder seam).
				if bmp := DecodeLayer(spec.Layers.ArmLeft); bmp != nil {
					px, py := pivotPt(spec.Pivots.ArmL)
					painter.Transform(ui.Rotation(float32(armL)).Around(px, py), func() {
						drawLayer(painter, bmp, dst)
					})
				}
				if bmp := DecodeLayer(spec.Layers.ArmRight); bmp != nil {
					px, py := pivotPt(spec.Pivots.ArmR)
					painter.Transform(ui.Rotation(float32(armR)).Around(px, py), func() {
						drawLayer(painter, bmp, dst)
					})
				}

				// 4d. Jacket / torso with subtle breathing scale.
				if bmp := DecodeLayer(spec.Layers.Jacket); bmp != nil {
					px, py := pivotPt(spec.Pivots.Jacket)
					painter.Transform(ui.Scaling(1, float32(chestScaleY)).Around(px, py), func() {
						drawLayer(painter, bmp, dst)
					})
				}

				// 4e. Head Group (pivots at Neck with gentle roll, 2.5D yaw/pitch perspective & gaze).
				drawHead := func() {
					// Antenna (Stella Classic) — tucked behind head base.
					if spec.Layers.Antenna != "" {
						if bmp := DecodeLayer(spec.Layers.Antenna); bmp != nil {
							antRot := clamp64(-headRoll*1.1+math.Sin(t*3.1)*6.0*ambient-impHeadRoll*0.9, -28, 28)
							if math.Abs(antRot) > 0.01 {
								px, py := pivotPt(spec.Pivots.Antenna)
								painter.Transform(ui.Rotation(float32(antRot)).Around(px, py), func() {
									drawLayer(painter, bmp, dst)
								})
							} else {
								drawLayer(painter, bmp, dst)
							}
						}
					}

					// Animal Ears (Kuro cat ears / Mochi shiba ears) — tucked behind skull.
					if spec.Layers.EarLeft != "" || spec.Layers.EarRight != "" {
						alertPerk := 0.0
						if opts.State == StateApproval || opts.State == StateHappy {
							alertPerk = 4.2
						}
						// Occasional playful ear twitch phased deterministically per actor.
						var twitchL, twitchR float64
						if !opts.Paused {
							twPeriod := 3.1 + float64(phaseHash%17)*0.12
							twCycle := math.Mod(t+phaseOff*0.5, twPeriod)
							if twCycle < 0 {
								twCycle += twPeriod
							}
							if twCycle < 0.28 {
								flick := math.Sin(twCycle/0.28*math.Pi) * 10.5
								if int(t/twPeriod)%2 == 0 {
									twitchL = -flick
								} else {
									twitchR = flick
								}
							}
						}
						earLRot := clamp64(alertPerk-headRoll*0.38+math.Sin(t*2.6+0.3)*2.0*ambient+twitchL-impEar*0.6, -14, 8)
						earRRot := clamp64(-alertPerk-headRoll*0.38+math.Sin(t*2.6+1.4)*2.0*ambient+twitchR+impEar*0.6, -8, 14)
						if bmp := DecodeLayer(spec.Layers.EarLeft); bmp != nil {
							if math.Abs(earLRot) > 0.01 {
								px, py := pivotPt(spec.Pivots.EarL)
								painter.Transform(ui.Rotation(float32(earLRot)).Around(px, py), func() {
									drawLayer(painter, bmp, dst)
								})
							} else {
								drawLayer(painter, bmp, dst)
							}
						}
						if bmp := DecodeLayer(spec.Layers.EarRight); bmp != nil {
							if math.Abs(earRRot) > 0.01 {
								px, py := pivotPt(spec.Pivots.EarR)
								painter.Transform(ui.Rotation(float32(earRRot)).Around(px, py), func() {
									drawLayer(painter, bmp, dst)
								})
							} else {
								drawLayer(painter, bmp, dst)
							}
						}
					}

					// Head base + eye sclera.
					if bmp := DecodeLayer(spec.Layers.HeadSclera); bmp != nil {
						drawLayer(painter, bmp, dst)
					}

					// Eyes: approval -> eyesApproval, happy -> eyesHappy, blink -> eyesBlink, else gaze-tracking iris!
					switch {
					case opts.State == StateApproval:
						if bmp := DecodeLayer(spec.Layers.EyesApproval); bmp != nil {
							drawLayer(painter, bmp, dst)
						}
					case opts.State == StateHappy:
						if bmp := DecodeLayer(spec.Layers.EyesHappy); bmp != nil {
							drawLayer(painter, bmp, dst)
						}
					case blinking:
						if bmp := DecodeLayer(spec.Layers.EyesBlink); bmp != nil {
							drawLayer(painter, bmp, dst)
						}
					default:
						if iris := DecodeLayer(spec.Layers.EyesIris); iris != nil {
							// Clamp iris glide smoothly inside ±2.5% X / ±1.6% Y and crop directly via
							// UV source sub-rect (zero painter.Clip inside 3D headTx -> zero CPU/GPU clip masks!).
							ixRatio := float32(clamp64(lookX*0.024, -0.025, 0.025))
							iyRatio := float32(clamp64(lookY*0.015, -0.016, 0.016))
							iw, ih := iris.Size()
							if iw > 0 && ih > 0 {
								drawSocket := func(sock [4]float32) {
									u0 := sock[0] - ixRatio
									u1 := sock[2] - ixRatio
									v0 := sock[1] - iyRatio
									v1 := sock[3] - iyRatio
									if u0 < 0 {
										u0 = 0
									}
									if v0 < 0 {
										v0 = 0
									}
									if u1 > 1 {
										u1 = 1
									}
									if v1 > 1 {
										v1 = 1
									}
									if u1 <= u0 || v1 <= v0 {
										return
									}
									srcCrop := ui.Rect{
										X: u0 * float32(iw),
										Y: v0 * float32(ih),
										W: (u1 - u0) * float32(iw),
										H: (v1 - v0) * float32(ih),
									}
									dstClip := ui.Rect{
										X: dst.X + (u0+ixRatio)*s,
										Y: dst.Y + (v0+iyRatio)*s,
										W: (u1 - u0) * s,
										H: (v1 - v0) * s,
									}
									painter.ImageRegion(iris, srcCrop, dstClip, ui.ImageOptions{})
								}
								drawSocket(spec.EyeSocketL)
								drawSocket(spec.EyeSocketR)
								maybeReleaseLayerPixels(painter, iris)
							}
						}
					}

					// Mouth closed patch (hidden when beaming / talking so open smile beneath shows!).
					if !mouthOpen {
						if bmp := DecodeLayer(spec.Layers.MouthClosed); bmp != nil {
							drawLayer(painter, bmp, dst)
						}
					}
				}
				if math.Abs(headYaw) > 0.01 || math.Abs(headPitch) > 0.01 {
					nx, ny := pivotPt(spec.Pivots.Neck)
					// Gentle 2.5D affine head turn approximation (foreshortening + subtle skew) for 2D ui.Matrix painting.
					yawRad := headYaw * math.Pi / 180.0
					pitchRad := headPitch * math.Pi / 180.0
					sx := float32(clamp64(math.Cos(yawRad), 0.88, 1.0))
					sy := float32(clamp64(math.Cos(pitchRad), 0.90, 1.0))
					skewX := float32(clamp64(headYaw*0.18, -4.5, 4.5))
					skewY := float32(clamp64(-headPitch*0.14, -3.5, 3.5))
					headTx := ui.Scaling(sx, sy).
						Then(ui.Skewing(skewX, skewY)).
						Then(ui.Rotation(float32(headRoll))).
						Then(ui.Translation(float32(headX), float32(headY)))
					painter.Transform(headTx.Around(nx, ny), drawHead)
				} else if math.Abs(headRoll) > 0.01 || math.Abs(headX) > 0.01 || math.Abs(headY) > 0.01 {
					nx, ny := pivotPt(spec.Pivots.Neck)
					headTx := ui.Rotation(float32(headRoll)).
						Then(ui.Translation(float32(headX), float32(headY)))
					painter.Transform(headTx.Around(nx, ny), drawHead)
				} else {
					drawHead()
				}

				// 4f. State VFX overlays (holographic typing console & celebratory starlight aura).
				if opts.State == StateWorking && opts.Framing == FramingFull {
					if bmp := DecodeLayer(spec.Layers.VFXWorking); bmp != nil {
						holoFloat := float32(math.Sin(t*3.1)*0.016*ambient) * s
						holoX := float32(-headX * 0.42)
						painter.Transform(ui.Translation(holoX, holoFloat).Around(dst.X+s*0.5, dst.Y+s*0.56), func() {
							drawLayer(painter, bmp, dst)
						})
					}
				}
				if opts.State == StateHappy || opts.State == StateApproval {
					if bmp := DecodeLayer(spec.Layers.VFXHappy); bmp != nil {
						orbRot := float32(math.Sin(t*2.4) * 6.5 * ambient)
						orbScale := float32(1.0 + math.Sin(t*4.0)*0.042*ambient)
						painter.Transform(ui.Scaling(orbScale, orbScale).Then(ui.Rotation(orbRot)).Around(dst.X+s*0.5, dst.Y+s*0.32), func() {
							drawLayer(painter, bmp, dst)
						})
					}
				}
			})
		})
	}

	if opts.Framing == FramingBust {
		// Use hard rectangular scissor (radius 0) around transformed layers so MyGo GPU
		// uses a zero-cost hardware scissor rect instead of allocating a rounded clip-mask texture.
		painter.Clip(r, 0, func() {
			bx, by := pivotPt(spec.Pivots.BustOrigin)
			bustTx := ui.Scaling(spec.Pivots.BustScale, spec.Pivots.BustScale).
				Then(ui.Translation(0, spec.Pivots.BustY*s))
			painter.Transform(bustTx.Around(bx, by), drawLayers)
		})
		return
	}

	// FramingFull: slight 1.04 optical showcase fill matching CSS .l2d-viewport.
	painter.Transform(ui.Scaling(1.04, 1.04).Around(dst.X+s*0.5, dst.Y+s*0.52), drawLayers)
}

func drawLayer(painter *ui.Painter, bmp *ui.Bitmap, dst ui.Rect) {
	if bmp == nil {
		return
	}
	painter.ImageRegion(bmp, ui.Rect{}, dst, ui.ImageOptions{})
	maybeReleaseLayerPixels(painter, bmp)
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
