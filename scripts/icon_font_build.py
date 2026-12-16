#!/usr/bin/env python3
"""UI Milestone 87: build the bundled Material Symbols Rounded icon fonts.

Parses the frozen name -> codepoint maps out of
``ui/qml/theme/MaterialCodepoints.qml``, validates every name against the
Google-published codepoints file, instances the static unfilled set
(FILL=0, GRAD=0, opsz=24, wght=400) from the pinned variable font, and
subsets it to exactly the mapped codepoints.

UI Milestone 87.3 additionally builds the FILL=1 variant
(``MaterialSymbolsRoundedFilled.ttf``) from the same pinned variable font
for the names listed in ``MaterialCodepoints.fillable`` (active-state icons
whose outline and filled forms differ), renaming its family to
``Material Symbols Rounded Filled`` so both can be loaded side by side.

Called by scripts/regen-icon-font.sh (maintainer tool, never build-time).
Exits non-zero when a mapped name is missing upstream so names are never
hand-invented silently.
"""

import argparse
import os
import re
import sys

from fontTools import subset
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont

FILLED_FAMILY = "Material Symbols Rounded Filled"
FILLED_POSTSCRIPT = "MaterialSymbolsRoundedFilled-Regular"


def parse_map_names(map_qml_path: str) -> list[tuple[str, str]]:
    """Return [(name, codepoint_literal), ...] from MaterialCodepoints.qml."""
    text = open(map_qml_path, encoding="utf-8").read()
    entries = re.findall(r'"([a-z0-9_]+)":\s*"(\\u[0-9A-Fa-f]{4})"', text)
    if not entries:
        raise SystemExit(f"ERROR: no map entries found in {map_qml_path}")
    return entries


def parse_fillable_names(map_qml_path: str) -> list[str]:
    """Return the names listed in the frozen ``fillable`` map."""
    text = open(map_qml_path, encoding="utf-8").read()
    match = re.search(r"readonly property var fillable:\s*\(\{(.*?)\}\)", text, re.S)
    if not match:
        raise SystemExit(f"ERROR: no fillable list found in {map_qml_path}")
    names = re.findall(r'"([a-z0-9_]+)":\s*true', match.group(1))
    if not names:
        raise SystemExit(f"ERROR: empty fillable list in {map_qml_path}")
    return names


def load_codepoints(path: str) -> dict[str, int]:
    """Google codepoints file: '<name> <hex>' per line."""
    out = {}
    for line in open(path, encoding="utf-8"):
        parts = line.split()
        if len(parts) == 2:
            out[parts[0]] = int(parts[1], 16)
    if not out:
        raise SystemExit(f"ERROR: no codepoints parsed from {path}")
    return out


def rename_family(font: TTFont, family: str, postscript: str) -> None:
    """Rename the font family so FontLoader registers a distinct family."""
    name = font["name"]
    for rec in list(name.names):
        if rec.nameID in (1, 16):
            name.setName(family, rec.nameID, rec.platformID, rec.platEncID, rec.langID)
        elif rec.nameID == 4:
            name.setName(family + " Regular", rec.nameID, rec.platformID, rec.platEncID, rec.langID)
        elif rec.nameID == 6:
            name.setName(postscript, rec.nameID, rec.platformID, rec.platEncID, rec.langID)


def build_font(variable_font: str, fill: int, unicodes: list[int], output: str,
               family: str | None = None, postscript: str | None = None) -> None:
    """Instance one static subset from the pinned variable font."""
    static_path = output + ".static-tmp"
    font = TTFont(variable_font)
    instantiateVariableFont(font, {"FILL": fill, "GRAD": 0, "opsz": 24, "wght": 400}, inplace=True)
    if family is not None and postscript is not None:
        rename_family(font, family, postscript)
    font.save(static_path)

    options = subset.Options()
    options.layout_features = ["*"]
    options.name_IDs = ["*"]
    options.notdef_outline = True
    options.recalc_bounds = True
    options.drop_tables += ["DSIG"]
    subsetter = subset.Subsetter(options=options)
    subsetter.populate(unicodes=unicodes)
    static = subset.load_font(static_path, options)
    subsetter.subset(static)
    subset.save_font(static, output, options)
    os.remove(static_path)
    print(f"Wrote {output}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--map", required=True, help="MaterialCodepoints.qml")
    parser.add_argument("--codepoints", required=True, help="published codepoints file")
    parser.add_argument("--variable-font", required=True, help="upstream variable TTF")
    parser.add_argument("--output", required=True, help="unfilled (FILL=0) subset static TTF to write")
    parser.add_argument("--filled-output", required=True, help="filled (FILL=1) subset static TTF to write")
    args = parser.parse_args()

    entries = parse_map_names(args.map)
    upstream = load_codepoints(args.codepoints)

    missing = [name for name, _ in entries if name not in upstream]
    if missing:
        print("ERROR: names absent from the published Material Symbols set:", file=sys.stderr)
        for name in missing:
            print(f"  {name}", file=sys.stderr)
        return 1

    seen = set()
    unicodes = []
    by_name = {}
    for name, literal in entries:
        if name in seen:
            raise SystemExit(f"ERROR: duplicate map entry '{name}'")
        seen.add(name)
        mapped_hex = int(literal[2:], 16)
        if upstream[name] != mapped_hex:
            raise SystemExit(
                f"ERROR: '{name}' maps to U+{mapped_hex:04X} but upstream publishes "
                f"U+{upstream[name]:04X}; copy codepoints verbatim from the "
                "published file, never by hand."
            )
        unicodes.append(upstream[name])
        by_name[name] = upstream[name]

    fillable = parse_fillable_names(args.map)
    unknown_fillable = [name for name in fillable if name not in by_name]
    if unknown_fillable:
        raise SystemExit(
            "ERROR: fillable names missing from the codepoint map: " + ", ".join(unknown_fillable)
        )
    filled_unicodes = [by_name[name] for name in fillable]

    print(f"Instancing unfilled static set (FILL=0) for {len(unicodes)} icons...")
    build_font(args.variable_font, 0, sorted(set(unicodes)), args.output)

    print(f"Instancing filled static set (FILL=1) for {len(fillable)} state icons ({', '.join(fillable)})...")
    build_font(args.variable_font, 1, sorted(set(filled_unicodes)), args.filled_output,
               family=FILLED_FAMILY, postscript=FILLED_POSTSCRIPT)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
