#!/usr/bin/env bash
# Rebuild icon.icns from icon.svg. Run it after editing the SVG and commit both:
# build.sh only copies the .icns, so a build needs neither ImageMagick nor a Mac.
# An .icns is a header plus one chunk per size, and macOS reads PNG chunks.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for s in 128 256 512 1024; do
  magick -background none icon.svg -resize "${s}x${s}" "$tmp/$s.png"
done
python3 - "$tmp" icon.icns <<'PY'
import struct, sys
tmp, out = sys.argv[1:]
# type code -> pixel size
chunks = [(b"ic07", 128), (b"ic08", 256), (b"ic09", 512), (b"ic10", 1024)]
body = b""
for code, size in chunks:
    data = open(f"{tmp}/{size}.png", "rb").read()
    body += code + struct.pack(">I", len(data) + 8) + data
open(out, "wb").write(b"icns" + struct.pack(">I", len(body) + 8) + body)
PY
