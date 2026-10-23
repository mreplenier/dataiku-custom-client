#!/usr/bin/env sh
# Put the app in the launcher: the binary in ~/.local/bin, the icon and the
# .desktop entry where desktops look for them. Run it from the unpacked folder.
# It installs whichever app the folder holds (dku, dku-demo), under its own name.
set -eu
cd "$(dirname "$0")"
bin=$(ls *-linux-* 2>/dev/null | head -n 1)
[ -n "$bin" ] || { echo "binaire *-linux-* introuvable à côté de ce script" >&2; exit 1; }
app=${bin%-linux-*}
mkdir -p ~/.local/bin ~/.local/share/applications ~/.local/share/icons/hicolor/512x512/apps
install -m 755 "$bin" ~/.local/bin/"$app"
install -m 644 "$app.png" ~/.local/share/icons/hicolor/512x512/apps/"$app.png"
sed "s|^Exec=.*|Exec=$HOME/.local/bin/$app|" "$app.desktop" > ~/.local/share/applications/"$app.desktop"
echo "$app est installé dans ~/.local/bin et dans le lanceur d'applications."
