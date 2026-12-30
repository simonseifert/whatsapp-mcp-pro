#!/usr/bin/env python3
"""Build the brand masters and the web app's icon set from the picked mark (option 2, Simon 2026-11-22).

Run from wa-app/docs/brand: python3 src/build-masters.py
Colours come from DESIGN.md tokens: primary #f0a94a, background #0b0b0c,
primary-light #a35e05, background-light #f7f5f1.
The PNG and ICO files need rsvg-convert and Pillow (uv run --with pillow).
"""
import io
import shutil
import subprocess
from pathlib import Path

from PIL import Image

AMBER, NIGHT, AMBER_INK, PAPER = "#f0a94a", "#0b0b0c", "#a35e05", "#f7f5f1"

def glyph(c, scale=1.0, dx=0.0, dy=0.0):
    t = f' transform="translate({dx} {dy}) scale({scale})"' if scale != 1 or dx or dy else ""
    return (f'<g{t}><rect x="176" y="194" width="672" height="476" rx="180" fill="none" '
            f'stroke="{c}" stroke-width="84"/>'
            f'<polygon points="572,660 696,660 734,836" fill="{c}" stroke="{c}" '
            f'stroke-width="44" stroke-linejoin="round"/>'
            f'<circle cx="512" cy="432" r="96" fill="{c}"/></g>')

def centred(c, scale):
    """The mark centred in the tile, a little below its box centre: the thin tail weighs less than the bubble."""
    return glyph(c, scale, round(512 - 512 * scale, 1), round(530 - 505 * scale, 1))

def svg(body, bg=None, clip_round=False, radius=0):
    out = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">'
    if bg and clip_round:
        out += f'<circle cx="512" cy="512" r="512" fill="{bg}"/>'
    elif bg:
        out += f'<rect width="1024" height="1024" fill="{bg}"/>'.replace('" fill', f'" rx="{radius}" fill' if radius else '" fill')
    return out + body + "</svg>\n"

# The glyph's bounding box is 134..890 x 152..858.
masters = {
    "mark.svg": svg(glyph(AMBER)),                              # transparent, for the header
    "mark-square.svg": svg(centred(NIGHT, 0.82), AMBER),        # full bleed, platform rounds it
    "mark-favicon.svg": svg(centred(NIGHT, 0.9), AMBER, radius=224),  # rounds itself, browsers don't
    "mark-round.svg": svg(glyph(AMBER, 0.78, 113, 113), NIGHT, clip_round=True),
    "mark-night.svg": svg(glyph(AMBER), NIGHT),                 # on dark backgrounds
    "mark-ink.svg": svg(glyph(NIGHT)),                          # one colour, dark on light
    "mark-paper.svg": svg(glyph(PAPER)),                        # one colour, light on dark
}
for name, data in masters.items():
    open(name, "w").write(data)
    print("wrote", name)

# The icon set. A near-black tile gets a white plate from browsers in dark mode, so the tile is amber.
icons, public = Path("icons"), Path("../../web/public")

def png(master, size):
    data = subprocess.run(["rsvg-convert", "-w", str(size), "-h", str(size), master], check=True, capture_output=True)
    return Image.open(io.BytesIO(data.stdout))

shutil.copy("mark-favicon.svg", icons / "favicon.svg")
for name, size in {"apple-touch-icon": 180, "icon-192": 192, "icon-512": 512, "icon-maskable-512": 512}.items():
    png("mark-square.svg", size).convert("RGB").save(icons / f"{name}.png", optimize=True)
sizes = [png("mark-favicon.svg", n) for n in (48, 32, 16)]
sizes[0].save(icons / "favicon.ico", sizes=[i.size for i in sizes], append_images=sizes[1:])
for path in sorted(icons.iterdir()):
    shutil.copy(path, public / path.name)
    print("wrote", path)
