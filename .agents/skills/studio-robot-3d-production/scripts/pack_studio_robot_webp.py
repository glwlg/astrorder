#!/usr/bin/env python3
"""Premultiplied-alpha supersampling, Animated WebP encoding, Dual-Theme QA Preview Sheet,
and automated RIFF ANIM/ANMF verification for Astrorder 3D Braun Studio Mini-Robots.
"""

from __future__ import annotations

import argparse
import os
import struct
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFont

DEFAULT_STATES = ["working", "idle", "approval", "happy"]


def resize_premultiplied_rgba(img: Image.Image, size: tuple[int, int]) -> Image.Image:
    """Premultiplied-alpha Lanczos resize + gentle contact shadow softening + zero-border cleanup."""
    rgba = np.asarray(img.convert("RGBA"), dtype=np.float32) / 255.0
    if img.size != size:
        a = rgba[..., 3:4]
        rgb_pm = rgba[..., :3] * a
        chans = []
        for ci in range(3):
            c_im = Image.fromarray(rgb_pm[..., ci], mode="F").resize(size, Image.Resampling.LANCZOS)
            chans.append(np.asarray(c_im, dtype=np.float32))
        a_im = Image.fromarray(rgba[..., 3], mode="F").resize(size, Image.Resampling.LANCZOS)
        a_out = np.clip(np.asarray(a_im, dtype=np.float32), 0.0, 1.0)
        rgb_out = np.stack(chans, axis=-1)
        safe_a = np.where(a_out > 1e-4, a_out, 1.0)[..., None]
        rgb_unpm = np.where(a_out[..., None] > 1e-4, np.clip(rgb_out / safe_a, 0.0, 1.0), 0.0)
        out = np.concatenate([rgb_unpm, a_out[..., None]], axis=-1)
    else:
        out = rgba

    alpha_f = out[..., 3]
    rgb_f = out[..., :3]
    lum = 0.299 * rgb_f[..., 0] + 0.587 * rgb_f[..., 1] + 0.114 * rgb_f[..., 2]
    is_shadow = (lum < 0.06) & (alpha_f > 0.0) & (alpha_f < 0.72)
    alpha_f = np.where(is_shadow, alpha_f * 0.65, alpha_f)

    h, w = alpha_f.shape
    yy, xx = np.ogrid[:h, :w]
    edge_dist = np.minimum(np.minimum(xx, w - 1 - xx), np.minimum(yy, h - 1 - yy)).astype(np.float32)
    border_fade = np.clip((edge_dist - 1.0) / 5.0, 0.0, 1.0)
    alpha_f = np.where(alpha_f < 0.35, alpha_f * border_fade, alpha_f)

    alpha_u8 = np.round(alpha_f * 255.0).astype(np.uint8)
    alpha_u8 = np.where(alpha_u8 <= 7, 0, alpha_u8)
    rgb_u8 = np.round(rgb_f * 255.0).astype(np.uint8)
    rgb_u8 = np.where(alpha_u8[..., None] == 0, 0, rgb_u8)
    return Image.fromarray(np.concatenate([rgb_u8, alpha_u8[..., None]], axis=-1), mode="RGBA")


def composite_over_hex(fg: Image.Image, bg_hex: str) -> Image.Image:
    h = bg_hex.lstrip("#")
    bg_col = (int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16), 255)
    bg = Image.new("RGBA", fg.size, bg_col)
    return Image.alpha_composite(bg, fg).convert("RGB")


def get_font(size: int):
    for path in (
        "/home/luwei/.fonts/NotoSansSC-Bold.otf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ):
        if os.path.exists(path):
            return ImageFont.truetype(path, size)
    return ImageFont.load_default()


def build_dual_preview_sheet(
    kinds: list[str],
    states: list[str],
    images_by_key: dict[tuple[str, str], Image.Image],
    out_path: Path,
) -> None:
    """Build dual-theme (Light #f5f3ea + Dark #1a1c22) preview sheet."""
    cell = 256
    pad = 16
    left_label_w = 180
    top_header_h = 54
    col_header_h = 34
    panel_w = left_label_w + len(states) * (cell + pad) + pad
    panel_h = top_header_h + col_header_h + len(kinds) * (cell + pad) + pad
    gap = 20

    sheet = Image.new("RGB", (panel_w * 2 + gap, panel_h), (218, 214, 204))
    draw = ImageDraw.Draw(sheet)
    f_title = get_font(20)
    f_head = get_font(16)
    f_row = get_font(15)

    themes = [
        ("LIGHT THEME  #f5f3ea", "#f5f3ea", "#ece8dc", (36, 38, 44), (105, 102, 94), 0),
        ("DARK THEME  #1a1c22", "#1a1c22", "#22252d", (236, 234, 226), (150, 154, 166), panel_w + gap),
    ]

    for title, bg_hex, card_hex, fg_col, sub_col, ox in themes:
        h = bg_hex.lstrip("#")
        bg_rgb = (int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16))
        hc = card_hex.lstrip("#")
        card_rgb = (int(hc[0:2], 16), int(hc[2:4], 16), int(hc[4:6], 16))
        draw.rectangle([ox, 0, ox + panel_w, panel_h], fill=bg_rgb)
        draw.text((ox + 20, 16), title, fill=fg_col, font=f_title)

        for ci, state in enumerate(states):
            cx = ox + left_label_w + ci * (cell + pad)
            draw.text((cx + cell // 2 - 32, top_header_h + 6), state, fill=sub_col, font=f_head)

        for ri, kind in enumerate(kinds):
            ry = top_header_h + col_header_h + ri * (cell + pad)
            draw.text((ox + 20, ry + cell // 2 - 10), kind, fill=fg_col, font=f_row)
            for ci, state in enumerate(states):
                cx = ox + left_label_w + ci * (cell + pad)
                draw.rounded_rectangle([cx - 2, ry - 2, cx + cell + 2, ry + cell + 2], radius=14, outline=card_rgb, width=2)
                img = images_by_key.get((kind, state))
                if img is not None:
                    sheet.paste(composite_over_hex(img, bg_hex), (cx, ry))

    out_path.parent.mkdir(parents=True, exist_ok=True)
    sheet.save(out_path, format="PNG", optimize=True)
    print(f"[Preview Sheet] Saved {out_path} ({sheet.size[0]}x{sheet.size[1]})")


def measure_margins(img: Image.Image, alpha_thresh: int = 80) -> tuple[float, float, float, float]:
    arr = np.asarray(img)
    mask = arr[..., 3] >= alpha_thresh
    if not mask.any():
        return (1.0, 1.0, 1.0, 1.0)
    ys, xs = np.where(mask)
    h, w = arr.shape[:2]
    return (ys.min() / h, (h - 1 - ys.max()) / h, xs.min() / w, (w - 1 - xs.max()) / w)


def inspect_webp_riff(path: Path) -> tuple[int | None, list[int]]:
    data = path.read_bytes()
    assert data[:4] == b"RIFF" and data[8:12] == b"WEBP"
    pos = 12
    loop_count: int | None = None
    frame_durs: list[int] = []
    while pos + 8 <= len(data):
        fourcc = data[pos : pos + 4]
        sz = struct.unpack("<I", data[pos + 4 : pos + 8])[0]
        payload = data[pos + 8 : pos + 8 + sz]
        if fourcc == b"ANIM":
            _, loop_count = struct.unpack("<IH", payload[:6])
        elif fourcc == b"ANMF":
            db = payload[12:15]
            frame_durs.append(db[0] | (db[1] << 8) | (db[2] << 16))
        pos += 8 + sz + (sz & 1)
    return loop_count, frame_durs


def pack_hero(kinds: list[str], states: list[str], in_dir: Path, out_preview: Path, target_size: int) -> None:
    imgs: dict[tuple[str, str], Image.Image] = {}
    for kind in kinds:
        for state in states:
            p = in_dir / "hero" / f"{kind}_{state}.png"
            if not p.exists():
                print(f"[WARN] Missing hero {p}")
                continue
            im = resize_premultiplied_rgba(Image.open(p), (target_size, target_size))
            imgs[(kind, state)] = im
            mt, mb, ml, mr = measure_margins(im, alpha_thresh=80)
            corners = [
                im.getpixel((0, 0))[3],
                im.getpixel((target_size - 1, 0))[3],
                im.getpixel((0, target_size - 1))[3],
                im.getpixel((target_size - 1, target_size - 1))[3],
            ]
            print(
                f"  {kind:12s}/{state:8s} | margin T={mt*100:4.1f}% B={mb*100:4.1f}% "
                f"L={ml*100:4.1f}% R={mr*100:4.1f}% | corners_a={corners}"
            )
    build_dual_preview_sheet(kinds, states, imgs, out_preview)


def pack_sequences(
    kinds: list[str],
    states: list[str],
    in_dir: Path,
    out_dir: Path,
    target_size: int,
    fps: int,
    quality: int,
    max_kb: float,
) -> None:
    duration_ms = round(1000.0 / fps)
    preview_imgs: dict[tuple[str, str], Image.Image] = {}
    hero_frame_idx = {"working": 2, "idle": 4, "approval": 4, "happy": 4}
    robots_out = out_dir / "robots"
    all_ok = True
    total_bytes = 0
    passed = 0
    total = 0

    for kind in kinds:
        for state in states:
            total += 1
            seq_dir = in_dir / "frames" / kind / state
            pngs = sorted(seq_dir.glob("frame_*.png"))
            if not pngs:
                print(f"[ERROR] Missing sequence in {seq_dir}")
                all_ok = False
                continue

            frames = [resize_premultiplied_rgba(Image.open(p), (target_size, target_size)) for p in pngs]
            h_idx = min(hero_frame_idx.get(state, 0), len(frames) - 1)
            preview_imgs[(kind, state)] = frames[h_idx]

            dest = robots_out / kind / f"{state}.webp"
            dest.parent.mkdir(parents=True, exist_ok=True)

            q_used = quality
            for q_try in (quality, 84, 80, 75):
                frames[0].save(
                    dest,
                    format="WEBP",
                    save_all=True,
                    append_images=frames[1:],
                    duration=duration_ms,
                    loop=0,
                    quality=q_try,
                    alpha_quality=95,
                    method=6,
                    minimize_size=True,
                )
                q_used = q_try
                if dest.stat().st_size <= max_kb * 1024:
                    break

            check_im = Image.open(dest)
            n_f = getattr(check_im, "n_frames", 1)
            is_anim = getattr(check_im, "is_animated", False)
            sz_b = dest.stat().st_size
            total_bytes += sz_b
            size_kb = sz_b / 1024.0
            loop_c, durs = inspect_webp_riff(dest)

            min_t = min_b = min_l = min_r = 1.0
            max_corner_a = 0
            for f in frames:
                mt, mb, ml, mr = measure_margins(f, alpha_thresh=80)
                min_t, min_b, min_l, min_r = min(min_t, mt), min(min_b, mb), min(min_l, ml), min(min_r, mr)
                for cx, cy in ((0, 0), (target_size - 1, 0), (0, target_size - 1), (target_size - 1, target_size - 1)):
                    max_corner_a = max(max_corner_a, f.getpixel((cx, cy))[3])

            ok = (
                check_im.size == (target_size, target_size)
                and check_im.mode == "RGBA"
                and is_anim
                and n_f == len(frames)
                and loop_c == 0
                and len(durs) == len(frames)
                and all(d == duration_ms for d in durs)
                and max_corner_a == 0
                and size_kb <= max_kb
            )
            if ok:
                passed += 1
            else:
                all_ok = False
            print(
                f"  [{'OK' if ok else 'FAIL'}] {kind:12s}/{state:8s} -> {size_kb:6.1f} KB (q={q_used}) | "
                f"{check_im.size[0]}x{check_im.size[1]} {n_f}f@{fps}fps loop={loop_c} dur={duration_ms}ms | "
                f"min_margin T={min_t*100:4.1f}% B={min_b*100:4.1f}% L={min_l*100:4.1f}% R={min_r*100:4.1f}% | corner_a={max_corner_a}"
            )

    build_dual_preview_sheet(kinds, states, preview_imgs, out_dir / "preview_sheet.png")
    print(f"[QA Summary] {passed}/{total} passed, total={total_bytes/1024:.1f} KB, all_ok={all_ok}")
    if not all_ok:
        raise SystemExit(1)


def main() -> None:
    p = argparse.ArgumentParser(description="Pack & QA Astrorder 3D studio robot Animated WebP assets.")
    p.add_argument("--mode", choices=["hero", "pack"], required=True)
    p.add_argument("--kinds", required=True, help="Comma-separated robot character ids (e.g. scout,catbot)")
    p.add_argument("--states", default=",".join(DEFAULT_STATES), help="Comma-separated animation states")
    p.add_argument("--in-dir", required=True, help="Input render directory containing hero/ or frames/<kind>/<state>/")
    p.add_argument("--out-dir", required=True, help="Output directory for robots/ and preview_sheet.png")
    p.add_argument("--size", type=int, default=256, help="Output square WebP resolution (default: 256)")
    p.add_argument("--fps", type=int, default=15, help="Animation FPS (default: 15)")
    p.add_argument("--quality", type=int, default=88, help="Starting WebP quality (default: 88)")
    p.add_argument("--max-kb", type=float, default=200.0, help="Max allowed WebP size in KB (default: 200)")
    args = p.parse_args()

    kinds = [k.strip() for k in args.kinds.split(",") if k.strip()]
    states = [s.strip() for s in args.states.split(",") if s.strip()]
    in_dir = Path(args.in_dir)
    out_dir = Path(args.out_dir)

    if args.mode == "hero":
        pack_hero(kinds, states, in_dir, out_dir / "hero_preview_sheet.png", target_size=args.size)
    else:
        pack_sequences(kinds, states, in_dir, out_dir, args.size, args.fps, args.quality, args.max_kb)


if __name__ == "__main__":
    main()
