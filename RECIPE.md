# JamesHerdr

A personal, agent-agnostic [Herdr](https://herdr.dev) workspace layout with a Cockpit dock, collapsible multi-folder Projects, integrated Source Control, To-dos, Runbook, Routines, Notes, GitHub hub, smart notifications, Omarchy theme sync, and a native Go CLI (`james-herdr` / `jh`).

![JamesHerdr Preview](preview.png)

## What It Includes

- **Layout**: `layouts/JamesHerdr.json` (`toast: "james-toast"`).
- **Mods (`mods/`)**:
  - `better-sidebar` — Cockpit dock (`Dashboard`, `To-do`, `Runbook`, `Notes`, `Routines`, `GitHub`, **Central Agent**), collapsible Projects & Spaces (only active Project/Space expanded on startup), and live CLI bridge.
  - `better-files` — Project folder switcher, whole-file `Copy`, `Select` toggle, inline `Edit` / `Save` / `Revert`.
  - `better-alerts` & `james-toast` — Native OS notifications when outside Herdr, in-app toasts when inside Herdr, and 1-click **Copy error** on error alerts/toasts.
  - `source-control` — Multi-repo Source Control, parallel Go `git-scan`, AI Commit (with Ollama support), commit `Graph`, and centre diff tab.
  - `james-new-menu`, `james-tabs`, `james-pane`, `james-status`, `james-settings`, `james-chrome`, `activity-bar`.
  - `james-dashboard`, `james-todos`, `james-runbook`, `james-routines`, `james-notes`, `james-github`.
- **Native Go CLI (`cli/`)**: `jh` (`james-herdr`), with `--agent` compact JSON mode, `jh --agent context`, `jh todo`, and optional [ai-memory](https://aimemory.sh/install/) integration.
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
