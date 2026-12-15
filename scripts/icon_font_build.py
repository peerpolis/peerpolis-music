#!/usr/bin/env python3
"""UI Milestone 87: build the bundled Material Symbols Rounded icon font.

Parses the frozen name -> codepoint map out of
``ui/qml/theme/MaterialCodepoints.qml``, validates every name against the
Google-published codepoints file, instances the static unfilled set
(FILL=0, GRAD=0, opsz=24, wght=400) from the pinned variable font, and
subsets it to exactly the mapped codepoints.

Called by scripts/regen-icon-font.sh (maintainer tool, never build-time).
Exits non-zero when a mapped name is missing upstream so names are never
hand-invented silently.
"""

import argparse
import re
import sys

from fontTools import subset
from fontTools.varLib.instancer import instantiateVariableFont


def parse_map_names(map_qml_path: str) -> list[tuple[str, str]]:
    """Return [(name, codepoint_literal), ...] from MaterialCodepoints.qml."""
    text = open(map_qml_path, encoding="utf-8").read()
    entries = re.findall(r'"([a-z0-9_]+)":\s*"(\\u[0-9A-Fa-f]{4})"', text)
    if not entries:
        raise SystemExit(f"ERROR: no map entries found in {map_qml_path}")
    return entries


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


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--map", required=True, help="MaterialCodepoints.qml")
    parser.add_argument("--codepoints", required=True, help="published codepoints file")
    parser.add_argument("--variable-font", required=True, help="upstream variable TTF")
    parser.add_argument("--output", required=True, help="subset static TTF to write")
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

    print(f"Instancing static set (FILL=0, GRAD=0, opsz=24, wght=400) for {len(unicodes)} icons...")
    static_path = args.output + ".static-tmp"
    from fontTools.ttLib import TTFont

    font = TTFont(args.variable_font)
    instantiateVariableFont(font, {"FILL": 0, "GRAD": 0, "opsz": 24, "wght": 400}, inplace=True)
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
    subset.save_font(static, args.output, options)
    import os

    os.remove(static_path)
    print(f"Wrote {args.output}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
