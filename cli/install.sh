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

rm -f "$BIN_DIR/james-herdr" "$BIN_DIR/james-todo"
(cd "$CLI_DIR" && "$GO_BIN" build -ldflags="-s -w" -o "$BIN_DIR/james-herdr" .)
chmod +x "$BIN_DIR/james-herdr"
ln -sf "$BIN_DIR/james-herdr" "$BIN_DIR/jh"

# Also expose jh on the system PATH: shells spawned with a clean PATH never
# load profiles, so ~/.local/bin is missing and `jh` looks not installed.
if [ -w /usr/local/bin ]; then SUDO=""; elif sudo -n true 2>/dev/null; then SUDO="sudo -n"; else SUDO=""; fi
if [ -w /usr/local/bin ] || [ -n "$SUDO" ]; then
  $SUDO ln -sf "$BIN_DIR/james-herdr" /usr/local/bin/james-herdr
  $SUDO ln -sf "$BIN_DIR/james-herdr" /usr/local/bin/jh
else
  echo "Warning: cannot link into /usr/local/bin; run once: sudo ln -sf $BIN_DIR/jh /usr/local/bin/jh" >&2
fi

cat > "$DATA_DIR/HERDR_AGENT.md" <<'EOF'
# JamesHerdr (`jh`) — Agent Reference

`jh` (alias `james-herdr`) controls Herdr projects, spaces, agents, notes, to-dos, routines, tools, harnesses, and orchestration.
Pass `--agent` (or `JAMES_AGENT=1`) for JSON (`{"ok":true,"data":...}`).
Prefer MCP `james-herdr` tools (`herdr_project_context`, `herdr_delegate`, `herdr_workers`, `herdr_merge_worker`, `herdr_send`, `herdr_resume`, `herdr_handoff`, `herdr_batch`) when available.

## Start / Context
- `jh --agent context` — snapshot: active space, project, git, to-dos, notes, agents, `ai-memory`
- `jh prompt [--project P] [--space S]` — compact initial prompt

## Token-Efficient I/O (prefer over raw shell dumps)
- `jh --agent git status|diff|log|commit [dir] ...` — compact git (`diff`: `-U1`, skips lockfiles/generated)
- `jh --agent run [--cwd DIR] [--max-lines N] [--no-rtk] -- <cmd...>` — RTK+dedup compression; raw log in `/tmp/jh-run-*.log`
- `jh --agent map [dir] [--depth N] [--max-files N] [--ext ...]` — AST/symbol map before full reads
- `jh --agent search <pat> [dir] [--glob G] [--fixed] [-i]` — `rg` skipping lockfiles/minified, capped/file
- `jh --agent to-md <file|url> [--max-chars N] [--out F]` — PDF/DOCX/XLSX/PPTX/HTML/URL/JSON/CSV -> compact MD
- `jh --agent tokens status` — check installed token tools & `useRtk`

## Projects, Spaces, Agents
- `jh project list|status|context|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space`
  - Context files: `~/.local/share/james-herdr/projects/<id>.md`. Verify open spaces via `jh space list` before `--space`.
- `jh space list|current|new|select|close|prune [--dry-run]`
- `jh agent list|launch|send|focus` (`launch --project P` reuses/opens space; supports `--cli`, `--model`, `--prompt`, `--memory|--no-memory`, `--central`)

## Notes, To-dos, Runbook, Routines, Memory, Config
- `jh note list|get|set|append|add|rename|rm|activate [--general|--project P|--space S] [--note ID|TITLE] [text]`
- `jh todo list|add|done|reopen|note|rm [--pending|--done|--all|--general]` (`--prio high|medium|low`, `--note "..."`)
- `jh runbook list|add|rm [--general|--project P|--space S]`
- `jh routine list|run|toggle [id|name]`
- `jh memory status | <subcmd...>` (optional `ai-memory` proxy)
- `jh config get [key] | set autoPrompt|useAiMemory|useRtk true|false`

## Harnesses, MCP & Tools
- `jh --agent harness list|models|conversations|artifacts|subagents|files|status|customizations|policy`
- `jh --agent harness mcp register|unregister [--harness ID|--all] [--dry-run]` — manages `james-herdr` stdio MCP in installed harnesses (no auto-trust)
- `jh mcp` — runs stdlib stdio JSON-RPC 2.0 MCP server (`herdr_batch`: max 32 steps, 30s/step, 60s total, 512KB)
- `jh tool list|add|run|rm [--project P|--general]` — store reusable Python/Go tools in `~/.local/share/james-herdr/tools/`, never inside the repo

## Orchestration (`JAMES_AGENT_ROLE=lead`)
- Resolve scope via `jh --agent project context`. Do not edit app code directly when delegating; split into 2–7 atomic DAG subtasks.
- `jh --agent lead init|status|tasks <set|list|update>|record-error|checkpoint|check [--project P]`
  - Caps: 4 concurrent workers, 3× same error, 15m no-progress -> `stuck`, 60m worker / 90m lead, checkpoint @60% ctx or 2 compactions.
- `jh --agent agent delegate --task "<desc>" [--role implementer|reviewer|tester|researcher] [--mode assign|handoff] [--no-worktree] [--wait] [--gate "<cmd>"] [--cli C] [--model M] [--env-allow F] [--target-branch B] [--request-id ID] [--dry-run]`
  - Isolated worktree outside repo (`jh/<slug>`), `0600` `.env`, disjoint ports, `PROGRESS.md`; `--gate` (or `DefaultQualityGate`) required for write roles.
- `jh --agent agent workers [--project P]` — reconcile `workers.json` vs `git worktree list`
- `jh --agent agent merge-worker <key> [--integration B] [--cleanup] [--approve-main] [--request-id ID]` — pre-merge gate, review, secret scan, `git diff --check`, safe 2-gate cleanup, revert-only rollback
- `jh --agent agent resume <key>` (max 2) | `handoff <key> --to <harness>`
EOF

ln -sf "$DATA_DIR/HERDR_AGENT.md" "$DATA_DIR/AGENTS.md"
printf "Built and installed Go binary %s (alias: jh)\n" "$BIN_DIR/james-herdr"
