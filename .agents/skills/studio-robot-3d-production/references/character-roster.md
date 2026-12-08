# Astrorder 3D Studio Robot Character Roster (10 Shipped Models)

All 10 models live in `frontend/public/studio-robots/<kind>/{working,idle,approval,happy}.webp` (`256×256 RGBA`, `16 frames @ 15fps`, `loop=0`, `110–150 KB` each) and share the exact locked camera (`85mm`, `20°` pitch, `+14°` yaw) and 4-state animation grammar.

## V1 Core Brand Characters (4)

| Kind | Display Name | Shell / Trim Palette | Eyes & Accent | Signature Accessory & Secondary Motion |
| --- | --- | --- | --- | --- |
| `antigravity` | 暖白星序 | Matte warm ivory ABS (`#f6f4ec`) + light warm bevels | Braun vermilion orange (`#dc6028`) eyes + 3 ET66 chest dots | Top flexible antenna with glowing vermilion orb |
| `codex` | 炭黑极客 | Matte dark charcoal (`#2f333c`) + brushed-silver bevel rims | Mint green (`#5ce19e`) glowing terminal eyes | Twin mechanical keycap ears on top |
| `hermes` | 陶金飞翼 | Cream terracotta (`#f2e2cb`) + brushed bronze-gold (`#c88a4b`) | Warm amber gold (`#f7b84b`) eyes | Paired sculpted Braun mini wings on helmet sides |
| `default` | 银灰复古 | Brushed titanium silver-grey (`#d8d5cb`) | Warm orange eyes | Side Braun orange rotary dial knob + retro antenna |

## V2 Thematic Role Characters (6)

| Kind | Display Name | Role Regex Match (`preferredRoleRobotKind`) | Shell / Trim Palette | Signature Accessory & Secondary Motion |
| --- | --- | --- | --- | --- |
| `scout` | 雾绿侦察 | `research / explore / search / scout / 调研 / 检索 / 分析` | Matte sage-green shell + brushed silver | Rotating mini radar dish (`dish` oscillates `±26°–32°`) |
| `studio` | 珊瑚画师 | `image / design / ui / art / css / video / 3d / 生图 / 设计` | Coral / warm terracotta-pink shell + ivory trim | Tilted artist beret (`beret` jiggles on `2*tau`) |
| `engineer` | 赭黄工匠 | `build / test / code / fix / debug / backend / frontend / 单测` | Ochre-yellow industrial hard-hat palette + slate accents | Hard hat + dual elastic visor/tool pillars (`pillars` counter-sway) |
| `radar` | 钢蓝监听 | `monitor / watch / guard / ci / ops / deploy / alert / 巡检 / 监控` | Cool steel-cobalt blue shell + brushed aluminum | Sleek dorsal telemetry fin (`fin` sways `±5.5°–12°`) |
| `scholar` | 燕麦学者 | `review / audit / doc / plan / write / digest / meeting / 审查 / 复盘` | Warm oat/latte ivory shell + bronze/slate trims | Round optical studio spectacles (`make_optic_glass_mat`) |
| `catbot` | 瓷白猫耳 | Deterministic unique fallback pool (`VARIANT_POOL` first pick) | Porcelain ice-white shell + sky/orange collar accent | Twin expressive cat ears (single-ear twitch in `idle`, dual wiggle in `working`/`happy`) + swinging collar bell (`bell`) |

## Reference Blender Source Artifacts (External Video Workspace)

When extending the Blender rig rather than rewriting from scratch, the reference source scripts & `.blend` files from the original V1/V2 builds are archived at:
- V1 (4 brand bots): `/home/luwei/workspace/video/output/job-20261201-095931-24fc/build_robots.py` & `robots_studio.blend`
- V2 (6 role bots): `/home/luwei/workspace/video/output/job-20261201-studio-robots-v2/build_robots_v2.py` & `robots_studio_v2.blend`
