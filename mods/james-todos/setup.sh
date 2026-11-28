#!/usr/bin/env sh
set -eu

MOD_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_ROOT=$(CDPATH= cd -- "$MOD_DIR/../.." && pwd)

"$REPO_ROOT/cli/install.sh"
"$HOME/.local/bin/james-herdr" setup-rules
