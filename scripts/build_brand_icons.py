"""Resize the transparent brand master into web and Windows icon assets."""

from __future__ import annotations

from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
PUBLIC = ROOT / "frontend" / "public"
SOURCE = ROOT / "assets" / "brand" / "astrorder-mark.png"
DESKTOP = ROOT / "desktop-wails" / "assets"
ICON_SIZES = (16, 20, 24, 32, 40, 48, 64, 128, 256)
TRAY_SIZES = (16, 20, 24, 32, 40, 48, 64)


def resize(image: Image.Image, size: int) -> Image.Image:
    # Resample premultiplied colors so transparent pixels cannot bleed a matte
    # into the visible edge when the master is reduced to small Windows icons.
    return image.convert("RGBa").resize(
        (size, size), Image.Resampling.LANCZOS
    ).convert("RGBA")


def save_png(image: Image.Image, path: Path, size: int) -> None:
    resize(image, size).save(path, "PNG", optimize=True)


def save_ico(image: Image.Image, path: Path, sizes: tuple[int, ...]) -> None:
    frames = [resize(image, size) for size in sizes]
    frames[-1].save(
        path,
        format="ICO",
        sizes=[(size, size) for size in sizes],
        append_images=frames[:-1],
    )


def save_icns(image: Image.Image, path: Path) -> None:
    # Pillow writes standard macOS .icns containers with multiple retina sizes.
    sizes = [(16, 16), (32, 32), (64, 64), (128, 128), (256, 256), (512, 512), (1024, 1024)]
    master = resize(image, 1024)
    master.save(path, format="ICNS", sizes=sizes)


def save_macos_template_png(image: Image.Image, path: Path, size: int) -> None:
    # macOS NSStatusItem template icons must be pure black pixels with alpha
    # encoding the silhouette so macOS adapts automatically to light/dark menu bars.
    resized = resize(image, size)
    alpha = resized.getchannel("A")
    black = Image.new("L", (size, size), 0)
    template = Image.merge("RGBA", (black, black, black, alpha))
    template.save(path, "PNG", optimize=True)


def main() -> None:
    image = Image.open(SOURCE)
    if image.mode != "RGBA" or image.width != image.height:
        raise ValueError("brand master must be a square RGBA PNG")
    alpha = image.getchannel("A")
    if alpha.getextrema()[0] != 0 or alpha.getbbox() is None:
        raise ValueError("brand master must have a transparent background")
    corners = ((0, 0), (image.width - 1, 0), (0, image.height - 1), (image.width - 1, image.height - 1))
    if any(alpha.getpixel(point) != 0 for point in corners):
        raise ValueError("brand master corners must be fully transparent")
    PUBLIC.mkdir(parents=True, exist_ok=True)
    for name in ("logo.png", "logo-dark.png"):
        save_png(image, PUBLIC / name, 512)
    for size in (192, 512):
        save_png(image, PUBLIC / f"pwa-{size}.png", size)
    for name in ("favicon.png", "favicon-dark.png"):
        save_png(image, PUBLIC / name, 64)
    save_png(image, PUBLIC / "apple-touch-icon.png", 180)
    save_ico(image, PUBLIC / "favicon.ico", ICON_SIZES)
    save_png(image, DESKTOP / "icon.png", 256)
    save_ico(image, DESKTOP / "app.ico", ICON_SIZES)
    icns_path = DESKTOP.parent / "build" / "darwin" / "AppIcon.icns"
    icns_path.parent.mkdir(parents=True, exist_ok=True)
    save_icns(image, icns_path)
    save_macos_template_png(image, DESKTOP / "trayTemplate.png", 22)
    save_macos_template_png(image, DESKTOP / "trayTemplate@2x.png", 44)
    for name in ("tray.ico", "tray-dark.ico"):
        save_ico(image, DESKTOP / name, TRAY_SIZES)
    print("wrote transparent brand assets to", PUBLIC, "and", DESKTOP)


if __name__ == "__main__":
    main()
