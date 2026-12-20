# JamesHerdr

Personal [Herdr](https://herdr.dev) workspace layout, mods, and [Omarchy](https://omarchy.org) theme integration.

![JamesHerdr Preview](preview.png)

## Features

JamesHerdr ships 20 mods in `mods/` and 23 bundled Omarchy themes in `themes/`.

### Workspace & Navigation
- **`better-sidebar` (customized)**: Based on `munza/herdr-mods/better-sidebar`, with the Cockpit dock (`Dashboard`, `To-do`, `Runbook`, `Notes`, `Routines`, `GitHub`, Central Agent), native command palette entries (`Ctrl+Shift+P`), per-machine collapsible Projects above standalone Spaces, startup auto-collapse (only the active Project and Space start expanded), `+` launch menus, inline reply on blocked agent badges via `hc send`, background routines ticker, `~/` home space creation, and live bidirectional CLI bridge syncing (`state.json`, `projects.json`, `notes.json`, `routines.json`, `config.json`, `cmd-queue.jsonl`). Local collapsed state lives in `project-prefs.json`, keeping `projects.json` limited to project definitions.
- **Keyboard & undo (`keys.json`, `better-sidebar`, `james-toast`)**: `F6` cycles regions, `Ctrl+Tab` / `Ctrl+Shift+Tab` switches MRU spaces, `Ctrl+Shift+T` reopens a closed space, and `Ctrl+Z` triggers 5-second undo toasts.
- **`james-dashboard` & `james-github`**: Both open as kept floating overlay windows (`1080×760` default). Dashboard prioritizes the cockpit above the fold, adds a `Tokens & RTK` snapshot card, and shows live agent counts, `Needs You`, `Apps`, General to-dos, Global runbook shortcuts, and General notes. GitHub queries `gh api graphql` for Pull Requests, Issues, and CI/Pages failures across accessible repos, with filters, alert muting, `Copy` prompt buttons, 1-click Default Agent launch, and a `Review Guide` sent to `james-artifacts`.
- **`james-tasks` & `james-artifacts`**: `james-tasks` renders the Lead/Workers cockpit from the coordinator snapshot, with one-click worker actions (`Focus`, `Diff`, `Resume`, `Handoff`, `Merge` with checklist confirmation). `james-artifacts` displays agent artifacts, including the GitHub `Review Guide`.

### Daily Panels
All five panels share consistent headers, instant search filters, and clear empty states.
- **`james-todos`**: `Space`, `General`, and `All` tabs, inline `@due` and `!high`/`!low` parsing, expandable task notes, double-click editing, collapsible `Done` section, `Send to agent` card, and live sync with `~/.local/share/james-herdr/todos.json` and `jh todo`.
- **`james-runbook`**: Project-aware and General command runbook with multi-folder script detection (`package.json`, `composer.json`, `Makefile`, `Cargo.toml`), ignore/restore controls, per-folder `cwd`, Shell / Agent / Split execution, inline editing, `DANGER` badges, and run history.
- **`james-routines`**: Scheduled commands and agent prompts via OS timers (`crontab` / `systemd --user`, local or remote) or in-app Herdr timers, failure-first sorting, semantic status colors, remote log viewer, and CLI control (`jh routine`). Use `jh routine migrate` (dry-run by default; pass `--apply` to write) to rewrite legacy JamesHerdr crontab/systemd entries to `launch-spec --exec`.
- **`james-notes`**: Persistent Markdown scratchpad with per-Space and General scopes, titled pages, sidebar search filter, auto-save, and live CLI sync (`jh note`).

### Code, Diff & Review
- **`source-control`**: Multi-repository Source Control with a Project repo switcher (parallel Go `git-scan`), header Pull/Push counters, AI commit generation (Global + per-Space prompt & diff ignore patterns, Ollama support, background drafts), Commit/Push/Amend (`Ctrl+Enter` + 72-char counter), `Merge Conflicts` & `Stashes`, flat/tree file views (`better-icons`), interactive commit `Graph`, and a centre diff tab.
- **Diff review & header (`source-control/diff-tab.js`)**: Review chips let you comment on diff lines, accumulate comments across files, and send them to an agent. The diff header adds a checkpoint source picker, find, ignore whitespace, viewed tracking, hunk staging, and keyboard navigation.
- **`better-files` (customized) & `james-pane`**: Multi-folder Project switcher, whole-file `Copy`, automatic selection on clean files, `Select` toggle on modified files with git gutter marks, inline `Edit` / `Save` (`Ctrl+S`) / `Revert`, `file:line` link handler (`layouts/JamesHerdr.json`), worker ports badge, and pane scroll-to-bottom.

### Coordinator, Alerts & Settings
- **`james-status` (coordinator)**: Single snapshot loop publishing shared state (`james.harness.status`, `james.snapshot.workerMeta`, etc.) to panels, reloading `mod-settings.json` on mtime change, auto-capturing a checkpoint when an agent finishes a turn, and polling remote space snapshots via `--on`.
- **`better-alerts` (customized) & `james-toast`**: Native OS notifications (with Hyprland window focus on click or **Copy error**) when outside Herdr; in-app toasts with **Copy** and undo actions inside Herdr.
- **`james-settings`, `james-new-menu`, `james-tabs`, `james-chrome`, `activity-bar`**: Unified settings for Default Agent (Auto-Prompt and optional `ai-memory`), Projects, AI Commit, Sidebar, Files, Alerts, and Omarchy. The `+` menu shows only genuinely installed CLIs via `jh harness installed` and builds launch flags via `jh harness launch-spec`, with per-agent model picker, prompt toggle, optional `Mem: ON/OFF`, Project folder picker, and Central Agent launch. When a worker is launched, its PID is recorded automatically so the reconciler can release ports for dead PIDs. `activity-bar` displays discrete badges and keybinding tooltips.
- **`cli/` (`jh` / `james-herdr`)**: Native Go binary (32 `.go` files in `cli/`) installed into `~/.local/bin/` via `./cli/install.sh`, with `--agent` JSON mode and rules in `~/.local/share/james-herdr/HERDR_AGENT.md`.
- **`themes/`**: 23 bundled Omarchy themes (`colors.chrome = background`, `colors.canvas = dark_background`).

## External Mod Prerequisites

JamesHerdr uses one optional unmodified upstream mod from [munza/herdr-mods](https://github.com/munza/herdr-mods) (not vendored in this repo):

- **`better-icons`** *(optional, recommended)*: VS Code Material Icon Theme icons for `better-files` and `source-control` (must be **copied**, not symlinked, into `~/.config/herdr-app/mods/better-icons`).

## Installation

> **Prerequisite:** [Go](https://go.dev/) 1.22+ (for building the `jh` / `james-herdr` native CLI binary) and `~/.local/bin` on your `PATH`.

1. Clone the repository into `~/.config/james-herdr`:

```bash
git clone https://github.com/ArthurWillers/JamesHerdr.git ~/.config/james-herdr
```

2. Install the optional upstream `better-icons` mod from `munza/herdr-mods`:

```bash
git clone --depth 1 --filter=blob:none --sparse https://github.com/munza/herdr-mods.git /tmp/herdr-mods
git -C /tmp/herdr-mods sparse-checkout set better-icons/mods/better-icons
mkdir -p ~/.config/herdr-app/mods
cp -r /tmp/herdr-mods/better-icons/mods/better-icons ~/.config/herdr-app/mods/better-icons
rm -rf /tmp/herdr-mods
```

3. Symlink the layout, JamesHerdr mods, themes, and helper script into `~/.config/herdr-app/`:

```bash
mkdir -p ~/.config/herdr-app/{layouts,mods,themes,scripts}

ln -sfn ~/.config/james-herdr/layouts/JamesHerdr.json ~/.config/herdr-app/layouts/JamesHerdr.json
ln -sfn ~/.config/james-herdr/keys.json ~/.config/herdr-app/keys.json

for mod in ~/.config/james-herdr/mods/*; do
  ln -sfn "$mod" ~/.config/herdr-app/mods/"$(basename "$mod")"
done

for theme in ~/.config/james-herdr/themes/*.json; do
  ln -sfn "$theme" ~/.config/herdr-app/themes/"$(basename "$theme")"
done

ln -sfn ~/.config/james-herdr/scripts/omarchy-theme-sync.sh ~/.config/herdr-app/scripts/omarchy-theme-sync.sh
```

4. Build & install the single native Go CLI (`james-herdr`, alias `jh`) and agent rules:

```bash
~/.config/james-herdr/cli/install.sh
~/.config/james-herdr/mods/james-todos/setup.sh
```

5. Switch Herdr to the `JamesHerdr` layout:

```bash
herdr-app do layout.switch '{"name":"JamesHerdr"}'
```

6. On Omarchy / Hyprland, tag `herdr-app` as a terminal in `~/.config/hypr/hyprland.lua` so universal `Super+C` / `Super+V` send `Ctrl+Shift+C` / `Ctrl+Shift+V` (matching `keys.json`):

```lua
o.window("herdr-app", { tag = "+terminal" })
```

### Or just paste this prompt to your AI agent

```text
Read ~/.config/herdr-app/AGENTS.md, then install and configure the JamesHerdr layout on this machine:

1. Clone https://github.com/ArthurWillers/JamesHerdr.git into ~/.config/james-herdr (or pull latest if it already exists).
2. Install the optional upstream mod from https://github.com/munza/herdr-mods into ~/.config/herdr-app/mods/ (by copying, NOT symlinking):
   - better-icons/mods/better-icons -> ~/.config/herdr-app/mods/better-icons
3. Create ~/.config/herdr-app/{layouts,mods,themes,scripts} and symlink from ~/.config/james-herdr:
   - layouts/JamesHerdr.json -> ~/.config/herdr-app/layouts/JamesHerdr.json
   - every folder in mods/* -> ~/.config/herdr-app/mods/
   - every file in themes/*.json -> ~/.config/herdr-app/themes/
   - scripts/omarchy-theme-sync.sh -> ~/.config/herdr-app/scripts/omarchy-theme-sync.sh (ensure chmod +x).
4. Build and install the native Go CLI (`jh` / `james-herdr`) and agent guides/rules by running:
   - ~/.config/james-herdr/cli/install.sh
   - ~/.config/james-herdr/mods/james-todos/setup.sh
5. Validate all installed mods by running `herdr-app check` on each mod in ~/.config/herdr-app/mods/.
6. If this system runs Omarchy with ~/.config/omarchy/hooks/theme-set.d, symlink ~/.config/herdr-app/scripts/omarchy-theme-sync.sh to ~/.config/omarchy/hooks/theme-set.d/herdr-theme-sync and run it once.
7. If Herdr is running, switch to the JamesHerdr layout with: herdr-app do layout.switch '{"name":"JamesHerdr"}'.
8. Report the installed paths, CLI binary check (`james-herdr --help`), mod check results, and whether Omarchy theme sync was enabled.
```

## Updating

Run the update script from your cloned repo (works for `~/.config/james-herdr` or any custom clone path):

```bash
~/.config/james-herdr/scripts/update.sh
```

It pulls the latest commits (`git pull --ff-only`), refreshes all layout/mod/theme/script symlinks (including newly added mods), rebuilds the Go CLI, updates `HERDR_AGENT.md` / `AGENT_GUIDE.md`, and reloads the `JamesHerdr` layout if Herdr is running.

### Or paste this prompt to your AI agent

```text
Update my JamesHerdr installation:

1. Locate the JamesHerdr git repo (check ~/.config/james-herdr or follow the ~/.config/herdr-app/layouts/JamesHerdr.json symlink).
2. Run `<repo>/scripts/update.sh` (it pulls latest changes, refreshes all symlinks for new mods/themes, rebuilds the Go CLI, updates agent guides, and reloads the layout).
3. Validate all installed JamesHerdr mods with `herdr-app check ~/.config/herdr-app/mods/<mod-name>`.
4. Report the new git commit, CLI check (`jh --agent memory status`), and mod validation results.
```

## CLI & Agent Mode (`jh`)

`jh` (symlink to `james-herdr`) is a single native Go binary built via `./cli/install.sh` (32 `.go` files in `cli/`).

- **Agent Mode (`--agent` or `JAMES_AGENT=1`)**: returns compact JSON (`{"ok":true,"data":...}` or `{"ok":false,"error":{"code":...,"message":...}}`) with no interactive prompts or ANSI codes.
- **Snapshots & coordination**:
  - `jh --agent context` — active space, project (folders & instructions), parallel git status, pending to-dos, notes, running agents, and `ai-memory` status in one call.
  - `jh --agent snapshot` — structured workspace snapshot consumed by the `james-status` coordinator loop and `james-tasks`.
  - `jh --agent lead <init|status|tasks|record-error|checkpoint|check>` — lead/worker task coordination and error tracking.
  - `jh --agent reconcile [--dry-run] [--project <id>]` — runs on startup and from Dashboard. Marks interrupted workers, releases dead-PID ports, flags blocked tasks, and quarantines orphaned state without deleting data.
- **Checkpoints (per turn)**:
  - `jh checkpoint capture --repo <path> --id <id>` — captures worktree state using an isolated temp index under `refs/james-checkpoints/`.
  - `jh checkpoint list --repo <path>` / `diff --repo <path> --from <id> [--to <id|worktree>]` / `prune --repo <path> [--keep <n>] [--prefix <p>]` (dry-run by default).
  - `james-status` auto-captures a checkpoint when an agent finishes a turn; `source-control/diff-tab.js` can diff from any checkpoint.
- **Harness launch-spec & detection**:
  - `jh harness installed` — cross-checks genuinely installed CLIs on a mise-free `PATH` (replaces duplicated shell checks).
  - `jh harness launch-spec --harness <id> [--exec|--wrap-only ...]` — single source of truth for interactive flags, headless OS routine commands (`--exec`), and resume wrappers (`--wrap-only`).
- **Workspace & agent control**:
  - `jh project <list|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context|status|sync-agents>`
  - `jh space <list|current|new|select|close|prune>`
  - `jh agent <list|launch|delegate|workers|merge-worker|discard-worker|resume|handoff|send|focus>` (`launch` supports `--central`, `--space`, `--cli`, `--model`, `--prompt`, `--memory`; launched worker PIDs are recorded automatically)
  - `jh note <list|get|set|append|add|rename|rm|activate>` / `jh runbook <list|add|rm>` / `jh todo <list|add|done|reopen|note|rm>`
  - `jh routine <list|add|run|toggle|rm|logs|migrate>` (`migrate` defaults to dry-run; pass `--apply` to rewrite legacy JamesHerdr crontab/systemd entries to `launch-spec --exec`)
  - `jh config <get [key] | set <key> <value>>` / `jh memory <status|run|search|...>` / `jh tool <list|add|run|rm>`
  - `jh git <status|diff|log|commit>` / `jh git-scan` / `jh run` / `jh map` / `jh search` / `jh to-md` / `jh tokens [status|gain]` / `jh guide`
- **MCP server & security boundaries**:
  - `jh mcp` starts Herdr's stdio JSON-RPC 2.0 MCP server (distinct from `jh harness mcp`, which edits external harness MCP configs).
  - **MCP permission ceiling**: `herdr_merge_worker` / `herdr_merge` require caller level `full`; `herdr_delegate` requires `delegate`. Denied calls are logged to `~/.local/share/james-herdr/mcp-audit.jsonl`.
  - **Inherited session env stripping**: delegated workers drop host agent session variables (`CLAUDECODE`, `CLAUDE_CODE_*`, `CODEX_*`, `OPENCODE_*`, `AGY_*`, `ANTIGRAVITY_*`, `CURSOR_*`) in addition to secret keys.
  - **Git hooks disabled by default on worker merges**: `merge-worker` runs git with `-c core.hooksPath=/dev/null` unless the project explicitly opts in with `"allowAgentGitHooks": true` in `projects.json`.
- **Verification**:
  - Go tests: `cd cli && go test ./...`
  - Pure JS tests: `node --test tests/pure.test.mjs`
  - Mod check: `herdr-app check ~/.config/herdr-app/mods/<mod-name>`

### Remote Parity (`--on <machine>`)

`jh --on <machine>` runs a narrow allowlist of inspection commands over SSH (`ControlMaster=auto`, `ControlPersist=60`, `BatchMode=yes`, `ConnectTimeout=5`, 15s command timeout):

- Allowed commands: `snapshot`, `harness status|subagents|installed`, `checkpoint capture|list|ls|diff`, `lead status`, `agent workers`. Other commands return `unsupported_remote_command`.
- Validated by unit/contract tests (`TestRemoteOnFlagContractAndFailure` in `cli/contract_r4_test.go`): `--on` / `--on=` flag extraction, machine name validation, allowlist enforcement, POSIX shell quoting, and structured JSON error handling.
- Tested against a real SSH host in this environment (`avw-server`, `Linux x86_64`, also configured as `avw-server-vpn`): SSH reached the host in batch mode, and because `jh` is not installed there yet, both `jh --on avw-server --agent snapshot` and `jh --on avw-server --agent checkpoint list` exited `1` with `{"error":{"code":"remote_exec_failed","message":"Remote execution on avw-server failed: bash: line 1: jh: command not found"},"ok":false}`. An unreachable host (`nope.invalid`) exited `1` with `remote_exec_failed`.
- **Not yet verified:** end-to-end `ok: true` responses from a remote host that actually has `jh` installed in `~/.local/bin` or `PATH` (including `ControlMaster` reuse and `checkpoint list` output parsing). Install `jh` on the target host and re-run those two commands before relying on remote parity.

## Optional Long-Term Memory (`ai-memory`)

JamesHerdr includes built-in optional support for [akitaonrails/ai-memory](https://github.com/akitaonrails/ai-memory) (cross-agent long-term wiki memory and handoffs — **not required**):

- When `ai-memory` is installed, **Settings → Default Agent** enables a **Long-Term Memory (`ai-memory`)** toggle and the **New Agent** menu shows a per-launch **`Mem: ON / OFF`** pill that wraps launches with `ai-memory run <agent>`.
- Use `jh memory status` to inspect installation/service status, or `jh memory <subcommand...>` (e.g. `jh memory resume`) directly from any terminal.
- If `ai-memory` is not installed, the extra menu pill stays hidden and everything works normally without it (see [aimemory.sh/install](https://aimemory.sh/install/) to install it using your preferred method).

## OpenCode Support

OpenCode (v2) is a first-class harness, detected like every other agent (real binary on a mise-free `PATH`, never a bare shim):

- **`jh harness … --harness opencode`**: model listing (`opencode models`, cached), conversations (`opencode session list/export/delete` plus local title/pin/archive/tag annotations), MCP servers parsed from global/project `opencode.json(c)` (`mcp.servers.*` and legacy `mcp.*`), skill/rule discovery (`.opencode/skills`, `AGENTS.md`), and normalized policy get/set for the default model.
- **Launch/resume**: interactive panes use `opencode [-s <session>] [-p "<initial prompt>"]` — the v2 TUI rejects a top-level `-m/--model` (that flag only exists on `opencode run`), and a positional argument is a directory, never a prompt. Headless routines and AI Commit use `opencode run [-m provider/model] "<prompt>"`.

The same `jh harness` layer also ships full adapters for **Claude Code** (settings/permissions, `~/.claude.json` MCP, `~/.claude/projects` transcripts) and **Codex** (`config.toml` model/approval/sandbox/MCP, `models_cache.json`, rollout sessions), plus detection/launch stubs for **Pi**, **Cursor Agent**, **Kimi Code** and **Qwen Code**. Nothing extra is installed — uninstalled harnesses are simply never listed.

## Omarchy Theme Sync

JamesHerdr includes native Omarchy theme synchronization **without external plugins**:

- **23 native Omarchy themes** are bundled in `themes/` (including a customized `kanagawa.json`).
- **Any custom Omarchy v4+ / Aether theme** containing a `colors.toml` (e.g., in `~/.config/omarchy/themes/<name>/colors.toml`) is generated on the fly directly into `~/.config/herdr-app/themes/<name>.json` with the same `chrome = background` and `canvas = dark_background` styling — without modifying the repository.
- **Startup sync**: `james-tabs` checks the active Omarchy theme when Herdr starts and applies it automatically.

### Enabling live theme switching

On compatible Omarchy systems (with `~/.config/omarchy/hooks/theme-set.d`):

- **Via UI**: Open **JamesHerdr Settings → Omarchy Theme** and click **Install Hook**.
- **Via CLI**:

```bash
mkdir -p ~/.config/omarchy/hooks/theme-set.d
ln -sfn ~/.config/herdr-app/scripts/omarchy-theme-sync.sh ~/.config/omarchy/hooks/theme-set.d/herdr-theme-sync
```

> **Note:** Legacy third-party Omarchy themes without a `colors.toml` file (e.g., older themes that only ship `alacritty.toml` or `kitty.conf`) are not auto-generated.

## Reference

- [munza/herdr-mods](https://github.com/munza/herdr-mods) — **Estro** layout, upstream base for `better-sidebar`, `better-files`, `better-alerts`, `better-icons`, and inspiration from `better-changes`, `branch-pr`, and `branch-issue`.
- [quaresc/cockpit](https://github.com/quaresc/cockpit) — Cockpit dock architecture, settings modal pattern, and UI ideas.
- [xvvhang/omarchy-herdr-theme-sync](https://github.com/xvvhang/omarchy-herdr-theme-sync) — Omarchy theme sync behavior.
- [akitaonrails/ai-memory](https://github.com/akitaonrails/ai-memory) — Optional long-term memory & cross-agent handoff integration.
- [Heroicons](https://heroicons.com/) — UI icons.

## License

MIT — Copyright (c) 2026 Arthur Willers. See [LICENSE](LICENSE).
