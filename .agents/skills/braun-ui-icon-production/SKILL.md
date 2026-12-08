---
name: braun-ui-icon-production
description: >-
  End-to-end production workflow for Astrorder's Dieter Rams / Braun ET66 matte
  colorful 3D UI icons (`frontend/public/ui-icons/*.webp`). Use whenever creating
  new UI icons, upgrading dark/monochrome icons to the cohesive Braun ET66 bright
  palette, batch-slicing 2x2/2x1 sprite sheets with matte white-halo removal and
  interior hole clearing, or wiring new icons into `SkeuoIcon`, `workbenchIcons`,
  desktop/mobile views, and PWA precache builds.
---

# Astrorder Braun ET66 UI Icon Production

Standard workflow for designing, generating, matte-extracting, QA-verifying, and wiring 3D tactile Braun ET66 UI icons across Astrorder (Desktop, Web, and Mobile PWA).

## 1. Visual Language & Palette Rules

All icons in `frontend/public/ui-icons/` share a single tactile Dieter Rams / Braun ET66 matte ABS plastic aesthetic:

- **Format**: `128×128 RGBA` transparent WebP (`quality=92, method=6`, typically 2.5–7.5 KB).
- **Camera & Lighting**: Straight-on orthographic front view, soft top-left studio lighting, gentle physical bevels, **zero** cast shadows on the background.
- **Core Material & Functional Color Tokens** (NO gloomy pitch-black slabs or heavy charcoal silhouettes):
  - Chassis / Primary body: Warm matte ivory ABS `#EAE6DB`
  - Metallic accents / clips / pins / rings: Matte brushed aluminum `#CFD4DC`
  - Primary interactive / structure: Cobalt blue `#3B6FD8`, cool slate-blue `#52729C`, soft sky/ice blue `#7CB0E6` / `#CBE0F6`
  - Brand accent / active / action: Braun vermilion orange `#E86228`, alert/stop red `#DE4B32`
  - Positive / confirmation / status: Sage-emerald green `#3F9F7A`
  - Warm highlight / tabs / clasps: Mustard yellow `#E5A935`
- **Gold-Standard Reference Icons** (pass 2–3 of these paths to `image-generator` for style anchoring):
  - `frontend/public/ui-icons/analytics.webp` (**DO NOT overwrite** unless explicitly asked)
  - `frontend/public/ui-icons/chat.webp`, `monitor.webp`, `compute.webp`, `learning.webp`

## 2. Batching & Prompting Rules (`image-generator`)

1. **Choose layout by relationship**:
   - **2×2 square (`1:1`)**: Standard batch for 4 independent icons (`TL, TR, BL, BR`).
   - **2×1 horizontal (`16:9`)**: Mandatory for exact chassis-matched state pairs (e.g., `draft-shelf` empty vs `draft-shelf-filled`) so outer shape, perspective, and lighting match pixel-for-pixel.
   - **1×1 standalone**: Use for topology-sensitive icons or targeted single-icon retries (e.g., `git-branch` Y-topology).
2. **Hard prompt constraints** (include verbatim in every `image-generator` brief):
   - Pure solid flat `#FFFFFF` white background everywhere around each icon.
   - NO grid lines, NO borders, NO frames, NO text labels, NO cast floor shadows on the white background.
   - Generous pure-white margin around every side of each quadrant so nothing clips.
   - Explicit negative rule: *"NO pitch-black or gloomy charcoal slabs!"*
3. **Mandatory visual pre-check**: Inspect every generated sheet with `read_file` **before slicing**. If any single icon has topology errors (extra lines, wrong shape) or dark muddy areas, regenerate ONLY that single icon as a `1:1` standalone rather than accepting a flawed glyph.

## 3. Slicing, Matte Keying & Interior Hole Clearing

Use the bundled reusable script [extract_braun_icon.py](./scripts/extract_braun_icon.py) to slice, matte-transparentize, normalize, and render dual-theme QA sheets before installing into `frontend/public/ui-icons/`:

```bash
# Example: extract a 2x2 sheet with interior hole clearing and render light/dark QA preview
python3 .agents/skills/braun-ui-icon-production/scripts/extract_braun_icon.py \
  --input /path/to/sheet.jpg \
  --layout 2x2 \
  --names play,stop,clock,tasks \
  --out-dir /tmp/icon-staging \
  --qa-out /tmp/icon-qa.png

# Example: sheet with enclosed white holes (format: name=x0,y0,x1,y1,min_px)
python3 .agents/skills/braun-ui-icon-production/scripts/extract_braun_icon.py \
  --input /path/to/sheet.jpg \
  --layout 2x2 \
  --names refresh,pin,target,briefcase \
  --hole briefcase=0.25,0.08,0.75,0.35,500 \
  --out-dir /tmp/icon-staging \
  --qa-out /tmp/icon-qa.png
```

### Critical Matting Gotchas (Learned in Production)
- **Protect warm-ivory highlights**: Outer flood-fill uses `(min_c >= 247) & (sat <= 9)` so warm ivory highlights (`R > B`, higher saturation) are never eaten while pure white JPEG background disappears cleanly.
- **Avoid false-positive specular holes**: Brushed silver rings/shackles/struts (e.g., `bell`, `approval-strict`, `graph`, `trash`) can contain pure-white specular spots (`20–923px` at 512px quadrant size). **Always** tune `min_px` in `--hole` above metallic highlight area (typically `1200` for large rings/shackles/triangles, `150–500` for small handles like `trash` / `briefcase`), inspect the printed `holes=[...]` log, and verify on the **dark `#1A1C22` QA panel** that metallic parts remain 100% solid!
- **White-halo decontamination & scale normalization**: The script performs 2px edge feathering (`soft_thr=237`, `sat<=18`), foreground color decontamination `(c - 255*(1-a)) / max(a, 0.14)`, and `1.12x` tight square normalization to `128×128 RGBA` (content bbox `~113–114px`, matching `analytics.webp`).

## 4. Dual-Theme Visual QA Checklist

Inspect `--qa-out` with `read_file` before copying staged `.webp` files into `frontend/public/ui-icons/`:
- [ ] All 4 corners report `corners=[0, 0, 0, 0]` (zero background residue).
- [ ] Zero white fringes or jagged halos on **dark `#1A1C22`** surface.
- [ ] Crisp silhouette & color pop at real UI size (**20–28px**) on both **light `#EBE9E2`** and **dark `#1A1C22`** surfaces.
- [ ] All intended open pockets (`settings` center, `approval-strict` shackle, `meetings` U-yoke, `accounts` clip slot, `groups` gap, `graph` triangle, `globe` arc, `bell` ring, `trash`/`briefcase` handles) show the dark background cleanly through with zero stray holes on metal surfaces.

## 5. Frontend Registration, Testing & Local Release

1. Copy verified `.webp` files into `frontend/public/ui-icons/<name>.webp` (never overwrite `analytics.webp` unless requested).
2. If adding **new** icon names:
   - Add union member(s) to `SkeuoIconName` in `frontend/src/components/SkeuoIcon.tsx`.
   - Export bound `createSkeuoIcon('<name>', <defaultSize>)` component(s) in `frontend/src/components/workbenchIcons.ts`.
   - Keep tiny micro chrome controls (`+`, `×`, `⋮`, `<`, `>`, `✓`, spinner) as crisp vector SVGs.
   - Append new names to `ALL_ICONS` in `frontend/src/components/SkeuoIcon.test.tsx`.
   - Note: `SkeuoIcon.test.tsx` asserts exact `src="/ui-icons/<name>.webp"` — do not append query strings to `skeuoIconSrc()`.
   - When placing `.astr-skeuo-icon` inside custom flex buttons/menus (like `.m-message-popover`), ensure `flex-shrink: 0` applies alongside `svg`.
3. Run unit tests:
   ```bash
   cd frontend && ./node_modules/.bin/vitest run src/components/SkeuoIcon.test.tsx
   ```
4. Build & deploy in **mandatory order** (desktop build overwrites `frontend/dist`, so always build browser dist second so `sw-astrorder.js` precaches all updated icons):
   ```bash
   node scripts/desktop-wails.mjs build-packaged
   cd frontend && ./node_modules/.bin/tsc -b && ./node_modules/.bin/vite build && cd ..
   node scripts/verify-frontend-dist.mjs --mode browser frontend/dist
   node scripts/deploy-local.mjs --frontend --desktop
   ```
5. Confirm all **6/6 gates PASS** and that Small Kernel `astrorder-sessiond.exe` PID remained unchanged.
