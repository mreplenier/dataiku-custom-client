#!/usr/bin/env sh
# Put dku in the launcher: the binary in ~/.local/bin, the icon and the
# .desktop entry where desktops look for them. Run it from the unpacked folder.
set -eu
cd "$(dirname "$0")"
bin=$(ls dku-linux-* 2>/dev/null | head -n 1)
[ -n "$bin" ] || { echo "dku-linux-* introuvable à côté de ce script" >&2; exit 1; }
mkdir -p ~/.local/bin ~/.local/share/applications ~/.local/share/icons/hicolor/512x512/apps
install -m 755 "$bin" ~/.local/bin/dku
install -m 644 dku.png ~/.local/share/icons/hicolor/512x512/apps/dku.png
sed "s|^Exec=.*|Exec=$HOME/.local/bin/dku|" dku.desktop > ~/.local/share/applications/dku.desktop
echo "dku est installé dans ~/.local/bin et dans le lanceur d'applications."
