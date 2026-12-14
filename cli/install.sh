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

cat > "$DATA_DIR/HERDR_AGENT.md" <<'EOF'
# JamesHerdr — Workspace & Agent Guide (`jh` / `james-herdr`)

You are running inside **JamesHerdr**, a customized Herdr desktop workspace.
You can inspect and control Projects, Spaces, Agents, Notes, Routines, To-dos, and Workspace Settings from any terminal using `jh` (alias for `james-herdr`, single native Go binary).

## Agent Mode (`--agent`)
Pass `--agent` to any command (or set `JAMES_AGENT=1`) for compact machine-readable JSON (`{"ok":true,"data":...}` / `{"ok":false,"error":...}`):
- `jh --agent context` — single-call snapshot of active space, current project, git repos, pending to-dos, notes, running agents, and `ai-memory` status
- `jh prompt [--project P] [--space S]` — print the initial agent prompt for the current (or specified) project/space

## 1. Projects (Collapsible Groups Above Spaces)
Projects group multiple folders/repositories and Spaces together with shared instructions.
- `james-herdr project list [--json]` — list all projects, linked folders, and attached spaces (note: `spaceIds` can contain historical/closed IDs; verify currently open spaces with `jh space list` before launching with `--space`)
- `james-herdr project status [id-or-name]` — parallel git status (branch, dirty, ahead/behind) across all linked folders (defaults to current project)
- `james-herdr project create "<name>" [--folder <path>] [--role "<role>"] [--instructions "..."]` — create a new project
- `james-herdr project rename <id-or-name> "<new-name>"` — rename a project
- `james-herdr project rm <id-or-name>` — delete a project (attached spaces become standalone)
- `james-herdr project instructions <id-or-name> "<text>" [--file <path>]` — set shared project instructions
- `james-herdr project add-folder <id-or-name> <path> [--label <name>] [--role "<role>"]` — link a folder/repo
- `james-herdr project rm-folder <id-or-name> <path-or-label>` — unlink a folder
- `james-herdr project attach-space <id-or-name> <space-id-or-name>` — move a space into a project
- `james-herdr project detach-space <space-id-or-name>` — make a space standalone (outside any project)
- `james-herdr project context <id-or-name>` — print the project's full context markdown

Per-project context files live at `~/.local/share/james-herdr/projects/<project-id>.md`.

## 2. Spaces (Inside Projects or Standalone)
Spaces can belong to a Project or live standalone (e.g. scratch `~` space without a repo).
- `james-herdr space list [--json]` — list all active Herdr spaces and their project membership
- `james-herdr space current` — show the active space and its project
- `james-herdr space new [folder] [--name "<name>"] [--project "<proj>"] [--machine "<m>"]` — open a new space in Herdr
- `james-herdr space select <id-or-name>` — focus a space in Herdr
- `james-herdr space close <id-or-name>` — close a specific space in Herdr
- `james-herdr space prune [--dry-run]` — close orphan/stale spaces whose local folders no longer exist, and clean closed/stale `spaceIds` from `projects.json`

## 3. Agents, Notes, Routines & Settings
- `james-herdr agent list` — list running agents in Herdr (address, status, name, cwd)
- `james-herdr agent launch [--project <p> | --space <id>] [--cli <bin>] [--model <m>] [--prompt "..."] [--memory|--no-memory] [--central]` — launch an agent in Herdr (`--project <p>` automatically reuses an open space for that project or creates one if none is open; when using `--space <id>`, verify it is open via `jh space list` first)
- `james-herdr agent send <address-or-space> "<message>"` — send a message to a running agent
- `james-herdr agent focus <address-or-space>` — focus a running agent pane
- `james-herdr note <list|get|set|append|add|rename|rm|activate> [--general] [--project <p>] [--space <id>] [--note <id-or-title>] [text]` — read/write Herdr Notes (scoped by Project by default). Each bucket (project/space/general) holds one or more titled notes; without `--note`, commands act on the bucket's active note. `add "<title>"` creates a page, `rename <id-or-title> "<new>"`, `rm <id-or-title>`, `activate <id-or-title>` switches the active page shown in the UI. `set`/`append --note <title>` create the note when it does not exist yet.
- `james-herdr runbook <list|add|rm> [--general] [--project <p>] [--space <id>]` — list, add, or remove custom Runbook commands (scoped by Project by default)
- `james-herdr routine <list|run|toggle> [id-or-name]` — list, run, or toggle Herdr Routines
- `james-herdr config get [key]` — inspect JamesHerdr settings
- `james-herdr config set autoPrompt|useAiMemory|useRtk true|false` — configure automatic prompt injection, optional `ai-memory` wrapping, or RTK compression in `jh run`

## 4. Optional Long-Term Memory (`ai-memory`)
If [akitaonrails/ai-memory](https://aimemory.sh/install/) is installed:
- `james-herdr memory status` — check whether `ai-memory` is installed, running, and enabled
- `james-herdr memory <subcommand...>` — proxy directly to `ai-memory` (e.g. `jh memory resume`, `jh memory run codex`)

## 5. To-dos (`jh todo`)
- `jh todo list [--pending|--done|--all|--general]` — list to-dos
- `jh todo add "<task>" [--prio high|medium|low] [--note "..."] [--general]` — add a to-do
- `jh todo done <id-or-text>` — mark a to-do completed
- `jh todo rm <id-or-text>` — remove a to-do
Full To-do CLI guide: `~/.local/share/james-herdr/AGENT_GUIDE.md`.

## 6. Harness Adapter Layer (`jh harness`)
Normalized, harness-agnostic inspection & control (Antigravity `agy` first, extensible to Claude/Codex/OpenCode):
- `jh --agent harness list` — installed harnesses & capabilities matrix
- `jh --agent harness models [--harness H] [--refresh]` — available models (cached)
- `jh --agent harness conversations <list|get|update|delete|resume-cmd>` — conversation history, search, annotations, and 1-click resume spec
- `jh --agent harness artifacts <list|read> <conv-id> [rel-path]` — plans, walkthroughs, markdown, mermaid, and image artifacts
- `jh --agent harness subagents <conv-id>` / `files <conv-id>` / `status` — live subagents, workflows, schedules, edited files, and session status
- `jh --agent harness customizations [--cwd DIR]` — unified plugins, skills, rules, and MCP servers snapshot
- `jh --agent harness policy <get|set <key> <value>>` — security, sandbox, permission preset, and default model settings

## 7. Reusable Agent Tools (`jh tool`)
When you need a recurring utility, parser, automation, or helper that does not exist yet, **create a reusable tool in Python or Go** (preferred over bash for reliability and structured output) and register it with `jh tool`.
**IMPORTANT**: Never store generated agent tools inside the JamesHerdr repository; `jh tool` stores all tools and their JSON catalog outside the repo in `~/.local/share/james-herdr/tools/` (global or per-project):
- `jh tool list [--project <p>|--general|--all]` — list registered tools
- `jh tool add <name> --lang python|go [--project <p>|--general] [--desc "..."] [--file <path>]` — register (or scaffold) a reusable tool (`bash`/`sh`/`bin` also supported)
- `jh tool run <name> [--project <p>|--general] [-- args...]` — run a tool (with `--agent`, returns structured JSON including `stdout`, `stderr`, `exitCode`, `durationMs`, and parsed `json` when stdout is JSON)
- `jh tool rm <name> [--project <p>|--general]` — remove a tool and its files

## 8. Token-Efficient Workflows (`jh git`, `jh run`, `jh map`, `jh search`, `jh to-md`)
Prefer these `jh --agent` commands over raw shell/git/file dumps to save 60%–90% of context tokens without losing accuracy:
- `jh --agent git status [dir]` — compact JSON (`branch`, `ahead`, `behind`, `clean`, `staged`, `unstaged`, `untracked`, `conflicts`)
- `jh --agent git diff [dir] [--staged] [--stat] [--max-lines N] [--context U] [--include-generated]` — compact diff (`-U1`, lockfiles/generated excluded by default with `skipped[]` summary)
- `jh --agent git log [dir] [-n N]` — compact commit list (`hash`, `subject`, `author`, `age`)
- `jh --agent git commit [dir] -m "<msg>" [--all | --files f1,f2]` — stage & commit returning `{hash, subject, filesChanged, insertions, deletions}`
- `jh --agent run [--cwd DIR] [--max-lines N] [--no-rtk] [--] <cmd...>` — run noisy tests/builds (`go test`, `pytest`, `npm`, `cargo`, `docker`, etc.) with RTK + ANSI/dedup compression; saves full raw log to `/tmp/jh-run-*.log` whenever truncated
- `jh --agent map [dir] [--depth N] [--max-files N] [--ext go,js,ts,py,php]` — structural code map (AST for Go + fast symbol extraction for JS/TS/Py/PHP/Rust) so you locate symbols before reading full files
- `jh --agent search <pattern> [dir] [--glob G] [--fixed] [-i]` — ripgrep wrapper that skips lockfiles/generated/minified files and caps matches per file
- `jh --agent to-md <file-or-url> [--max-chars N] [--out <file>]` — converts PDF/DOCX/XLSX/PPTX/HTML/URLs via Microsoft `markitdown` (or `defuddle`), summarizes large JSON schemas, and formats CSVs as compact Markdown tables
- `jh --agent tokens status` — check installed token-saving tools (`rtk`, `markitdown`, `rg`, `fd`, `jq`, `tree-sitter`) and `useRtk` setting

## 9. Three-Level Orchestration (`JAMES_AGENT_ROLE=lead`)
When running with `JAMES_AGENT_ROLE=lead` (launched via **Launch Project Lead** in `better-sidebar` or `env JAMES_AGENT_ROLE=lead ...`), you act as the **Project Lead** for `$JAMES_PROJECT_ID` (`$JAMES_PROJECT_NAME`):
- **Scope & Discipline**: Always resolve project context via `jh --agent project context` (honors `$JAMES_PROJECT_ID` automatically). Do not edit application code directly when delegating; decompose work into 2–7 atomic subtasks in the Lead DAG (`tasks.json`) and delegate isolated workers.
- **Lead Ledgers & DAG (`jh lead`)**:
  - `jh --agent lead init [--project P]` — initialize Lead ledger under `~/.local/share/james-herdr/leads/<project>/` (0700/0600)
  - `jh --agent lead status [--project P]` — inspect Lead status, active workers, circuit-breaker counters, and DAG progress
  - `jh --agent lead tasks <set|list|update> ...` — manage `tasks.json` subtasks (`depends_on` is validated acyclic; downstream tasks cannot integrate before dependencies are merged)
  - `jh --agent lead record-error` / `checkpoint` / `check` — deterministic circuit breakers (default caps: max 4 concurrent workers, 3× same error, 15min no-progress -> `stuck`, 60min worker / 90min lead, checkpoint at 60% context or 2 compactions, `lead_stuck` detection)
- **Delegation (`jh agent delegate`)**:
  - `jh --agent agent delegate --task "<desc>" [--role implementer|reviewer|tester|researcher] [--mode assign|handoff] [--no-worktree] [--wait] [--gate "<cmd>"] [--cli <bin>] [--model <m>] [--env-allow ".env.example"] [--target-branch <branch>] [--request-id <id>] [--dry-run]`
  - Creates an isolated git worktree **outside** the repo (`WorktreeBase`), branch `jh/<slug>`, copies allowlisted `.env` files with `0600`, allocates disjoint port blocks (`ports.json`), writes `PROGRESS.md`, and requires `--gate` or project `DefaultQualityGate` for write roles.
  - Always pass `--request-id <id>` on write operations (`delegate`, `merge-worker`, `send`, `resume`, `handoff`) for atomic idempotency.
- **Monitoring, Review & Safe Integration**:
  - `jh --agent agent workers [--project P]` — list workers and reconcile `workers.json` against `git worktree list --porcelain -z` (quarantines divergences without destructive sweeps)
  - `jh --agent agent merge-worker <worker-key> [--integration <branch>] [--cleanup] [--approve-main] [--request-id <id>]` — runs pre-merge checklist (green gate on HEAD, independent reviewer harness when available, `merge --no-commit --no-ff`, secret scan on `base..HEAD`, `git diff --check`), FIFO integration branch, 2-gate safe cleanup (never `git worktree remove --force`), rollback via `git revert` only.
  - `jh --agent agent resume <worker-key>` — resume on the same worktree/branch (max 2 resumes, preserves commits & artifacts)
  - `jh --agent agent handoff <worker-key> --to <harness>` — structured handoff package with verbatim user request (automatic manual fallback for stub harnesses)

## 10. MCP Server (`jh mcp`) & Harness Registration
`jh mcp` runs a stdlib-only stdio JSON-RPC 2.0 MCP server (`james-herdr`) over the same CLI core, exposing `herdr_project_context`, `herdr_delegate`, `herdr_workers`, `herdr_merge_worker`, `herdr_send`, `herdr_resume`, `herdr_handoff`, and `herdr_batch` (max 32 steps, 30s/step, 60s total, 512KB cap; `wait`/`merge`/`resume`/`handoff` excluded from batch). Note: `jh mcp` runs the server, while `jh harness mcp` manages external harness MCP configs.
- `jh --agent harness mcp register [--harness <id> | --all] [--dry-run]` — register `james-herdr` stdio MCP server in installed harnesses (`antigravity`, `claude`, `codex`, `opencode`, `cursor`, `qwen`, `kimi`; `pi` outputs a manual snippet) without auto-enabling trust/auto-approve
- `jh --agent harness mcp unregister [--harness <id> | --all] [--dry-run]` — cleanly remove `james-herdr` from harness MCP configs
EOF

ln -sf "$DATA_DIR/HERDR_AGENT.md" "$DATA_DIR/AGENTS.md"
printf "Built and installed Go binary %s (alias: jh)\n" "$BIN_DIR/james-herdr"
