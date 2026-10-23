#!/usr/bin/env bash
# Rebuild every icon from icon.svg. Run it after editing the SVG and commit the
# results: build.sh only copies them, so a build needs neither ImageMagick nor
# network access nor a Mac or a Windows box.
#
#   icon.icns  macOS bundle; a header plus one PNG chunk per size
#   icon.png   Linux, for the .desktop entry
#   icon.ico   Windows, PNG entries (Vista and later)
#   ../cmd/dku{,-demo}/rsrc_windows_*.syso  the .ico as a resource the Go linker picks up
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for s in 16 24 32 48 64 128 256 512 1024; do
  magick -background none icon.svg -resize "${s}x${s}" "$tmp/$s.png"
done
cp "$tmp/512.png" icon.png
python3 - "$tmp" <<'PY'
import struct, sys
tmp = sys.argv[1]
def png(size): return open(f"{tmp}/{size}.png", "rb").read()

# type code -> pixel size
body = b""
for code, size in [(b"ic07", 128), (b"ic08", 256), (b"ic09", 512), (b"ic10", 1024)]:
    data = png(size)
    body += code + struct.pack(">I", len(data) + 8) + data
open("icon.icns", "wb").write(b"icns" + struct.pack(">I", len(body) + 8) + body)

sizes = [16, 24, 32, 48, 64, 128, 256]
head = struct.pack("<HHH", 0, 1, len(sizes))
entries, blobs, offset = b"", b"", 6 + 16 * len(sizes)
for s in sizes:
    data = png(s)
    # a width or height of 0 means 256
    entries += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(data), offset)
    blobs += data
    offset += len(data)
open("icon.ico", "wb").write(head + entries + blobs)
PY
for arch in amd64 arm64; do
  go run github.com/akavel/rsrc@v0.10.2 -ico icon.ico -arch "$arch" -o "../cmd/dku/rsrc_windows_$arch.syso"
  cp "../cmd/dku/rsrc_windows_$arch.syso" "../cmd/dku-demo/"
done
