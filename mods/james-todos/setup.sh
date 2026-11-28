#!/usr/bin/env sh
set -eu

SELF=$(readlink -f "$0" 2>/dev/null || printf %s "$0")
MOD_DIR=$(CDPATH= cd -- "$(dirname -- "$SELF")" && pwd)
REPO_ROOT=$(CDPATH= cd -- "$MOD_DIR/../.." && pwd)

if [ -x "$REPO_ROOT/cli/install.sh" ]; then
  "$REPO_ROOT/cli/install.sh"
fi

"$HOME/.local/bin/james-herdr" setup-rules
