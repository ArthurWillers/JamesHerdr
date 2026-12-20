# james-runbook

Runbook commands execute via `sh -lc` with the command passed as a positional argument (no `eval`, no interactive `-ic` shell startup).

## Limitation

Because commands run in a non-interactive login shell (`sh -lc`), aliases and functions defined only in interactive shell profiles (e.g., `~/.bashrc`, `~/.zshrc`, `config.fish`) are not loaded. After the command finishes, the pane drops into `${SHELL:-bash}`.
