#!/usr/bin/env sh
set -eu

CLI_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
BIN_DIR="$HOME/.local/bin"
DATA_DIR="$HOME/.local/share/james-herdr"

mkdir -p "$BIN_DIR" "$DATA_DIR/projects"

GO_BIN=$(command -v go 2>/dev/null || echo "$HOME/.local/share/mise/installs/go/1.27.4/bin/go")
if [ ! -x "$GO_BIN" ]; then
  echo "Error: Go compiler not found in PATH" >&2
  exit 1
fi

rm -f "$BIN_DIR/james-herdr"
(cd "$CLI_DIR" && "$GO_BIN" build -ldflags="-s -w" -o "$BIN_DIR/james-herdr" .)
chmod +x "$BIN_DIR/james-herdr"
ln -sf "$BIN_DIR/james-herdr" "$BIN_DIR/jh"
ln -sf "$BIN_DIR/james-herdr" "$BIN_DIR/james-todo"

cat > "$DATA_DIR/HERDR_AGENT.md" <<'EOF'
# JamesHerdr — Workspace & Agent Guide (`james-herdr` / `jh`)

You are running inside **JamesHerdr**, a customized Herdr desktop workspace.
You can inspect and control Projects, Spaces, Agents, To-dos, and Workspace Settings from any terminal using `james-herdr` (short alias: `jh`) and `james-todo` (single native Go binary).

## 1. Projects (Collapsible Groups Above Spaces)
Projects group multiple folders/repositories and Spaces together with shared instructions.
- `james-herdr project list [--json]` — list all projects, linked folders, and attached spaces
- `james-herdr project create "<name>" [--folder <path>] [--role "<role>"] [--instructions "..."]` — create a new project
- `james-herdr project rename <id-or-name> "<new-name>"` — rename a project
- `james-herdr project rm <id-or-name>` — delete a project (attached spaces become standalone)
- `james-herdr project instructions <id-or-name> "<text>" [--file <path>]` — set shared project instructions
- `james-herdr project add-folder <id-or-name> <path> [--label <name>] [--role "<role>"]` — link a folder/repo
- `james-herdr project rm-folder <id-or-name> <path-or-label>` — unlink a folder
- `james-herdr project attach-space <id-or-name> <space-id-or-name>` — move a space into a project
- `james-herdr project detach-space <space-id-or-name>` — make a space standalone (outside any project)
- `james-herdr project context <id-or-name>` — print the project's full context markdown
- `james-herdr project sync-agents <id-or-name>` — sync project instructions into `AGENTS.md` (and existing `CLAUDE.md`/`GEMINI.md`)

Per-project context files live at `~/.local/share/james-herdr/projects/<project-id>.md`.

## 2. Spaces (Inside Projects or Standalone)
Spaces can belong to a Project or live standalone (e.g. scratch `~` space without a repo).
- `james-herdr space list [--json]` — list all active Herdr spaces and their project membership
- `james-herdr space new [folder] [--name "<name>"] [--project "<proj>"] [--machine "<m>"]` — open a new space in Herdr
- `james-herdr space select <id-or-name>` — focus a space in Herdr

## 3. Agents & Settings
- `james-herdr agent launch [--space <id-or-name>] [--prompt "..."] [--central]` — launch the Default Agent in Herdr (`--central` opens a workspace-level agent outside any project)
- `james-herdr config get [key]` — inspect JamesHerdr settings
- `james-herdr config set autoPrompt true|false` — enable/disable automatic workspace prompt injection when launching new agents

## 4. To-dos (`james-todo` or `james-herdr todo`)
- `james-todo list [--pending|--done|--all|--general]` — list to-dos
- `james-todo add "<task>" [--prio high|medium|low] [--note "..."] [--general]` — add a to-do
- `james-todo done <id-or-text>` — mark a to-do completed
- `james-todo rm <id-or-text>` — remove a to-do
Full To-do CLI guide: `~/.local/share/james-herdr/AGENT_GUIDE.md`.
EOF

ln -sf "$DATA_DIR/HERDR_AGENT.md" "$DATA_DIR/AGENTS.md"
printf "Built and installed Go binary %s (aliases: jh, james-todo)\n" "$BIN_DIR/james-herdr"
