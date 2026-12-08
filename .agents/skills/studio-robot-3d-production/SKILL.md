---
name: studio-robot-3d-production
description: >-
  End-to-end 3D Blender Cycles modeling, animation, premultiplied-alpha
  Animated WebP packaging, and frontend integration workflow for Astrorder's
  Braun ET66 mini-bot characters (`frontend/public/studio-robots/<kind>/*.webp`)
  used in the frameless roaming `AgentCollabStage` ("工位小剧场"). Use whenever
  designing or adding new 3D studio robot characters, re-rendering animation
  states (`working`, `idle`, `approval`, `happy`), fixing dual-theme edge/shadow
  artifacts, or wiring new robot models into `AgentCollabStage`.
---

# Astrorder 3D Studio Robot Production

Standard workflow for producing Blender 5.1 Cycles-rendered, transparent-background looping Animated WebP mini-robots for Astrorder's frameless roaming companion playground (`AgentCollabStage`), calibrated for both light (`#f5f3ea`) and dark (`#1a1c22`) themes with zero frame-to-frame jump.

## 1. Character Design & Proportions Standard

Before designing a new character, read [character-roster.md](./references/character-roster.md) to avoid duplicating shell hues, eye colors, or head silhouettes across the existing 10 characters (`antigravity`, `codex`, `hermes`, `default`, `scout`, `studio`, `engineer`, `radar`, `scholar`, `catbot`).

- **Silhouette**: Q-version desktop collector figurine (`~1:1` head-to-body ratio), rounded Braun ET66 beveled shell (`add_rounded_box` / `bmesh` bevels), glossy curved dark OLED faceplate (`#13161b`, `Roughness 0.18`, `Coat Weight 0.72`, `Coat Roughness 0.08`), expressive glowing eyes, stubby articulated arms & feet, and **1 distinct silhouette accessory** (ears, beret, radar dish, wings, hard hat, glasses, etc.) with secondary follow-through motion.
- **PBR Material Recipe (Blender 5.1 compatible, locale-independent)**:
  - Convert sRGB hex to linear RGBA before assigning shader inputs.
  - Matte ABS shell: `Principled BSDF` (`Roughness 0.34–0.42`, `Specular IOR Level 0.45`) + `ShaderNodeAmbientOcclusion` (`samples=8, Distance=0.11`, `MULTIPLY` factor `0.32`) for crisp industrial seam depth + subtle procedural `ShaderNodeTexNoise` micro-bump (`Strength ~0.015–0.025`, or anisotropic `Mapping Scale (14, 140, 140)` for brushed aluminum).
  - Never rely on dark-only edges: dark-chassis characters (like `codex`) MUST include brushed-silver bevel trims and Rim Light separation so their silhouette stays sharp on `#1a1c22`.

## 2. Locked Studio Camera, Lighting & Cycles Light-Linking

Every robot and every animation state **MUST use the exact locked V1/V2 camera** so switching states or cycling skins (`换造型`) produces zero position jump:

- **Camera (`StudioCam`)**: `lens = 85.0mm`, `sensor_width = 36.0`, `target = (0.0, -0.06, 0.83)`, `dist = 6.62`, `elev = 20°`, `azim = +14°`, `direction.to_track_quat("-Z", "Y")`.
- **World (`BraunStudioWorld`)**: Vertical `Generated.Z` gradient ramp `#4a4c54 (0.12) -> #ccc8be (0.52) -> #fff8ec (0.90)` at `Strength = 0.42`.
- **5 Area Softboxes + Light-Linking Secret**:
  - `KeySoftbox` `(-1.8, -2.0, 4.2)` `#fff5e6` 94W; `FillSoftbox` `(2.6, -1.9, 1.8)` `#e6eefc` 36W;
  - `RimLeft` `(-2.1, 2.3, 2.2)` `#eef4ff` 118W; `RimRight` `(2.2, 2.2, 2.0)` `#ffeed4` 88W (mandatory for dark-mode outline pop!);
  - `TopSoftFill` `(0.0, -0.14, 4.4)` `#ffffff` 62W.
  - **CRITICAL**: Link `Key`, `Fill`, `RimLeft`, `RimRight` via `light.light_linking.receiver_collection = LightLink_RobotsOnly` (containing only robot collections) so **ONLY `TopSoftFill`** casts a soft, centered circular contact shadow onto `ShadowCatcherFloor` (`floor.is_shadow_catcher = True`). Without Light-Linking, side lights throw harsh angled shadows that clip against the `256×256` frame edges!
- **Cycles Render Settings**:
  - Engine: `CYCLES`, GPU via `HIP` (AMD RX 7900 XT on Windows host, auto-fallback `CPU`).
  - Supersampled PNG output: `384×384 RGBA`, `film_transparent = True`, `samples = 48`, `use_adaptive_sampling = True` (`adaptive_threshold = 0.012`), `OPENIMAGEDENOISE` (`RGB_ALBEDO_NORMAL`), `max_bounces = 8`.
  - Color Management: `AgX`, look `AgX - Medium High Contrast`, `exposure = -0.18`, `gamma = 1.0`.

## 3. Four Mandatory Seamless Periodic Animations

Render **16 frames** (`u = fi / 16.0`, `tau = 2 * pi * u`, exact period `1.0`) per state so frame 15 loops smoothly into frame 0 at **15 fps (`67ms/frame`)**:

1. **`working.webp`**: Seated behind mini Braun desk (`desk_root` visible), alternating arm typing (`4 * tau`), gentle torso/head bob (`2 * tau`), dynamic screen light energy pulse (`1.45 + 0.35 * sin(4 * tau)`).
2. **`idle.webp`**: Relaxed standing breathe (`sin(tau)`), natural blink window (`u in [0.68, 0.88]`), holding coffee mug (`idle_mug` visible) with 3 phase-staggered rising steam puffs (`su = (u + idx/3) % 1`).
3. **`approval.webp`**: Excited double-hop (`hop_phase = abs(sin(tau))`, squash & stretch volume-preserving scale), both arms raised high waving (`2 * tau`), pulsing starry eyes (`eyes_approval`).
4. **`happy.webp`**: Celebratory jump (`max(0, sin(tau))`) with landing squash dip, joyful `^ ^` curved eyes (`eyes_happy`), arms cheering, and 3 orbiting 3D orange-gold star props (`happy_stars_root`).

Always include **Hero Keyframe Pre-Check first** (`--mode hero`, sampling 1 frame per state) and visually inspect the dual-theme hero sheet BEFORE launching full 16-frame batch renders.

## 4. Premultiplied-Alpha Supersampling, WebP Packing & RIFF QA

Use [pack_studio_robot_webp.py](./scripts/pack_studio_robot_webp.py) on the rendered `384×384` RGBA PNG frames:

```bash
# 1) Hero keyframe dual-theme check first
python3 .agents/skills/studio-robot-3d-production/scripts/pack_studio_robot_webp.py \
  --mode hero \
  --kinds mybot \
  --in-dir /path/to/render_work \
  --out-dir /path/to/render_out

# 2) Full 16-frame Animated WebP packing + automated RIFF & margin QA
python3 .agents/skills/studio-robot-3d-production/scripts/pack_studio_robot_webp.py \
  --mode pack \
  --kinds mybot \
  --in-dir /path/to/render_work \
  --out-dir /path/to/render_out \
  --size 256 --fps 15 --quality 88
```

### Critical Packing Gotchas (Learned in Production)
- **Never resize transparent RGBA PNGs directly with Pillow `Image.resize()`**: It bleeds dark/white color into semi-transparent edges. The script premultiplies `RGB * A` in float32, Lanczos-resizes each channel `384 -> 256`, then unpremultiplies safely.
- **Contact shadow & zero-border cleanup**: Gently attenuates pure-dark shadow pixels (`lum < 0.06` -> `alpha * 0.65`), feathers faint dust within 6px of borders (`alpha < 0.35`), and zeroes pixels with `alpha <= 7` (`RGB = 0`) so all 4 corners are guaranteed `alpha == 0`.
- **Automated Hard QA Gates**: Every WebP must pass `256×256 RGBA`, `is_animated == True`, `16 frames`, RIFF `ANIM loop == 0`, all `ANMF` frame durations `== 67ms`, `max_corner_a == 0`, safe solid margins (`>= 8%`), and size `<= 200 KB` (auto-steps quality `88 -> 84 -> 80 -> 75` if needed).
- Always visually inspect `preview_sheet.png` (Light `#f5f3ea` + Dark `#1a1c22`) with `read_file` before installing.

## 5. Frontend Integration (`AgentCollabStage`) & Release Verification

1. Copy verified files to `frontend/public/studio-robots/<kind>/{working,idle,approval,happy}.webp`.
2. Register `<kind>` in `frontend/src/features/chat/AgentCollabStage.tsx`:
   - Add to `RobotModelKind`, `ALL_ROBOT_MODELS`, `VARIANT_POOL`, and `ROBOT_MODEL_LABELS`.
   - Optionally map thematic roles in `preferredRoleRobotKind()` so subagents with matching roles automatically pick the new character without duplicating skins in the same room.
   - Remember `AgentCollabStage` renders as a **frameless click-through roaming playground** showing only the main coordinator plus **actively `working` / `approval`** subagents & peers (never idle/completed subagents).
3. Add `<kind>` to the asset existence assertion in `frontend/src/features/chat/AgentCollabStage.test.tsx` and run:
   ```bash
   cd frontend && ./node_modules/.bin/vitest run src/features/chat/AgentCollabStage.test.tsx
   ```
4. Build & deploy locally in mandatory order (`desktop-wails.mjs build-packaged` -> browser `tsc -b && vite build` + `verify-frontend-dist.mjs --mode browser` -> `deploy-local.mjs --frontend --desktop`) and confirm **6/6 gates PASS** with Small Kernel PID unchanged.
