// Cockpit-inspired Agent-Agnostic Routines (Scheduled Commands & Agent Prompts).
// Supports:
// - OS Scheduler (24/7): installs directly on local or remote server (e.g. avw-server-vpn)
//   via crontab or systemd --user timers so routines run even when your PC is turned off!
// - Herdr App timer: runs in-app via projects-sidebar (for interactive Terminal / Agent tabs).
// - Choose any installed agent on the target machine (100% agent-agnostic).
import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
import {
  spaces,
  panes,
  machines,
  knownAgents,
  run,
  exec,
  notify as appNotify,
  openOverlay,
  theme,
  shared,
  setShared,
  home,
  checking,
} from "herdr";
import { tr } from "./i18n.js";
import { fetchLaunchSpec } from "./launch-spec.js";

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

const ICON = {
  clock: "mods/activity-bar/icons/routines.svg",
  play: "mods/activity-bar/icons/runbook.svg",
  plus: "mods/james-chrome/plus.svg",
  close: "mods/james-chrome/x.svg",
  server: "mods/james-chrome/server.svg",
  monitor: "mods/james-chrome/monitor.svg",
};

const STORE_KEY = "james-routines.data";

const PRESETS = [
  { id: "5m", type: "interval", minutes: 5, label: "5m" },
  { id: "15m", type: "interval", minutes: 15, label: "15m" },
  { id: "30m", type: "interval", minutes: 30, label: "30m" },
  { id: "1h", type: "interval", minutes: 60, label: "1h" },
  { id: "6h", type: "interval", minutes: 360, label: "6h" },
  { id: "12h", type: "interval", minutes: 720, label: "12h" },
  { id: "24h", type: "interval", minutes: 1440, label: "24h" },
  { id: "daily", type: "daily", minutes: 0, label: "Daily" },
  { id: "cron", type: "cron", minutes: 0, label: "Cron" },
];

const WEEKDAYS = [
  { d: 1, label: "Mon", sys: "Mon" },
  { d: 2, label: "Tue", sys: "Tue" },
  { d: 3, label: "Wed", sys: "Wed" },
  { d: 4, label: "Thu", sys: "Thu" },
  { d: 5, label: "Fri", sys: "Fri" },
  { d: 6, label: "Sat", sys: "Sat" },
  { d: 0, label: "Sun", sys: "Sun" },
];

function shQuote(str) {
  return `'${String(str ?? "").replace(/'/g, `'\\''`)}'`;
}

function toCronExpr(r) {
  if (r.scheduleType === "cron") {
    return (r.cronExpr || "0 * * * *").trim();
  }
  if (r.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((r.dailyTime || "09:00").trim());
    const hh = m ? Math.min(23, Math.max(0, Number(m[1]))) : 9;
    const mm = m ? Math.min(59, Math.max(0, Number(m[2]))) : 0;
    const days = Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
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

function toSystemdCalendar(r) {
  if (r.scheduleType === "cron") {
    return "hourly";
  }
  if (r.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((r.dailyTime || "09:00").trim());
    const hh = String(m ? Math.min(23, Math.max(0, Number(m[1]))) : 9).padStart(2, "0");
    const mm = String(m ? Math.min(59, Math.max(0, Number(m[2]))) : 0).padStart(2, "0");
    const days = Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
      ? r.weekdays.map((d) => WEEKDAYS.find((w) => w.d === d)?.sys).filter(Boolean).join(",")
      : "";
    return days ? `${days} *-*-* ${hh}:${mm}:00` : `*-*-* ${hh}:${mm}:00`;
  }
  const mins = Math.max(1, Number(r.intervalMinutes) || 30);
  if (mins < 60) return `*:0/${mins}`;
  if (mins === 60) return "hourly";
  if (mins < 1440 && mins % 60 === 0) return `*-*-* 0/${mins / 60}:00:00`;
  return "daily";
}

function computeNextRun(routine, fromMs = Date.now()) {
  if (!routine.enabled) return null;
  if (routine.scheduleType === "cron") return null;
  if (routine.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((routine.dailyTime || "09:00").trim());
    const hh = m ? Math.min(23, Math.max(0, Number(m[1]))) : 9;
    const mm = m ? Math.min(59, Math.max(0, Number(m[2]))) : 0;
    const allowed = Array.isArray(routine.weekdays) && routine.weekdays.length > 0
      ? new Set(routine.weekdays)
      : null;
    const d = new Date(fromMs);
    d.setHours(hh, mm, 0, 0);
    if (d.getTime() <= fromMs + 1000) d.setDate(d.getDate() + 1);
    if (allowed) {
      for (let i = 0; i < 7 && !allowed.has(d.getDay()); i++) {
        d.setDate(d.getDate() + 1);
      }
    }
    return d.getTime();
  }
  const mins = Math.max(1, Number(routine.intervalMinutes) || 30);
  return fromMs + mins * 60 * 1000;
}

function formatSchedule(r) {
  if (r.scheduleType === "cron") {
    return `Cron: ${r.cronExpr || "0 * * * *"}`;
  }
  if (r.scheduleType === "daily") {
    const days = Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
      ? r.weekdays.map((d) => WEEKDAYS.find((w) => w.d === d)?.label).filter(Boolean).join(",") + " "
      : `${tr("routines.daily")} `;
    return `${days}${r.dailyTime || "09:00"}`;
  }
  const m = Number(r.intervalMinutes) || 30;
  if (m >= 60 && m % 60 === 0) return tr("routines.every_h", { n: m / 60 });
  return tr("routines.every_m", { n: m });
}

function formatRelative(ts) {
  if (!ts) return "—";
  const diff = ts - Date.now();
  const abs = Math.abs(diff);
  const mins = Math.round(abs / 60000);
  if (abs < 60000) return diff >= 0 ? "< 1m" : tr("routines.just_now");
  const str =
    mins < 60
      ? `${mins}m`
      : mins < 1440
        ? `${Math.floor(mins / 60)}h ${mins % 60 > 0 ? `${mins % 60}m` : ""}`.trim()
        : `${Math.floor(mins / 1440)}d`;
  return diff >= 0 ? tr("routines.in_time", { time: str }) : tr("routines.ago_time", { time: str });
}

function safeId(id) {
  return String(id).replace(/[^a-zA-Z0-9_-]/g, "");
}

function resolveRoutineCwd(routine) {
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

function withModelArgv(argv, model) {
  const m = (model || "").trim();
  if (!m) return argv;
  const bin = (argv[0] ?? "").split("/").pop();
  // OpenCode v2 TUI rejects -m at the top level; its model is passed after
  // `run` in headless commands (see buildOsCommand), never interactively.
  if (bin === "opencode") return argv;
  const flag = bin === "codex" ? "-m" : "--model";
  return [...argv, flag, m];
}

function buildOsCommand(routine) {
  if (routine.mode !== "agent") return routine.cmd;
  const def = shared("james.defaultAgent");
  const base = routine.agentRun ?? def?.run ?? ["claude"];
  const bin = (base[0] || "claude").split("/").pop();
  const model = (routine.agentModel || "").trim();
  const args = [
    "jh", "--agent", "harness", "launch-spec",
    "--harness", shQuote(bin),
    "--base-bin", shQuote(base[0] || bin),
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

async function syncOsRoutine(routine, removeOnly = false) {
  const sid = safeId(routine.id);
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
    '{',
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
Description=JamesHerdr Routine: ${routine.name.replace(/\n/g, " ")}

[Service]
Type=oneshot
ExecStart=$SCRIPT
UNIT_EOF
  cat <<TIMER_EOF > "$HOME/.config/systemd/user/\${UNIT}.timer"
[Unit]
Description=JamesHerdr Routine Timer: ${routine.name.replace(/\n/g, " ")}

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

// tab.new can lose the focus race from a panel click; re-select the new tab and focus its pane.
function focusNewTabAfterLaunch(cx, spaceId, beforeTabIds, name) {
  if (!cx?.timer?.after || !spaceId) return;
  const attempt = (timerCx, triesLeft) => {
    const sp = spaces().find((s) => s.id === spaceId);
    const fresh = (sp?.tabs ?? []).filter((t) => !beforeTabIds.has(t.id));
    const tab = fresh.filter((t) => !name || t.name === name).pop() ?? fresh.pop();
    if (!tab) {
      if (triesLeft > 0) timerCx.timer.after(120, (tCx) => attempt(tCx, triesLeft - 1));
      return;
    }
    run("layout.select", { stack: "center-stage", child: "work" });
    run("space.select", { id: spaceId });
    run("tab.select", { id: tab.id });
    const pane = panes().find((p) => p.tab === tab.id && p.terminal);
    if (pane) run("pane.focus", { pane: pane.pane });
  };
  cx.timer.after(150, (timerCx) => attempt(timerCx, 10));
}

export default class JamesRoutines extends View {
  init(_props, cx) {
    this.adding = false;
    this.editingId = null;
    this.expandedLogId = null;
    this.runningIds = new Set();
    this.syncError = "";

    this.engine = "os"; // "os" (24/7 cron/systemd) | "app" (Herdr timer)
    this.mode = "background"; // "background" | "terminal" | "agent"
    this.presetId = "30m";
    this.weekdays = []; // [] = every day, or [1,2,3,4,5]
    this.targetMachine = null; // null = This computer, or remote machine name
    this.targetProjectId = ""; // "" = Global
    this.targetSpaceId = ""; // "" = Global
    this.targetCwd = "";
    this.agentKey = "__default__";
    this.installedAgents = [];
    this.agentsMachine = undefined;
    this.harnessSchedules = [];
    this.harnessSchedulesLoading = false;
    this.harnessSchedulesMeta = null;

    this.nameInput = InputState.new({ placeholder: tr("routines.name_placeholder") });
    this.cmdInput = InputState.new({ placeholder: tr("routines.cmd_placeholder") });
    this.timeInput = InputState.new({ placeholder: "09:00", value: "09:00" });
    this.cronInput = InputState.new({ placeholder: "0 9 * * 1-5", value: "0 9 * * 1-5" });
    this.modelInput = InputState.new({ placeholder: "Model (optional)" });
    this.cwdInput = InputState.new({ placeholder: "Working directory (optional)" });
    this.cmdInput.on("submit", (_ev, cx) => this.saveForm(cx));
    this.searchQuery = "";
    this.searchInput = InputState.new({ placeholder: "Filter routines… (/)" });
    this.searchInput.on("change", (_ev, cx) => {
      this.searchQuery = this.searchInput.value() ?? "";
      cx.notify();
    });

    if (!checking()) {
      this.loadAgents(null, cx);
      this.loadHarnessSchedules(cx);
      cx.timer.every(15000, (timerCx) => {
        this.loadHarnessSchedules(timerCx);
        timerCx.notify();
      });
    }
  }

  loadHarnessSchedules(cx) {
    if (checking() || this.harnessSchedulesLoading) return;
    const activeSpace = spaces().find((s) => s.active);
    if (activeSpace?.machine) {
      this.harnessSchedules = [];
      this.harnessSchedulesMeta = null;
      return;
    }
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = activeSpace?.id
      ? projects.find((p) => (p.spaceIds ?? []).includes(activeSpace.id))
      : null;
    const args = ["--agent", "harness", "subagents"];
    if (proj?.id) args.push("--project", proj.id);
    else if (activeSpace?.folder) args.push("--folder", activeSpace.folder);
    this.harnessSchedulesLoading = true;
    const jhBin = `${home()}/.local/bin/james-herdr`;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(jhBin, args).catch(() => null);
        if (res?.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          if (parsed?.ok && parsed.data) {
            const all = Array.isArray(parsed.data.items) ? parsed.data.items : [];
            this.harnessSchedules = all.filter((it) => it.kind === "schedule");
            this.harnessSchedulesMeta = {
              harness: parsed.data.harness || "",
              conversationId: parsed.data.conversationId || "",
              title: parsed.data.title || "",
            };
          }
        }
      } catch {
        // ignore transient CLI errors
      } finally {
        this.harnessSchedulesLoading = false;
        spawnCx.notify();
      }
    });
  }

  promoteScheduleToRoutine(item, cx) {
    this.adding = true;
    this.editingId = null;
    this.engine = "os";
    this.mode = "agent";
    this.presetId = item.cronExpression ? "cron" : "1h";
    this.nameInput.set_value(item.title || "Agent schedule");
    this.cmdInput.set_value(item.summary || item.title || "");
    if (item.cronExpression) {
      this.cronInput.set_value(item.cronExpression);
    }
    cx.notify();
  }

  runScheduleNow(item) {
    const prompt = item.summary || item.title;
    if (!prompt) return;
    const activeSpace = spaces().find((s) => s.active);
    const defKey = shared("james.defaultAgent");
    const ag = this.installedAgents.find((a) => a.key === defKey) || this.installedAgents[0];
    if (!ag?.run?.length) {
      notify({ title: "No installed agent", body: "Configure a Default Agent in Settings.", level: "warning" });
      return;
    }
    const bin = (ag.run[0] ?? "").split("/").pop();
    cx.spawn(async (spawnCx) => {
      const spec = await fetchLaunchSpec({
        harness: bin,
        baseBin: ag.run[0],
        prompt,
        extraArgs: ag.run.slice(1),
      });
      const argv = spec?.argv ?? ag.run;
      const task = spec ? spec.promptArg : prompt;
      if (activeSpace?.id) {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: activeSpace.id });
      }
      run("tab.new", {
        name: item.title ? `Schedule: ${item.title.slice(0, 22)}` : "Agent Schedule",
        space: activeSpace?.id,
        argv,
        ...(task ? { task } : {}),
      });
      spawnCx.notify();
    });
    notify({ title: "Schedule triggered", body: item.title || prompt.slice(0, 60), level: "info" });
  }

  loadAgents(machine, cx) {
    if (checking()) return;
    const mKey = machine ?? null;
    if (this.agentsMachine === mKey && this.installedAgents.length > 0) return;
    this.agentsMachine = mKey;
    this.installedAgents = [];
    cx.spawn(async (spawnCx) => {
      try {
        const opts = mKey ? { on: mKey } : undefined;
        const [list, realRes] = await Promise.all([
          knownAgents(opts),
          exec("jh", ["--agent", "harness", "installed"], opts).catch(() => ({ code: 1, stdout: "" })),
        ]);
        let realBins = null;
        if (realRes.code === 0 && realRes.stdout) {
          try {
            const parsed = JSON.parse(realRes.stdout);
            if (parsed?.ok && Array.isArray(parsed.data?.bins)) {
              realBins = new Set(parsed.data.bins);
            }
          } catch {
            // ignore
          }
        }
        if (this.agentsMachine === mKey) {
          this.installedAgents = (list ?? []).filter((a) => {
            if (!a.installed) return false;
            if (realBins) {
              const bin = a.run?.[0] ?? "";
              return realBins.has(bin) || realBins.has(a.key);
            }
            return true;
          });
          spawnCx.notify();
        }
      } catch {
        // ignore
      }
    });
  }

  getList() {
    const raw = shared(STORE_KEY);
    return Array.isArray(raw) ? raw : [];
  }

  saveList(list) {
    setShared(STORE_KEY, list);
  }

  patchRoutine(id, patch) {
    const next = this.getList().map((x) => (x.id === id ? { ...x, ...patch } : x));
    this.saveList(next);
  }

  openNewForm(cx) {
    this.editingId = null;
    this.adding = true;
    this.syncError = "";
    this.engine = "os";
    this.mode = "background";
    this.presetId = "30m";
    this.weekdays = [];
    this.targetMachine = null;
    this.targetProjectId = "";
    this.targetSpaceId = "";
    this.targetCwd = "";
    this.agentKey = "__default__";
    this.nameInput.set_value("");
    this.cmdInput.set_value("");
    this.timeInput.set_value("09:00");
    this.cronInput.set_value("0 9 * * 1-5");
    this.modelInput.set_value("");
    this.cwdInput.set_value("");
    this.loadAgents(null, cx);
    cx.timer.after(20, () => this.nameInput.focus());
    cx.notify();
  }

  openEditForm(r, cx) {
    this.editingId = r.id;
    this.adding = true;
    this.syncError = "";
    this.engine = r.engine || "app";
    this.mode = r.mode || "background";
    this.targetMachine = r.machine ?? null;
    this.targetProjectId = r.projectId || "";
    this.targetSpaceId = r.spaceId || "";
    this.targetCwd = r.cwd || "";
    this.agentKey = r.agentKey || "__default__";
    this.weekdays = Array.isArray(r.weekdays) ? [...r.weekdays] : [];
    if (r.scheduleType === "cron") {
      this.presetId = "cron";
      this.cronInput.set_value(r.cronExpr || "0 9 * * 1-5");
    } else if (r.scheduleType === "daily") {
      this.presetId = "daily";
      this.timeInput.set_value(r.dailyTime || "09:00");
    } else {
      const match = PRESETS.find((p) => p.type === "interval" && p.minutes === r.intervalMinutes);
      this.presetId = match ? match.id : "30m";
    }
    this.nameInput.set_value(r.name || "");
    this.cmdInput.set_value(r.cmd || "");
    this.modelInput.set_value(r.agentModel || "");
    this.cwdInput.set_value(r.cwd || "");
    this.loadAgents(this.targetMachine, cx);
    cx.timer.after(20, () => this.nameInput.focus());
    cx.notify();
  }

  saveForm(cx) {
    const cmd = (this.cmdInput.value() ?? "").trim();
    if (!cmd) return;
    const name = (this.nameInput.value() ?? "").trim() || cmd.split(/\s+/)[0];
    const preset = PRESETS.find((p) => p.id === this.presetId) ?? PRESETS[2];
    const scheduleType = preset.type;
    const intervalMinutes = preset.minutes || 30;
    const dailyTime = (this.timeInput.value() ?? "09:00").trim() || "09:00";
    const cronExpr = (this.cronInput.value() ?? "0 9 * * 1-5").trim() || "0 9 * * 1-5";
    const weekdays = scheduleType === "daily" ? [...this.weekdays].sort((a, b) => a - b) : [];
    const cwd = (this.cwdInput.value() ?? this.targetCwd ?? "").trim();
    const agentModel = (this.modelInput.value() ?? "").trim();

    const pickedAgent =
      this.mode === "agent" && this.agentKey !== "__default__"
        ? this.installedAgents.find((a) => a.key === this.agentKey)
        : null;

    // OS Scheduler supports headless Shell (background) or headless Agent
    const finalMode = this.engine === "os" && this.mode === "terminal" ? "background" : this.mode;

    const list = [...this.getList()];
    let savedItem;
    if (this.editingId) {
      const idx = list.findIndex((x) => x.id === this.editingId);
      if (idx >= 0) {
        savedItem = {
          ...list[idx],
          name,
          cmd,
          engine: this.engine,
          mode: finalMode,
          machine: this.targetMachine,
          scheduleType,
          intervalMinutes,
          dailyTime,
          weekdays,
          cronExpr,
          projectId: this.targetProjectId,
          spaceId: this.targetSpaceId,
          cwd,
          agentKey: finalMode === "agent" ? this.agentKey : null,
          agentName: pickedAgent?.name ?? null,
          agentRun: pickedAgent?.run ?? null,
          agentModel: finalMode === "agent" ? agentModel : "",
        };
        savedItem.nextRunAt = computeNextRun(savedItem, Date.now());
        list[idx] = savedItem;
      }
    } else {
      savedItem = {
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        name,
        cmd,
        engine: this.engine,
        mode: finalMode,
        machine: this.targetMachine,
        scheduleType,
        intervalMinutes,
        dailyTime,
        weekdays,
        cronExpr,
        projectId: this.targetProjectId,
        spaceId: this.targetSpaceId,
        cwd,
        agentKey: finalMode === "agent" ? this.agentKey : null,
        agentName: pickedAgent?.name ?? null,
        agentRun: pickedAgent?.run ?? null,
        agentModel: finalMode === "agent" ? agentModel : "",
        enabled: true,
        osBackend: null,
        lastRunAt: null,
        lastStatus: null,
        lastOutput: "",
        runCount: 0,
      };
      savedItem.nextRunAt = computeNextRun(savedItem, Date.now());
      list.unshift(savedItem);
    }

    this.saveList(list);
    this.adding = false;
    this.editingId = null;
    this.syncError = "";
    cx.notify();

    if (savedItem) {
      cx.spawn(async (spawnCx) => {
        try {
          const { backend } = await syncOsRoutine(savedItem, savedItem.engine !== "os");
          this.patchRoutine(savedItem.id, { osBackend: backend, osSyncError: "" });
        } catch (err) {
          this.patchRoutine(savedItem.id, {
            osSyncError: String(err?.message || err || "OS sync failed").slice(0, 140),
          });
        }
        spawnCx.notify();
      });
    }
  }

  toggleEnabled(id, cx) {
    let target = null;
    const list = this.getList().map((r) => {
      if (r.id !== id) return r;
      const enabled = !r.enabled;
      target = {
        ...r,
        enabled,
        nextRunAt: enabled ? computeNextRun({ ...r, enabled: true }, Date.now()) : null,
      };
      return target;
    });
    this.saveList(list);
    cx.notify();

    if (target && target.engine === "os") {
      cx.spawn(async (spawnCx) => {
        try {
          const { backend } = await syncOsRoutine(target, !target.enabled);
          this.patchRoutine(target.id, { osBackend: backend, osSyncError: "" });
        } catch (err) {
          this.patchRoutine(target.id, {
            osSyncError: String(err?.message || err || "OS sync failed").slice(0, 140),
          });
        }
        spawnCx.notify();
      });
    }
  }

  deleteRoutine(id, cx) {
    const target = this.getList().find((r) => r.id === id);
    const list = this.getList().filter((r) => r.id !== id);
    if (this.expandedLogId === id) this.expandedLogId = null;
    this.saveList(list);
    cx.notify();

    if (target && target.engine === "os") {
      cx.spawn(async () => {
        try {
          await syncOsRoutine(target, true);
        } catch {
          // ignore
        }
      });
    }
  }

  refreshLog(r, cx) {
    if (r.engine !== "os") return;
    const sid = safeId(r.id);
    const opts = r.machine ? { on: r.machine } : undefined;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(
          "sh",
          ["-c", `tail -n 120 "$HOME/.local/share/james-routines/${sid}.log" 2>/dev/null || echo "(No log output yet)"`],
          opts
        );
        if (res.stdout) {
          this.patchRoutine(r.id, { lastOutput: res.stdout.trim().slice(-3000) });
          spawnCx.notify();
        }
      } catch {
        // ignore
      }
    });
  }

  toggleLog(r, cx) {
    if (this.expandedLogId === r.id) {
      this.expandedLogId = null;
      cx.notify();
      return;
    }
    this.expandedLogId = r.id;
    cx.notify();
    this.refreshLog(r, cx);
  }

  runNow(r, cx) {
    if (this.runningIds.has(r.id)) return;
    const allSpaces = spaces();
    const sp = r.spaceId ? allSpaces.find((s) => s.id === r.spaceId) : null;
    const folder = resolveRoutineCwd(r) || undefined;
    const now = Date.now();

    if (r.mode === "terminal") {
      run("layout.select", { stack: "center-stage", child: "work" });
      const sid = sp?.id || spaces().find((s) => s.active)?.id;
      const beforeTabs = new Set((spaces().find((s) => s.id === sid)?.tabs ?? []).map((t) => t.id));
      run("tab.new", {
        name: r.name,
        space: sp?.id,
        focus: true,
        folder,
        argv: [
          "sh",
          "-c",
          'S="${SHELL:-bash}"; exec "$S" -ic \'eval "$1"; echo ""; exec "${SHELL:-bash}"\' _ "$1"',
          "_",
          r.cmd,
        ],
      });
      if (sid) focusNewTabAfterLaunch(cx, sid, beforeTabs, r.name);
      this.patchRoutine(r.id, {
        lastRunAt: now,
        lastStatus: "ok",
        runCount: (r.runCount || 0) + 1,
        nextRunAt: r.enabled ? computeNextRun(r, now) : null,
      });
      cx.notify();
      return;
    }

    if (r.mode === "agent" && r.engine !== "os") {
      const def = shared("james.defaultAgent");
      const baseArgv = r.agentRun ?? def?.run;
      if (baseArgv) {
        const bin0 = (baseArgv[0] ?? "").split("/").pop();
        cx.spawn(async (spawnCx) => {
          const spec = await fetchLaunchSpec({
            harness: bin0,
            baseBin: baseArgv[0],
            model: r.agentModel || undefined,
            prompt: r.cmd || undefined,
            extraArgs: baseArgv.slice(1),
          });
          const finalArgv = spec?.argv ?? baseArgv;
          const finalTask = spec ? spec.promptArg : r.cmd;
          run("layout.select", { stack: "center-stage", child: "work" });
          const sid = sp?.id || spaces().find((s) => s.active)?.id;
          const beforeTabs = new Set((spaces().find((s) => s.id === sid)?.tabs ?? []).map((t) => t.id));
          run("tab.new", {
            name: r.name.slice(0, 28),
            space: sp?.id,
            focus: true,
            folder,
            argv: finalArgv,
            ...(finalTask ? { task: finalTask } : {}),
          });
          if (sid) focusNewTabAfterLaunch(spawnCx, sid, beforeTabs, r.name.slice(0, 28));
          spawnCx.notify();
        });
        this.patchRoutine(r.id, {
          lastRunAt: now,
          lastStatus: "ok",
          runCount: (r.runCount || 0) + 1,
          nextRunAt: r.enabled ? computeNextRun(r, now) : null,
        });
      } else {
        openOverlay({
          mod: "james-settings",
          kind: "dialog",
          width: 600,
          height: 500,
          props: { section: "default-agent" },
        });
      }
      cx.notify();
      return;
    }

    // Background shell execution (local or remote machine!)
    this.runningIds.add(r.id);
    cx.notify();
    cx.spawn(async (spawnCx) => {
      let status = "ok";
      let output = "";
      try {
        const opts = {};
        if (folder) opts.cwd = folder;
        if (r.machine) opts.on = r.machine;
        const cmdToRun = r.engine === "os" && r.mode === "agent" ? buildOsCommand(r) : r.cmd;
        const res = await exec("sh", ["-c", cmdToRun], Object.keys(opts).length ? opts : undefined);
        const combined = [res?.stdout, res?.stderr].filter(Boolean).join("\n").trim();
        output = combined.slice(-1500);
        if (res && typeof res.code === "number" && res.code !== 0) {
          status = "error";
        }
      } catch (err) {
        status = "error";
        output = String(err?.message || err || "Failed").slice(-1500);
      } finally {
        this.runningIds.delete(r.id);
        this.patchRoutine(r.id, {
          lastRunAt: Date.now(),
          lastStatus: status,
          lastOutput: output,
          runCount: (r.runCount || 0) + 1,
          nextRunAt: r.enabled ? computeNextRun(r, Date.now()) : null,
        });
        if (status === "error") {
          notify({
            title: `${tr("routines.title")}: ${r.name}`,
            body: output.split("\n")[0] || tr("routines.status_error"),
          });
        }
        spawnCx.notify();
      }
    });
  }

  render() {
    const t = theme();
    const list = this.getList();
    const allSpaces = spaces();
    const allMachines = machines();
    const projects = shared("james.projects.v2")?.projects ?? [];
    const selectedProj = this.targetProjectId ? projects.find((p) => p.id === this.targetProjectId) : null;
    const enabledCount = list.filter((r) => r.enabled).length;
    const failedCount = list.filter((r) => r.lastStatus === "error" || r.osSyncError).length;
    const q = (this.searchQuery ?? "").trim().toLowerCase();
    const visibleList = list
      .filter((r) => {
        if (!q) return true;
        return `${r.name ?? ""} ${r.cmd ?? ""} ${r.mode ?? ""} ${r.engine ?? ""}`.toLowerCase().includes(q);
      })
      .sort((a, b) => {
        const af = a.lastStatus === "error" || a.osSyncError ? 0 : 1;
        const bf = b.lastStatus === "error" || b.osSyncError ? 0 : 1;
        return af - bf;
      });
    const machineSpaces = allSpaces.filter((s) => (s.machine ?? null) === this.targetMachine);

    const pillBtn = (id, label, active, onClick) =>
      h_flex()
        .id(id)
        .h(26)
        .px(10)
        .rounded(6)
        .items_center()
        .justify_center()
        .cursor_pointer()
        .border_1()
        .border_color(active ? t.accent : t.border)
        .bg(active ? t.selected : t.raised)
        .text_size(11.5)
        .font_weight(active ? 600 : 400)
        .text_color(active ? t.foreground : t.muted)
        .hover((s) => s.bg(t.hover))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          onClick(cx);
        })
        .child(label);

    const modeLabel = (r) => {
      const ag = r.mode === "agent" ? ` · ${r.agentName || tr("routines.mode_agent")}` : "";
      if (r.engine === "os") return `${r.osBackend ? `OS (${r.osBackend})` : tr("routines.engine_os")}${ag}`;
      if (r.mode === "terminal") return tr("routines.mode_terminal");
      if (r.mode === "agent") return r.agentName || tr("routines.mode_agent");
      return tr("routines.mode_bg");
    };

    return v_flex()
      .id("james-routines")
      .size_full()
      .min_h(0)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .on_key_down((e, cx) => {
        if (e.key === "/") {
          this.searchInput.focus();
          cx.stop_propagation();
          return;
        }
        if (e.key === "escape" && this.searchQuery) {
          this.searchQuery = "";
          this.searchInput.set_value("");
          cx.stop_propagation();
          cx.notify();
        }
      })
      // Consistent Panel Header
      .child(
        h_flex()
          .h(44)
          .flex_none()
          .px(16)
          .gap(8)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(div().font_semibold().text_size(14).child(tr("routines.title")))
          .child(
            div()
              .px(6)
              .py(1)
              .rounded(999)
              .bg(t.background)
              .border_1()
              .border_color(t.border)
              .text_size(10.5)
              .text_color(failedCount > 0 ? (t.blocked ?? t.ansi1) : t.muted)
              .child(
                failedCount > 0
                  ? `${failedCount} failed · ${enabledCount} active`
                  : tr("routines.active_count", { count: enabledCount })
              )
          )
          .child(div().flex_1())
          .child(div().text_size(11).text_color(t.dim).child("/ search"))
          .child(
            h_flex()
              .id("rt-new-btn")
              .h(26)
              .px(10)
              .gap(5)
              .rounded(6)
              .items_center()
              .cursor_pointer()
              .border_1()
              .border_color(this.adding ? t.accent : t.border)
              .bg(this.adding ? t.selected : t.raised)
              .text_size(11.5)
              .font_weight(500)
              .text_color(t.foreground)
              .hover((s) => s.bg(t.hover))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                if (this.adding) {
                  this.adding = false;
                  this.editingId = null;
                  cx.notify();
                } else {
                  this.openNewForm(cx);
                }
              })
              .child(svg(ICON.plus).size(12).text_color(t.accent))
              .child(div().child(tr("routines.new")))
          )
      )
      // Instant Search Strip
      .child(
        h_flex()
          .flex_none()
          .px(10)
          .py(6)
          .gap(8)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .child(
            h_flex()
              .flex_1()
              .h(30)
              .px(8)
              .gap(6)
              .rounded(7)
              .items_center()
              .bg(t.raised)
              .border_1()
              .border_color(t.border)
              .child(
                Input.new(this.searchInput)
                  .flex_1()
                  .text_size(12)
                  .text_color(t.foreground)
              )
              .when(Boolean(q), (c) =>
                c.child(
                  div()
                    .id("rt-search-clear")
                    .text_size(11)
                    .text_color(t.dim)
                    .cursor_pointer()
                    .hover((s) => s.text_color(t.foreground))
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.searchQuery = "";
                      this.searchInput.set_value("");
                      cx.notify();
                    })
                    .child("×")
                )
              )
          )
      )
      // Body
      .child(
        v_flex()
          .id("routines-scroll")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .p(18)
          .gap(14)
          // Create / Edit Form
          .when(this.adding, (col) =>
            col.child(
              v_flex()
                .p(14)
                .gap(10)
                .rounded(10)
                .border_1()
                .border_color(t.accent + "66")
                .bg(t.chrome ?? t.raised)
                .child(
                  div()
                    .text_size(12)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .child(this.editingId ? tr("routines.edit") : tr("routines.new"))
                )
                .child(
                  h_flex()
                    .gap(8)
                    .child(
                      Input.new(this.nameInput)
                        .flex_grow(1)
                        .h(30)
                        .px(10)
                        .rounded(6)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.canvas ?? t.background)
                        .text_size(12)
                        .text_color(t.foreground)
                    )
                    .child(
                      Input.new(this.cmdInput)
                        .flex_grow(2)
                        .h(30)
                        .px(10)
                        .rounded(6)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.canvas ?? t.background)
                        .text_size(12)
                        .text_color(t.foreground)
                    )
                )
                // Machine selector (This computer or remote server!)
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .flex_wrap()
                    .child(
                      div()
                        .w(88)
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child(tr("routines.machine_label"))
                    )
                    .children(
                      allMachines.map((m) =>
                        pillBtn(
                          `rt-m-${m.name ?? "local"}`,
                          m.name ?? tr("sb.this_computer"),
                          this.targetMachine === m.name,
                          (cx) => {
                            this.targetMachine = m.name;
                            this.targetSpaceId = "";
                            this.loadAgents(m.name, cx);
                            cx.notify();
                          }
                        )
                      )
                    )
                )
                // Engine selector (OS 24/7 vs Herdr App)
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .flex_wrap()
                    .child(
                      div()
                        .w(88)
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child(tr("routines.engine_label"))
                    )
                    .child(
                      pillBtn("rt-eng-os", tr("routines.engine_os"), this.engine === "os", (cx) => {
                        this.engine = "os";
                        if (this.mode === "terminal") this.mode = "background";
                        cx.notify();
                      })
                    )
                    .child(
                      pillBtn("rt-eng-app", tr("routines.engine_app"), this.engine === "app", (cx) => {
                        this.engine = "app";
                        cx.notify();
                      })
                    )
                )
                // Mode selector (both OS/Server and Herdr App support Agent!)
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .flex_wrap()
                    .child(
                      div()
                        .w(88)
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child(tr("routines.mode_label"))
                    )
                    .child(
                      pillBtn(
                        "rt-mode-bg",
                        this.engine === "os" ? "Shell" : tr("routines.mode_bg"),
                        this.mode === "background",
                        (cx) => {
                          this.mode = "background";
                          cx.notify();
                        }
                      )
                    )
                    .when(this.engine === "app", (row) =>
                      row.child(
                        pillBtn(
                          "rt-mode-term",
                          tr("routines.mode_terminal"),
                          this.mode === "terminal",
                          (cx) => {
                            this.mode = "terminal";
                            cx.notify();
                          }
                        )
                      )
                    )
                    .child(
                      pillBtn(
                        "rt-mode-agent",
                        tr("dash.agent_label"),
                        this.mode === "agent",
                        (cx) => {
                          this.mode = "agent";
                          cx.notify();
                        }
                      )
                    )
                )
                // Agent picker when Mode === Agent (only installed agents + Default)
                .when(this.mode === "agent", (form) =>
                  form.child(
                    h_flex()
                      .gap(6)
                      .items_center()
                      .flex_wrap()
                      .child(
                        div()
                          .w(88)
                          .text_size(11.5)
                          .text_color(t.muted)
                          .child(tr("dash.agent_label"))
                      )
                      .child(
                        pillBtn(
                          "rt-ag-default",
                          tr("dash.default_tag"),
                          this.agentKey === "__default__",
                          (cx) => {
                            this.agentKey = "__default__";
                            cx.notify();
                          }
                        )
                      )
                      .children(
                        this.installedAgents.map((ag) =>
                          pillBtn(`rt-ag-${ag.key}`, ag.name, this.agentKey === ag.key, (cx) => {
                            this.agentKey = ag.key;
                            cx.notify();
                          })
                        )
                      )
                      .child(
                        Input.new(this.modelInput)
                          .w(150)
                          .h(26)
                          .px(8)
                          .rounded(6)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.canvas ?? t.background)
                          .text_size(11.5)
                          .text_color(t.foreground)
                      )
                  )
                )
                // Schedule selector
                .child(
                  v_flex()
                    .gap(6)
                    .child(
                      h_flex()
                        .gap(6)
                        .items_center()
                        .flex_wrap()
                        .child(
                          div()
                            .w(88)
                            .text_size(11.5)
                            .text_color(t.muted)
                            .child(tr("routines.schedule_label"))
                        )
                        .children(
                          PRESETS.filter((p) => p.id !== "cron" || this.engine === "os").map((p) =>
                            pillBtn(
                              `rt-pre-${p.id}`,
                              p.id === "daily" ? tr("routines.daily") : p.label,
                              this.presetId === p.id,
                              (cx) => {
                                this.presetId = p.id;
                                cx.notify();
                              }
                            )
                          )
                        )
                        .when(this.presetId === "daily", (row) =>
                          row.child(
                            Input.new(this.timeInput)
                              .w(74)
                              .h(26)
                              .px(8)
                              .rounded(6)
                              .border_1()
                              .border_color(t.accent)
                              .bg(t.canvas ?? t.background)
                              .text_size(12)
                              .text_color(t.foreground)
                          )
                        )
                        .when(this.presetId === "cron", (row) =>
                          row.child(
                            Input.new(this.cronInput)
                              .w(140)
                              .h(26)
                              .px(8)
                              .rounded(6)
                              .border_1()
                              .border_color(t.accent)
                              .bg(t.canvas ?? t.background)
                              .text_size(12)
                              .text_color(t.foreground)
                          )
                        )
                    )
                    .when(this.presetId === "daily", (col) =>
                      col.child(
                        h_flex()
                          .gap(6)
                          .items_center()
                          .flex_wrap()
                          .child(div().w(88).text_size(11).text_color(t.dim).child("Days"))
                          .child(
                            pillBtn("rt-wd-all", "Every day", this.weekdays.length === 0, (cx) => {
                              this.weekdays = [];
                              cx.notify();
                            })
                          )
                          .child(
                            pillBtn(
                              "rt-wd-mf",
                              "Mon-Fri",
                              this.weekdays.length === 5 && [1, 2, 3, 4, 5].every((d) => this.weekdays.includes(d)),
                              (cx) => {
                                this.weekdays = [1, 2, 3, 4, 5];
                                cx.notify();
                              }
                            )
                          )
                          .children(
                            WEEKDAYS.map((w) => {
                              const on = this.weekdays.includes(w.d);
                              return pillBtn(`rt-wd-${w.d}`, w.label, on, (cx) => {
                                this.weekdays = on
                                  ? this.weekdays.filter((x) => x !== w.d)
                                  : [...this.weekdays, w.d];
                                cx.notify();
                              });
                            })
                          )
                      )
                    )
                )
                // Target Project / Folder / Space selector
                .child(
                  v_flex()
                    .gap(6)
                    .child(
                      h_flex()
                        .gap(6)
                        .items_center()
                        .flex_wrap()
                        .child(
                          div()
                            .w(88)
                            .text_size(11.5)
                            .text_color(t.muted)
                            .child("Project")
                        )
                        .child(
                          pillBtn(
                            "rt-proj-global",
                            tr("todos.general"),
                            this.targetProjectId === "" && this.targetSpaceId === "",
                            (cx) => {
                              this.targetProjectId = "";
                              this.targetSpaceId = "";
                              this.targetCwd = "";
                              this.cwdInput.set_value("");
                              cx.notify();
                            }
                          )
                        )
                        .children(
                          projects.map((p) =>
                            pillBtn(`rt-proj-${p.id}`, p.name, this.targetProjectId === p.id, (cx) => {
                              this.targetProjectId = p.id;
                              this.targetSpaceId = "";
                              this.targetCwd = p.folders?.[0]?.path || "";
                              this.cwdInput.set_value(this.targetCwd);
                              cx.notify();
                            })
                          )
                        )
                    )
                    .when((selectedProj?.folders?.length ?? 0) > 1, (col) =>
                      col.child(
                        h_flex()
                          .gap(6)
                          .items_center()
                          .flex_wrap()
                          .child(div().w(88).text_size(11).text_color(t.dim).child("Folder"))
                          .children(
                            (selectedProj?.folders ?? []).map((pf, idx) =>
                              pillBtn(
                                `rt-pf-${idx}`,
                                pf.label || pf.path.split(/[\\/]/).pop(),
                                (this.cwdInput.value() || this.targetCwd) === pf.path,
                                (cx) => {
                                  this.targetCwd = pf.path;
                                  this.cwdInput.set_value(pf.path);
                                  cx.notify();
                                }
                              )
                            )
                          )
                      )
                    )
                    .child(
                      h_flex()
                        .gap(6)
                        .items_center()
                        .child(div().w(88).text_size(11).text_color(t.dim).child("Folder path"))
                        .child(
                          Input.new(this.cwdInput)
                            .flex_1()
                            .h(26)
                            .px(8)
                            .rounded(6)
                            .border_1()
                            .border_color(t.border)
                            .bg(t.canvas ?? t.background)
                            .text_size(11.5)
                            .text_color(t.foreground)
                        )
                    )
                    .when(machineSpaces.length > 0, (col) =>
                      col.child(
                        h_flex()
                          .gap(6)
                          .items_center()
                          .flex_wrap()
                          .child(div().w(88).text_size(11).text_color(t.dim).child(tr("routines.space_label")))
                          .children(
                            machineSpaces.map((sp) =>
                              pillBtn(`rt-sp-${sp.id}`, sp.name, this.targetSpaceId === sp.id, (cx) => {
                                this.targetSpaceId = this.targetSpaceId === sp.id ? "" : sp.id;
                                if (this.targetSpaceId && sp.folder && !(this.cwdInput.value() || "").trim()) {
                                  this.targetCwd = sp.folder;
                                  this.cwdInput.set_value(sp.folder);
                                }
                                cx.notify();
                              })
                            )
                          )
                      )
                    )
                )
                // Form actions
                .child(
                  h_flex()
                    .justify_end()
                    .gap(8)
                    .pt(4)
                    .child(
                      div()
                        .id("rt-cancel")
                        .px(12)
                        .py(5)
                        .rounded(6)
                        .cursor_pointer()
                        .text_size(12)
                        .text_color(t.muted)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.adding = false;
                          this.editingId = null;
                          cx.notify();
                        })
                        .child(tr("runbook.cancel"))
                    )
                    .child(
                      div()
                        .id("rt-save")
                        .px(14)
                        .py(5)
                        .rounded(6)
                        .cursor_pointer()
                        .border_1()
                        .border_color(t.accent)
                        .bg(t.selected)
                        .text_size(12)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.saveForm(cx);
                        })
                        .child(tr("runbook.save"))
                    )
                )
            )
          )
          // Empty state
          .when(visibleList.length === 0 && !this.adding, (col) =>
            col.child(
              v_flex()
                .p(16)
                .gap(6)
                .rounded(8)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(
                  div()
                    .text_size(13)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .child(q ? "No matching routines" : tr("routines.empty_title"))
                )
                .child(
                  div()
                    .text_size(12)
                    .text_color(t.muted)
                    .child(
                      q
                        ? `Nothing matches "${this.searchQuery.trim()}". Press Esc to clear.`
                        : tr("routines.empty_desc")
                    )
                )
            )
          )
          // Routine Cards (failures sorted first)
          .children(
            visibleList.map((r) => {
              const sp = r.spaceId ? allSpaces.find((s) => s.id === r.spaceId) : null;
              const proj = r.projectId ? projects.find((p) => p.id === r.projectId) : null;
              const cwdVal = resolveRoutineCwd(r);
              const cwdShort = cwdVal ? cwdVal.split(/[\\/]/).filter(Boolean).pop() : "";
              const scopeBadge = proj
                ? (cwdShort && cwdShort !== proj.name ? `${proj.name} · ${cwdShort}` : proj.name)
                : (sp?.name || cwdShort || "");
              const isRunning = this.runningIds.has(r.id);
              const showLog = this.expandedLogId === r.id;
              const statusColor = isRunning
                ? t.working ?? t.accent
                : r.lastStatus === "error" || r.osSyncError
                  ? t.blocked ?? t.ansi1
                  : r.lastStatus === "ok"
                    ? t.done ?? t.ansi2
                    : t.dim;

              return v_flex()
                .id(`rt-card-${r.id}`)
                .w_full()
                .rounded(10)
                .border_1()
                .border_color(r.lastStatus === "error" || r.osSyncError ? (t.blocked ?? t.ansi1) : t.border)
                .bg(t.raised)
                .child(
                  h_flex()
                    .p(12)
                    .gap(12)
                    .items_center()
                    // Enable/Disable toggle pill
                    .child(
                      h_flex()
                        .id(`rt-toggle-${r.id}`)
                        .w(34)
                        .h(18)
                        .px(2)
                        .rounded(9)
                        .flex_none()
                        .items_center()
                        .cursor_pointer()
                        .justify_end()
                        .when(!r.enabled, (el) => el.justify_start())
                        .bg(r.enabled ? t.accent : t.canvas ?? t.background)
                        .border_1()
                        .border_color(r.enabled ? t.accent : t.border)
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.toggleEnabled(r.id, cx);
                        })
                        .child(
                          div()
                            .size(12)
                            .rounded(6)
                            .bg(r.enabled ? (t.accent_foreground ?? "#ffffff") : t.dim)
                        )
                    )
                    // Main info
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(4)
                        .child(
                          h_flex()
                            .gap(6)
                            .items_center()
                            .flex_wrap()
                            .child(
                              div()
                                .text_size(13)
                                .font_weight(600)
                                .text_color(r.enabled ? t.foreground : t.dim)
                                .child(r.name)
                            )
                            .child(
                              div()
                                .px(6)
                                .py(1)
                                .rounded(5)
                                .bg(t.canvas ?? t.background)
                                .border_1()
                                .border_color(t.border)
                                .text_size(10)
                                .text_color(t.muted)
                                .child(formatSchedule(r))
                            )
                            .child(
                              div()
                                .px(6)
                                .py(1)
                                .rounded(5)
                                .bg(t.selected)
                                .text_size(10)
                                .text_color(t.accent)
                                .child(modeLabel(r))
                            )
                            .child(
                              h_flex()
                                .px(6)
                                .py(1)
                                .gap(4)
                                .rounded(5)
                                .items_center()
                                .bg(t.canvas ?? t.background)
                                .text_size(10)
                                .text_color(r.machine ? t.foreground : t.dim)
                                .child(
                                  svg(r.machine ? ICON.server : ICON.monitor)
                                    .size(10)
                                    .text_color(r.machine ? t.accent : t.dim)
                                )
                                .child(r.machine ?? tr("sb.this_computer"))
                            )
                            .when(Boolean(scopeBadge), (el) =>
                              el.child(
                                div()
                                  .px(6)
                                  .py(1)
                                  .rounded(5)
                                  .bg(t.canvas ?? t.background)
                                  .text_size(10)
                                  .text_color(t.dim)
                                  .child(scopeBadge)
                              )
                            )
                        )
                        .child(
                          div()
                            .text_size(11.5)
                            .text_color(t.muted)
                            .truncate()
                            .child(r.cmd)
                        )
                        .child(
                          h_flex()
                            .gap(10)
                            .items_center()
                            .text_size(10.5)
                            .text_color(t.dim)
                            .child(
                              div().child(
                                r.enabled
                                  ? r.engine === "os"
                                    ? tr("routines.os_active")
                                    : `${tr("routines.next")}: ${formatRelative(r.nextRunAt)}`
                                  : tr("routines.paused")
                              )
                            )
                            .when(Boolean(r.osSyncError), (row) =>
                              row.child(div().text_color("#f14c4c").child(r.osSyncError))
                            )
                            .when(Boolean(r.lastRunAt) || isRunning, (row) =>
                              row.child(
                                h_flex()
                                  .gap(5)
                                  .items_center()
                                  .child(div().size(6).rounded(3).bg(statusColor))
                                  .child(
                                    div()
                                      .text_color(statusColor)
                                      .child(
                                        isRunning
                                          ? tr("routines.running")
                                          : `${tr("routines.last")}: ${formatRelative(r.lastRunAt)}`
                                      )
                                  )
                              )
                            )
                        )
                    )
                    // Actions
                    .child(
                      h_flex()
                        .gap(6)
                        .flex_none()
                        .items_center()
                        .child(
                          h_flex()
                            .id(`rt-run-${r.id}`)
                            .h(26)
                            .px(9)
                            .gap(5)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(t.accent + "66")
                            .bg(t.selected)
                            .text_size(11)
                            .text_color(t.foreground)
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.runNow(r, cx);
                            })
                            .child(svg(ICON.play).size(10).text_color(t.accent))
                            .child(div().child(tr("runbook.run")))
                        )
                        .when(Boolean(r.lastOutput) || r.engine === "os", (row) =>
                          row.child(
                            h_flex()
                              .id(`rt-log-${r.id}`)
                              .h(26)
                              .px(8)
                              .rounded(6)
                              .items_center()
                              .cursor_pointer()
                              .border_1()
                              .border_color(showLog ? t.accent : t.border)
                              .bg(showLog ? t.selected : t.background)
                              .text_size(11)
                              .text_color(t.muted)
                              .hover((s) => s.bg(t.hover).text_color(t.foreground))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                this.toggleLog(r, cx);
                              })
                              .child(tr("routines.log"))
                          )
                        )
                        .child(
                          h_flex()
                            .id(`rt-edit-${r.id}`)
                            .h(26)
                            .px(8)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(t.border)
                            .bg(t.background)
                            .text_size(11)
                            .text_color(t.muted)
                            .hover((s) => s.bg(t.hover).text_color(t.foreground))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.openEditForm(r, cx);
                            })
                            .child(tr("routines.edit_btn"))
                        )
                        .child(
                          h_flex()
                            .id(`rt-del-${r.id}`)
                            .w(26)
                            .h(26)
                            .rounded(6)
                            .items_center()
                            .justify_center()
                            .cursor_pointer()
                            .hover((s) => s.bg(t.surface))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.deleteRoutine(r.id, cx);
                            })
                            .child(svg(ICON.close).size(12).text_color(t.dim))
                        )
                    )
                )
                .when(showLog, (card) =>
                  card.child(
                    v_flex()
                      .p(10)
                      .gap(6)
                      .rounded_b(9)
                      .border_t(1)
                      .border_color(t.border)
                      .bg(t.canvas ?? t.background)
                      .child(
                        h_flex()
                          .items_center()
                          .justify_between()
                          .text_size(10.5)
                          .text_color(t.dim)
                          .child(cwdVal ? `cwd: ${cwdVal}` : "cwd: (default)")
                          .when(r.engine === "os", (hdr) =>
                            hdr.child(
                              div()
                                .id(`rt-log-refresh-${r.id}`)
                                .px(6)
                                .py(2)
                                .rounded(4)
                                .cursor_pointer()
                                .border_1()
                                .border_color(t.border)
                                .bg(t.raised)
                                .text_color(t.muted)
                                .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.refreshLog(r, cx);
                                })
                                .child("Refresh")
                            )
                          )
                      )
                      .child(
                        div()
                          .text_size(11)
                          .text_color(t.muted)
                          .child(r.lastOutput || "…")
                      )
                  )
                );
            })
          )
          // Agent Harness Schedules & Crons section
          .child(
            v_flex()
              .mt(10)
              .pt(12)
              .gap(8)
              .border_t(1)
              .border_color(t.border)
              .child(
                h_flex()
                  .items_center()
                  .justify_between()
                  .child(
                    h_flex()
                      .gap(8)
                      .items_center()
                      .child(
                        div()
                          .text_size(11.5)
                          .font_weight(600)
                          .text_color(t.muted)
                          .child("AGENT SCHEDULES & CRONS")
                      )
                      .when(this.harnessSchedules.length > 0, (el) =>
                        el.child(
                          div()
                            .px(6)
                            .py(1)
                            .rounded(4)
                            .bg(t.raised)
                            .border_1()
                            .border_color(t.border)
                            .text_size(10.5)
                            .text_color(t.accent)
                            .child(`${this.harnessSchedules.length} active`)
                        )
                      )
                  )
                  .child(
                    h_flex()
                      .gap(6)
                      .child(
                        div()
                          .id("rt-harness-sched-open-tasks")
                          .px(7)
                          .py(3)
                          .rounded(5)
                          .cursor_pointer()
                          .bg(t.raised)
                          .border_1()
                          .border_color(t.border)
                          .text_size(10.8)
                          .text_color(t.muted)
                          .hover((s) => s.bg(t.hover).text_color(t.foreground))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            run("layout.select", { stack: "panel-body", child: "tasks" });
                            run("layout.show", { id: "panel" });
                          })
                          .child("Subagents & Tasks")
                      )
                      .child(
                        div()
                          .id("rt-harness-sched-refresh")
                          .px(7)
                          .py(3)
                          .rounded(5)
                          .cursor_pointer()
                          .bg(t.raised)
                          .border_1()
                          .border_color(t.border)
                          .text_size(10.8)
                          .text_color(t.muted)
                          .hover((s) => s.bg(t.hover).text_color(t.foreground))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.loadHarnessSchedules(cx);
                          })
                          .child(this.harnessSchedulesLoading ? "…" : "Refresh")
                      )
                  )
              )
              .when(this.harnessSchedules.length === 0, (el) =>
                el.child(
                  div()
                    .p(10)
                    .rounded(8)
                    .bg(t.raised)
                    .border_1()
                    .border_color(t.border)
                    .text_size(11.5)
                    .text_color(t.dim)
                    .child("No active agent schedules or crons detected in the current session.")
                )
              )
              .when(this.harnessSchedules.length > 0, (el) =>
                el.children(
                  this.harnessSchedules.map((item, idx) => {
                    const isActive = item.status === "scheduled" || item.status === "running";
                    const dotColor = isActive
                      ? (t.working ?? t.accent)
                      : item.status === "error"
                        ? t.blocked
                        : t.dim;
                    return v_flex()
                      .id(`rt-hsched-${idx}`)
                      .p(10)
                      .gap(6)
                      .rounded(8)
                      .bg(t.raised)
                      .border_1()
                      .border_color(t.border)
                      .child(
                        h_flex()
                          .items_center()
                          .justify_between()
                          .gap(8)
                          .child(
                            h_flex()
                              .flex_1()
                              .min_w(0)
                              .gap(8)
                              .items_center()
                              .child(div().size(7).rounded(4).flex_none().bg(dotColor))
                              .child(
                                div()
                                  .flex_1()
                                  .min_w(0)
                                  .truncate()
                                  .text_size(12.5)
                                  .font_weight(600)
                                  .text_color(t.foreground)
                                  .child(item.title || "Scheduled Task")
                              )
                              .when(Boolean(item.cronExpression), (r) =>
                                r.child(
                                  div()
                                    .px(6)
                                    .py(1)
                                    .rounded(4)
                                    .bg(t.background)
                                    .border_1()
                                    .border_color(t.border)
                                    .text_size(10.5)
                                    .text_color(t.accent)
                                    .child(item.cronExpression)
                                )
                              )
                              .child(
                                div()
                                  .px(6)
                                  .py(1)
                                  .rounded(4)
                                  .bg(t.background)
                                  .border_1()
                                  .border_color(t.border)
                                  .text_size(10)
                                  .text_color(t.muted)
                                  .child(item.status || "scheduled")
                              )
                          )
                          .child(
                            h_flex()
                              .gap(6)
                              .flex_none()
                              .child(
                                div()
                                  .id(`rt-hsched-run-${idx}`)
                                  .px(8)
                                  .py(3)
                                  .rounded(5)
                                  .cursor_pointer()
                                  .border_1()
                                  .border_color(t.accent + "66")
                                  .bg(t.selected)
                                  .text_size(10.8)
                                  .text_color(t.foreground)
                                  .hover((s) => s.bg(t.hover))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.runScheduleNow(item);
                                  })
                                  .child("Run now")
                              )
                              .child(
                                div()
                                  .id(`rt-hsched-promote-${idx}`)
                                  .px(8)
                                  .py(3)
                                  .rounded(5)
                                  .cursor_pointer()
                                  .border_1()
                                  .border_color(t.border)
                                  .bg(t.background)
                                  .text_size(10.8)
                                  .text_color(t.muted)
                                  .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.promoteScheduleToRoutine(item, cx);
                                  })
                                  .child("Promote to Routine")
                              )
                          )
                      )
                      .when(Boolean(item.summary), (card) =>
                        card.child(
                          div()
                            .truncate()
                            .text_size(11.2)
                            .text_color(t.muted)
                            .child(item.summary)
                        )
                      );
                  })
                )
              )
          )
      );
  }
}
