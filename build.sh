#!/usr/bin/env bash
# Build dku for every mainstream desktop platform into dist/.
#
#   ./build.sh              # all targets
#   ./build.sh mac          # only the targets whose name matches "mac"
#   ./build.sh linux amd64  # anything matching "linux" OR "amd64"
#
# The Windows icon is a .syso resource committed in cmd/dku (and cmd/dku-demo), which the linker
# picks up by its name; packaging/make-icons.sh regenerates it.
#
# The same script builds the synthetic-DSS demo (see build-demo.sh) when given
# DKU_PKG, DKU_APP and DKU_OUT; nothing else changes.
#
# CGO is disabled on purpose: the only native piece is the optional WebView2
# window on Windows, which go-webview2 reaches through syscalls, so every target
# cross-compiles from any host with nothing but Go installed.
set -euo pipefail

cd "$(dirname "$0")"
pkg=${DKU_PKG:-./cmd/dku}   # the main package to build
app=${DKU_APP:-dku}         # file prefix and name in the launcher
out=${DKU_OUT:-dist}
# Extra linker flags, e.g. -X main.standalone=1 for the demo.
extra_ld=${DKU_LDFLAGS:-}

# goos goarch output-name
targets=(
  "darwin  arm64 ${app}-macos-arm64"        # Apple Silicon Macs
  "darwin  amd64 ${app}-macos-amd64"        # Intel Macs
  "windows amd64 ${app}-windows-amd64.exe"  # standard PCs
  "windows arm64 ${app}-windows-arm64.exe"  # Snapdragon / Surface ARM
  "linux   amd64 ${app}-linux-amd64"        # most distros, WSL
  "linux   arm64 ${app}-linux-arm64"        # Graviton, Raspberry Pi 4/5 64-bit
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
  ldflags="-s -w $extra_ld"
  # A GUI-subsystem binary, so that a double-click opens the browser and no
  # console next to it; started from a terminal, dku reattaches to that console.
  if [ "$goos" = windows ]; then
    ldflags="$ldflags -H=windowsgui"
  fi
  printf '  %-14s ' "$goos/$goarch"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags="$ldflags" -o "$out/$name" "$pkg"
  printf 'ok  %-26s %s\n' "$name" "$(du -h "$out/$name" | cut -f1)"
done

# rcodesign logs every step on stderr; only a failure is worth showing.
quiet() {
  local log
  log=$("$@" 2>&1) || { echo "$log" >&2; return 1; }
}

# A bare Mach-O file double-clicked in Finder opens in Terminal; a .app bundle
# is what makes it a windowed application. The zip keeps the executable bit,
# which a plain copy off a non-Mac host would lose.
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  [ "$goos" = darwin ] || continue
  bundle="$out/$app-macos-$goarch.app"
  mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Resources"
  cp packaging/icon.icns "$bundle/Contents/Resources/$app.icns"
  cp "$out/$name" "$bundle/Contents/MacOS/$app"
  cat >"$bundle/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>$app</string>
  <key>CFBundleDisplayName</key><string>$app</string>
  <key>CFBundleIdentifier</key><string>io.github.$app</string>
  <key>CFBundleExecutable</key><string>$app</string>
  <key>CFBundleIconFile</key><string>$app</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
  chmod +x "$bundle/Contents/MacOS/$app"
  # Whatever carries the zip (a browser, Teams, Mail) sets the quarantine flag,
  # and Gatekeeper then judges the signature:
  #   - none at all, or only the linker's on the executable: "damaged", and
  #     nothing in Privacy & Security lets it through;
  #   - ad-hoc: "Apple could not verify", then Privacy & Security > Open Anyway;
  #   - Developer ID, notarized and stapled: opens on a double-click, offline.
  # Only the last one needs an Apple Developer account. rcodesign signs and
  # notarizes from any host; see packaging/macos-signing.md.
  if ! command -v rcodesign >/dev/null 2>&1; then
    echo "  (rcodesign not found: $bundle left unsigned, macOS will call it damaged)" >&2
  elif [ -n "${DKU_MACOS_P12:-}" ]; then
    quiet rcodesign sign --for-notarization \
      --p12-file "$DKU_MACOS_P12" --p12-password-file "${DKU_MACOS_P12_PASSWORD_FILE:?with DKU_MACOS_P12}" \
      "$bundle"
    if [ -n "${DKU_NOTARY_KEY:-}" ]; then
      printf '  %-14s ' "notarization"
      # --staple puts the ticket inside the bundle, so the first launch needs
      # no network to check it.
      quiet rcodesign notary-submit --api-key-file "$DKU_NOTARY_KEY" --staple "$bundle"
      echo "ok  $app-macos-$goarch.app"
    else
      echo "  (DKU_NOTARY_KEY not set: $bundle signed but not notarized, macOS will still ask)" >&2
    fi
  else
    quiet rcodesign sign "$bundle"
  fi
  (cd "$out" && zip -qry -X "$app-macos-$goarch.app.zip" "$app-macos-$goarch.app")
  rm -rf "$bundle"
  printf '  %-14s ok  %-26s %s\n' "app bundle" "$app-macos-$goarch.app.zip" "$(du -h "$out/$app-macos-$goarch.app.zip" | cut -f1)"
done

# A Linux binary carries no icon; the launcher reads it from a .desktop entry.
for t in "${targets[@]}"; do
  read -r goos goarch name <<<"$t"
  [ "$goos" = linux ] || continue
  stage=$(mktemp -d)
  cp "$out/$name" packaging/install-linux.sh "$stage/"
  cp packaging/icon.png "$stage/$app.png"
  # The launcher entry carries the app's name, so that the demo installs
  # beside dku rather than over it.
  sed -e "s|^Name=.*|Name=$app|" -e "s|^Exec=.*|Exec=$app|" -e "s|^Icon=.*|Icon=$app|" \
    -e "s|^StartupWMClass=.*|StartupWMClass=$app|" \
    packaging/dku.desktop >"$stage/$app.desktop"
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
  (cd "$out" && sha256sum "$app"-* > SHA256SUMS.txt)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$out" && shasum -a 256 "$app"-* > SHA256SUMS.txt)
fi
[ -f "$out/SHA256SUMS.txt" ] && echo "  checksums      ok  SHA256SUMS.txt"

echo
echo "Done. Binaries are in $out/."
echo "On Linux, unpack the .tar.gz and run install-linux.sh to get the icon in the launcher."
if [ -z "${DKU_NOTARY_KEY:-}" ] && compgen -G "$out/$app-macos-*.app.zip" >/dev/null; then
  echo "On macOS, the app is not notarized: the first launch goes through"
  echo "System Settings > Privacy & Security > Open Anyway (see packaging/macos-signing.md)."
fi
