#!/usr/bin/env bash
# Build dku for every mainstream desktop platform into dist/.
#
#   ./build.sh              # all targets
#   ./build.sh mac          # only the targets whose name matches "mac"
#   ./build.sh linux amd64  # anything matching "linux" OR "amd64"
#
# The Windows icon is a .syso resource committed in cmd/dku, which the linker
# picks up by its name; packaging/make-icons.sh regenerates it.
#
# CGO is disabled on purpose: the only native piece is the optional WebView2
# window on Windows, which go-webview2 reaches through syscalls, so every target
# cross-compiles from any host with nothing but Go installed.
set -euo pipefail

cd "$(dirname "$0")"
out=dist

# goos goarch output-name
targets=(
  "darwin  arm64 dku-macos-arm64"        # Apple Silicon Macs
  "darwin  amd64 dku-macos-amd64"        # Intel Macs
  "windows amd64 dku-windows-amd64.exe"  # standard PCs
  "windows arm64 dku-windows-arm64.exe"  # Snapdragon / Surface ARM
  "linux   amd64 dku-linux-amd64"        # most distros, WSL
  "linux   arm64 dku-linux-arm64"        # Graviton, Raspberry Pi 4/5 64-bit
)

# With arguments, keep only the targets matching one of them.
if [ $# -gt 0 ]; then
  selected=()
  for t in "${targets[@]}"; do
    for want in "$@"; do
      if [[ "$t" == *"$want"* ]]; then
        selected+=("$t")
        break
      fi
    done
  done
  if [ ${#selected[@]} -eq 0 ]; then
    echo "no target matches: $*" >&2
    printf '  %s\n' "${targets[@]}" >&2
    exit 1
  fi
  targets=("${selected[@]}")
fi

echo "▸ checks"
gofmt -l . | (! grep . ) || { echo "gofmt: files need formatting (see above)" >&2; exit 1; }
go vet ./...
go test ./...

echo
echo "▸ building ${#targets[@]} target(s) into $out/"
rm -rf "$out"
mkdir -p "$out"
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  ldflags="-s -w"
  # A GUI-subsystem binary, so that a double-click opens the browser and no
  # console next to it; started from a terminal, dku reattaches to that console.
  if [ "$goos" = windows ]; then
    ldflags="$ldflags -H=windowsgui"
  fi
  printf '  %-14s ' "$goos/$goarch"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags="$ldflags" -o "$out/$name" ./cmd/dku
  printf 'ok  %-26s %s\n' "$name" "$(du -h "$out/$name" | cut -f1)"
done

# A bare Mach-O file double-clicked in Finder opens in Terminal; a .app bundle
# is what makes it a windowed application. The zip keeps the executable bit,
# which a plain copy off a non-Mac host would lose.
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  [ "$goos" = darwin ] || continue
  app="$out/dku-macos-$goarch.app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cp packaging/icon.icns "$app/Contents/Resources/dku.icns"
  cp "$out/$name" "$app/Contents/MacOS/dku"
  cat >"$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>dku</string>
  <key>CFBundleDisplayName</key><string>dku</string>
  <key>CFBundleIdentifier</key><string>io.github.dku</string>
  <key>CFBundleExecutable</key><string>dku</string>
  <key>CFBundleIconFile</key><string>dku</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
  chmod +x "$app/Contents/MacOS/dku"
  # An unsigned bundle is reported as "damaged" once downloaded, with no way to
  # allow it in Privacy & Security; an ad-hoc signature turns that back into
  # the usual "Open Anyway". rcodesign signs from any host (cargo install
  # apple-codesign).
  if command -v rcodesign >/dev/null 2>&1; then
    rcodesign sign "$app" >/dev/null
  else
    echo "  (rcodesign not found: $app left unsigned, macOS will call it damaged)" >&2
  fi
  (cd "$out" && zip -qry -X "dku-macos-$goarch.app.zip" "dku-macos-$goarch.app")
  rm -rf "$app"
  printf '  %-14s ok  %-26s %s\n' "app bundle" "dku-macos-$goarch.app.zip" "$(du -h "$out/dku-macos-$goarch.app.zip" | cut -f1)"
done

# A Linux binary carries no icon; the launcher reads it from a .desktop entry.
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  [ "$goos" = linux ] || continue
  stage=$(mktemp -d)
  cp "$out/$name" packaging/dku.desktop packaging/install-linux.sh "$stage/"
  cp packaging/icon.png "$stage/dku.png"
  tar -C "$stage" -czf "$out/$name.tar.gz" .
  rm -rf "$stage"
  printf '  %-14s ok  %-26s %s\n' "linux bundle" "$name.tar.gz" "$(du -h "$out/$name.tar.gz" | cut -f1)"
done

# The bundles replace the bare Mach-O and ELF binaries; only the Windows
# executables stay as they are.
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  case "$goos" in darwin | linux) rm -f "$out/$name" ;; esac
done

# Checksums, so a binary copied to another machine can be verified.
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$out" && sha256sum dku-* > SHA256SUMS.txt)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$out" && shasum -a 256 dku-* > SHA256SUMS.txt)
fi
[ -f "$out/SHA256SUMS.txt" ] && echo "  checksums      ok  SHA256SUMS.txt"

echo
echo "Done. Binaries are in $out/."
echo "On Linux, unpack the .tar.gz and run install-linux.sh to get the icon in the launcher."
echo "On macOS, open the .app.zip's app; unsigned, the first launch is right-click > Open,"
echo "or: xattr -dr com.apple.quarantine dku-macos-*.app"
