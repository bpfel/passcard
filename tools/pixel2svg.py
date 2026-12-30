#!/usr/bin/env python3
"""Turn a text pixel grid into a crisp SVG (and optionally a PNG preview).

Grid file format:

    # comments start with '#'
    palette:
    H #5a3a24        one character, then a colour
    S #f2c7a8
    grid:
    ..HHHH..         '.' is transparent; every row must be the same width
    .HSSSSH.

Usage:
    pixel2svg.py picture.txt -o picture.svg [--png preview.png --scale 12] [--title "Alt text"]

Standard library only, apart from the optional PNG preview, which needs Pillow.
"""
import argparse
import re
import sys
from xml.sax.saxutils import escape

COLOUR = re.compile(r"^#[0-9a-fA-F]{6}$")


def parse(text):
    palette, rows, mode = {}, [], None
    for n, raw in enumerate(text.splitlines(), 1):
        line = raw.rstrip()
        if not line or line.lstrip().startswith("#") and mode != "grid":
            continue
        if line.strip() in ("palette:", "grid:"):
            mode = line.strip()[:-1]
            continue
        if mode == "palette":
            key, _, colour = line.strip().partition(" ")
            colour = colour.strip()
            if len(key) != 1 or key == "." or not COLOUR.match(colour):
                sys.exit(f"line {n}: palette entries look like 'H #5a3a24'")
            palette[key] = colour
        elif mode == "grid":
            rows.append(line)
        else:
            sys.exit(f"line {n}: expected 'palette:' or 'grid:' first")
    if not rows:
        sys.exit("no grid rows")
    width = len(rows[0])
    for i, r in enumerate(rows):
        if len(r) != width:
            sys.exit(f"grid row {i} is {len(r)} wide, expected {width}")
        for ch in r:
            if ch != "." and ch not in palette:
                sys.exit(f"grid row {i}: '{ch}' is not in the palette")
    return palette, rows


def to_svg(palette, rows, title=None):
    h, w = len(rows), len(rows[0])
    out = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" '
        f'width="{w}" height="{h}" shape-rendering="crispEdges">'
    ]
    if title:
        out.append(f"<title>{escape(title)}</title>")
    for key, colour in palette.items():
        runs = []
        for y, row in enumerate(rows):
            x = 0
            while x < w:
                if row[x] == key:
                    start = x
                    while x < w and row[x] == key:
                        x += 1
                    runs.append(f"M{start} {y}h{x - start}v1h-{x - start}z")
                else:
                    x += 1
        if runs:
            out.append(f'<path fill="{colour}" d="{"".join(runs)}"/>')
    out.append("</svg>")
    return "\n".join(out) + "\n"


def to_png(palette, rows, path, scale):
    from PIL import Image

    h, w = len(rows), len(rows[0])
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    for y, row in enumerate(rows):
        for x, ch in enumerate(row):
            if ch != ".":
                c = palette[ch]
                img.putpixel((x, y), (int(c[1:3], 16), int(c[3:5], 16), int(c[5:7], 16), 255))
    img.resize((w * scale, h * scale), Image.NEAREST).save(path)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("grid")
    ap.add_argument("-o", "--output", required=True)
    ap.add_argument("--title")
    ap.add_argument("--png")
    ap.add_argument("--scale", type=int, default=12)
    a = ap.parse_args()
    with open(a.grid, encoding="utf-8") as f:
        palette, rows = parse(f.read())
    with open(a.output, "w", encoding="utf-8") as f:
        f.write(to_svg(palette, rows, a.title))
    if a.png:
        to_png(palette, rows, a.png, a.scale)


if __name__ == "__main__":
    main()
