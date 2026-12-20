# JamesHerdr

A personal, agent-agnostic [Herdr](https://herdr.dev) workspace layout with a Cockpit dock, collapsible multi-folder Projects, integrated Source Control, To-dos, Runbook, Routines, Notes, GitHub hub, smart notifications, Omarchy theme sync, and a native Go CLI (`james-herdr` / `jh`).

![JamesHerdr Preview](preview.png)

## What It Includes

- **Layout**: `layouts/JamesHerdr.json` (`toast: "james-toast"`).
- **Mods (`mods/`, 20 total)**:
  - `better-sidebar` — Cockpit dock (`Dashboard`, `To-do`, `Runbook`, `Notes`, `Routines`, `GitHub`, **Central Agent**), collapsible Projects & Spaces (collapsed state stored in `project-prefs.json`, not `projects.json`), inline reply on blocked agent badges, `F6`/MRU/reopen/5s undo shortcuts, and live CLI bridge.
  - `better-files` — Project folder switcher, whole-file `Copy`, `Select` toggle, inline `Edit` / `Save` / `Revert`, and `file:line` link handler.
  - `better-alerts` & `james-toast` — Native OS notifications outside Herdr, in-app toasts with **Copy error** and 5s undo inside Herdr.
  - `source-control` — Multi-repo Source Control, parallel Go `git-scan`, AI Commit (with Ollama support), commit `Graph`, and centre diff tab with review chips, checkpoint source picker, find, ignore whitespace, viewed tracking, and hunk staging.
  - `james-tasks` & `james-artifacts` — Lead/Workers cockpit (`Focus`, `Diff`, `Resume`, `Handoff`, `Merge` with checklist) and Artifacts viewer (including GitHub `Review Guide`).
  - `james-new-menu`, `james-tabs`, `james-pane`, `james-status` (snapshot coordinator, auto-checkpoint on turn end, remote polling), `james-settings`, `james-chrome`, `activity-bar`.
  - `james-dashboard`, `james-github` (both floating `1080×760` overlay windows), `james-todos`, `james-runbook`, `james-routines`, `james-notes`.
- **Native Go CLI (`cli/`, 32 `.go` files)**: `jh` (`james-herdr`), with `--agent` JSON mode, `context`/`snapshot`, `lead`, `reconcile`, `checkpoint`, `harness launch-spec`/`installed`, `routine migrate`, `mcp` (with permission ceiling), git hooks disabled by default on worker merges, read-only SSH `--on <machine>`, and optional [ai-memory](https://aimemory.sh/install/) integration.
- **Tests**: `cd cli && go test ./...` and `node --test tests/pure.test.mjs`.
- **Themes (`themes/`)**: 23 bundled Omarchy themes + live `colors.toml` sync.

## External Optional Mod

- `better-icons` from [munza/herdr-mods](https://github.com/munza/herdr-mods) (copied into `~/.config/herdr-app/mods/better-icons`).

## Install

```bash
git clone https://github.com/ArthurWillers/JamesHerdr.git ~/.config/james-herdr
mkdir -p ~/.config/herdr-app/{layouts,mods,themes,scripts}
ln -sfn ~/.config/james-herdr/layouts/JamesHerdr.json ~/.config/herdr-app/layouts/JamesHerdr.json
for mod in ~/.config/james-herdr/mods/*; do ln -sfn "$mod" ~/.config/herdr-app/mods/"$(basename "$mod")"; done
for theme in ~/.config/james-herdr/themes/*.json; do ln -sfn "$theme" ~/.config/herdr-app/themes/"$(basename "$theme")"; done
ln -sfn ~/.config/james-herdr/scripts/omarchy-theme-sync.sh ~/.config/herdr-app/scripts/omarchy-theme-sync.sh
~/.config/james-herdr/cli/install.sh
~/.config/james-herdr/mods/james-todos/setup.sh
herdr-app do layout.switch '{"name":"JamesHerdr"}'
```

## Update

```bash
~/.config/james-herdr/scripts/update.sh
```
