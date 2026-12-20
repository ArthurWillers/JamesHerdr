# JamesHerdr

Personal [Herdr](https://herdr.dev) workspace layout, mods, and [Omarchy](https://omarchy.org) theme integration.

![JamesHerdr Preview](preview.png)

## Features

- **`better-sidebar` (customized)**: Based on `munza/herdr-mods/better-sidebar`, extended with the JamesHerdr Cockpit dock (`Dashboard`, `To-do`, `Runbook`, `Notes`, `Routines`, `GitHub`, and **Central Agent**), native Herdr command palette entries (`Ctrl+Shift+P`) for JamesHerdr pages, right-panel views, settings, work focus, and Central Agent launch, per-machine collapsible **Projects** (grouping linked folders & Spaces with shared instructions) above standalone Spaces, startup auto-collapse (only the active Project and Space start expanded), `+` launch menus on every Project and Space, background routines ticker, `~/` home space creation, and live bidirectional CLI bridge syncing (`state.json` with spaces & running agents, `projects.json`, `notes.json`, `routines.json`, `config.json`, and `cmd-queue.jsonl`).
- **`better-files` (customized)**: Based on `munza/herdr-mods/better-files`, adding a multi-folder Project switcher bar, a one-click whole-file `Copy` button, automatic native text selection on clean files, a `Select` toggle for modified files with git gutter marks, and an inline `Edit` / `Save` (`Ctrl+S`) / `Revert` mode for local and remote files.
- **`james-dashboard`**: Cockpit-style agent-agnostic General Overview with live agent status counters, `Needs You` spotlight, `Apps` quick-launcher, General to-dos with priority picker, Global runbook shortcuts, and live General notes.
- **`james-todos`**: Minimal agentic To-do list (`Space`, `General`, `All` tabs) with inline `@due` & `!high`/`!low` parsing, expandable task notes, double-click inline editing, collapsible `Done` section, `Send to agent` card (`Current conversation`, `Start a new one`, `Copy prompt with instructions`), and live disk sync with `~/.local/share/james-herdr/todos.json` + `jh todo`.
- **`james-runbook`**: Project-aware and General command runbook with multi-folder script detection (`package.json`, `composer.json`, `Makefile`, `Cargo.toml`) across all folders in a Project, ignore/restore controls for detected scripts, per-folder `cwd` execution, Shell / Agent / Split (multi-terminal in one tab) commands, and inline editing.
- **`james-routines`**: Scheduled commands and agent prompts supporting 24/7 OS-level execution (`crontab` / `systemd --user` on local or remote machines) or in-app Herdr timers, with remote log viewer and CLI control (`jh routine`).
- **`james-github`**: Zero-config GitHub hub (`gh api graphql`) for Pull Requests, Issues, and CI & GitHub Pages failures across all accessible repos/orgs, with filters, alert muting, `Copy` prompt buttons, and 1-click Default Agent launch.
- **`james-notes`**: Persistent Markdown scratchpad with per-Space and General scopes, auto-save, and live CLI sync (`jh note`). Each scope holds one or more titled pages (page list on the left; create/rename/delete from the title bar), with legacy single-note data migrated to a "Main" page.
- **`source-control`**: VS Code-inspired multi-repository Source Control panel with a Project repo switcher bar (powered by parallel Go `git-scan`), header Pull/Push sync counters, AI commit message generation (Global + per-Space prompt & diff ignore patterns, including Ollama support, background generation & per-repo drafts), Commit/Push/Amend actions (`Ctrl+Enter` + 72-char counter), `Merge Conflicts` & `Stashes` sections, flat/tree file views with Material icons (`better-icons`) opening in `better-files`, a multi-lane interactive commit `Graph` (All/Branch toggle + commit actions), and a dedicated centre diff tab (inline & side-by-side, `Full file`, Stage/Unstage, prev/next file nav, and syntax highlighting).
- **`better-alerts` (customized) & `james-toast`**: `better-alerts` dispatches native OS notifications (with Hyprland window focus on click, or 1-click **Copy error** on error alerts) when you are outside Herdr, while `james-toast` handles in-app toasts without duplicating agent-finished alerts and adds a **Copy** button on error toasts.
- **`james-settings`**: Unified settings dialog for **Default Agent** (including **Auto-Prompt** toggle for `HERDR_AGENT.md` and optional **Long-Term Memory (`ai-memory`)** toggle), **Projects** (multi-folder groups, per-machine projects, attached spaces, shared instructions, `Copy Initial Prompt`), **AI Commit**, **Sidebar** (`better-sidebar`), **Files** (`better-files`), **Alerts** (`better-alerts`), and **Omarchy**.
- **`james-tabs`, `james-pane` & `james-new-menu`**: Custom tab bar with smart auto-titling and `copy_prompt` shortcut, split-pane **Detach to own tab** button, startup Omarchy theme sync, and a `+` menu showing only genuinely installed CLIs with per-agent **Model picker** (`--model` / `-m`), `Prompt: ON/OFF` toggle (including custom Project instructions), `Copy` initial prompt button, optional `Mem: ON/OFF` toggle (`ai-memory run`), Project folder picker, and **Central Agent** launch.
- **`cli/` (`jh` / `james-herdr`)**: Single native Go binary (`cli/main.go`) installed into `~/.local/bin/` via `./cli/install.sh` (zero Python dependencies), with global **`--agent`** compact JSON mode (`{"ok":true,"data":...}`), 1-call `context` snapshot, parallel Git scanning (`project status` / `git-scan`), and full control over Projects, Spaces, Agents (`list`/`launch`/`send`/`focus`), Notes, Routines, To-dos (`jh todo`), Config, and optional `ai-memory` (`jh memory`), documented in `~/.local/share/james-herdr/HERDR_AGENT.md`.
- **`james-chrome`, `james-status`, `activity-bar`**: Top sidebar brand/chrome, shared icons & English UI dictionary, status bar (with one-click `copy prompt`), and right activity rail.
- **`themes/`**: Bundled native Omarchy themes styled with unified sidebar/topbar chrome (`colors.chrome = background`) and darker panel contrast (`colors.canvas = dark_background`).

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

`jh` (symlink to `james-herdr`) is a single native Go binary built via `./cli/install.sh`.

- **Agent Mode (`--agent` or `JAMES_AGENT=1`)**: pass `--agent` to any command for compact, machine-readable JSON output (`{"ok":true,"data":...}` / `{"ok":false,"error":{"code":...,"message":...}}`) with zero interactive prompts or ANSI formatting.
- **1-call workspace snapshot**: `jh --agent context` returns the active space, current project (folders & instructions), parallel git status, pending to-dos, notes, running agents, and `ai-memory` status in a single call.
- **Full workspace control**:
  - `jh project <list|status|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context>`
  - `jh space <list|current|new|select>`
  - `jh agent <list|launch|send|focus>` (`launch` supports `--space`, `--cli`, `--model`, `--prompt`, `--memory`, `--central`)
  - `jh note <list|get|set|append>`
  - `jh routine <list|run|toggle>`
  - `jh todo <list|add|done|reopen|note|rm>`
  - `jh config <get|set>` (`autoPrompt`, `useAiMemory`)
  - `jh memory <status|...>`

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
