#!/usr/bin/env sh
set -eu

MOD_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
BIN_DIR="$HOME/.local/bin"
BIN_PATH="$BIN_DIR/james-todo"

mkdir -p "$BIN_DIR"
cp "$MOD_DIR/james-todo.py" "$BIN_PATH"
chmod +x "$BIN_PATH"

RULE_START="<!-- james-todo:start -->"
RULE_END="<!-- james-todo:end -->"
RULE_BLOCK="$RULE_START
## Herdr To-dos (\`james-todo\`)
You can read and manage the user's Herdr To-do list from any directory using \`$BIN_PATH\` (or \`james-todo\`):
- \`james-todo list [--pending|--done|--all|--general]\` — list to-dos (auto-detects current repo/folder; \`--general\` for global to-dos)
- \`james-todo add \"<task>\" [--prio high|medium|low] [--note \"...\"] [--general]\` — create a to-do
- \`james-todo done <id-or-text>\` — mark a to-do completed
- \`james-todo reopen <id-or-text>\` — reopen a completed to-do
- \`james-todo note <id-or-text> \"<note>\"\` — update a to-do's note
- \`james-todo rm <id-or-text>\` — delete a to-do
When finishing a task assigned from Herdr To-dos, mark it done with \`james-todo done <id>\`.
$RULE_END"

update_rule_file() {
  target="$1"
  dir=$(dirname "$target")
  [ -d "$dir" ] || return 0
  if [ -f "$target" ]; then
    python3 - "$target" "$RULE_START" "$RULE_END" "$RULE_BLOCK" <<'PY'
import sys
from pathlib import Path

path = Path(sys.argv[1])
start, end, block = sys.argv[2], sys.argv[3], sys.argv[4]
text = path.read_text(encoding="utf-8")
if start in text and end in text:
    pre = text.split(start, 1)[0]
    post = text.split(end, 1)[1]
    updated = pre + block + post
else:
    sep = "\n\n" if text.strip() else ""
    updated = text.rstrip() + sep + block + "\n"
path.write_text(updated, encoding="utf-8")
PY
  else
    printf "%s\n" "$RULE_BLOCK" > "$target"
  fi
}

mkdir -p "$HOME/.local/share/james-herdr"
cat > "$HOME/.local/share/james-herdr/AGENT_GUIDE.md" <<EOF
# Herdr To-dos — Agent CLI Guide (\`james-todo\`)

Manage the user's Herdr To-do list from any directory using \`$BIN_PATH\` (or \`james-todo\`):

## Commands
- \`james-todo list [--pending|--done|--all|--general|--json]\` — list to-dos (auto-detects current git repo / folder; \`--general\` for global to-dos; \`--all\` for every space)
- \`james-todo add "<task>" [--prio high|medium|low] [--note "..."] [--general]\` — create a new to-do
- \`james-todo done <id-or-text>\` — mark a to-do completed (searches current repo, General, and all other spaces)
- \`james-todo reopen <id-or-text>\` — reopen a completed to-do
- \`james-todo note <id-or-text> "<note>"\` — set or update a to-do's note
- \`james-todo rm <id-or-text>\` — delete a to-do

## Workflow
- Always run \`james-todo done <id>\` once you finish a task assigned from Herdr To-dos.
- If a task reveals follow-up work, add it with \`james-todo add "<follow-up>"\`.
EOF

mkdir -p "$HOME/.agents"
update_rule_file "$HOME/.agents/AGENTS.md"
update_rule_file "$HOME/.claude/CLAUDE.md"
update_rule_file "$HOME/.gemini/GEMINI.md"
update_rule_file "$HOME/.codex/AGENTS.md"

printf "Installed %s and updated agent rules.\n" "$BIN_PATH"
