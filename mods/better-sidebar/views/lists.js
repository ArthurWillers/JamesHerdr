// Spaces and agents in one block, with JamesHerdr Cockpit Dock at top and Routines ticker.
import { div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
import {
  spaces,
  agents,
  panes,
  focused,
  theme,
  layout,
  run,
  exec,
  hc,
  home,
  openOverlay,
  readTextFile,
  notify as appNotify,
  shared,
  setShared,
  setAgentOrder,
  checking,
  nextCommand,
} from "herdr";
import { Spaces, spaceProjectId } from "./spaces.js";
import { Agents } from "./agents.js";
import { Conversations } from "./conversations.js";
import { findNode } from "./find-node.js";
import { TEXT, RADIUS, Badge, Rail } from "./ui.js";
import { writeJsonAtomic } from "../state-io.js";
import { stripProjectCollapsed, mergeMigratedPrefs } from "../project-prefs.js";
import { matchWorkerProjectForSpace, resolvePendingAttaches, normalizePath } from "../worker-sweep.js";
import { parseEventInbox, needsYouEvents } from "../events-inbox.js";
import { fetchLaunchSpec } from "../launch-spec.js";
import {
  SESSION_STATES,
  deriveSessionState,
  buildNeedsYouItems,
  stateMeta,
  stateColor,
  formatRelativeWait,
  summarizeProjectStates,
} from "../session-state.js";
import { filterQuickSearch, matchProjectHotkey } from "../quick-search.js";
import {
  normalizeSessionPrefs,
  togglePin,
  settleSession,
  unsettleSession,
  computeSnoozeTarget,
  snoozeSession,
  clearSnooze,
  markUnread,
  markRead,
  reconcileSessionLifecycle,
  partitionProjectSessions,
} from "../session-lifecycle.js";
import {
  UNDO_TTL_MS,
  updateSpaceMru,
  nextMruSpace,
  pushClosedSpace,
  popClosedSpace,
  pushUndoEntry,
  takeUndoEntry,
  nextRegion,
} from "../keyboard-undo.js";

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

// tab.new shows the new tab by default, but a launch kicked off from a
// sidebar click can lose the focus race (focus stays on the old pane/tab).
// Once the launch settles, re-select the tab created after `beforeTabIds`
// and focus its pane. Retries briefly while Herdr registers the new tab.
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

function tabIdsOf(spaceId) {
  const sp = spaces().find((s) => s.id === spaceId);
  return new Set((sp?.tabs ?? []).map((t) => t.id));
}

const TABS = ["spaces", "agents", "chats"];

function shQuote(str) {
  return `'${String(str ?? "").replace(/'/g, `'\\''`)}'`;
}

function computeNextRoutineRun(routine, fromMs = Date.now()) {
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

function routineToCronExpr(r) {
  if (r.scheduleType === "cron") return (r.cronExpr || "0 * * * *").trim();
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

function routineToSystemdCalendar(r) {
  const sysNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  if (r.scheduleType === "cron") return "hourly";
  if (r.scheduleType === "daily") {
    const m = /^(\d{1,2}):(\d{2})$/.exec((r.dailyTime || "09:00").trim());
    const hh = String(m ? Math.min(23, Math.max(0, Number(m[1]))) : 9).padStart(2, "0");
    const mm = String(m ? Math.min(59, Math.max(0, Number(m[2]))) : 0).padStart(2, "0");
    const days = Array.isArray(r.weekdays) && r.weekdays.length > 0 && r.weekdays.length < 7
      ? r.weekdays.map((d) => sysNames[d]).filter(Boolean).join(",")
      : "";
    return days ? `${days} *-*-* ${hh}:${mm}:00` : `*-*-* ${hh}:${mm}:00`;
  }
  const mins = Math.max(1, Number(r.intervalMinutes) || 30);
  if (mins < 60) return `*:0/${mins}`;
  if (mins === 60) return "hourly";
  if (mins < 1440 && mins % 60 === 0) return `*-*-* 0/${mins / 60}:00:00`;
  return "daily";
}

async function syncOsRoutineFromBridge(routine, removeOnly = false) {
  const sid = String(routine.id || "").replace(/[^a-zA-Z0-9_-]/g, "");
  if (!sid) return { backend: null };
  const opts = routine.machine ? { on: routine.machine } : undefined;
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
`;
  if (removeOnly || !routine.enabled || routine.engine !== "os") {
    await exec("sh", ["-c", uninstallScript], opts).catch(() => null);
    return { backend: null };
  }
  const sp = routine.spaceId ? spaces().find((s) => s.id === routine.spaceId) : null;
  const proj = routine.projectId
    ? (shared("james.projects.v2")?.projects ?? []).find((p) => p.id === routine.projectId)
    : null;
  const cwd = routine.cwd || sp?.folder || proj?.folders?.[0]?.path || "";
  const def = shared("james.defaultAgent");
  const baseArgv = routine.agentRun ?? def?.run ?? ["claude"];
  const m = (routine.agentModel || "").trim();
  const bin0 = (baseArgv[0] || "claude").split("/").pop();
  let execLine = routine.cmd;
  if (routine.mode === "agent") {
    const args = [
      "jh", "--agent", "harness", "launch-spec",
      "--harness", shQuote(bin0),
      "--base-bin", shQuote(baseArgv[0] || bin0),
    ];
    if (m) args.push("--model", shQuote(m));
    args.push("--mode", "headless");
    for (const extra of baseArgv.slice(1)) {
      args.push("--flag", shQuote(extra));
    }
    if (routine.cmd) args.push("--prompt", shQuote(routine.cmd));
    args.push("--exec");
    execLine = args.join(" ");
  }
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
  ].filter(Boolean).join("\n");
  const cronExpr = routineToCronExpr(routine);
  const calExpr = routineToSystemdCalendar(routine);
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
Description=JamesHerdr Routine: ${String(routine.name || "Routine").replace(/\n/g, " ")}

[Service]
Type=oneshot
ExecStart=$SCRIPT
UNIT_EOF
  cat <<TIMER_EOF > "$HOME/.config/systemd/user/\${UNIT}.timer"
[Unit]
Description=JamesHerdr Routine Timer: ${String(routine.name || "Routine").replace(/\n/g, " ")}

[Timer]
OnCalendar=${calExpr}
Persistent=true

[Install]
WantedBy=timers.target
TIMER_EOF
  systemctl --user daemon-reload
  systemctl --user enable --now "\${UNIT}.timer"
  echo "BACKEND:systemd"
fi
`;
  const res = await exec("sh", ["-c", installScript], opts);
  const match = /BACKEND:(cron|systemd)/.exec(res.stdout || "");
  return { backend: match ? match[1] : "os" };
}

export class Lists {
  init(props, cx) {
    this.spaces = new Spaces();
    this.spaces.init(props, cx);
    this.agents = new Agents();
    this.agents.init(props, cx);
    this.conversations = new Conversations();
    this.conversations.init(props, cx);
    this.runningRoutines = new Set();
    const saved = localStorage.getItem("lists.tab");
    this.tab = TABS.includes(saved) ? saved : "spaces";
    this.lastProjectsRaw = "";
    this.lastProjectPrefsRaw = "";
    this.lastConfigRaw = "";
    this.lastStateRaw = "";
    this.lastNotesDisk = "";
    this.lastNotesShared = "";
    this.lastRoutinesDisk = "";
    this.lastRoutinesShared = "";
    this.lastRunbookDisk = "";
    this.lastRunbookShared = "";
    this.pendingAttaches = [];
    this._pendingAttachQueued = false;
    this.pendingLaunchSpec = null;
    this.lastProjectLaunchAt = 0;
    this.lastSpacesMap = new Map();
    this.lastActiveSpaceId = null;
    this.focusRegion = "terminal";
    this.expandedWorking = new Set();
    this.expandedSettled = new Set();
    this._lastSettleUndoKey = "";
    this._reconcileQueued = false;
    this.searchOpen = false;
    this.searchIdx = 0;
    this.searchInput = InputState.new({ placeholder: "Search sessions, projects, commands…" });
    this.searchInput.on("change", (_ev, icx) => {
      this.searchIdx = 0;
      icx.notify();
    });
    this.quickNewOpen = false;
    this.quickNewFocus = cx.focus_handle();
    this.needsYouCursor = 0;
    this.lastNeedsYou = [];
    this.lastEntries = [];
    if (!checking()) {
      try {
        const savedWidth = Number(localStorage.getItem("sidebar.width"));
        if (Number.isFinite(savedWidth) && savedWidth >= 160 && savedWidth <= 600) {
          this.spaces._savedWidth = savedWidth;
          run("layout.resize", { id: "sidebar", px: savedWidth });
        }
      } catch {}
    }
    if (!checking()) {
      cx.spawn(async (spawnCx) => {
        try {
          const r = await exec("sh", ["-c", 'PATH="$HOME/.local/bin:$PATH"; command -v ai-memory >/dev/null 2>&1']);
          setShared("james.aiMemoryAvailable", r.code === 0);
          spawnCx.notify();
        } catch {
          setShared("james.aiMemoryAvailable", false);
        }
      });
      this.pollCliBridge(cx);
      cx.timer.every(15000, (timerCx) => this.tickRoutines(timerCx));
      cx.timer.every(2000, (timerCx) => this.pollCliBridge(timerCx));
      // james.projectLaunchReq and pendingAttach are consumed reactively in render(cx).
      cx.spawn(async (spawnCx) => {
        for (;;) {
          const cmd = await nextCommand();
          if (cmd === "launch-central") {
            this.launchCentralAgent("", spawnCx);
          } else if (cmd === "focus-work") {
            run("layout.select", { stack: "center-stage", child: "work" });
          } else if (cmd === "toggle-right-panel") {
            run("layout.toggle", { id: "panel" });
          } else if (cmd.startsWith("show-panel-")) {
            run("layout.select", { stack: "panel-body", child: cmd.slice("show-panel-".length) });
            run("layout.show", { id: "panel" });
          } else if (cmd === "cycle-region") {
            this.cycleFocusRegion(spawnCx);
          } else if (cmd === "space-mru") {
            this.switchMruSpace(1);
          } else if (cmd === "space-mru-prev") {
            this.switchMruSpace(-1);
          } else if (cmd === "reopen-space") {
            this.reopenLastClosedSpace(spawnCx);
          } else if (cmd === "undo") {
            this.performUndo(spawnCx);
          } else if (cmd === "quick-search") {
            this.toggleQuickSearch(spawnCx);
          } else if (cmd === "next-needs-you") {
            this.jumpNextNeedsYou(spawnCx);
          } else if (cmd === "quick-new") {
            this.toggleQuickNew(spawnCx);
          }
        }
      });
    }
  }

  async resolveLaunch(baseArgv, { model, prompt, aiMemory } = {}) {
    if (!baseArgv?.length) return { argv: baseArgv, task: prompt || undefined };
    let bin = (baseArgv[0] ?? "").split("/").pop();
    let baseBin = baseArgv[0];
    let extraArgs = baseArgv.slice(1);
    let effectiveAiMemory = Boolean(aiMemory);
    if (bin === "ai-memory" && baseArgv[1] === "run") {
      let i = 2;
      let exe = "";
      while (i < baseArgv.length && baseArgv[i].startsWith("--")) {
        if (baseArgv[i] === "--executable" && i + 1 < baseArgv.length) {
          exe = baseArgv[i + 1];
          i += 2;
        } else {
          break;
        }
      }
      if (i < baseArgv.length) {
        bin = baseArgv[i];
        baseBin = exe || bin;
        extraArgs = baseArgv.slice(i + 1);
        effectiveAiMemory = true;
      }
    }
    const spec = await fetchLaunchSpec({
      harness: bin,
      baseBin,
      model: model || undefined,
      prompt: prompt || undefined,
      aiMemory: effectiveAiMemory,
      extraArgs,
    });
    if (!spec) return { argv: baseArgv, task: prompt || undefined };
    return { argv: spec.argv, task: spec.promptArg || undefined };
  }

  buildProjectPrompt(proj) {
    const dir = `${home()}/.local/share/james-herdr`;
    const folders = (proj?.folders ?? [])
      .map((f) => `${f.path}${f.role ? ` (${f.role})` : ""}`)
      .join(", ");
    const extra = proj?.instructions?.trim();
    const lines = [
      `Context: \`jh --agent context\` (or MCP \`herdr_project_context\`) | Guide: ${dir}/HERDR_AGENT.md`,
      `Project: ${proj?.name || "Workspace"}`,
      ...(folders ? [`Folders: ${folders}`] : []),
      ...(extra ? ["", extra] : []),
    ];
    return lines.join("\n");
  }

  buildProjectLeadPrompt(proj) {
    const base = this.buildProjectPrompt(proj);
    const meta = [
      proj?.defaultQualityGate ? `Gate: \`${proj.defaultQualityGate}\`` : "",
      proj?.integrationBranch ? `Integration: \`${proj.integrationBranch}\`` : "",
    ].filter(Boolean).join(" | ");
    return [
      base,
      "",
      "Role: **Project Lead** (`JAMES_AGENT_ROLE=lead`). Create a run via `jh --agent runs create`, dispatch isolated workers (`jh --agent runs dispatch <run-id>`), and block on `jh check --wait --run <run-id> --json` (zero polling). Harvest diffs with `jh runs harvest <run-id> <task-id>`.",
      ...(meta ? [meta] : []),
    ].join("\n");
  }

  syncSpaceTracking(cx) {
    this._spaceTrackingQueued = false;
    const current = spaces();
    const curIds = new Set(current.map((s) => s.id));
    const active = current.find((s) => s.active)?.id ?? null;

    if (active && active !== this.lastActiveSpaceId) {
      this.lastActiveSpaceId = active;
      const mru = updateSpaceMru(shared("james.spaceMru"), active, [...curIds]);
      setShared("james.spaceMru", mru);
    }

    if (this.lastSpacesMap.size > 0) {
      const closedEntries = [];
      for (const [id, prev] of this.lastSpacesMap.entries()) {
        if (!curIds.has(id)) {
          closedEntries.push(prev);
        }
      }
      if (closedEntries.length > 0) {
        let closedList = shared("james.closedSpaces");
        let undoList = shared("james.undo");
        for (const prev of closedEntries) {
          const entry = {
            name: prev.named ? prev.name : undefined,
            folder: prev.folder || "",
            machine: prev.machine ?? "",
            label: prev.name || prev.folder || "Space",
            projectId: prev.projectId || null,
            closedAt: Date.now(),
          };
          closedList = pushClosedSpace(closedList, entry);
          const pushed = pushUndoEntry(
            undoList,
            { kind: "space.close", label: entry.label, payload: entry },
            UNDO_TTL_MS
          );
          undoList = pushed.list;
          appNotify({
            title: `Closed "${entry.label}"`,
            body: "Ctrl+Z or Undo within 5s to reopen",
            level: "info",
            timeout: UNDO_TTL_MS,
            action: { name: "better-sidebar.undo" },
          });
        }
        setShared("james.closedSpaces", closedList);
        setShared("james.undo", undoList);
        cx?.notify?.();
      }
    }

    const nextMap = new Map();
    const projectList = shared("james.projects.v2")?.projects ?? [];
    for (const s of current) {
      const owner = projectList.find((p) => Array.isArray(p.spaceIds) && p.spaceIds.includes(s.id));
      nextMap.set(s.id, {
        id: s.id,
        name: s.name,
        named: Boolean(s.named),
        folder: s.folder || "",
        projectId: owner?.id ?? null,
        machine: s.machine ?? null,
      });
    }
    this.lastSpacesMap = nextMap;
  }

  cycleFocusRegion(cx) {
    const f = focused();
    const target = nextRegion({
      focusInTerminal: Boolean(f?.terminal),
      lastRegion: this.focusRegion,
    });
    this.focusRegion = target;
    setShared("james.focusRegion", target);
    if (target === "sidebar") {
      run("layout.show", { id: "sidebar" });
    } else if (target === "terminal") {
      run("layout.select", { stack: "center-stage", child: "work" });
      const activeSpace = spaces().find((s) => s.active);
      const activeTab = activeSpace?.tabs?.find((t) => t.active);
      const tabPane = panes().find((p) => p.tab === activeTab?.id && p.terminal);
      if (tabPane) run("pane.focus", { pane: tabPane.pane });
    } else {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("layout.show", { id: "panel" });
      const panelBody = findNode(layout(), "panel-body");
      if (panelBody?.active === "files") {
        run("better-files.focus");
      }
    }
    cx?.notify?.();
  }

  switchMruSpace(dir = 1) {
    const openIds = spaces().map((s) => s.id);
    const activeId = spaces().find((s) => s.active)?.id ?? null;
    const targetId = nextMruSpace(shared("james.spaceMru"), activeId, openIds, dir);
    if (!targetId) return;
    run("layout.select", { stack: "center-stage", child: "work" });
    run("space.select", { id: targetId });
  }

  reopenLastClosedSpace(cx) {
    const { entry, rest } = popClosedSpace(shared("james.closedSpaces"));
    if (!entry) {
      appNotify({
        title: "No closed spaces to reopen",
        level: "info",
        timeout: 2500,
      });
      return;
    }
    setShared("james.closedSpaces", rest);
    const folder = entry.folder || home();
    if (entry.projectId && cx) {
      this.queuePendingAttach(
        entry.projectId,
        folder,
        entry.machine ?? null,
        spaces().map((s) => s.id),
        cx,
      );
    }
    run("layout.select", { stack: "center-stage", child: "work" });
    run("space.new", {
      folder,
      ...(entry.name ? { name: entry.name } : {}),
      machine: entry.machine ?? "",
    });
  }

  performUndo(cx) {
    const { entry, rest } = takeUndoEntry(shared("james.undo"), null);
    setShared("james.undo", rest);
    if (!entry) {
      // No active undo window: forward Ctrl+Z to the focused terminal (SIGTSTP).
      if (focused()?.terminal) {
        run("terminal.send_key", { keys: "ctrl-z" });
      }
      return;
    }
    if (entry.kind === "space.close" && entry.payload) {
      const sp = entry.payload;
      const closed = (Array.isArray(shared("james.closedSpaces")) ? shared("james.closedSpaces") : []).filter(
        (c) => c.closedAt !== sp.closedAt || c.folder !== sp.folder
      );
      setShared("james.closedSpaces", closed);
      const folder = sp.folder || home();
      if (sp.projectId && cx) {
        this.queuePendingAttach(
          sp.projectId,
          folder,
          sp.machine ?? null,
          spaces().map((s) => s.id),
          cx,
        );
      }
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.new", {
        folder,
        ...(sp.name ? { name: sp.name } : {}),
        machine: sp.machine ?? "",
      });
    } else if (entry.kind === "session.settle" && entry.payload?.id) {
      const sp = normalizeSessionPrefs(shared("james.projectPrefs")?.sessions);
      const next = unsettleSession(sp, entry.payload.id);
      this.saveSessionPrefs(next, cx);
      if (cx) cx.notify();
    } else if (entry.kind === "todo.archive" && entry.payload) {
      const { bucket, todoId } = entry.payload;
      const raw = shared("james-todos.data");
      const data = raw && typeof raw === "object" && !Array.isArray(raw) ? { ...raw } : {};
      const list = Array.isArray(data[bucket]) ? data[bucket] : [];
      data[bucket] = list.map((item) =>
        item.id === todoId ? { ...item, done: false, doneAt: null } : item
      );
      setShared("james-todos.data", data);
      setShared("james-todos.dirty", Date.now());
    } else if (entry.kind === "todo.delete" && entry.payload) {
      const { bucket, item, index } = entry.payload;
      const raw = shared("james-todos.data");
      const data = raw && typeof raw === "object" && !Array.isArray(raw) ? { ...raw } : {};
      const list = Array.isArray(data[bucket]) ? [...data[bucket]] : [];
      if (!list.some((x) => x.id === item?.id)) {
        const at = typeof index === "number" ? Math.max(0, Math.min(index, list.length)) : 0;
        list.splice(at, 0, item);
        data[bucket] = list;
        setShared("james-todos.data", data);
        setShared("james-todos.dirty", Date.now());
      }
    } else if (entry.kind === "note.delete" && entry.payload) {
      const { bucket, note, index } = entry.payload;
      const raw = shared("james-notes.data");
      const data = raw && typeof raw === "object" && !Array.isArray(raw) ? { ...raw } : {};
      const prev = data[bucket] && typeof data[bucket] === "object" ? data[bucket] : { notes: [] };
      const notes = Array.isArray(prev.notes) ? [...prev.notes] : [];
      if (note?.id && !notes.some((n) => n.id === note.id)) {
        const at = typeof index === "number" ? Math.max(0, Math.min(index, notes.length)) : notes.length;
        notes.splice(at, 0, note);
        data[bucket] = { ...prev, notes, active: note.id };
        setShared("james-notes.data", data);
      }
    }
    cx?.notify?.();
  }

  launchProjectLead(proj, cx, opts = {}) {
    if (!proj) return;
    const def = shared("james.defaultAgent");
    const rawLeadCli = (opts.cli ?? proj.defaultLeadCli ?? "").trim();
    const leadCliAlias = { antigravity: "agy" };
    const leadCli = leadCliAlias[rawLeadCli.toLowerCase()] || rawLeadCli;
    let baseArgv = leadCli ? [leadCli] : def?.run;
    if (!baseArgv?.length) {
      openOverlay({
        mod: "james-settings",
        kind: "dialog",
        width: 720,
        height: 580,
        props: { section: "default-agent" },
      });
      return;
    }
    const leadModel = opts.model === "__default__" ? "" : (opts.model ?? proj.defaultLeadModel ?? "").trim();
    const prompt = this.buildProjectLeadPrompt(proj);
    const useMem = shared("james.aiMemoryAvailable") === true && shared("james.useAiMemory") !== false;
    const rawFolder = proj.folders?.[0]?.path || (proj.machine ? "" : home());
    const folder = rawFolder
      ? rawFolder.startsWith("~/")
        ? `${home()}/${rawFolder.slice(2)}`
        : rawFolder === "~"
          ? home()
          : rawFolder
      : rawFolder;
    cx.spawn(async (spawnCx) => {
      const launch = await this.resolveLaunch(baseArgv, {
        model: leadModel,
        prompt,
        aiMemory: useMem,
      });
      const finalArgv = [
        "env",
        "JAMES_AGENT_ROLE=lead",
        `JAMES_PROJECT_ID=${proj.id}`,
        `JAMES_PROJECT_NAME=${proj.name}`,
        ...launch.argv,
      ];
      const openSpaces = spaces();
      const allProjects = shared("james.projects.v2")?.projects ?? [];
      const existing =
        openSpaces.find((s) => (proj.spaceIds ?? []).includes(s.id)) ??
        openSpaces.find((s) => spaceProjectId(s, allProjects) === proj.id);
      if (existing) {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: existing.id });
        const beforeTabs = tabIdsOf(existing.id);
        run("tab.new", {
          name: `Lead: ${proj.name}`.slice(0, 28),
          space: existing.id,
          focus: true,
          ...(folder ? { folder } : {}),
          argv: finalArgv,
          ...(launch.task ? { task: launch.task } : {}),
        });
        focusNewTabAfterLaunch(spawnCx, existing.id, beforeTabs, `Lead: ${proj.name}`.slice(0, 28));
      } else {
        this.queuePendingAttach(proj.id, folder, proj.machine ?? null, openSpaces.map((s) => s.id), spawnCx);
        this.pendingLaunchSpec = null;
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.new", {
          ...(folder ? { folder } : {}),
          name: proj.name,
          machine: proj.machine ?? "",
          tab: `Lead: ${proj.name}`.slice(0, 28),
          argv: finalArgv,
          ...(launch.task ? { task: launch.task } : {}),
        });
      }
      // Initialize lead ledger in background (non-blocking).
      const jhBin = `${home()}/.local/bin/james-herdr`;
      exec("env", ["JAMES_AGENT_ROLE=lead", jhBin, "--agent", "lead", "init", "--project", proj.id]).catch(() => null);
      spawnCx.notify();
    });
  }

  async handleProjectLaunchReq(req, cx) {
    if (!req || !req.projectId || req.at === this.lastProjectLaunchAt || req.at === shared("james.lastProjectLaunchAt")) {
      return;
    }
    this.lastProjectLaunchAt = req.at;
    setShared("james.lastProjectLaunchAt", req.at);
    setShared("james.projectLaunchReq", null);
    if (typeof req.at === "number" && Date.now() - req.at > 15000) return;
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = projects.find((p) => p.id === req.projectId);
    if (!proj) return;
    if (req.mode === "lead") {
      this.launchProjectLead(proj, cx, { cli: req.cli, model: req.model });
      return;
    }
    const rawFolder = req.folder || proj.folders?.[0]?.path || (proj.machine ? "" : home());
    const folder = !proj.machine
      ? rawFolder.startsWith("~/")
        ? `${home()}/${rawFolder.slice(2)}`
        : rawFolder === "~"
          ? home()
          : rawFolder
      : rawFolder;
    const openSpaces = spaces();
    const projSpaces = openSpaces.filter((s) => spaceProjectId(s, projects) === proj.id);
    const normFolder = normalizePath(folder, home());
    const existing =
      projSpaces.find((s) => normalizePath(s.folder || "", home()) === normFolder) ??
      projSpaces.find((s) => s.active) ??
      projSpaces[0] ??
      null;
    if (existing) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.select", { id: existing.id });
      const beforeTabs = tabIdsOf(existing.id);
      const tabArgs = {
        space: existing.id,
        focus: true,
        ...(folder ? { folder } : {}),
      };
      let tabName = "";
      if (req.mode === "agent" && req.argv?.length) {
        const prompt = req.useAutoPrompt ? this.buildProjectPrompt(proj) : "";
        const launch = await this.resolveLaunch(req.argv, { prompt });
        tabName = req.agentName || "Agent";
        tabArgs.name = tabName;
        tabArgs.argv = launch.argv;
        if (launch.task) tabArgs.task = launch.task;
      }
      run("tab.new", tabArgs);
      focusNewTabAfterLaunch(cx, existing.id, beforeTabs, tabName);
      return;
    }
    this.queuePendingAttach(proj.id, folder, proj.machine ?? null, openSpaces.map((s) => s.id), cx);
    this.pendingLaunchSpec = null;
    run("layout.select", { stack: "center-stage", child: "work" });
    const spaceArgs = {
      ...(folder ? { folder } : {}),
      focus: true,
      name: req.spaceName || proj.name,
      // Always explicit: without `machine`, space.new inherits the FOCUSED
      // space's machine (keys/clicks default) — a remote focused space made
      // local-project spaces land on the wrong machine and fail. "" = local.
      machine: proj.machine ?? "",
    };
    if (req.mode === "agent" && req.argv?.length) {
      const prompt = req.useAutoPrompt ? this.buildProjectPrompt(proj) : "";
      const launch = await this.resolveLaunch(req.argv, { prompt });
      spaceArgs.tab = req.agentName || "Agent";
      spaceArgs.argv = launch.argv;
      if (launch.task) spaceArgs.task = launch.task;
    }
    run("space.new", spaceArgs);
  }

  queuePendingAttach(projId, expectedFolder, machine, beforeIds, cx) {
    const token = Date.now() + Math.random();
    const entry = {
      token,
      projId,
      folder: normalizePath(expectedFolder, home()),
      machine: machine || null,
      beforeIds: new Set(beforeIds),
      at: Date.now(),
    };
    this.pendingAttaches.push(entry);
    cx.timer.after(10000, () => {
      const idx = this.pendingAttaches.findIndex((p) => p.token === token);
      if (idx >= 0) {
        const [expired] = this.pendingAttaches.splice(idx, 1);
        const candidates = spaces()
          .filter((s) => s?.id && !expired.beforeIds.has(s.id))
          .map((s) => s.folder || "(empty)");
        console.warn(
          `[better-sidebar] pendingAttach timed out after 10s for project ${projId} (folder=${expectedFolder || ""}, candidates=${JSON.stringify(candidates)})`
        );
      }
    });
  }

  tryResolvePendingAttach(spList, cx) {
    if (!this.pendingAttaches.length) return;
    // Unified 10s timeout and tolerant parent/child folder matching cover slow worktree/agent startup.
    const { matched, remaining } = resolvePendingAttaches(this.pendingAttaches, spList, home(), { tolerant: true });
    if (!matched.length) return;
    this.pendingAttaches = remaining;
    this.pendingLaunchSpec = null;
    const cur = shared("james.projects.v2") ?? { version: 2, projects: [] };
    const attachByProj = new Map();
    for (const { entry, space } of matched) {
      const list = attachByProj.get(entry.projId) ?? [];
      list.push(space.id);
      attachByProj.set(entry.projId, list);
    }
    const next = {
      version: 2,
      projects: (cur.projects ?? []).map((p) => {
        const { collapsed: _c, ...rest } = p;
        const addedIds = attachByProj.get(p.id);
        return addedIds
          ? { ...rest, spaceIds: [...new Set([...(p.spaceIds ?? []), ...addedIds])] }
          : rest;
      }),
    };
    setShared("james.projects.v2", next);
    const curPrefs = shared("james.projectPrefs") ?? { collapsed: {} };
    const nextCollapsed = { ...(curPrefs.collapsed ?? {}) };
    for (const projId of attachByProj.keys()) {
      nextCollapsed[projId] = false;
    }
    const nextPrefs = {
      ...curPrefs,
      collapsed: nextCollapsed,
    };
    setShared("james.projectPrefs", nextPrefs);
    const dir = `${home()}/.local/share/james-herdr`;
    cx.spawn(async () => {
      try {
        await Promise.all([
          writeJsonAtomic(`${dir}/projects.json`, next),
          writeJsonAtomic(`${dir}/project-prefs.json`, nextPrefs),
        ]);
      } catch {}
    });
  }

  launchCentralAgent(customPrompt = "", cx = null) {
    const def = shared("james.defaultAgent");
    if (!def?.run?.length) {
      openOverlay({
        mod: "james-settings",
        kind: "dialog",
        width: 720,
        height: 580,
        props: { section: "default-agent" },
      });
      return;
    }
    const centralDir = `${home()}/.local/share/james-herdr`;
    const existing = spaces().find(
      (s) => s.name === "Central" || (s.folder ?? "").replace(/\/+$/, "") === centralDir,
    );
    if (!customPrompt?.trim()) {
      const runningCentral = agents().find(
        (a) =>
          (existing && a.space === existing.id) ||
          (a.cwd ?? "").replace(/\/+$/, "") === centralDir,
      );
      if (runningCentral) {
        run("layout.select", { stack: "center-stage", child: "work" });
        if (runningCentral.space) run("space.select", { id: runningCentral.space });
        run("pane.focus", { terminal: runningCentral.address });
        return;
      }
      const existingTab = (existing?.tabs ?? []).find(
        (t) => t.name === "Central Agent" && !t.settled,
      );
      if (existing && existingTab) {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: existing.id });
        run("tab.select", { id: existingTab.id });
        return;
      }
    }

    const guidePath = `${centralDir}/HERDR_AGENT.md`;
    const baseTask =
      `You are the Central Workspace Agent for JamesHerdr (running in ${centralDir}, outside any project). ` +
      `Run \`jh --agent context\` for live workspace state and read ${guidePath} for full CLI access via \`jh\`.`;
    const fullTask = customPrompt?.trim() ? `${customPrompt.trim()}\n\n${baseTask}` : baseTask;
    cx.spawn(async (spawnCx) => {
      const launch = await this.resolveLaunch(def.run, { prompt: fullTask });
      const wrappedArgv = [
        "sh",
        "-c",
        'mkdir -p "$1" && cd "$1" && shift && exec "$@"',
        "_",
        centralDir,
        ...launch.argv,
      ];
      const openInSpace = (spaceId) => {
        run("layout.select", { stack: "center-stage", child: "work" });
        if (spaceId) run("space.select", { id: spaceId });
        const sid = spaceId || spaces().find((s) => s.active)?.id;
        const beforeTabs = sid ? tabIdsOf(sid) : new Set();
        run("tab.new", {
          name: "Central Agent",
          ...(spaceId ? { space: spaceId } : {}),
          focus: true,
          argv: wrappedArgv,
          ...(launch.task ? { task: launch.task } : {}),
        });
        if (sid) focusNewTabAfterLaunch(spawnCx, sid, beforeTabs, "Central Agent");
      };
      if (existing) {
        openInSpace(existing.id);
      } else {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.new", {
          folder: centralDir,
          name: "Central",
          machine: "",
          tab: "Central Agent",
          argv: wrappedArgv,
          ...(launch.task ? { task: launch.task } : {}),
        });
      }
      spawnCx.notify();
    });
  }

  pollCliBridge(cx) {
    // Re-entrancy guard: the 120ms attach polls can overlap a still-running
    // poll spawn; two concurrent spawns racing write-backs can clobber
    // external (CLI) writes. Defer instead of running concurrently.
    if (this.pollInFlight && Date.now() - (this.pollStartedAt || 0) < 10000) {
      cx.timer.after(250, (timerCx) => this.pollCliBridge(timerCx));
      return;
    }
    this.pollInFlight = false;
    const launchReq = shared("james.projectLaunchReq");
    if (launchReq && launchReq.at !== this.lastProjectLaunchAt) {
      this.handleProjectLaunchReq(launchReq, cx);
    }
    const dir = `${home()}/.local/share/james-herdr`;
    const spList = spaces();
    const paneList = panes();
    // If a CLI `space new --project ...` or Project `+` menu just created a space, auto-attach it!
    this.tryResolvePendingAttach(spList, cx);
    // Folder sweep: a space created directly in a project folder (dashboard,
    // new-menu, CLI without --project) belongs to that project — the same
    // folder-prefix membership notes/todos/runbook already use. Attach any
    // still-standalone space whose folder is inside a project's folder (and
    // whose machine matches the project's), so it opens inside the project
    // instead of lingering under standalone spaces.
    {
      const doc0 = shared("james.projects.v2");
      if (doc0?.projects?.length) {
        const assigned = new Set(doc0.projects.flatMap((p) => p.spaceIds ?? []));
        const expandFolder = (raw) => {
          if (!raw) return "";
          if (raw === "~") return home();
          if (raw.startsWith("~/")) return `${home()}/${raw.slice(2)}`;
          return raw;
        };
        const strip = (p) => String(p).replace(/\/+$/, "");
        let nextDoc = null;
        for (const s of spList) {
          if (assigned.has(s.id) || !s.folder) continue;
          const sf = strip(s.folder);
          let proj = doc0.projects.find((p) => {
            if ((p.machine ?? null) !== (s.machine ?? null)) return false;
            return (p.folders ?? []).some((f) => {
              const fp = strip(expandFolder(f.path || ""));
              return fp && (sf === fp || sf.startsWith(`${fp}/`));
            });
          });
          if (!proj) {
            proj = matchWorkerProjectForSpace(s, shared("james.workers") ?? [], doc0.projects, home());
          }
          if (!proj) continue;
          if (!nextDoc) {
            nextDoc = {
              version: 2,
              projects: doc0.projects.map((p) => ({ ...p, spaceIds: [...(p.spaceIds ?? [])] })),
            };
          }
          const tp = nextDoc.projects.find((p) => p.id === proj.id);
          if (tp && !tp.spaceIds.includes(s.id)) tp.spaceIds.push(s.id);
          assigned.add(s.id);
        }
        if (nextDoc) {
          setShared("james.projects.v2", nextDoc);
          cx.spawn(async () => {
            try {
              await writeJsonAtomic(`${dir}/projects.json`, nextDoc);
            } catch {}
          });
        }
      }
    }

    const agentList = agents();
    const stateObj = {
      updatedAt: Date.now(),
      autoPrompt: shared("james.autoPrompt") !== false,
      useAiMemory: shared("james.useAiMemory") !== false,
      spaces: spList.map((s) => {
        const tabIds = new Set((s.tabs ?? []).map((t) => t.id));
        const live = paneList.find((p) => tabIds.has(p.tab) && p.cwd)?.cwd || s.folder || "";
        // state.json folder must be the canonical SPACE folder (the CLI's note/
        // todo bucket), not a pane cwd that changes as the user cd's around.
        return { id: s.id, name: s.name, folder: s.folder || live, active: Boolean(s.active), machine: s.machine ?? null };
      }),
      agents: agentList.map((a) => ({
        address: a.address ?? "",
        space: a.space ?? "",
        name: a.title || a.name || a.kind || "Agent",
        status: a.status ?? "",
        cwd: a.cwd ?? "",
        kind: a.kind ?? "",
        machine: a.machine ?? null,
      })),
    };
    const stateStr = JSON.stringify({
      autoPrompt: stateObj.autoPrompt,
      useAiMemory: stateObj.useAiMemory,
      spaces: stateObj.spaces,
      agents: stateObj.agents,
    });
    const needStateWrite = stateStr !== this.lastStateRaw;
    if (needStateWrite) this.lastStateRaw = stateStr;

    const notesObj = shared("james-notes.data");
    const notesStr = notesObj && typeof notesObj === "object" && !Array.isArray(notesObj) ? JSON.stringify(notesObj, null, 2) : "";
    const needNotesWrite = Boolean(notesStr) && notesStr !== this.lastNotesShared;
    // NOTE: do not preset lastNotesShared/lastNotesDisk here. The spawn below
    // re-reads notes.json first and only writes shared state to disk when no
    // external (CLI) write landed since the last sync — presetting the disk
    // marker before writing used to clobber concurrent CLI note writes.

    const routinesArr = shared("james-routines.data");
    const routinesStr = Array.isArray(routinesArr) ? JSON.stringify(routinesArr, null, 2) : "";
    const needRoutinesWrite = Boolean(routinesStr) && routinesStr !== this.lastRoutinesShared;
    if (needRoutinesWrite) {
      this.lastRoutinesShared = routinesStr;
      this.lastRoutinesDisk = routinesStr;
    }

    const runbookObj = shared("james-runbook.custom");
    const runbookStr = runbookObj && typeof runbookObj === "object" && !Array.isArray(runbookObj) ? JSON.stringify(runbookObj, null, 2) : "";
    const needRunbookWrite = Boolean(runbookStr) && runbookStr !== this.lastRunbookShared;
    if (needRunbookWrite) {
      this.lastRunbookShared = runbookStr;
      this.lastRunbookDisk = runbookStr;
    }

    this.pollInFlight = true;
    this.pollStartedAt = Date.now();
    cx.spawn(async (spawnCx) => {
      try {
        // Read notes.json BEFORE any write-back: a CLI write since the last
        // sync wins over stale shared state and must never be overwritten.
        let skipNotesWrite = false;
        let changed = false;
        try {
          const notesRawEarly = await readTextFile(`${dir}/notes.json`);
          if (
            notesRawEarly &&
            notesRawEarly.trim() !== this.lastNotesDisk.trim() &&
            notesRawEarly.trim() !== notesStr.trim()
          ) {
            this.lastNotesDisk = notesRawEarly;
            const parsed = JSON.parse(notesRawEarly);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              this.lastNotesShared = JSON.stringify(parsed, null, 2);
              setShared("james-notes.data", parsed);
              changed = true;
              spawnCx.notify();
            }
            skipNotesWrite = true;
          }
        } catch {}
        if (needStateWrite) {
          await writeJsonAtomic(`${dir}/state.json`, stateObj);
        }
        if (needNotesWrite && !skipNotesWrite) {
          await writeJsonAtomic(`${dir}/notes.json`, notesObj);
          this.lastNotesShared = notesStr;
          this.lastNotesDisk = notesStr;
        }
        if (needRoutinesWrite) {
          await writeJsonAtomic(`${dir}/routines.json`, routinesArr);
        }
        if (needRunbookWrite) {
          await writeJsonAtomic(`${dir}/runbook.json`, runbookObj);
        }
        const [projRaw, projPrefsRaw, cfgRaw, notesRaw, routinesRaw, runbookRaw, workersRaw, eventsRaw, runsRaw, leadsRes, queueRes] = await Promise.all([
          readTextFile(`${dir}/projects.json`).catch(() => null),
          readTextFile(`${dir}/project-prefs.json`).catch(() => null),
          readTextFile(`${dir}/config.json`).catch(() => null),
          readTextFile(`${dir}/notes.json`).catch(() => null),
          readTextFile(`${dir}/routines.json`).catch(() => null),
          readTextFile(`${dir}/runbook.json`).catch(() => null),
          readTextFile(`${dir}/workers.json`).catch(() => null),
          readTextFile(`${dir}/events.jsonl`).catch(() => null),
          readTextFile(`${dir}/runs.json`).catch(() => null),
          exec("sh", [
            "-c",
            'd="$1/leads"; [ -d "$d" ] || exit 0; first=1; printf "{"; for f in "$d"/*/ledger.json; do [ -f "$f" ] || continue; k=$(basename "$(dirname "$f")"); [ $first -eq 0 ] && printf ","; first=0; printf "\"%s\":" "$k"; cat "$f"; done; printf "}"',
            "leads",
            dir,
          ]).catch(() => ({ code: 1, stdout: "" })),
          exec("sh", [
            "-c",
            'q="$1/cmd-queue.jsonl"; [ -s "$q" ] || exit 0; tmp="$q.$$"; mv "$q" "$tmp" 2>/dev/null || exit 0; cat "$tmp"; rm -f "$tmp"',
            "drain",
            dir,
          ]).catch(() => ({ code: 1, stdout: "" })),
        ]);
        if (workersRaw && workersRaw !== this.lastWorkersRaw) {
          this.lastWorkersRaw = workersRaw;
          try {
            const parsed = JSON.parse(workersRaw);
            if (Array.isArray(parsed?.workers)) {
              setShared("james.workers", parsed.workers);
              changed = true;
            }
          } catch {}
        }
        if (eventsRaw != null && eventsRaw !== this.lastEventsRaw) {
          const isInitial = this.lastEventsRaw === undefined;
          this.lastEventsRaw = eventsRaw;
          const inbox = parseEventInbox(eventsRaw);
          setShared("james.events.inbox", inbox);
          if (!this.seenInboxIds) this.seenInboxIds = new Set();
          if (isInitial) {
            for (const ev of inbox) this.seenInboxIds.add(ev.id);
          } else {
            const fresh = needsYouEvents(inbox).filter((ev) => !this.seenInboxIds.has(ev.id));
            for (const ev of fresh) this.seenInboxIds.add(ev.id);
            if (fresh.length > 0) {
              const first = fresh[0];
              const label = first.type === "worker_pergunta" ? "Worker question" : first.type === "worker_escalacao" ? "Worker escalation" : "Task failed";
              notify({
                title: fresh.length === 1 ? label : `${fresh.length} worker alerts`,
                body: `${first.runId || ""}${first.taskId ? "/" + first.taskId : ""}: ${first.summary || first.detail || ""}`.slice(0, 180),
              });
            }
          }
          changed = true;
        }
        if (runsRaw && runsRaw !== this.lastRunsRaw) {
          this.lastRunsRaw = runsRaw;
          try {
            const parsed = JSON.parse(runsRaw);
            if (Array.isArray(parsed?.runs)) {
              setShared("james.runs", parsed.runs);
              changed = true;
            }
          } catch {}
        }
        if (leadsRes?.code === 0 && leadsRes.stdout && leadsRes.stdout !== this.lastLeadsRaw) {
          this.lastLeadsRaw = leadsRes.stdout;
          try {
            const parsed = JSON.parse(leadsRes.stdout);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              setShared("james.leads", parsed);
              changed = true;
            }
          } catch {}
        }
        if (projPrefsRaw && projPrefsRaw !== this.lastProjectPrefsRaw) {
          this.lastProjectPrefsRaw = projPrefsRaw;
          try {
            const parsed = JSON.parse(projPrefsRaw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              const collapsed =
                parsed.collapsed && typeof parsed.collapsed === "object" && !Array.isArray(parsed.collapsed)
                  ? parsed.collapsed
                  : {};
              setShared("james.projectPrefs", { ...parsed, collapsed });
              changed = true;
            }
          } catch {}
        }
        if (projRaw && projRaw !== this.lastProjectsRaw) {
          this.lastProjectsRaw = projRaw;
          try {
            const parsed = JSON.parse(projRaw);
            if (parsed?.version === 2 && Array.isArray(parsed.projects)) {
              const { doc: cleaned, migrated, hadCollapsed } = stripProjectCollapsed(parsed);
              if (hadCollapsed) {
                const { prefs: nextPrefs, prefsChanged } = mergeMigratedPrefs(
                  shared("james.projectPrefs") ?? { collapsed: {} },
                  migrated,
                );
                // Persist prefs first so a failed write never loses collapsed state.
                if (prefsChanged || !projPrefsRaw) {
                  await writeJsonAtomic(`${dir}/project-prefs.json`, nextPrefs);
                  this.lastProjectPrefsRaw = JSON.stringify(nextPrefs, null, 2);
                }
                await writeJsonAtomic(`${dir}/projects.json`, cleaned);
                this.lastProjectsRaw = JSON.stringify(cleaned, null, 2);
                setShared("james.projectPrefs", nextPrefs);
              }
              setShared("james.projects.v2", cleaned);
              changed = true;
            }
          } catch {}
        }
        if (notesRaw && notesRaw.trim() !== this.lastNotesDisk.trim()) {
          this.lastNotesDisk = notesRaw;
          try {
            const parsed = JSON.parse(notesRaw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              this.lastNotesShared = JSON.stringify(parsed, null, 2);
              setShared("james-notes.data", parsed);
              changed = true;
            }
          } catch {}
        }
        if (routinesRaw && routinesRaw.trim() !== this.lastRoutinesDisk.trim()) {
          this.lastRoutinesDisk = routinesRaw;
          try {
            const parsed = JSON.parse(routinesRaw);
            if (Array.isArray(parsed)) {
              this.lastRoutinesShared = JSON.stringify(parsed, null, 2);
              setShared("james-routines.data", parsed);
              changed = true;
            }
          } catch {}
        }
        if (runbookRaw && runbookRaw.trim() !== this.lastRunbookDisk.trim()) {
          this.lastRunbookDisk = runbookRaw;
          try {
            const parsed = JSON.parse(runbookRaw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              this.lastRunbookShared = JSON.stringify(parsed, null, 2);
              setShared("james-runbook.custom", parsed);
              changed = true;
            }
          } catch {}
        }
        const curDoc = shared("james.projects.v2");
        if (
          !shared("james.sidebar.startupProjectsCollapsed") &&
          spList.length > 0 &&
          curDoc?.version === 2 &&
          Array.isArray(curDoc.projects)
        ) {
          const activeId = spList.find((s) => s.active)?.id ?? null;
          const curPrefs = shared("james.projectPrefs") ?? { collapsed: {} };
          const curMap =
            curPrefs.collapsed && typeof curPrefs.collapsed === "object" ? curPrefs.collapsed : {};
          const nextMap = { ...curMap };
          for (const p of curDoc.projects) {
            if (!Object.prototype.hasOwnProperty.call(nextMap, p.id)) {
              nextMap[p.id] = activeId ? !(p.spaceIds ?? []).includes(activeId) : true;
            }
          }
          setShared("james.projectPrefs", { ...curPrefs, collapsed: nextMap });
          setShared("james.sidebar.startupProjectsCollapsed", true);
          changed = true;
        }
        if (cfgRaw && cfgRaw !== this.lastConfigRaw) {
          this.lastConfigRaw = cfgRaw;
          try {
            const parsed = JSON.parse(cfgRaw);
            if (typeof parsed?.autoPrompt === "boolean") {
              setShared("james.autoPrompt", parsed.autoPrompt);
              changed = true;
            }
            if (typeof parsed?.useAiMemory === "boolean") {
              setShared("james.useAiMemory", parsed.useAiMemory);
              changed = true;
            }
          } catch {}
        }
        if (queueRes?.code === 0 && queueRes.stdout?.trim()) {
          for (const line of queueRes.stdout.split("\n")) {
            if (!line.trim()) continue;
            try {
              const cmd = JSON.parse(line);
              if (cmd.action === "space.new") {
                const projForNew = cmd.projectId
                  ? (shared("james.projects.v2")?.projects ?? []).find((p) => p.id === cmd.projectId)
                  : null;
                const rawFolder = cmd.folder || projForNew?.folders?.[0]?.path || "";
                const newFolder =
                  rawFolder === "~"
                    ? home()
                    : rawFolder.startsWith("~/")
                      ? `${home()}/${rawFolder.slice(2)}`
                      : rawFolder || home();
                if (cmd.projectId) {
                  this.queuePendingAttach(
                    cmd.projectId,
                    newFolder,
                    cmd.machine ?? projForNew?.machine ?? null,
                    spaces().map((s) => s.id),
                    spawnCx,
                  );
                }
                run("layout.select", { stack: "center-stage", child: "work" });
                // Open directly in the selected project: folder/machine fall
                // back to the project's, machine always explicit ("" = local)
                // so a remote focused space can't hijack the new space.
                run("space.new", {
                  folder: newFolder,
                  ...(cmd.name ? { name: cmd.name } : {}),
                  machine: cmd.machine ?? projForNew?.machine ?? "",
                });
              } else if (cmd.action === "space.select" && cmd.spaceId) {
                run("layout.select", { stack: "center-stage", child: "work" });
                run("space.select", { id: cmd.spaceId });
              } else if (cmd.action === "space.close" && cmd.spaceId) {
                run("space.close", { id: cmd.spaceId });
              } else if (cmd.action === "agent.launch") {
                if (cmd.central) {
                  this.launchCentralAgent(cmd.prompt || "", spawnCx);
                } else {
                  const def = shared("james.defaultAgent");
                  let baseArgv = cmd.cli ? [cmd.cli] : def?.run;
                  if (baseArgv?.length) {
                    const useMem =
                      typeof cmd.memory === "boolean"
                        ? cmd.memory
                        : shared("james.aiMemoryAvailable") === true && shared("james.useAiMemory") !== false;
                    const launch = await this.resolveLaunch(baseArgv, {
                      model: cmd.model || undefined,
                      prompt: cmd.prompt || "",
                      aiMemory: useMem,
                    });
                    let finalArgv = launch.argv;
                    if (cmd.env && typeof cmd.env === "object") {
                      const envPairs = Object.entries(cmd.env)
                        .filter(([k, v]) => /^[A-Z_][A-Z0-9_]*$/i.test(k) && v != null && String(v) !== "")
                        .map(([k, v]) => `${k}=${String(v)}`);
                      if (envPairs.length > 0) {
                        finalArgv = ["env", ...envPairs, ...finalArgv];
                      }
                    }
                    // Record the launched shell PID (preserved across exec) so reconcile can release ports on dead PID.
                    if (cmd.workerKey && /^[A-Za-z0-9_.:-]+$/.test(String(cmd.workerKey)) && finalArgv.length > 0) {
                      finalArgv = [
                        "sh",
                        "-c",
                        'wk="$1"; shift; jh_bin="${HOME}/.local/bin/james-herdr"; [ -x "$jh_bin" ] || jh_bin=jh; "$jh_bin" --agent agent workers --worker "$wk" --pid "$$" >/dev/null 2>&1 || true; exec "$@"',
                        "jh-worker",
                        String(cmd.workerKey),
                        ...finalArgv,
                      ];
                    }
                    const tabLabel = cmd.tabName || cmd.cli || def?.name || "Agent";
                    run("layout.select", { stack: "center-stage", child: "work" });
                    let targetSpaceId = cmd.spaceId || "";
                    const openSpaces = spaces();
                    if (targetSpaceId && !openSpaces.some((s) => s.id === targetSpaceId)) {
                      targetSpaceId = "";
                    }
                    // Prefer the worker's bound parentSpaceId when it is open and belongs to this project.
                    if (!targetSpaceId && cmd.parentSpaceId && openSpaces.some((s) => s.id === cmd.parentSpaceId)) {
                      const projectsList = shared("james.projects.v2")?.projects ?? [];
                      const p = cmd.projectId ? projectsList.find((pr) => pr.id === cmd.projectId) : null;
                      if (!p || (p.spaceIds || []).includes(cmd.parentSpaceId)) {
                        targetSpaceId = cmd.parentSpaceId;
                      }
                    }
                    if (!targetSpaceId && cmd.projectId) {
                      const projectsList = shared("james.projects.v2")?.projects ?? [];
                      const p = projectsList.find((pr) => pr.id === cmd.projectId);
                      const openById = p ? openSpaces.find((s) => (p.spaceIds || []).includes(s.id)) : null;
                      const expandFolder = (raw) => {
                        if (!raw) return "";
                        if (raw === "~") return home();
                        if (raw.startsWith("~/")) return `${home()}/${raw.slice(2)}`;
                        return raw;
                      };
                      const openByFolder = !openById && p
                        ? openSpaces.find((s) =>
                            (p.folders || []).some((f) => {
                              const fp = expandFolder(f.path);
                              return fp && (s.folder === fp || s.folder?.startsWith(fp + "/"));
                            }),
                          )
                        : null;
                      targetSpaceId = openById?.id || openByFolder?.id || "";
                    }
                    if (!targetSpaceId && (cmd.createSpace || cmd.projectId)) {
                      const projForLaunch = cmd.projectId
                        ? (shared("james.projects.v2")?.projects ?? []).find((pr) => pr.id === cmd.projectId)
                        : null;
                      const launchFolder = cmd.folder || cmd.worktreePath || cmd.cwd || home();
                      if (cmd.projectId) {
                        this.queuePendingAttach(
                          cmd.projectId,
                          launchFolder,
                          cmd.machine ?? projForLaunch?.machine ?? null,
                          openSpaces.map((s) => s.id),
                          spawnCx,
                        );
                      }
                      run("space.new", {
                        ...(cmd.projectName ? { name: cmd.projectName } : {}),
                        folder: launchFolder,
                        // Explicit machine: project-local launches must not
                        // inherit a remote focused space's machine.
                        machine: cmd.machine ?? projForLaunch?.machine ?? "",
                        tab: tabLabel,
                        focus: true,
                        argv: finalArgv,
                        ...(launch.task ? { task: launch.task } : {}),
                      });
                    } else {
                      const launchFolder = cmd.folder || cmd.worktreePath || cmd.cwd || "";
                      const sid = targetSpaceId || spaces().find((s) => s.active)?.id;
                      const beforeTabs = sid ? tabIdsOf(sid) : new Set();
                      run("tab.new", {
                        name: tabLabel,
                        ...(targetSpaceId ? { space: targetSpaceId } : {}),
                        focus: true,
                        ...(launchFolder ? { folder: launchFolder } : {}),
                        argv: finalArgv,
                        ...(launch.task ? { task: launch.task } : {}),
                      });
                      if (sid) focusNewTabAfterLaunch(spawnCx, sid, beforeTabs, tabLabel);
                    }
                  }
                }
              } else if (cmd.action === "agent.send" && cmd.address && cmd.message) {
                hc(["send", cmd.address, cmd.message]).catch(() => null);
              } else if (cmd.action === "agent.focus" && cmd.address) {
                run("layout.select", { stack: "center-stage", child: "work" });
                run("pane.focus", { terminal: cmd.address });
              } else if (cmd.action === "routine.run" && cmd.id) {
                const curR = shared("james-routines.data");
                if (Array.isArray(curR)) {
                  setShared(
                    "james-routines.data",
                    curR.map((r) => (r.id === cmd.id ? { ...r, enabled: true, nextRunAt: Date.now() - 1000 } : r)),
                  );
                  this.tickRoutines(spawnCx);
                }
              } else if (cmd.action === "routine.sync" && cmd.id) {
                const curR = shared("james-routines.data");
                const target = Array.isArray(curR) ? curR.find((r) => r.id === cmd.id) : null;
                if (target) {
                  syncOsRoutineFromBridge(target, !target.enabled || target.engine !== "os")
                    .then(({ backend }) => {
                      const latest = shared("james-routines.data");
                      if (Array.isArray(latest)) {
                        setShared(
                          "james-routines.data",
                          latest.map((r) => (r.id === target.id ? { ...r, osBackend: backend, osSyncError: "" } : r)),
                        );
                      }
                    })
                    .catch((err) => {
                      const latest = shared("james-routines.data");
                      if (Array.isArray(latest)) {
                        setShared(
                          "james-routines.data",
                          latest.map((r) =>
                            r.id === target.id
                              ? { ...r, osSyncError: String(err?.message || err || "OS sync failed").slice(0, 140) }
                              : r,
                          ),
                        );
                      }
                    });
                }
              } else if (cmd.action === "routine.remove" && cmd.id) {
                syncOsRoutineFromBridge(
                  { id: cmd.id, engine: cmd.engine || "os", machine: cmd.machine || null },
                  true,
                ).catch(() => null);
              } else if (cmd.action === "config.set" && cmd.key === "autoPrompt") {
                setShared("james.autoPrompt", Boolean(cmd.value));
                changed = true;
              } else if (cmd.action === "config.set" && cmd.key === "useAiMemory") {
                setShared("james.useAiMemory", Boolean(cmd.value));
                changed = true;
              } else if (cmd.action === "config.set" && cmd.key === "useRtk") {
                setShared("james.useRtk", Boolean(cmd.value));
                changed = true;
              }
            } catch {}
          }
        }
        if (changed) spawnCx.notify();
      } catch {}
      this.pollInFlight = false;
    });
  }

  tickRoutines(cx) {
    const raw = shared("james-routines.data");
    if (!Array.isArray(raw) || raw.length === 0) return;
    const now = Date.now();
    const due = raw.filter(
      (r) =>
        r.enabled &&
        r.engine !== "os" &&
        r.nextRunAt &&
        now >= r.nextRunAt &&
        !this.runningRoutines.has(r.id),
    );
    if (due.length === 0) return;

    const allSpaces = spaces();
    const allProjects = shared("james.projects.v2")?.projects ?? [];
    const updated = raw.map((r) =>
      due.some((d) => d.id === r.id) ? { ...r, nextRunAt: computeNextRoutineRun(r, now) } : r,
    );
    setShared("james-routines.data", updated);

    const patchRoutine = (id, patch) => {
      const cur = shared("james-routines.data");
      if (!Array.isArray(cur)) return;
      setShared(
        "james-routines.data",
        cur.map((x) => (x.id === id ? { ...x, ...patch } : x)),
      );
    };

    for (const r of due) {
      const sp = r.spaceId ? allSpaces.find((s) => s.id === r.spaceId) : null;
      const proj = r.projectId ? allProjects.find((p) => p.id === r.projectId) : null;
      const folder = r.cwd || sp?.folder || proj?.folders?.[0]?.path || undefined;
      if (r.mode === "terminal") {
        run("tab.new", {
          name: r.name,
          space: sp?.id,
          folder,
          argv: [
            "sh",
            "-c",
            'S="${SHELL:-bash}"; exec "$S" -ic \'eval "$1"; echo ""; exec "${SHELL:-bash}"\' _ "$1"',
            "_",
            r.cmd,
          ],
        });
        patchRoutine(r.id, { lastRunAt: now, lastStatus: "ok", runCount: (r.runCount || 0) + 1 });
      } else if (r.mode === "agent") {
        const def = shared("james.defaultAgent");
        const baseArgv = r.agentRun ?? def?.run;
        const m = (r.agentModel || "").trim();
        if (baseArgv?.length) {
          this.resolveLaunch(baseArgv, { model: m, prompt: r.cmd }).then((launch) => {
            run("tab.new", {
              name: r.name.slice(0, 28),
              space: sp?.id,
              folder,
              argv: launch.argv,
              ...(launch.task ? { task: launch.task } : {}),
            });
          });
          patchRoutine(r.id, { lastRunAt: now, lastStatus: "ok", runCount: (r.runCount || 0) + 1 });
        }
      } else {
        this.runningRoutines.add(r.id);
        cx.spawn(async (spawnCx) => {
          let status = "ok";
          let output = "";
          try {
            const opts = {};
            if (folder) opts.cwd = folder;
            if (r.machine) opts.on = r.machine;
            const res = await exec("sh", ["-c", r.cmd], Object.keys(opts).length ? opts : undefined);
            output = [res?.stdout, res?.stderr].filter(Boolean).join("\n").trim().slice(-1200);
            if (res && typeof res.code === "number" && res.code !== 0) status = "error";
          } catch (err) {
            status = "error";
            output = String(err?.message || err || "Failed").slice(-1200);
          } finally {
            this.runningRoutines.delete(r.id);
            patchRoutine(r.id, {
              lastRunAt: Date.now(),
              lastStatus: status,
              lastOutput: output,
              runCount: (r.runCount || 0) + 1,
            });
            if (status === "error") {
              notify({
                title: `Routines: ${r.name}`,
                body: output.split("\n")[0] || "Failed",
              });
            }
            spawnCx.notify();
          }
        });
      }
    }
  }

  pick(tab, cx) {
    this.tab = tab;
    localStorage.setItem("lists.tab", tab);
    cx.notify();
  }

  cockpitDock(t) {
    const centerActive = findNode(layout(), "center-stage")?.active;
    const ag = agents();
    const blockedCount = ag.filter((a) => a.status === "blocked").length;
    const globalTodoCount = ((shared("james-todos.data") ?? {})["__global__"] ?? []).filter(
      (x) => !x.done,
    ).length;
    const routinesList = Array.isArray(shared("james-routines.data"))
      ? shared("james-routines.data")
      : [];
    const failedRoutines = routinesList.filter((r) => r.enabled && r.lastStatus === "error").length;
    const activeRoutines = routinesList.filter((r) => r.enabled).length;

    const ghCache = shared("james-github.cache") ?? {};
    const ghIgnored = new Set(
      Array.isArray(shared("james-github.ignored")) ? shared("james-github.ignored") : [],
    );
    const ghMine = (Array.isArray(ghCache.mine) ? ghCache.mine : []).filter((p) => !ghIgnored.has(p.id));
    const ghReviews = (Array.isArray(ghCache.reviews) ? ghCache.reviews : []).filter(
      (p) => !ghIgnored.has(p.id),
    );
    const ghRepoCi = (Array.isArray(ghCache.repoCi) ? ghCache.repoCi : []).filter(
      (p) => !ghIgnored.has(p.id),
    );
    const ghFailing = [...ghMine, ...ghReviews, ...ghRepoCi].filter(
      (p) => (p.ciState ?? p.state) === "FAILURE" || (p.ciState ?? p.state) === "ERROR",
    ).length;
    const ghBadge = ghFailing > 0 ? ghFailing : ghReviews.length;
    const ghColor = ghFailing > 0 ? "#f14c4c" : t.accent;

    const dockItem = (pageId, iconPath, label, count, color) => {
      const active = centerActive === pageId;
      return h_flex()
        .id(`dock-${pageId}`)
        .flex_1()
        .min_w(0)
        .h(30)
        .rounded(6)
        .relative()
        .items_center()
        .justify_center()
        .cursor_pointer()
        .tooltip(label)
        .when(active, (e) => e.bg(t.selected))
        .hover((e) => e.bg(active ? t.selected : t.hover))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          // Dashboard/GitHub float as kept windows so the agent terminal stays visible.
          if (pageId === "dashboard-page" || pageId === "github-page") {
            openOverlay({
              kind: "window",
              key: `james-${pageId}`,
              keep: true,
              mod: pageId === "dashboard-page" ? "james-dashboard" : "james-github",
              width: 0.6,
              height: 0.75,
            });
            return;
          }
          run("layout.select", { stack: "center-stage", child: pageId });
        })
        .child(svg(iconPath).size(14).text_color(active ? t.accent : t.muted))
        .when(count > 0, (e) =>
          e.child(
            div()
              .absolute()
              .top(2)
              .right(3)
              .px(3)
              .min_w(13)
              .h(13)
              .flex()
              .items_center()
              .justify_center()
              .rounded(7)
              .bg(color ?? t.accent)
              .text_size(9)
              .font_weight(700)
              .text_color(t.accent_foreground ?? "#ffffff")
              .child(String(count > 99 ? "99+" : count)),
          ),
        );
    };

    return div()
      .px(8)
      .pt(4)
      .pb(2)
      .flex_none()
      .child(
        h_flex()
          .id("sidebar-cockpit-dock")
          .w_full()
          .h(32)
          .p(2)
          .gap(2)
          .items_center()
          .rounded(RADIUS.card)
          .border_1()
          .border_color(t.border)
          .bg(t.raised)
          .child(dockItem("todos-page", "mods/activity-bar/icons/todos.svg", "To-do (General)", globalTodoCount, t.accent))
          .child(dockItem("runbook-page", "mods/activity-bar/icons/runbook.svg", "Runbook (General)", 0, null))
          .child(dockItem("notes-page", "mods/activity-bar/icons/notes.svg", "Notes (General)", 0, null))
          .child(
            dockItem(
              "routines-page",
              "mods/activity-bar/icons/routines.svg",
              "Routines",
              failedRoutines > 0 ? failedRoutines : activeRoutines,
              failedRoutines > 0 ? "#f14c4c" : t.accent,
            ),
          )
          .child(dockItem("github-page", "mods/activity-bar/icons/github.svg", "GitHub", ghBadge, ghColor))
          .child(div().w(1).h(16).mx(1).flex_none().bg(t.border))
          .child(
            h_flex()
              .id("dock-central-agent")
              .flex_1()
              .min_w(0)
              .h(26)
              .rounded(6)
              .items_center()
              .justify_center()
              .cursor_pointer()
              .tooltip("Central Agent (Workspace) — pick harness & model")
              .hover((e) => e.bg(t.hover))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                // Central lives ONLY here (not in the space "+" menu): open
                // the chooser to pick harness + model for the local Central
                // space. `jh launch --central` still launches/focuses directly.
                openOverlay({
                  mod: "james-new-menu",
                  kind: "popup",
                  width: 320,
                  height: 560,
                  props: { central: true },
                });
              })
              .child(svg("mods/source-control/icons/sparkles.svg").size(14).text_color(t.accent)),
          ),
      );
  }

  getSessionPrefs() {
    return normalizeSessionPrefs(shared("james.projectPrefs")?.sessions);
  }

  saveSessionPrefs(nextSessionPrefs, cx) {
    const cur = shared("james.projectPrefs");
    const base = cur && typeof cur === "object" && !Array.isArray(cur) ? cur : { collapsed: {} };
    const nextDoc = { ...base, sessions: normalizeSessionPrefs(nextSessionPrefs) };
    setShared("james.projectPrefs", nextDoc);
    const dir = `${home()}/.local/share/james-herdr`;
    if (cx?.spawn) {
      cx.spawn(async () => {
        try {
          await writeJsonAtomic(`${dir}/project-prefs.json`, nextDoc);
        } catch {}
      });
    }
  }

  makeSessionActions(sessionPrefs, spList) {
    const projects = shared("james.projects.v2")?.projects ?? [];
    const resolveProjectId = (spaceId) => {
      if (!spaceId) return null;
      const byId = projects.find((p) => Array.isArray(p.spaceIds) && p.spaceIds.includes(spaceId));
      if (byId) return byId.id;
      const sp = spList.find((s) => s.id === spaceId);
      if (!sp?.folder) return null;
      const sf = normalizePath(sp.folder, home());
      const byFolder = projects.find((p) => {
        if ((p.machine ?? null) !== (sp.machine ?? null)) return false;
        return (p.folders ?? []).some((f) => {
          const fp = normalizePath(f.path || "", home());
          return fp && (sf === fp || sf.startsWith(`${fp}/`));
        });
      });
      return byFolder?.id ?? null;
    };

    return {
      prefs: sessionPrefs,
      onTogglePin: (id, cx) => {
        const next = togglePin(this.getSessionPrefs(), id);
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onSettle: (id, label, cx) => {
        const now = Date.now();
        const next = settleSession(this.getSessionPrefs(), id, { now, reason: "manual" });
        this.saveSessionPrefs(next, cx);
        // Dedupe 5s undo toast outside render so double clicks never stack toasts.
        const dedupeKey = `${id}:${Math.floor(now / 1500)}`;
        if (this._lastSettleUndoKey !== dedupeKey) {
          this._lastSettleUndoKey = dedupeKey;
          const { list } = pushUndoEntry(
            shared("james.undo"),
            { kind: "session.settle", label: `Settled ${label || id}`, payload: { id } },
            UNDO_TTL_MS,
            now,
          );
          setShared("james.undo", list);
          notify({
            title: `Settled ${label || "session"}`,
            body: "Press Ctrl+Z or Undo within 5s to restore.",
            action: { name: "better-sidebar.undo" },
          });
        }
        cx.notify();
      },
      onUnsettle: (id, cx) => {
        const next = unsettleSession(this.getSessionPrefs(), id);
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onSnooze: (id, preset, cx) => {
        const until = computeSnoozeTarget(preset, Date.now());
        const next = snoozeSession(this.getSessionPrefs(), id, until);
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onClearSnooze: (id, cx) => {
        const next = clearSnooze(this.getSessionPrefs(), id);
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onMarkUnread: (id, cx) => {
        const next = markUnread(this.getSessionPrefs(), id);
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onMarkRead: (id, cx) => {
        const next = markRead(this.getSessionPrefs(), id, Date.now());
        this.saveSessionPrefs(next, cx);
        cx.notify();
      },
      onFocusSession: (id, cx) => {
        const cur = this.getSessionPrefs();
        if (cur.unread[id]) {
          const next = markRead(cur, id, Date.now());
          this.saveSessionPrefs(next, cx);
        }
      },
      onNewInProject: (spaceId) => {
        const projId = resolveProjectId(spaceId);
        openOverlay({
          mod: "james-new-menu",
          kind: "popup",
          width: 360,
          height: 560,
          props: projId ? { projectId: projId } : { spaceId },
        });
      },
    };
  }

  deriveAllSessions(view, spList, sessionPrefs) {
    const projects = shared("james.projects.v2")?.projects ?? [];
    const homeDir = home();
    const projectById = new Map(projects.map((p) => [p.id, p]));
    const spaceById = new Map(spList.map((s) => [s.id, s]));

    const resolveProject = (spaceId, fallbackProjId = null) => {
      if (fallbackProjId && projectById.has(fallbackProjId)) return projectById.get(fallbackProjId);
      if (!spaceId) return null;
      const byId = projects.find((p) => Array.isArray(p.spaceIds) && p.spaceIds.includes(spaceId));
      if (byId) return byId;
      const sp = spaceById.get(spaceId);
      if (!sp?.folder) return null;
      const sf = normalizePath(sp.folder, homeDir);
      return (
        projects.find((p) => {
          if ((p.machine ?? null) !== (sp.machine ?? null)) return false;
          return (p.folders ?? []).some((f) => {
            const fp = normalizePath(f.path || "", homeDir);
            return fp && (sf === fp || sf.startsWith(`${fp}/`));
          });
        }) ?? null
      );
    };

    const fileWorkers = Array.isArray(shared("james.workers")) ? shared("james.workers") : [];
    const snapWorkers = Array.isArray(shared("james.snapshot.workers"))
      ? shared("james.snapshot.workers")
      : [];
    const workerSources = new Map();
    const addWorkerReading = (w, sourceTag) => {
      if (!w?.workerKey) return;
      const rec = workerSources.get(w.workerKey) ?? { meta: w, readings: [] };
      rec.meta = { ...rec.meta, ...w };
      const ts = Number(w.updatedAtMs) || (w.updatedAt ? Date.parse(w.updatedAt) || 0 : 0);
      rec.readings.push({
        source: "worker",
        rawStatus: w.workerStatus || "working",
        updatedAt: ts,
        since: ts,
        detail: [w.lastError, w.statusReason, w.role, sourceTag].filter(Boolean).join(" "),
      });
      workerSources.set(w.workerKey, rec);
    };
    for (const w of fileWorkers) addWorkerReading(w, "workers.json");
    for (const w of snapWorkers) addWorkerReading(w, "snapshot");

    const harnessSnap = shared("james.snapshot.harness") ?? null;
    const harnessTs = harnessSnap?.updatedAt ? Date.parse(harnessSnap.updatedAt) || 0 : 0;

    const derivedStates = new Map();
    const entries = [];
    const claimedWorkers = new Set();

    for (const a of view.model) {
      const aSince = this.agents.since(a);
      const isForceUnread = Boolean(sessionPrefs.unread[a.address]);
      const isSeen = Boolean(a.focused || (sessionPrefs.seenAt[a.address] || 0) >= aSince);
      const readings = [
        {
          source: "agent",
          rawStatus: a.status,
          updatedAt: aSince,
          since: aSince,
          detail: a.title || "",
          seen: isSeen,
          forceUnread: isForceUnread,
        },
      ];
      // Attach matching worker readings if this agent owns a worker address.
      for (const [wkKey, rec] of workerSources.entries()) {
        const w = rec.meta;
        if ((w.address && w.address === a.address) || (w.paneAddress && w.paneAddress === a.address)) {
          claimedWorkers.add(wkKey);
          for (const r of rec.readings) readings.push(r);
        }
      }
      // Attach coordinator harness snapshot when it explicitly targets this agent/space.
      if (
        harnessSnap &&
        harnessSnap.status &&
        ((harnessSnap.address && harnessSnap.address === a.address) ||
          (harnessSnap.spaceId && harnessSnap.spaceId === a.space && a.focused))
      ) {
        readings.push({
          source: "harness",
          rawStatus: harnessSnap.status,
          updatedAt: harnessTs,
          since: harnessTs,
          detail: harnessSnap.reason || "",
          seen: isSeen,
          forceUnread: isForceUnread,
        });
      }

      const derived = deriveSessionState(readings, { seen: isSeen, forceUnread: isForceUnread });
      derivedStates.set(a.address, derived);

      const proj = resolveProject(a.space);
      const sp = spaceById.get(a.space);
      entries.push({
        id: a.address,
        kind: "agent",
        agent: a,
        address: a.address,
        paneId: a.pane,
        spaceId: a.space,
        tabId: a.tab,
        focused: Boolean(a.focused),
        projectId: proj?.id ?? null,
        projectName: proj?.name ?? sp?.name ?? a.space_name ?? "",
        title: this.agents.rowName(a, view.label(a)),
        state: derived.state,
        since: derived.since || aSince,
        conflict: derived.conflict,
      });
    }

    // Delegated workers without a matching live agent row in agents().
    for (const [wkKey, rec] of workerSources.entries()) {
      if (claimedWorkers.has(wkKey)) continue;
      const w = rec.meta;
      const wkStatus = String(w?.workerStatus || "").toLowerCase();
      if (wkStatus === "cleaned" || wkStatus === "discarded") continue;
      const wkId = `wk:${wkKey}`;
      const isForceUnread = Boolean(sessionPrefs.unread[wkId]);
      const wkTs = Number(w.updatedAtMs) || (w.updatedAt ? Date.parse(w.updatedAt) || 0 : 0);
      const isSeen = Boolean((sessionPrefs.seenAt[wkId] || 0) >= wkTs && wkTs > 0);
      const derived = deriveSessionState(rec.readings, { seen: isSeen, forceUnread: isForceUnread });
      let proj = resolveProject(w.spaceId, w.projectId);
      if (!proj && w.spaceId && spaceById.has(w.spaceId)) {
        proj = matchWorkerProjectForSpace(spaceById.get(w.spaceId), [w], projects, homeDir);
      }
      entries.push({
        id: wkId,
        kind: "worker",
        workerKey: wkKey,
        workerStatus: w.workerStatus || "",
        address: w.address || w.paneAddress || "",
        paneId: null,
        spaceId: w.spaceId || null,
        tabId: null,
        focused: false,
        projectId: proj?.id ?? w.projectId ?? null,
        projectName: proj?.name ?? "",
        title: w.role ? `${w.role} · ${wkKey}` : wkKey,
        state: derived.state,
        since: derived.since,
        conflict: derived.conflict,
      });
    }

    // Unresolved orchestration events (worker_pergunta, worker_escalacao, task_falhou)
    // flow directly into the unified "Needs you" inbox without duplicating state.
    const inboxAlerts = needsYouEvents(shared("james.events.inbox") ?? []);
    for (const ev of inboxAlerts) {
      const proj = resolveProject(ev.spaceId, ev.projectId);
      const state =
        ev.type === "worker_pergunta"
          ? SESSION_STATES.AWAITING_INPUT
          : SESSION_STATES.ERROR;
      entries.push({
        id: `ev:${ev.id}`,
        kind: "event",
        eventId: ev.id,
        eventType: ev.type,
        runId: ev.runId || "",
        taskId: ev.taskId || "",
        address: ev.address || "",
        paneId: null,
        spaceId: ev.spaceId || null,
        tabId: null,
        focused: false,
        projectId: proj?.id ?? ev.projectId ?? null,
        projectName: proj?.name ?? (ev.runId || ""),
        title: ev.summary || ev.detail || ev.type,
        state,
        since: Number(ev.ts) || 0,
        conflict: null,
      });
    }

    const conflicts = entries
      .filter((e) => e.conflict)
      .map((e) => ({ id: e.id, title: e.title, ...e.conflict }));

    // Filter out settled sessions from Needs You (reconcile auto-unsettles if live work arrives).
    const activeEntries = entries.filter((e) => !sessionPrefs.settled[e.id]);

    return {
      derivedStates,
      entries,
      needsYou: buildNeedsYouItems(activeEntries, {
        now: view.now,
        snoozedUntil: sessionPrefs.snoozed,
      }),
      conflicts,
    };
  }

  focusNeedsYouItem(item, cx) {
    if (!item) return;
    if (item.projectId && shared("james.projectPrefs")?.collapsed?.[item.projectId]) {
      this.spaces.toggleProjectCollapse(item.projectId, cx);
    }
    if (item.spaceId && this.spaces.collapsedSpaces.has(item.spaceId)) {
      this.spaces.toggleSpaceCollapse(item.spaceId, cx);
    }
    if (item.paneId) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("pane.focus", { pane: item.paneId });
      return;
    }
    if (item.address) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("pane.focus", { terminal: item.address });
      return;
    }
    if (item.spaceId) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.select", { id: item.spaceId });
      if (item.tabId) run("tab.select", { id: item.tabId });
      return;
    }
    if (item.kind === "worker" || item.kind === "event") {
      run("layout.select", { stack: "right-panel", child: "tasks-panel" });
    }
  }

  toggleQuickSearch(cx) {
    this.quickNewOpen = false;
    this.searchOpen = !this.searchOpen;
    this.searchIdx = 0;
    if (this.searchOpen) {
      this.searchInput.set_value("");
      this.searchInput.focus();
    }
    cx.notify();
  }

  toggleQuickNew(cx) {
    this.searchOpen = false;
    this.quickNewOpen = !this.quickNewOpen;
    if (this.quickNewOpen) this.quickNewFocus.focus();
    cx.notify();
  }

  jumpNextNeedsYou(cx) {
    const list = this.lastNeedsYou;
    if (!Array.isArray(list) || list.length === 0) return;
    const item = list[this.needsYouCursor % list.length];
    this.needsYouCursor = (this.needsYouCursor + 1) % list.length;
    this.focusNeedsYouItem(item, cx);
    cx.notify();
  }

  quickSearchCommands(cx) {
    return [
      {
        id: "next-needs-you",
        title: "Jump to next Needs you",
        shortcut: "Alt+N",
        words: "inbox attention queue next",
        run: () => this.jumpNextNeedsYou(cx),
      },
      {
        id: "quick-new",
        title: "New session in project…",
        shortcut: "Alt+Shift+N",
        words: "new session agent terminal project",
        run: () => this.toggleQuickNew(cx),
      },
      {
        id: "undo",
        title: "Undo last action",
        shortcut: "Ctrl+Z",
        words: "undo restore settle",
        run: () => this.performUndo(cx),
      },
      {
        id: "settings",
        title: "Sidebar Settings",
        shortcut: "Ctrl+,",
        words: "settings preferences theme",
        run: () => run("app.settings"),
      },
    ];
  }

  quickSearchBox(t, entries, cx) {
    if (!this.searchOpen) return null;
    const projects = shared("james.projects.v2")?.projects ?? [];
    const results = filterQuickSearch(this.searchInput.value(), {
      sessions: entries,
      projects,
      commands: this.quickSearchCommands(cx),
    });
    const clampedIdx = results.length ? Math.max(0, Math.min(this.searchIdx, results.length - 1)) : 0;
    const activate = (res, acx) => {
      if (!res) return;
      this.searchOpen = false;
      if (res.kind === "session") {
        this.focusNeedsYouItem(res.item, acx);
      } else if (res.kind === "project") {
        openOverlay({
          mod: "james-new-menu",
          kind: "popup",
          width: 360,
          height: 560,
          props: { projectId: res.item.id },
        });
      } else if (res.kind === "command") {
        res.item.run?.();
      }
      acx.notify();
    };

    return v_flex()
      .id("sidebar-quick-search")
      .mx(8)
      .mb(6)
      .p(4)
      .gap(2)
      .rounded(RADIUS.popover)
      .border_1()
      .border_color(t.accent)
      .bg(t.popover)
      .flex_none()
      .on_key_down((e, kcx) => {
        if (e.key === "escape") {
          kcx.stop_propagation();
          this.searchOpen = false;
          kcx.notify();
        } else if (e.key === "down") {
          kcx.stop_propagation();
          if (results.length) this.searchIdx = (clampedIdx + 1) % results.length;
          kcx.notify();
        } else if (e.key === "up") {
          kcx.stop_propagation();
          if (results.length) this.searchIdx = (clampedIdx - 1 + results.length) % results.length;
          kcx.notify();
        } else if (e.key === "enter") {
          kcx.stop_propagation();
          activate(results[clampedIdx], kcx);
        }
      })
      .child(
        Input.new(this.searchInput)
          .h(26)
          .px(8)
          .rounded(RADIUS.control)
          .bg(t.background)
          .text_size(TEXT.small)
          .text_color(t.foreground),
      )
      .children(
        results.map((r, i) => {
          const active = i === clampedIdx;
          const color = r.kind === "session" ? stateColor(t, r.state) : t.accent;
          const meta = r.kind === "session" ? stateMeta(r.state) : null;
          return h_flex()
            .id(`qs-${r.id}`)
            .h(26)
            .px(6)
            .gap(6)
            .rounded(RADIUS.control)
            .items_center()
            .cursor_pointer()
            .when(active, (el) => el.bg(t.selected))
            .hover((s) => s.bg(t.hover))
            .on_click((_e, ccx) => {
              ccx.stop_propagation();
              activate(r, ccx);
            })
            .child(
              h_flex()
                .w(16)
                .flex_none()
                .items_center()
                .justify_center()
                .text_size(TEXT.caption)
                .font_bold()
                .text_color(color)
                .child(r.kind === "session" ? (meta?.glyph || "·") : r.kind === "project" ? "▸" : "⌘"),
            )
            .child(
              div()
                .flex_1()
                .min_w(0)
                .truncate()
                .text_size(TEXT.small)
                .text_color(t.foreground)
                .child(r.title),
            )
            .when(Boolean(r.subtitle), (el) =>
              el.child(
                div()
                  .flex_none()
                  .max_w(80)
                  .truncate()
                  .text_size(TEXT.caption)
                  .text_color(t.dim)
                  .child(r.subtitle),
              ),
            );
        }),
      );
  }

  quickNewBox(t) {
    if (!this.quickNewOpen) return null;
    const projects = shared("james.projects.v2")?.projects ?? [];
    const launchProject = (p, kcx) => {
      this.quickNewOpen = false;
      openOverlay({
        mod: "james-new-menu",
        kind: "popup",
        width: 360,
        height: 560,
        props: { projectId: p.id },
      });
      kcx.notify();
    };

    return v_flex()
      .id("sidebar-quick-new")
      .mx(8)
      .mb(6)
      .p(4)
      .gap(2)
      .rounded(RADIUS.popover)
      .border_1()
      .border_color(t.accent)
      .bg(t.popover)
      .flex_none()
      .track_focus(this.quickNewFocus)
      .on_key_down((e, kcx) => {
        if (e.key === "escape") {
          kcx.stop_propagation();
          this.quickNewOpen = false;
          kcx.notify();
          return;
        }
        const hit = matchProjectHotkey(e.key, projects);
        if (hit) {
          kcx.stop_propagation();
          launchProject(hit, kcx);
        }
      })
      .child(
        div()
          .px(6)
          .py(2)
          .text_size(TEXT.caption)
          .font_semibold()
          .text_color(t.accent)
          .child("New session — press 1–9 or initial (Esc)"),
      )
      .children(
        projects.slice(0, 9).map((p, i) =>
          h_flex()
            .id(`qn-${p.id}`)
            .h(24)
            .px(6)
            .gap(6)
            .rounded(RADIUS.control)
            .items_center()
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_click((_e, ccx) => {
              ccx.stop_propagation();
              launchProject(p, ccx);
            })
            .child(Badge(i + 1))
            .child(
              div()
                .flex_1()
                .min_w(0)
                .truncate()
                .text_size(TEXT.small)
                .text_color(t.foreground)
                .child(p.name),
            ),
        ),
      );
  }

  needsYouSection(items, t, now, narrowMeta = false) {
    if (!Array.isArray(items) || items.length === 0) return [];
    const topState = items[0].state;
    const accentColor = stateColor(t, topState);
    const header = h_flex()
      .id("needs-you-header")
      .h(26)
      .flex_none()
      .px(8)
      .gap(6)
      .items_center()
      .child(
        div()
          .text_size(TEXT.caption)
          .font_semibold()
          .text_color(accentColor)
          .child("Needs you"),
      )
      .child(Badge(items.length))
      .child(div().flex_1());

    const rows = items.map((item) => {
      const meta = stateMeta(item.state);
      const color = stateColor(t, item.state);
      const badgeBg = color.startsWith("#") && color.length === 7 ? `${color}26` : t.selected;
      const waitText = item.since > 0 ? formatRelativeWait(now - item.since) : "";
      const indicator =
        item.state === SESSION_STATES.READY
          ? h_flex().w(16).flex_none().items_center().justify_center().child(div().size(7).rounded(4).bg(color))
          : div()
              .size(16)
              .flex_none()
              .rounded(RADIUS.small)
              .bg(badgeBg)
              .text_size(TEXT.avatar)
              .font_bold()
              .text_color(color)
              .flex()
              .items_center()
              .justify_center()
              .child(meta.glyph || "!");

      return h_flex()
        .id(`needs-you-${item.id}`)
        .h(28)
        .flex_none()
        .px(8)
        .gap(7)
        .rounded(RADIUS.row)
        .items_center()
        .cursor_pointer()
        .tooltip(`${meta.label}${item.projectName ? ` · ${item.projectName}` : ""}`)
        .hover((s) => s.bg(t.hover))
        .on_click((_e, cx) => {
          cx.stop_propagation();
          this.focusNeedsYouItem(item, cx);
        })
        .child(indicator)
        .child(
          div()
            .flex_1()
            .min_w(0)
            .truncate()
            .font_semibold()
            .text_size(TEXT.small)
            .text_color(t.foreground)
            .child(item.title || item.id),
        )
        .when(!narrowMeta && Boolean(item.projectName), (el) =>
          el.child(
            div()
              .max_w(72)
              .flex_none()
              .truncate()
              .text_size(TEXT.caption)
              .text_color(t.dim)
              .child(item.projectName),
          ),
        )
        .when(!narrowMeta && Boolean(waitText), (el) =>
          el.child(
            div()
              .flex_none()
              .text_size(TEXT.caption)
              .text_color(t.dim)
              .child(waitText),
          ),
        )
        .when(item.kind === "event" && Boolean(item.eventId), (el) =>
          el.child(
            div()
              .id(`needs-you-dismiss-${item.eventId}`)
              .size(16)
              .flex_none()
              .rounded(RADIUS.small)
              .flex()
              .items_center()
              .justify_center()
              .text_size(TEXT.caption)
              .text_color(t.dim)
              .hover((s) => s.bg(t.selected).text_color(t.foreground))
              .tooltip("Dismiss event")
              .on_click((_e, dcx) => {
                dcx.stop_propagation();
                const jhBin = `${home()}/.local/bin/james-herdr`;
                const evId = item.eventId;
                dcx.spawn(async () => {
                  await exec(jhBin, ["--agent", "events", "resolve", evId, "--reason", "dismissed"]).catch(() => null);
                  const cur = shared("james.events.inbox");
                  if (Array.isArray(cur)) {
                    setShared("james.events.inbox", cur.filter((x) => x.id !== evId));
                  }
                });
              })
              .child("×"),
          ),
        );
    });

    return [
      v_flex()
        .id("needs-you-section")
        .flex_none()
        .pb(8)
        .mb(8)
        .border_b(1)
        .border_color(t.border)
        .gap(2)
        .child(header)
        .children(rows),
    ];
  }

  projectMonogram(name) {
    const raw = String(name || "").trim();
    if (!raw) return "?";
    const parts = raw.split(/[\s\-_/.]+/).filter(Boolean);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
    const camel = raw.match(/[A-Z]/g);
    if (camel && camel.length >= 2) return (camel[0] + camel[1]).toUpperCase();
    return raw.slice(0, 2).toUpperCase();
  }

  renderCollapsedRail(t, cx) {
    const allProjects = shared("james.projects.v2")?.projects ?? [];
    const spList = spaces();
    const allAgents = agents();
    const activeSpace = spList.find((s) => s.active);

    const railBtn = (id, tip, content, onClick, opts = {}) =>
      h_flex()
        .id(id)
        .w(30)
        .h(30)
        .flex_none()
        .relative()
        .rounded(0)
        .items_center()
        .justify_center()
        .cursor_pointer()
        .when(Boolean(opts.bg), (el) => el.bg(opts.bg))
        .when(Boolean(opts.border), (el) => el.border_1().border_color(opts.border))
        .hover((s) => s.bg(opts.hoverBg ?? t.hover))
        .tooltip(tip)
        .on_mouse_down("left", (_e, c) => c.stop_propagation())
        .on_click((_e, c) => {
          c.stop_propagation();
          onClick(c);
        })
        .child(content);

    const projectItems = allProjects.map((p) => {
      const pSpaces = spList.filter((s) => spaceProjectId(s, allProjects) === p.id);
      const pSpaceIds = new Set(pSpaces.map((s) => s.id));
      const pAgents = allAgents.filter((a) => pSpaceIds.has(a.space));
      const pTabs = pSpaces.flatMap((s) => (s.tabs ?? []).map((tb) => ({ tab: tb, space: s })));
      const isActive = Boolean(activeSpace && pSpaceIds.has(activeSpace.id));
      const hasSessions = pSpaces.length > 0;
      const isBlocked = pAgents.some((a) => a.status === "blocked");
      const isWorking = pAgents.some((a) => a.status === "working");
      const isDone = pAgents.some((a) => a.status === "done");
      const mono = this.projectMonogram(p.name);
      const tip = hasSessions
        ? `${p.name} · ${pAgents.length || pTabs.length} ${(pAgents.length || pTabs.length) === 1 ? "session" : "sessions"}`
        : `${p.name} · Click to launch`;

      const statusBadge = isBlocked
        ? div().absolute().top(-2).right(-2).size(7).rounded(0).bg(t.blocked ?? "#f14c4c").border_1().border_color(t.chrome)
        : isWorking
          ? div().absolute().top(-2).right(-2).size(7).rounded(0).bg(t.working ?? t.accent).border_1().border_color(t.chrome)
          : isDone
            ? div().absolute().top(-2).right(-2).size(6).rounded(0).bg(t.done ?? t.ansi2 ?? t.accent).border_1().border_color(t.chrome)
            : null;

      return h_flex()
        .id(`rail-proj-wrap-${p.id}`)
        .w_full()
        .h(32)
        .relative()
        .flex_none()
        .items_center()
        .justify_center()
        .when(isActive, (el) =>
          el.child(
            div()
              .absolute()
              .left(0)
              .top(5)
              .w(2.5)
              .h(22)
              .rounded(0)
              .bg(t.accent),
          ),
        )
        .child(
          h_flex()
            .id(`rail-proj-${p.id}`)
            .w(30)
            .h(30)
            .relative()
            .rounded(0)
            .items_center()
            .justify_center()
            .cursor_pointer()
            .border_1()
            .border_color(isActive ? t.accent : hasSessions ? t.border : t.chrome)
            .when(isActive, (el) => el.bg(t.selected))
            .when(!isActive && hasSessions, (el) => el.bg(t.raised))
            .hover((s) => s.bg(isActive ? t.selected : t.hover).border_color(isActive ? t.accent : t.border))
            .tooltip(tip)
            .on_mouse_down("left", (_e, c) => c.stop_propagation())
            .on_click((_e, c) => {
              c.stop_propagation();
              if (!hasSessions) {
                openOverlay({
                  mod: "james-new-menu",
                  kind: "popup",
                  width: 360,
                  height: 560,
                  props: { projectId: p.id },
                });
                return;
              }
              run("layout.select", { stack: "center-stage", child: "work" });
              if (!isActive) {
                run("space.select", { id: pSpaces[0].id });
              } else if (pTabs.length > 1) {
                const curIdx = pTabs.findIndex((x) => x.space.active && x.tab.active);
                const next = pTabs[(curIdx + 1) % pTabs.length];
                if (!next.space.active) run("space.select", { id: next.space.id });
                run("tab.select", { id: next.tab.id });
              }
            })
            .child(
              div()
                .text_size(11)
                .when(isActive, (el) => el.font_bold().text_color(t.foreground))
                .when(!isActive && hasSessions, (el) => el.font_semibold().text_color(t.foreground))
                .when(!isActive && !hasSessions, (el) => el.font_medium().text_color(t.dim))
                .child(mono),
            )
            .when(Boolean(statusBadge), (el) => el.child(statusBadge)),
        );
    });

    return v_flex()
      .id("better-sidebar-rail")
      .flex_1()
      .min_h(0)
      .w_full()
      .py(6)
      .gap(4)
      .items_center()
      .child(
        v_flex()
          .id("rail-projects-scroll")
          .flex_1()
          .min_h(0)
          .w_full()
          .gap(4)
          .items_center()
          .overflow_y_scrollbar()
          .children(projectItems)
          .child(
            railBtn(
              "rail-new-project",
              "New Project",
              svg("mods/better-sidebar/icons/plus.svg").size(13).text_color(t.dim),
              () => this.spaces.openProjectSettings("", null),
            ),
          ),
      )
      .child(div().w(20).h(1).my(2).flex_none().bg(t.border))
      .child(
        railBtn(
          "rail-central-agent",
          "Central Agent",
          svg("mods/source-control/icons/sparkles.svg").size(14).text_color(t.accent),
          () =>
            openOverlay({
              mod: "james-new-menu",
              kind: "popup",
              width: 320,
              height: 560,
              props: { central: true },
            }),
        ),
      )
      .child(
        railBtn(
          "rail-github",
          "GitHub PRs & CI",
          svg("mods/activity-bar/icons/github.svg").size(14).text_color(t.muted),
          () =>
            openOverlay({
              kind: "window",
              key: "james-github-page",
              keep: true,
              mod: "james-github",
              width: 0.6,
              height: 0.75,
            }),
        ),
      )
      .child(
        railBtn(
          "rail-picker",
          "Quick Picker",
          svg("mods/workspace-chrome/search.svg").size(14).text_color(t.muted),
          () => run("mod.open", { name: "picker" }),
        ),
      );
  }

  render(cx) {
    if (!checking()) {
      if (!this._spaceTrackingQueued) {
        this._spaceTrackingQueued = true;
        cx.timer.after(0, (timerCx) => this.syncSpaceTracking(timerCx));
      }
      if (this.pendingAttaches.length > 0 && !this._pendingAttachQueued) {
        this._pendingAttachQueued = true;
        cx.timer.after(0, (timerCx) => {
          this._pendingAttachQueued = false;
          this.tryResolvePendingAttach(spaces(), timerCx);
        });
      }
      const req = shared("james.projectLaunchReq");
      if (req && req.at !== this.lastProjectLaunchAt) {
        cx.timer.after(0, (timerCx) => this.handleProjectLaunchReq(req, timerCx));
      }
    }
    const t = theme();
    const collapsed = this.spaces.collapsed();
    const root = v_flex()
      .id("better-sidebar-lists")
      .size_full()
      .min_h(0)
      .bg(t.chrome)
      .text_size(TEXT.body)
      .on_size_change((size, cx) => this.spaces.resized(size, cx));
    this.spaces.under = null;
    this.spaces.quiet = null;
    this.spaces.above = null;
    this.spaces.projectTop = null;
    this.spaces.projectExtra = null;
    this.spaces.projectSummary = null;
    if (collapsed) {
      return root.child(this.renderCollapsedRail(t, cx));
    }
    if (!this.spaces.settings.combined)
      return root
        .child(
          v_flex()
            .flex_1()
            .min_h(0)
            .child(this.spaces.header(t, false))
            .child(this.spaces.body(t, false)),
        )
        .child(v_flex().flex_1().min_h(0).child(this.agents.render()));

    const view = this.agents.readView();
    const spList = spaces();
    const sessionPrefs = this.getSessionPrefs();
    const { derivedStates, entries, needsYou, conflicts } = this.deriveAllSessions(
      view,
      spList,
      sessionPrefs,
    );
    view.derivedStates = derivedStates;
    view.narrowMeta = this.spaces.narrowMeta();
    view.sessionActions = this.makeSessionActions(sessionPrefs, spList);
    this.lastNeedsYou = needsYou;
    this.lastEntries = entries;
    if (!checking()) {
      const sig = JSON.stringify(conflicts);
      if (sig !== this._lastConflictSig) {
        this._lastConflictSig = sig;
        if (conflicts.length > 0) {
          console.warn("[better-sidebar] session state conflicts:", sig);
        }
        cx.timer.after(0, () => setShared("james.sidebar.stateConflicts", conflicts));
      }
      const autoSettleDays = Number(this.spaces.settings.auto_settle_days ?? 3);
      const focusedId = focused()?.agent ?? null;
      const reconciled = reconcileSessionLifecycle(sessionPrefs, entries, {
        now: view.now,
        autoSettleDays,
        focusedId,
      });
      if (reconciled.changed && !this._reconcileQueued) {
        this._reconcileQueued = true;
        cx.timer.after(0, (timerCx) => {
          this._reconcileQueued = false;
          this.saveSessionPrefs(reconciled.prefs, timerCx);
          timerCx.notify();
        });
      }
    }
    this.conversations.syncIfDirty(cx);
    root.child(this.tabBar(t, view, needsYou));
    const qsBox = this.quickSearchBox(t, entries, cx);
    if (qsBox) root.child(qsBox);
    const qnBox = this.quickNewBox(t);
    if (qnBox) root.child(qnBox);
    if (this.tab === "agents") return root.child(this.agents.render({ view, heading: false }));
    if (this.tab === "chats") return root.child(this.conversations.render(cx));

    const nested = { ...view, sort: { id: "grouped" }, byPriority: false, nested: true };
    const order = [];
    const all = view.model;
    const collapseWorking = this.spaces.settings.collapse_working === true;
    const focusedId = focused()?.agent ?? null;

    // Partition entries per project so pinned stay at top of their project,
    // working sessions collapse cleanly, and settled sessions sit at the bottom.
    const projectPartitions = new Map();
    const movedFromSpaces = new Set();
    const projectIds = new Set(entries.map((e) => e.projectId).filter(Boolean));
    for (const pid of projectIds) {
      const projEntries = entries.filter((e) => e.projectId === pid);
      const part = partitionProjectSessions(projEntries, sessionPrefs, {
        collapseWorking,
        focusedId,
      });
      projectPartitions.set(pid, part);
      for (const e of [...part.pinned, ...part.workingCollapsed, ...part.settled]) {
        if (e.kind === "agent") movedFromSpaces.add(e.address);
      }
    }

    this.spaces.above = () => this.needsYouSection(needsYou, t, view.now, view.narrowMeta);
    this.spaces.projectSummary = (proj, themeObj) => {
      const projEntries = entries.filter((e) => e.projectId === proj.id && !sessionPrefs.settled[e.id]);
      const summary = summarizeProjectStates(projEntries);
      if (!summary) return null;
      return div()
        .flex_none()
        .max_w(110)
        .truncate()
        .text_size(TEXT.caption)
        .text_color(themeObj.dim)
        .child(summary);
    };

    const renderWorkerEntry = (wk, themeObj) => {
      const meta = stateMeta(wk.state);
      const color = stateColor(themeObj, wk.state);
      const badgeBg = color.startsWith("#") && color.length === 7 ? `${color}26` : themeObj.selected;
      const waitText = wk.since > 0 ? formatRelativeWait(view.now - wk.since) : "";
      return h_flex()
        .id(`proj-wk-${wk.workerKey}`)
        .h(28)
        .px(8)
        .gap(7)
        .rounded(0)
        .flex_none()
        .items_center()
        .cursor_pointer()
        .hover((s) => s.bg(themeObj.hover))
        .on_click((_e, clickCx) => {
          clickCx.stop_propagation();
          this.focusNeedsYouItem(wk, clickCx);
        })
        .child(
          wk.state === SESSION_STATES.WORKING
            ? svg("mods/better-sidebar/icons/spinner.svg")
                .size(12)
                .flex_none()
                .text_color(color)
                .when(shared("james.reducedMotion") !== true, (el) => el.spin(900))
            : wk.state === SESSION_STATES.READY
              ? div().size(7).mx(4).flex_none().rounded(0).bg(color)
              : wk.state === SESSION_STATES.IDLE
                ? div().size(7).mx(4).flex_none()
                : div()
                    .size(16)
                    .flex_none()
                    .rounded(0)
                    .bg(badgeBg)
                    .text_size(TEXT.avatar)
                    .font_bold()
                    .text_color(color)
                    .flex()
                    .items_center()
                    .justify_center()
                    .child(meta.glyph || "·"),
        )
        .child(
          div()
            .flex_1()
            .min_w(0)
            .truncate()
            .when(meta.unreadWeight, (el) => el.font_semibold())
            .text_size(TEXT.small)
            .text_color(wk.state === SESSION_STATES.IDLE ? themeObj.muted : themeObj.foreground)
            .child(wk.title),
        )
        .when(Boolean(waitText), (el) =>
          el.child(
            div()
              .flex_none()
              .text_size(TEXT.caption)
              .text_color(themeObj.dim)
              .child(waitText),
          ),
        );
    };

    const renderEntryRow = (e, idx, themeObj) =>
      e.kind === "agent" && e.agent
        ? this.agents.agentWithSubs(e.agent, idx, nested, themeObj)
        : [renderWorkerEntry(e, themeObj)];

    // Pinned sessions stay at the top of their own project.
    this.spaces.projectTop = (proj, themeObj) => {
      const part = projectPartitions.get(proj.id);
      if (!part?.pinned?.length) return [];
      order.push(...part.pinned.filter((e) => e.kind === "agent").map((e) => e.address));
      return part.pinned.flatMap((e, i) => renderEntryRow(e, i, themeObj));
    };

    const attachedWorkerKeys = new Set();
    for (const a of all) {
      for (const wk of this.agents.workersForLead(a, nested)) {
        if (wk?.workerKey) attachedWorkerKeys.add(wk.workerKey);
      }
    }

    // Unattached active workers + collapsible Working (N) + collapsible N settled.
    this.spaces.projectExtra = (proj, themeObj) => {
      const part = projectPartitions.get(proj.id);
      if (!part) return [];
      const out = [];
      for (const wk of part.active.filter((e) => e.kind === "worker" && !attachedWorkerKeys.has(e.workerKey))) {
        out.push(renderWorkerEntry(wk, themeObj));
      }
      if (part.workingCollapsed.length > 0) {
        const open = this.expandedWorking.has(proj.id);
        out.push(
          h_flex()
            .id(`proj-working-${proj.id}`)
            .h(24)
            .px(8)
            .gap(6)
            .rounded(6)
            .flex_none()
            .items_center()
            .cursor_pointer()
            .text_size(TEXT.caption)
            .text_color(themeObj.dim)
            .hover((s) => s.bg(themeObj.hover).text_color(themeObj.foreground))
            .on_click((_e, clickCx) => {
              clickCx.stop_propagation();
              if (this.expandedWorking.has(proj.id)) this.expandedWorking.delete(proj.id);
              else this.expandedWorking.add(proj.id);
              clickCx.notify();
            })
            .child(
              svg(`mods/better-sidebar/icons/${open ? "chevron-down" : "chevron-right"}.svg`)
                .size(10)
                .flex_none()
                .text_color(themeObj.dim),
            )
            .child(
              svg("mods/better-sidebar/icons/spinner.svg")
                .size(11)
                .flex_none()
                .text_color(themeObj.working ?? themeObj.accent)
                .when(shared("james.reducedMotion") !== true, (el) => el.spin(900)),
            )
            .child(`Working (${part.workingCollapsed.length})`),
        );
        if (open) {
          for (let i = 0; i < part.workingCollapsed.length; i++) {
            out.push(...renderEntryRow(part.workingCollapsed[i], i, themeObj));
          }
        }
      }
      if (part.settled.length > 0) {
        const open = this.expandedSettled.has(proj.id);
        out.push(
          h_flex()
            .id(`proj-settled-${proj.id}`)
            .h(24)
            .px(8)
            .gap(6)
            .rounded(6)
            .flex_none()
            .items_center()
            .cursor_pointer()
            .text_size(TEXT.caption)
            .text_color(themeObj.dim)
            .hover((s) => s.bg(themeObj.hover).text_color(themeObj.foreground))
            .on_click((_e, clickCx) => {
              clickCx.stop_propagation();
              if (this.expandedSettled.has(proj.id)) this.expandedSettled.delete(proj.id);
              else this.expandedSettled.add(proj.id);
              clickCx.notify();
            })
            .child(
              svg(`mods/better-sidebar/icons/${open ? "chevron-down" : "chevron-right"}.svg`)
                .size(10)
                .flex_none()
                .text_color(themeObj.dim),
            )
            .child(`${part.settled.length} settled`),
        );
        if (open) {
          for (let i = 0; i < part.settled.length; i++) {
            out.push(...renderEntryRow(part.settled[i], i, themeObj));
          }
        }
      }
      return out;
    };

    const nest = (lines, row) => h_flex().children(lines.map((l) => Rail(l))).child(row.flex_1().min_w(0));
    const shownTab = focused()?.tab;
    const plain = (tab) => !all.some((a) => a.tab === tab.id);
    this.spaces.under = ({ w, tree, kids }) => {
      const items = w.tabs.flatMap((tab) =>
        plain(tab)
          ? tab.settled ? [] : [{ tab }]
          : all
              .filter((a) => a.tab === tab.id && !movedFromSpaces.has(a.address))
              .map((a) => ({ a })),
      );
      order.push(...items.filter((x) => x.a).map((x) => x.a.address));
      const before = tree ? [tree.startsWith("└") ? "" : "│"] : [];
      return items.flatMap((x, i) => {
        const last = i === items.length - 1 && !kids;
        const [row, ...subs] = x.a
          ? this.agents.agentWithSubs(x.a, i, nested, t)
          : [this.agents.tabRow(w, x.tab, x.tab.id === shownTab, t)];
        return [nest([...before, last ? "└" : "├"], row), ...subs.map((s) => nest([...before, last ? "" : "│"], s))];
      });
    };
    this.spaces.underForProject = (memberRows) => {
      const items = memberRows.flatMap(({ w }) =>
        w.tabs.flatMap((tab) =>
          plain(tab)
            ? tab.settled ? [] : [{ w, tab }]
            : all
                .filter((a) => a.tab === tab.id && !movedFromSpaces.has(a.address))
                .map((a) => ({ w, a })),
        ),
      );
      order.push(...items.filter((x) => x.a).map((x) => x.a.address));
      return items.flatMap((x, i) => {
        const last = i === items.length - 1;
        const [row, ...subs] = x.a
          ? this.agents.agentWithSubs(x.a, i, nested, t)
          : [this.agents.tabRow(x.w, x.tab, x.tab.id === shownTab, t)];
        return [nest([last ? "└" : "├"], row), ...subs.map((s) => nest([last ? "" : "│"], s))];
      });
    };
    this.spaces.quiet = (w) =>
      all.some((a) => a.space === w.id && a.focused) || w.tabs.some((tab) => tab.id === shownTab && plain(tab));
    const body = this.spaces.body(t, false);
    setAgentOrder(order);
    return root.child(body);
  }

  tabBar(t, view, needsYou = []) {
    const needsCount = Array.isArray(needsYou) ? needsYou.length : 0;
    const needsTint = needsCount > 0 ? stateColor(t, needsYou[0].state) : null;
    const tab = (id, label, count, tint = null) =>
      h_flex()
        .id(`lists-tab-${id}`)
        .px(8)
        .h(24)
        .gap(5)
        .justify_center()
        .items_center()
        .rounded(0)
        .cursor_pointer()
        .text_size(TEXT.label)
        .font_medium()
        .border_1()
        .border_color(this.tab === id ? t.accent : t.chrome)
        .text_color(this.tab === id ? t.foreground : t.dim)
        .when(this.tab === id, (el) => el.bg(t.selected))
        .when(this.tab !== id, (el) => el.hover((s) => s.bg(t.hover).text_color(t.foreground)))
        .on_click((_e, cx) => this.pick(id, cx))
        .child(label)
        .when(count !== null, (el) =>
          el.child(
            tint
              ? div()
                  .flex_none()
                  .px(4)
                  .py(1)
                  .rounded(0)
                  .bg(tint.startsWith("#") && tint.length === 7 ? `${tint}26` : t.selected)
                  .text_size(TEXT.badge)
                  .font_semibold()
                  .text_color(tint)
                  .child(String(count))
              : Badge(count),
          ),
        );
    return h_flex()
      .h(40)
      .pt(4)
      .px(8)
      .mb(4)
      .border_b(1)
      .border_color(t.border)
      .flex_none()
      .gap(4)
      .items_center()
      .child(
        h_flex()
          .flex_1()
          .gap(2)
          .items_center()
          .child(tab("spaces", "Projects", needsCount > 0 ? needsCount : null, needsTint))
          .child(tab("agents", "Agents", view.count))
          .child(tab("chats", "Chats", this.conversations.count() || null)),
      )
      .child(
        this.tab === "spaces"
          ? this.spaces.headerButtons()
          : this.tab === "chats"
            ? this.conversations.headerButtons()
            : this.agents.sortMenu(),
      );
  }
}
