#!/usr/bin/env sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
HERDR_DIR="${HERDR_DIR:-$HOME/.config/herdr-app}"
BIN_DIR="$HOME/.local/bin"

DO_PULL=1
for arg in "$@"; do
  case "$arg" in
    --no-pull|--skip-pull) DO_PULL=0 ;;
  esac
done

if [ "$DO_PULL" = "1" ]; then
  echo "Updating JamesHerdr in $REPO_DIR..."
  git -C "$REPO_DIR" pull --ff-only
else
  echo "Installing/updating JamesHerdr from $REPO_DIR (skipping git pull)..."
fi

mkdir -p "$HERDR_DIR/layouts" "$HERDR_DIR/mods" "$HERDR_DIR/themes" "$HERDR_DIR/scripts" "$BIN_DIR"

ln -sfn "$REPO_DIR/layouts/JamesHerdr.json" "$HERDR_DIR/layouts/JamesHerdr.json"

# Keybindings: versioned so removals (e.g. Alt+[/] tab.prev/next, which collide
# with agy's Agent View keys) survive a Herdr reset/reinstall. Tab switching
# remains on Alt+Left/Right, Ctrl+Tab/Ctrl+Shift+Tab, and Ctrl+PageUp/PageDown.
ln -sfn "$REPO_DIR/keys.json" "$HERDR_DIR/keys.json"

for mod in "$REPO_DIR"/mods/*; do
  [ -d "$mod" ] && ln -sfn "$mod" "$HERDR_DIR/mods/$(basename "$mod")"
done

for theme in "$REPO_DIR"/themes/*.json; do
  [ -f "$theme" ] && ln -sfn "$theme" "$HERDR_DIR/themes/$(basename "$theme")"
done

ln -sfn "$REPO_DIR/scripts/omarchy-theme-sync.sh" "$HERDR_DIR/scripts/omarchy-theme-sync.sh"
chmod +x "$HERDR_DIR/scripts/omarchy-theme-sync.sh" "$REPO_DIR/scripts/update.sh"

# Install/repair external prerequisite better-icons (must be the mod folder itself,
# with icons.json at its root — not the upstream repo wrapper containing mods/better-icons).
ICONS_DIR="$HERDR_DIR/mods/better-icons"
if [ ! -f "$ICONS_DIR/icons.json" ] && [ -f "$ICONS_DIR/mods/better-icons/icons.json" ]; then
  echo "Repairing nested better-icons installation..."
  TMP_ICONS_FIX=$(mktemp -d)
  cp -a "$ICONS_DIR/mods/better-icons/." "$TMP_ICONS_FIX/"
  rm -rf "$ICONS_DIR"
  mkdir -p "$ICONS_DIR"
  cp -a "$TMP_ICONS_FIX/." "$ICONS_DIR/"
  rm -rf "$TMP_ICONS_FIX"
fi
if [ ! -f "$ICONS_DIR/icons.json" ] && command -v git >/dev/null 2>&1; then
  echo "Installing external mod better-icons..."
  TMP_ICONS=$(mktemp -d)
  if git clone --depth 1 https://github.com/munza/herdr-mods "$TMP_ICONS" >/dev/null 2>&1; then
    if [ -d "$TMP_ICONS/better-icons/mods/better-icons" ]; then
      cp -a "$TMP_ICONS/better-icons/mods/better-icons" "$ICONS_DIR"
    elif [ -d "$TMP_ICONS/mods/better-icons" ]; then
      cp -a "$TMP_ICONS/mods/better-icons" "$ICONS_DIR"
    elif [ -f "$TMP_ICONS/better-icons/mod.json" ]; then
      cp -a "$TMP_ICONS/better-icons" "$ICONS_DIR"
    fi
  fi
  rm -rf "$TMP_ICONS"
fi

# Build & install Go CLI (jh / james-herdr) + HERDR_AGENT.md
"$REPO_DIR/cli/install.sh"
"$BIN_DIR/james-herdr" setup-rules

# Install/upgrade Microsoft MarkItDown (PDF/Office/HTML -> Markdown)
if command -v uv >/dev/null 2>&1; then
  echo "Ensuring markitdown is installed/up-to-date..."
  uv tool install --upgrade "markitdown[pdf,docx,xlsx,pptx]" >/dev/null 2>&1 || \
    echo "Warning: markitdown install/upgrade failed (continuing)." >&2
fi

# Install/upgrade RTK (Rust Token Killer) and configure agent hooks
if command -v curl >/dev/null 2>&1; then
  ARCH=$(uname -m)
  OS=$(uname -s)
  if [ "$OS" = "Linux" ] && [ "$ARCH" = "x86_64" ]; then
    LATEST_TAG=$(curl -fsSL https://api.github.com/repos/rtk-ai/rtk/releases/latest 2>/dev/null | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)
    CUR_VER=$("$BIN_DIR/rtk" --version 2>/dev/null | awk '{print "v"$2}' || true)
    if [ -n "$LATEST_TAG" ] && [ "$LATEST_TAG" != "$CUR_VER" ]; then
      echo "Installing/updating rtk ($LATEST_TAG)..."
      TMP_RTK=$(mktemp -d)
      if curl -fsSL "https://github.com/rtk-ai/rtk/releases/download/${LATEST_TAG}/rtk-x86_64-unknown-linux-musl.tar.gz" | tar -xz -C "$TMP_RTK" 2>/dev/null; then
        install -m 755 "$TMP_RTK/rtk" "$BIN_DIR/rtk"
      fi
      rm -rf "$TMP_RTK"
    fi
  fi
fi

if [ -x "$BIN_DIR/rtk" ]; then
  if command -v agy >/dev/null 2>&1 && [ ! -f "$HOME/.gemini/config/plugins/rtk/hooks.json" ]; then
    "$BIN_DIR/rtk" init -g --agent antigravity --auto-patch >/dev/null 2>&1 || true
  fi
  if command -v claude >/dev/null 2>&1 && [ ! -d "$HOME/.claude/hooks" ]; then
    "$BIN_DIR/rtk" init -g --agent claude --auto-patch >/dev/null 2>&1 || true
  fi
  if command -v codex >/dev/null 2>&1; then
    "$BIN_DIR/rtk" init -g --codex --auto-patch >/dev/null 2>&1 || true
  fi
  if command -v gemini >/dev/null 2>&1; then
    "$BIN_DIR/rtk" init -g --gemini --auto-patch >/dev/null 2>&1 || true
  fi
fi

if command -v herdr-app >/dev/null 2>&1 && pgrep -x herdr-app >/dev/null 2>&1; then
  herdr-app do layout.switch '{"name":"JamesHerdr"}' >/dev/null 2>&1 || true
fi

echo "JamesHerdr updated successfully."
