#!/usr/bin/env python3
"""Generate Agent Runtime app icon (.icns) and system tray icons (unix PNG + windows ICO)."""

import io
import math
import os
import subprocess
from PIL import Image, ImageDraw, ImageFilter

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ASSETS_DIR = os.path.join(ROOT, "assets")
TRAY_DIR = os.path.join(ROOT, "cmd", "tray")
WEBUI_STATIC_DIR = os.path.join(ROOT, "pkg", "webui", "static")
os.makedirs(ASSETS_DIR, exist_ok=True)
os.makedirs(WEBUI_STATIC_DIR, exist_ok=True)


def draw_squircle_mask(size: int, margin: int, radius: int) -> Image.Image:
    mask = Image.new("L", (size, size), 0)
    d = ImageDraw.Draw(mask)
    d.rounded_rectangle(
        [margin, margin, size - margin - 1, size - margin - 1],
        radius=radius,
        fill=255,
    )
    return mask


def lerp_color(c1, c2, t: float):
    return tuple(int(c1[i] + (c2[i] - c1[i]) * t) for i in range(len(c1)))


def draw_app_icon(size: int = 1024) -> Image.Image:
    # Supersample 2x for crisp anti-aliased edges
    ss = size * 2
    img = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))

    margin = int(ss * 0.08)
    radius = int((ss - 2 * margin) * 0.225)
    mask = draw_squircle_mask(ss, margin, radius)

    # Background gradient (deep slate-navy -> obsidian)
    bg = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))
    px = bg.load()
    top_col = (24, 32, 48, 255)
    bot_col = (10, 13, 20, 255)
    for y in range(ss):
        t = max(0.0, min(1.0, (y - margin) / max(1, ss - 2 * margin)))
        col = lerp_color(top_col, bot_col, t)
        for x in range(ss):
            px[x, y] = col

    # Subtle top-center blue ambient glow
    glow = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    cx, cy = ss // 2, int(ss * 0.42)
    glow_r = int(ss * 0.38)
    gd.ellipse([cx - glow_r, cy - glow_r, cx + glow_r, cy + glow_r], fill=(56, 189, 248, 52))
    glow = glow.filter(ImageFilter.GaussianBlur(int(ss * 0.12)))
    bg = Image.alpha_composite(bg, glow)

    img.paste(bg, (0, 0), mask)

    # Subtle inner border highlight
    border = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))
    bd = ImageDraw.Draw(border)
    bd.rounded_rectangle(
        [margin + 4, margin + 4, ss - margin - 5, ss - margin - 5],
        radius=max(1, radius - 4),
        outline=(255, 255, 255, 36),
        width=max(2, int(ss * 0.005)),
    )
    img = Image.alpha_composite(img, border)

    # Center motif: dual-tone runtime gauge arc + inner core + 3 satellite nodes
    d = ImageDraw.Draw(img)
    cx, cy = ss // 2, ss // 2
    outer_r = int(ss * 0.27)
    stroke = int(ss * 0.056)

    # Background track ring
    d.arc(
        [cx - outer_r, cy - outer_r, cx + outer_r, cy + outer_r],
        start=135,
        end=405,
        fill=(255, 255, 255, 28),
        width=stroke,
    )

    # Active cyan-blue arc (segmented smoothly via steps)
    steps = 120
    start_deg, end_deg = 135.0, 345.0
    c_start = (59, 130, 246, 255)   # #3B82F6
    c_end = (34, 211, 238, 255)     # #22D3EE
    for i in range(steps):
        t0 = i / steps
        t1 = (i + 1.4) / steps
        a0 = start_deg + (end_deg - start_deg) * t0
        a1 = start_deg + (end_deg - start_deg) * min(1.0, t1)
        col = lerp_color(c_start, c_end, t0)
        d.arc(
            [cx - outer_r, cy - outer_r, cx + outer_r, cy + outer_r],
            start=a0,
            end=a1,
            fill=col,
            width=stroke,
        )

    # Rounded endcaps on the active arc
    for deg, col in ((start_deg, c_start), (end_deg, c_end)):
        rad = math.radians(deg)
        r_mid = outer_r - stroke / 2
        ex = cx + math.cos(rad) * r_mid
        ey = cy + math.sin(rad) * r_mid
        cap_r = stroke / 2
        d.ellipse([ex - cap_r, ey - cap_r, ex + cap_r, ey + cap_r], fill=col)

    # Center core pulse node
    core_r = int(ss * 0.078)
    d.ellipse([cx - core_r, cy - core_r, cx + core_r, cy + core_r], fill=(240, 249, 255, 255))
    inner_dot = int(ss * 0.032)
    d.ellipse([cx - inner_dot, cy - inner_dot, cx + inner_dot, cy + inner_dot], fill=(59, 130, 246, 255))

    # Bottom-right active node dot
    n_rad = math.radians(45)
    nr_mid = outer_r - stroke / 2
    nx = cx + math.cos(n_rad) * nr_mid
    ny = cy + math.sin(n_rad) * nr_mid
    node_r = int(ss * 0.038)
    d.ellipse([nx - node_r, ny - node_r, nx + node_r, ny + node_r], fill=(34, 211, 238, 255))

    return img.resize((size, size), Image.Resampling.LANCZOS)


def draw_tray_template_png(size: int = 44) -> bytes:
    # Supersample 4x for ultra-clean 44x44 (@2x retina) monochrome template icon
    ss = size * 4
    img = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    cx, cy = ss // 2, ss // 2
    outer_r = int(ss * 0.45)
    stroke = int(ss * 0.135)
    black = (0, 0, 0, 255)

    # Open arc (135 deg -> 360 deg)
    d.arc(
        [cx - outer_r, cy - outer_r, cx + outer_r, cy + outer_r],
        start=135,
        end=360,
        fill=black,
        width=stroke,
    )
    # Rounded caps
    r_mid = outer_r - stroke / 2
    for deg in (135, 360):
        rad = math.radians(deg)
        ex = cx + math.cos(rad) * r_mid
        ey = cy + math.sin(rad) * r_mid
        cap_r = stroke / 2
        d.ellipse([ex - cap_r, ey - cap_r, ex + cap_r, ey + cap_r], fill=black)

    # Center dot
    core_r = int(ss * 0.15)
    d.ellipse([cx - core_r, cy - core_r, cx + core_r, cy + core_r], fill=black)

    # Indicator dot at 45 deg
    rad = math.radians(45)
    nx = cx + math.cos(rad) * r_mid
    ny = cy + math.sin(rad) * r_mid
    dot_r = int(ss * 0.088)
    d.ellipse([nx - dot_r, ny - dot_r, nx + dot_r, ny + dot_r], fill=black)

    out = img.resize((size, size), Image.Resampling.LANCZOS)
    buf = io.BytesIO()
    out.save(buf, format="PNG")
    return buf.getvalue()


def draw_windows_tray_ico() -> bytes:
    img = draw_app_icon(256).resize((32, 32), Image.Resampling.LANCZOS)
    buf = io.BytesIO()
    img.save(buf, format="ICO", sizes=[(32, 32)])
    return buf.getvalue()


def write_go_icon(path: str, build_tag: str, data: bytes):
    hex_bytes = ", ".join(f"0x{b:02x}" for b in data)
    with open(path, "w", encoding="utf-8") as f:
        f.write(f"//go:build {build_tag}\n\npackage main\n\nvar trayIcon = []byte{{{hex_bytes}}}\n")


def main():
    app_1024 = draw_app_icon(1024)
    png_path = os.path.join(ASSETS_DIR, "app-icon.png")
    app_1024.save(png_path, format="PNG")

    iconset_dir = os.path.join(ASSETS_DIR, "AppIcon.iconset")
    os.makedirs(iconset_dir, exist_ok=True)
    iconset_sizes = [
        ("icon_16x16.png", 16),
        ("icon_16x16@2x.png", 32),
        ("icon_32x32.png", 32),
        ("icon_32x32@2x.png", 64),
        ("icon_128x128.png", 128),
        ("icon_128x128@2x.png", 256),
        ("icon_256x256.png", 256),
        ("icon_256x256@2x.png", 512),
        ("icon_512x512.png", 512),
        ("icon_512x512@2x.png", 1024),
    ]
    for filename, px in iconset_sizes:
        resized = app_1024.resize((px, px), Image.Resampling.LANCZOS)
        resized.save(os.path.join(iconset_dir, filename), format="PNG")

    icns_path = os.path.join(ASSETS_DIR, "AppIcon.icns")
    subprocess.run(["iconutil", "-c", "icns", iconset_dir, "-o", icns_path], check=True)
    subprocess.run(["rm", "-rf", iconset_dir], check=True)

    unix_png = draw_tray_template_png(44)
    write_go_icon(os.path.join(TRAY_DIR, "icon_unix.go"), "!windows", unix_png)

    win_ico = draw_windows_tray_ico()
    write_go_icon(os.path.join(TRAY_DIR, "icon_windows.go"), "windows", win_ico)

    # Web UI favicons (multi-size ICO + 180x180 Apple Touch Icon)
    web_ico_path = os.path.join(WEBUI_STATIC_DIR, "favicon.ico")
    app_1024.save(web_ico_path, format="ICO", sizes=[(16, 16), (32, 32)])
    apple_icon_path = os.path.join(WEBUI_STATIC_DIR, "apple-touch-icon.png")
    app_1024.resize((180, 180), Image.Resampling.LANCZOS).save(apple_icon_path, format="PNG")

    print(f"Generated {icns_path}, {png_path}, {web_ico_path}, {apple_icon_path}, icon_unix.go ({len(unix_png)}B), icon_windows.go ({len(win_ico)}B)")


if __name__ == "__main__":
    main()
