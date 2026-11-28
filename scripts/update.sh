#!/usr/bin/env sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
HERDR_DIR="${HERDR_DIR:-$HOME/.config/herdr-app}"

echo "Updating JamesHerdr in $REPO_DIR..."
git -C "$REPO_DIR" pull --ff-only

mkdir -p "$HERDR_DIR/layouts" "$HERDR_DIR/mods" "$HERDR_DIR/themes" "$HERDR_DIR/scripts"

ln -sfn "$REPO_DIR/layouts/JamesHerdr.json" "$HERDR_DIR/layouts/JamesHerdr.json"

for mod in "$REPO_DIR"/mods/*; do
  [ -d "$mod" ] && ln -sfn "$mod" "$HERDR_DIR/mods/$(basename "$mod")"
done

for theme in "$REPO_DIR"/themes/*.json; do
  [ -f "$theme" ] && ln -sfn "$theme" "$HERDR_DIR/themes/$(basename "$theme")"
done

ln -sfn "$REPO_DIR/scripts/omarchy-theme-sync.sh" "$HERDR_DIR/scripts/omarchy-theme-sync.sh"
chmod +x "$HERDR_DIR/scripts/omarchy-theme-sync.sh" "$REPO_DIR/scripts/update.sh"

"$REPO_DIR/cli/install.sh"
"$HOME/.local/bin/james-herdr" setup-rules

if command -v herdr-app >/dev/null 2>&1 && pgrep -x herdr-app >/dev/null 2>&1; then
  herdr-app do layout.switch '{"name":"JamesHerdr"}' >/dev/null 2>&1 || true
fi

echo "JamesHerdr updated successfully."
