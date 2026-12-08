#!/usr/bin/env python3
"""Reusable Braun ET66 UI icon extractor & dual-theme QA sheet generator.

Supports 2x2 sprite sheets, 2x1 side-by-side pairs, or 1x1 standalone images on pure #FFFFFF white.
Performs warm-ivory-safe border flood-fill, region-bounded interior hole clearing with specular-highlight
min-pixel guards, 2px anti-aliased white-halo decontamination, 1.12x bbox normalization to 128x128 RGBA WebP,
and renders a Light (#EBE9E2) + Dark (#1A1C22) QA preview board at 60px and 22px.
"""

from __future__ import annotations

import argparse
from collections import deque
from pathlib import Path
import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont


def load_font(size: int, bold: bool = False):
    candidates = (
        [
            "/home/luwei/.fonts/NotoSansSC-Bold.otf",
            "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
        ]
        if bold
        else [
            "/home/luwei/.fonts/NotoSansSC-Regular.otf",
            "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
        ]
    )
    for path in candidates:
        if Path(path).exists():
            return ImageFont.truetype(path, size)
    return ImageFont.load_default()


def parse_holes(hole_args: list[str]) -> dict[str, tuple[float, float, float, float, int]]:
    """Parse --hole specs of the form 'name=x0,y0,x1,y1,min_px'."""
    parsed: dict[str, tuple[float, float, float, float, int]] = {}
    for spec in hole_args:
        if "=" not in spec:
            raise ValueError(f"Invalid --hole spec '{spec}'; expected name=x0,y0,x1,y1,min_px")
        name, vals = spec.split("=", 1)
        parts = [p.strip() for p in vals.split(",")]
        if len(parts) not in (4, 5):
            raise ValueError(f"Invalid --hole coords '{spec}'; expected 4 or 5 numbers")
        x0, y0, x1, y1 = (float(parts[0]), float(parts[1]), float(parts[2]), float(parts[3]))
        min_px = int(parts[4]) if len(parts) == 5 else 1200
        parsed[name.strip()] = (x0, y0, x1, y1, min_px)
    return parsed


def extract_icon(
    img: Image.Image,
    hole_box: tuple[float, float, float, float, int] | None = None,
    white_thr: int = 247,
    soft_thr: int = 237,
    size: int = 128,
    margin_scale: float = 1.12,
) -> tuple[Image.Image, list[dict]]:
    rgba_in = img.convert("RGBA")
    arr = np.array(rgba_in, dtype=np.uint8)
    h, w, _ = arr.shape
    r = arr[:, :, 0].astype(np.int16)
    g = arr[:, :, 1].astype(np.int16)
    b = arr[:, :, 2].astype(np.int16)

    min_c = np.minimum(np.minimum(r, g), b)
    max_c = np.maximum(np.maximum(r, g), b)
    sat = max_c - min_c
    # sat <= 9 protects warm matte ivory ABS highlights (where R > B)
    is_bg_cand = (min_c >= white_thr) & (sat <= 9)

    bg = np.zeros((h, w), dtype=bool)
    q: deque[tuple[int, int]] = deque()
    for x in range(w):
        for y in (0, h - 1):
            if is_bg_cand[y, x] and not bg[y, x]:
                bg[y, x] = True
                q.append((y, x))
    for y in range(h):
        for x in (0, w - 1):
            if is_bg_cand[y, x] and not bg[y, x]:
                bg[y, x] = True
                q.append((y, x))

    while q:
        cy, cx = q.popleft()
        for ny, nx in ((cy - 1, cx), (cy + 1, cx), (cy, cx - 1), (cy, cx + 1)):
            if 0 <= ny < h and 0 <= nx < w and not bg[ny, nx] and is_bg_cand[ny, nx]:
                bg[ny, nx] = True
                q.append((ny, nx))

    punched_holes: list[dict] = []
    if hole_box is not None:
        rx0, ry0, rx1, ry1, min_px = hole_box
        hx0, hy0 = int(rx0 * w), int(ry0 * h)
        hx1, hy1 = int(rx1 * w), int(ry1 * h)
        hole_cand = (min_c >= 248) & (sat <= 7)
        visited = bg.copy()
        for sy in range(hy0, hy1):
            for sx in range(hx0, hx1):
                if hole_cand[sy, sx] and not visited[sy, sx]:
                    comp: list[tuple[int, int]] = []
                    cq: deque[tuple[int, int]] = deque([(sy, sx)])
                    visited[sy, sx] = True
                    while cq:
                        cy, cx = cq.popleft()
                        comp.append((cy, cx))
                        for ny, nx in ((cy - 1, cx), (cy + 1, cx), (cy, cx - 1), (cy, cx + 1)):
                            if 0 <= ny < h and 0 <= nx < w and not visited[ny, nx] and is_bg_cand[ny, nx]:
                                visited[ny, nx] = True
                                cq.append((ny, nx))
                    if len(comp) >= min_px:
                        ys_c = [p[0] for p in comp]
                        xs_c = [p[1] for p in comp]
                        cy_m = sum(ys_c) / len(ys_c)
                        cx_m = sum(xs_c) / len(xs_c)
                        if hy0 <= cy_m <= hy1 and hx0 <= cx_m <= hx1:
                            for py, px in comp:
                                bg[py, px] = True
                            punched_holes.append({
                                "px": len(comp),
                                "cx": round(cx_m / w, 3),
                                "cy": round(cy_m / h, 3),
                            })

    alpha = np.where(bg, 0.0, 255.0).astype(np.float32)

    # Anti-aliased soft edge transition (within 2px of transparent background)
    bg_img = Image.fromarray((bg.astype(np.uint8) * 255))
    dilated = np.array(bg_img.filter(ImageFilter.MaxFilter(5))) > 0
    edge = dilated & (~bg)
    if np.any(edge):
        edge_min = min_c[edge].astype(np.float32)
        edge_sat = sat[edge].astype(np.float32)
        soft_mask = (edge_min >= soft_thr) & (edge_sat <= 18)
        t = np.clip((white_thr - edge_min) / max(1.0, float(white_thr - soft_thr)), 0.0, 1.0)
        alpha[edge] = np.where(soft_mask, t * 255.0, 255.0)

    # White-halo foreground color decontamination
    out = arr.astype(np.float32)
    semi = (alpha > 4.0) & (alpha < 252.0)
    if np.any(semi):
        a_norm = alpha[semi] / 255.0
        for ch in range(3):
            c = out[:, :, ch][semi]
            decontam = (c - 255.0 * (1.0 - a_norm)) / np.maximum(a_norm, 0.14)
            out[:, :, ch][semi] = np.clip(decontam, 0.0, 255.0)

    out[:, :, 3] = np.clip(alpha, 0.0, 255.0)

    solid = alpha >= 200.0
    ys, xs = np.where(solid)
    if len(xs) > 0 and len(ys) > 0:
        pad = 2
        x0 = max(0, int(xs.min()) - pad)
        y0 = max(0, int(ys.min()) - pad)
        x1 = min(w, int(xs.max()) + pad + 1)
        y1 = min(h, int(ys.max()) + pad + 1)
        out[:y0, :, 3] = 0
        out[y1:, :, 3] = 0
        out[:, :x0, 3] = 0
        out[:, x1:, 3] = 0
        rgba = Image.fromarray(out.astype(np.uint8), "RGBA")
        cropped = rgba.crop((x0, y0, x1, y1))
        cw, ch = cropped.size
        side = int(max(cw, ch) * margin_scale)
        canvas = Image.new("RGBA", (side, side), (0, 0, 0, 0))
        canvas.paste(cropped, ((side - cw) // 2, (side - ch) // 2), cropped)
        return canvas.resize((size, size), Image.Resampling.LANCZOS), punched_holes

    return Image.fromarray(out.astype(np.uint8), "RGBA").resize((size, size), Image.Resampling.LANCZOS), punched_holes


def split_input(full: Image.Image, layout: str) -> list[Image.Image]:
    w, h = full.size
    if layout == "1x1":
        return [full]
    if layout == "2x1":
        hw = w // 2
        return [full.crop((0, 0, hw, h)), full.crop((hw, 0, w, h))]
    if layout == "2x2":
        hw, hh = w // 2, h // 2
        return [
            full.crop((0, 0, hw, hh)),
            full.crop((hw, 0, w, hh)),
            full.crop((0, hh, hw, h)),
            full.crop((hw, hh, w, h)),
        ]
    raise ValueError(f"Unsupported layout: {layout}")


def render_qa(icons: list[tuple[str, Image.Image]], qa_out: Path) -> None:
    cols = min(6, max(1, len(icons)))
    rows = (len(icons) + cols - 1) // cols
    cw, ch = 152, 126
    pad = 20
    block_w = cols * cw + 2 * pad
    block_h = rows * ch + 52 + 12

    sheet = Image.new("RGB", (block_w, block_h * 2), (235, 233, 226))
    draw = ImageDraw.Draw(sheet)
    f_h1 = load_font(18, bold=True)
    f_lbl = load_font(12, bold=False)

    for bi, (title, bg, card, fg) in enumerate([
        ("Braun ET66 Icon QA — LIGHT (#EBE9E2 · 60px + 22px)", (235, 233, 226), (247, 246, 242), (42, 44, 48)),
        ("Braun ET66 Icon QA — DARK (#1A1C22 · 60px + 22px)", (26, 28, 34), (36, 39, 48), (222, 226, 236)),
    ]):
        by = bi * block_h
        draw.rectangle((0, by, block_w, by + block_h), fill=bg)
        draw.text((pad, by + 14), title, fill=fg, font=f_h1)
        for i, (name, im) in enumerate(icons):
            r, c = divmod(i, cols)
            x0, y0 = pad + c * cw, by + 48 + r * ch
            draw.rounded_rectangle((x0 + 4, y0 + 4, x0 + cw - 6, y0 + ch - 6), radius=10, fill=card)
            big = im.resize((60, 60), Image.Resampling.LANCZOS)
            sm = im.resize((22, 22), Image.Resampling.LANCZOS)
            sheet.paste(big, (x0 + 16, y0 + 16), big)
            sheet.paste(sm, (x0 + 96, y0 + 50), sm)
            draw.text((x0 + 14, y0 + 88), name, fill=fg, font=f_lbl)

    qa_out.parent.mkdir(parents=True, exist_ok=True)
    sheet.save(qa_out, optimize=True)


def main() -> None:
    p = argparse.ArgumentParser(description="Extract Braun ET66 transparent 128x128 WebP UI icons.")
    p.add_argument("--input", required=True, help="Path to source sprite sheet or standalone icon image")
    p.add_argument("--layout", choices=["2x2", "2x1", "1x1"], default="2x2", help="Input image tile layout")
    p.add_argument("--names", required=True, help="Comma-separated icon names (use '-' or 'none' to skip a tile)")
    p.add_argument("--out-dir", required=True, help="Directory where <name>.webp files will be written")
    p.add_argument("--qa-out", default="", help="Optional path to save dual-theme light/dark QA PNG")
    p.add_argument("--hole", action="append", default=[], help="Interior hole spec: name=x0,y0,x1,y1,min_px")
    p.add_argument("--white-thr", type=int, default=247, help="Background pure-white threshold (default: 247)")
    p.add_argument("--soft-thr", type=int, default=237, help="Soft anti-alias edge threshold (default: 237)")
    p.add_argument("--size", type=int, default=128, help="Output square WebP size (default: 128)")
    p.add_argument("--quality", type=int, default=92, help="WebP quality (default: 92)")
    args = p.parse_args()

    hole_map = parse_holes(args.hole)
    names = [n.strip() for n in args.names.split(",")]
    tiles = split_input(Image.open(args.input).convert("RGBA"), args.layout)
    if len(names) != len(tiles):
        raise SystemExit(f"Expected {len(tiles)} names for layout {args.layout}, got {len(names)}")

    out_dir = Path(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    extracted: list[tuple[str, Image.Image]] = []
    for name, tile in zip(names, tiles):
        if not name or name.lower() in ("-", "none", "skip"):
            continue
        im, holes = extract_icon(
            tile,
            hole_box=hole_map.get(name),
            white_thr=args.white_thr,
            soft_thr=args.soft_thr,
            size=args.size,
        )
        dest = out_dir / f"{name}.webp"
        im.save(dest, "WEBP", quality=args.quality, method=6)
        arr = np.array(im)
        a = arr[:, :, 3]
        corners = [int(a[0, 0]), int(a[0, -1]), int(a[-1, 0]), int(a[-1, -1])]
        ys, xs = np.where(a >= 128)
        bw = int(xs.max() - xs.min() + 1) if len(xs) else 0
        bh = int(ys.max() - ys.min() + 1) if len(ys) else 0
        print(
            f"  - {name:20s}: bbox={bw:3d}x{bh:<3d} corners={corners} "
            f"opaque={int((a >= 200).sum()) / (args.size * args.size) * 100:4.1f}% "
            f"size={dest.stat().st_size:5d}B holes={holes}"
        )
        if any(c != 0 for c in corners):
            raise SystemExit(f"[FAIL] {name} has non-transparent corners: {corners}")
        extracted.append((name, im))

    if args.qa_out and extracted:
        qa_path = Path(args.qa_out)
        render_qa(extracted, qa_path)
        print(f"Saved dual-theme QA preview: {qa_path}")


if __name__ == "__main__":
    main()
