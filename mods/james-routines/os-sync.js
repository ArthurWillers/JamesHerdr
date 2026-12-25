import { exec, shared, spaces } from "herdr";

const WEEKDAY_SYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export function shQuote(str) {
  return `'${String(str ?? "").replace(/'/g, `'\\''`)}'`;
}

export function safeRoutineId(id) {
  return String(id ?? "").replace(/[^a-zA-Z0-9_-]/g, "");
}

export function toCronExpr(r) {
  if (r.scheduleType === "cron") {
    return (r.cronExpr || "0 * * * *").trim();
  }
  if (r.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((r.dailyTime || "09:00").trim());
    const hh = m ? Math.min(23, Math.max(0, Number(m[1]))) : 9;
    const mm = m ? Math.min(59, Math.max(0, Number(m[2]))) : 0;
    const days =
      Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
        ? r.weekdays.join(",")
        : "*";
    return `${mm} ${hh} * * ${days}`;
  }
  const mins = Math.max(1, Number(r.intervalMinutes) || 30);
  if (mins < 60) return `*/${mins} * * * *`;
  if (mins === 60) return "0 * * * *";
  if (mins < 1440 && mins % 60 === 0) return `0 */${mins / 60} * * *`;
  return "0 0 * * *";
}

export function toSystemdCalendar(r) {
  if (r.scheduleType === "cron") {
    return "hourly";
  }
  if (r.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((r.dailyTime || "09:00").trim());
    const hh = String(m ? Math.min(23, Math.max(0, Number(m[1]))) : 9).padStart(2, "0");
    const mm = String(m ? Math.min(59, Math.max(0, Number(m[2]))) : 0).padStart(2, "0");
    const days =
      Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
        ? r.weekdays.map((d) => WEEKDAY_SYS[d]).filter(Boolean).join(",")
        : "";
    return days ? `${days} *-*-* ${hh}:${mm}:00` : `*-*-* ${hh}:${mm}:00`;
  }
  const mins = Math.max(1, Number(r.intervalMinutes) || 30);
  if (mins < 60) return `*:0/${mins}`;
  if (mins === 60) return "hourly";
  if (mins < 1440 && mins % 60 === 0) return `*-*-* 0/${mins / 60}:00:00`;
  return "daily";
}

export function resolveRoutineCwd(routine) {
  if (routine?.cwd) return routine.cwd;
  if (routine?.spaceId) {
    const sp = spaces().find((s) => s.id === routine.spaceId);
    if (sp?.folder) return sp.folder;
  }
  if (routine?.projectId) {
    const proj = (shared("james.projects.v2")?.projects ?? []).find((p) => p.id === routine.projectId);
    if (proj?.folders?.[0]?.path) return proj.folders[0].path;
  }
  return "";
}

export function buildOsCommand(routine) {
  if (routine.mode !== "agent") return routine.cmd;
  const def = shared("james.defaultAgent");
  const base =
    Array.isArray(routine.agentRun) && routine.agentRun.length > 0
      ? routine.agentRun
      : Array.isArray(def?.run) && def.run.length > 0
        ? def.run
        : null;
  if (!base || !base[0]) {
    throw new Error("No agent configured for this routine. Select an installed agent or configure a Default Agent.");
  }
  const bin = String(base[0]).split("/").pop();
  const model = (routine.agentModel || "").trim();
  const args = [
    "jh", "--agent", "harness", "launch-spec",
    "--harness", shQuote(bin),
    "--base-bin", shQuote(base[0]),
  ];
  if (model) args.push("--model", shQuote(model));
  args.push("--mode", "headless");
  for (const extra of base.slice(1)) {
    args.push("--flag", shQuote(extra));
  }
  if (routine.cmd) args.push("--prompt", shQuote(routine.cmd));
  args.push("--exec");
  return args.join(" ");
}

export async function syncOsRoutine(routine, removeOnly = false) {
  const sid = safeRoutineId(routine?.id);
  if (!sid) return { backend: null };
  const opts = routine.machine ? { on: routine.machine } : undefined;
  const cwd = resolveRoutineCwd(routine);

  const uninstallScript = `
set -e
UNIT="james-routine-${sid}"
if command -v crontab >/dev/null 2>&1; then
  (crontab -l 2>/dev/null | grep -v "# james-routine:${sid}$" || true) | crontab - 2>/dev/null || true
fi
if command -v systemctl >/dev/null 2>&1; then
  systemctl --user disable --now "\${UNIT}.timer" >/dev/null 2>&1 || true
  rm -f "$HOME/.config/systemd/user/\${UNIT}.service" "$HOME/.config/systemd/user/\${UNIT}.timer"
  systemctl --user daemon-reload >/dev/null 2>&1 || true
fi
rm -f "$HOME/.local/share/james-routines/${sid}.sh"
echo "REMOVED"
`;

  if (removeOnly || !routine.enabled || routine.engine !== "os") {
    await exec("sh", ["-c", uninstallScript], opts);
    return { backend: null };
  }

  const cronExpr = toCronExpr(routine);
  const calExpr = toSystemdCalendar(routine);
  const execLine = buildOsCommand(routine);
  const scriptBody = [
    "#!/usr/bin/env sh",
    'export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:/usr/local/bin:/usr/bin:/bin:$PATH"',
    'mkdir -p "$HOME/.local/share/james-routines"',
    `LOG="$HOME/.local/share/james-routines/${sid}.log"`,
    "{",
    '  echo "=== $(date -Iseconds) ==="',
    cwd ? `  cd ${shQuote(cwd)} || exit 1` : "",
    `  ${execLine}`,
    '  EC=$?',
    '  echo "EXIT:$EC"',
    '  exit $EC',
    '} > "$LOG" 2>&1',
  ]
    .filter(Boolean)
    .join("\n");

  const safeName = String(routine.name || "Routine").replace(/\n/g, " ");
  const installScript = `
set -e
UNIT="james-routine-${sid}"
mkdir -p "$HOME/.local/share/james-routines"
SCRIPT="$HOME/.local/share/james-routines/${sid}.sh"
cat <<'JAMES_EOF' > "$SCRIPT"
${scriptBody}
JAMES_EOF
chmod +x "$SCRIPT"

if command -v crontab >/dev/null 2>&1; then
  (crontab -l 2>/dev/null | grep -v "# james-routine:${sid}$" || true; echo "${cronExpr} $SCRIPT # james-routine:${sid}") | crontab -
  echo "BACKEND:cron"
elif command -v systemctl >/dev/null 2>&1; then
  mkdir -p "$HOME/.config/systemd/user"
  cat <<UNIT_EOF > "$HOME/.config/systemd/user/\${UNIT}.service"
[Unit]
Description=JamesHerdr Routine: ${safeName}

[Service]
Type=oneshot
ExecStart=$SCRIPT
UNIT_EOF
  cat <<TIMER_EOF > "$HOME/.config/systemd/user/\${UNIT}.timer"
[Unit]
Description=JamesHerdr Routine Timer: ${safeName}

[Timer]
OnCalendar=${calExpr}
Persistent=true

[Install]
WantedBy=timers.target
TIMER_EOF
  systemctl --user daemon-reload
  systemctl --user enable --now "\${UNIT}.timer"
  echo "BACKEND:systemd"
else
  echo "BACKEND:none"
  exit 1
fi
`;

  const res = await exec("sh", ["-c", installScript], opts);
  if (res.code !== 0) {
    throw new Error(res.stderr || res.stdout || "Failed to install OS schedule");
  }
  const m = /BACKEND:(cron|systemd)/.exec(res.stdout || "");
  return { backend: m ? m[1] : "os" };
}
