// Cockpit-inspired Project-First & Agent-Agnostic Dashboard:
// Greeting header + quick actions, 4 cross-project KPI cards, 2:1 asymmetric grid with
// Needs You spotlight, Projects Hub, Cross-Project Open To-dos, Apps quick-nav, Routines, and General Notes.
import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState, Editor, EditorState } from "gpui-base";
import { spaces, agents, panes, run, exec, readTextFile, openOverlay, closeOverlay, props, theme, settings, shared, setShared, home, checking, notify as appNotify } from "herdr";
import { tr, currentLang } from "./i18n.js";

const JH_BIN = () => `${home()}/.local/bin/james-herdr`;

const ICON = {
  check: "mods/james-chrome/check.svg",
  plus: "mods/james-chrome/plus.svg",
  play: "mods/activity-bar/icons/runbook.svg",
  todos: "mods/activity-bar/icons/todos.svg",
  notes: "mods/activity-bar/icons/notes.svg",
  dashboard: "mods/activity-bar/icons/dashboard.svg",
  clock: "mods/activity-bar/icons/routines.svg",
  github: "mods/activity-bar/icons/github.svg",
  sliders: "mods/source-control/icons/sliders.svg",
  sparkles: "mods/source-control/icons/sparkles.svg",
  folder: "mods/james-chrome/folder.svg",
  pin: "mods/james-chrome/pin.svg",
  pinOff: "mods/james-chrome/pin-off.svg",
  archive: "mods/james-chrome/archive.svg",
  x: "mods/james-chrome/x.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  search: "mods/james-chrome/search.svg",
  file: "mods/james-chrome/file-text.svg",
  tasks: "mods/activity-bar/icons/tasks.svg",
};

function dashNotify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

// tab.new shows the new tab by default, but a dashboard-launched tab.new
// can lose the focus race (focus stays on the old pane/tab). Once the
// launch settles, re-select the tab created after `beforeTabIds` and
// focus its pane. Retries briefly while Herdr registers the new tab.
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

function normPath(p) {
  if (!p) return "";
  const h = home();
  let s = String(p).trim();
  if (s === "~") s = h;
  else if (s.startsWith("~/")) s = h + s.slice(1);
  return s.length > 1 ? s.replace(/\/+$/, "") : s;
}

function relTime(iso) {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return "";
  const m = Math.floor(Math.max(0, Date.now() - ts) / 60000);
  if (m < 1) return "now";
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  const d = Math.floor(h / 24);
  return d < 30 ? `${d}d` : `${Math.floor(d / 30)}mo`;
}

function findProjectForDir(targetDir) {
  if (!targetDir) return null;
  const h = normPath(home());
  const projects = shared("james.projects.v2")?.projects ?? [];
  for (const proj of projects) {
    for (const f of proj.folders ?? []) {
      const nf = normPath(f.path);
      if (!nf) continue;
      if (nf === h) {
        if (targetDir === nf) return proj;
      } else if (targetDir === nf || targetDir.startsWith(`${nf}/`)) {
        return proj;
      }
    }
  }
  return null;
}

function findOpenTabForConversation(conv) {
  const allSpaces = spaces();
  const allPanes = panes();
  const tracked = (shared("james.openConversations") ?? {})[conv.id];
  const expectedTitle = (conv.title || "").slice(0, 40).trim().toLowerCase();
  const wsSet = new Set((conv.workspaces ?? []).map(normPath).filter(Boolean));
  const h = (conv.harness || "").toLowerCase();

  if (tracked?.tabName) {
    for (const sp of allSpaces) {
      if (tracked.spaceId && sp.id !== tracked.spaceId) continue;
      const tab = (sp.tabs ?? []).find((t) => !t.settled && t.name === tracked.tabName);
      if (tab) return { spaceId: sp.id, tabId: tab.id };
    }
  }
  if (expectedTitle) {
    for (const sp of allSpaces) {
      const tab = (sp.tabs ?? []).find(
        (t) => !t.settled && (t.name || "").trim().toLowerCase() === expectedTitle,
      );
      if (tab) return { spaceId: sp.id, tabId: tab.id };
    }
  }
  if ((conv.open || conv.status === "running") && wsSet.size > 0) {
    for (const p of allPanes) {
      if (!p.program?.agent) continue;
      const pName = (p.program.name || "").toLowerCase();
      const pKey = (p.program.key || "").toLowerCase();
      const harnessMatch =
        !h ||
        pKey === h ||
        pName.includes(h) ||
        (h === "antigravity" && (pKey === "agy" || pName.includes("antigravity")));
      if (!harnessMatch) continue;
      const sp = allSpaces.find((s) => (s.tabs ?? []).some((t) => t.id === p.tab && !t.settled));
      if (!sp) continue;
      const paneCwd = normPath(p.cwd || sp.folder || "");
      if (paneCwd && wsSet.has(paneCwd)) {
        return { spaceId: sp.id, tabId: p.tab, terminal: p.terminal };
      }
    }
  }
  return null;
}

async function runJHRaw(args) {
  const res = await exec(JH_BIN(), ["--agent", ...args]).catch(() => null);
  if (!res || !res.stdout) return { ok: false, error: { message: "CLI execution failed" } };
  try {
    return JSON.parse(res.stdout);
  } catch {
    return { ok: false, error: { message: res.stderr || "Invalid CLI output" } };
  }
}

async function runJH(args) {
  const parsed = await runJHRaw(args);
  return parsed?.ok ? parsed.data : null;
}

const GLOBAL_KEY = "__global__";
const PRIO_ORDER = { high: 0, medium: 1, low: 2 };

// General notes bucket: legacy plain string or { notes: [{id,title,content}], active }.
// The dashboard scratchpad edits the bucket's active page only.
function normalizeNotesBucket(value) {
  if (typeof value === "string") {
    return { notes: [{ id: "main", title: "Main", content: value }], active: "main" };
  }
  if (value && typeof value === "object" && Array.isArray(value.notes) && value.notes.length > 0) {
    const notes = value.notes.map((n, i) => ({
      id: n?.id ? String(n.id) : `n${i}`,
      title: n?.title ? String(n.title) : n?.id === "main" ? "Main" : "Untitled",
      content: n?.content ?? "",
    }));
    const active = notes.some((n) => n.id === value.active) ? value.active : notes[0].id;
    return { notes, active };
  }
  return { notes: [{ id: "main", title: "Main", content: "" }], active: "main" };
}

function activeGeneralNoteContent(notesData) {
  const bucket = normalizeNotesBucket(notesData?.[GLOBAL_KEY]);
  return bucket.notes.find((n) => n.id === bucket.active)?.content ?? "";
}

function greetingKey() {
  const h = new Date().getHours();
  if (h < 12) return "dash.good_morning";
  if (h < 18) return "dash.good_afternoon";
  return "dash.good_evening";
}

function formattedDate() {
  try {
    return new Intl.DateTimeFormat(currentLang(), {
      weekday: "short",
      day: "numeric",
      month: "short",
    }).format(new Date());
  } catch {
    return new Date().toDateString().slice(0, 10);
  }
}

function agentTitle(a) {
  const clean = (s) => (s ?? "").replace(/^[^\p{L}\p{N}\p{Ps}\p{Pi}]+/u, "").trim();
  const live = clean(a.title);
  const prog = a.program?.name || "Agent";
  const isPath = /^[~/]|^[A-Za-z]:\\/.test((a.title ?? "").replace(/^[^\p{L}\p{N}~/]+/u, ""));
  if (live && live !== a.address && live !== prog && !isPath && !live.includes("@")) return live;
  if (a.tab_name && a.tab_name !== prog) return a.tab_name;
  return prog;
}

function formatTokens(n) {
  const num = Number(n) || 0;
  if (num >= 1_000_000) return `${(num / 1_000_000).toFixed(1)}M`;
  if (num >= 1_000) return `${(num / 1_000).toFixed(1)}k`;
  return String(num);
}

function prioColor(priority, t) {
  if (priority === "high") return t.blocked ?? t.ansi1;
  if (priority === "low") return t.done ?? t.ansi2;
  return t.accent;
}

export default class JamesDashboard extends View {
  init(_props, cx) {
    this.todoInput = InputState.new({ placeholder: tr("todos.placeholder") });
    this.todoInput.on("submit", (_ev, icx) => this.addGeneralTodo(icx));
    this.newTodoPriority = "medium";

    this.needReplyInput = InputState.new({ placeholder: "Type a reply to send via `jh agent send`..." });
    this.needReplyTarget = "";
    this.progressTails = {};
    this.sendingNeedId = "";
    this.reconciling = false;

    this.conversations = Array.isArray(shared("james.conversations.cache")) ? shared("james.conversations.cache") : [];
    this.convFilter = "all"; // "all" | "pinned" | "archived"
    this.convQuery = "";
    this.convLoading = false;
    this.convSearchSeq = 0;
    this.lastConvLiveSig = "";
    this.convLiveTimerSet = false;
    this.convSearchInput = InputState.new({ placeholder: "Filter conversations..." });
    this.convSearchInput.on("change", (_ev, icx) => {
      this.convQuery = (this.convSearchInput.value() ?? "").trim();
      const seq = ++this.convSearchSeq;
      icx.timer.after(220, (timerCx) => {
        if (this.convSearchSeq !== seq) return;
        this.refreshConversations(timerCx);
      });
    });

    if (!checking()) {
      this.refreshProgressTails(cx);
      // Conversations come reactively from the coordinator snapshot (james.snapshot.conversations).
      cx.timer.every(6000, (timerCx) => this.refreshProgressTails(timerCx));
    }

    const t = theme();
    const notesData = shared("james-notes.data") ?? {};
    this.lastSyncedNote = activeGeneralNoteContent(notesData);
    this.suppressNoteChange = false;
    this.noteSaveSeq = 0;

    this.notesEditor = EditorState.new({
      language: "md",
      readonly: false,
      line_numbers: false,
      folding: false,
      soft_wrap: true,
      value: this.lastSyncedNote,
      font_family: settings().font_family,
      font_size: 12,
      syntax: {
        keyword: t.ansi5,
        string: t.ansi2,
        comment: t.dim,
        function: t.ansi4,
        type: t.ansi3,
        number: t.ansi1,
        constant: t.ansi6,
      },
    });
    this.notesEditor.on("change", (_ev, cx) => {
      if (this.suppressNoteChange) return;
      const val = this.notesEditor.value();
      const seq = ++this.noteSaveSeq;
      cx.timer.after(300, (timerCx) => {
        if (this.noteSaveSeq !== seq) return;
        const raw = shared("james-notes.data");
        const all = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
        this.lastSyncedNote = val;
        const bucket = normalizeNotesBucket(all[GLOBAL_KEY]);
        const activeNote = bucket.notes.find((n) => n.id === bucket.active) ?? bucket.notes[0];
        if (activeNote) activeNote.content = val;
        setShared("james-notes.data", { ...all, [GLOBAL_KEY]: bucket });
        timerCx.notify();
      });
    });
  }

  refreshProgressTails(cx) {
    const workers = Array.isArray(shared("james.workers")) ? shared("james.workers") : [];
    const attention = workers.filter(
      (w) =>
        w &&
        (w.workerStatus === "needs_input" ||
          w.workerStatus === "stuck" ||
          w.workerStatus === "blocked"),
    );
    if (attention.length === 0) return;
    cx.spawn(async (spawnCx) => {
      let changed = false;
      for (const wk of attention) {
        const path = wk.progressPath || (wk.worktreePath ? `${wk.worktreePath}/PROGRESS.md` : "");
        if (!path) continue;
        const raw = await readTextFile(path).catch(() => null);
        if (!raw) continue;
        const tail = raw
          .split("\n")
          .map((l) => l.trimEnd())
          .filter((l) => l.trim().length > 0)
          .slice(-6)
          .join("\n");
        if (this.progressTails[wk.workerKey] !== tail) {
          this.progressTails[wk.workerKey] = tail;
          changed = true;
        }
      }
      if (changed) spawnCx.notify();
    });
  }

  sendAgentReply(targetId, address, message, clearInput, cx) {
    const cleanMsg = String(message ?? "").trim();
    if (!address || !cleanMsg) {
      dashNotify({ title: "Reply skipped", body: !address ? "No live terminal address for this item." : "Message is empty." });
      return;
    }
    this.sendingNeedId = targetId;
    cx.notify();
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(["agent", "send", address, cleanMsg]);
      this.sendingNeedId = "";
    this.reconciling = false;
      if (res?.ok) {
        if (clearInput) this.needReplyInput.set_value("");
        dashNotify({ title: "Sent to agent", body: `${address}: ${cleanMsg.slice(0, 100)}` });
      } else {
        dashNotify({ title: "Send failed", body: res?.error?.message || "Failed to send message" });
      }
      spawnCx.notify();
    });
  }

  addGeneralTodo(cx) {
    const text = (this.todoInput.value() ?? "").trim();
    if (!text) return;
    const raw = shared("james-todos.data");
    const all = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
    const list = [...(all[GLOBAL_KEY] ?? [])];
    list.unshift({
      id: `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
      text,
      note: "",
      priority: this.newTodoPriority,
      done: false,
    });
    setShared("james-todos.data", { ...all, [GLOBAL_KEY]: list });
    this.todoInput.set_value("");
    cx.notify();
  }

  refreshConversations(cx, silent = false) {
    if (this.convLoading && silent) return;
    if (!silent) {
      this.convLoading = true;
      cx.notify();
    }
    const args = ["harness", "conversations", "list", "--limit", "12"];
    if (this.convFilter === "archived") args.push("--include-archived");
    if (this.convQuery) args.push("--query", this.convQuery);
    cx.spawn(async (spawnCx) => {
      const data = await runJH(args);
      this.convLoading = false;
      if (data && Array.isArray(data.conversations)) {
        this.conversations = data.conversations;
        if (this.convFilter === "all" && !this.convQuery) {
          setShared("james.conversations.cache", data.conversations);
        }
      }
      spawnCx.notify();
    });
  }

  resumeConversation(conv, cx) {
    const existing = findOpenTabForConversation(conv);
    if (existing) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.select", { id: existing.spaceId });
      run("tab.select", { id: existing.tabId });
      if (existing.terminal) {
        run("pane.focus", { terminal: existing.terminal });
      }
      setShared("james.activeConversation", {
        id: conv.id,
        harness: conv.harness,
        title: conv.title,
        at: Date.now(),
      });
      return;
    }

    cx.spawn(async (spawnCx) => {
      const spec = await runJH([
        "harness",
        "conversations",
        "resume-cmd",
        conv.id,
        "--harness",
        conv.harness || "antigravity",
      ]);
      if (!spec || !Array.isArray(spec.argv) || spec.argv.length === 0) {
        dashNotify({ title: "Resume failed", body: `Could not resume ${conv.title}` });
        return;
      }
      const targetDir = normPath(spec.cwd || conv.workspaces?.[0] || "");
      const allSpaces = spaces();
      const matchedProj = findProjectForDir(targetDir);
      const projSpaceSet = new Set(matchedProj?.spaceIds ?? []);
      const targetSpace =
        (targetDir && allSpaces.find((s) => normPath(s.folder) === targetDir)) ||
        (matchedProj && allSpaces.find((s) => projSpaceSet.has(s.id))) ||
        (!targetDir ? allSpaces.find((s) => s.active) || allSpaces[0] : null);
      run("layout.select", { stack: "center-stage", child: "work" });
      const tabName = (conv.title || "Resumed Chat").slice(0, 40);
      const wsName = targetDir === normPath(home()) ? "~" : targetDir.split("/").filter(Boolean).pop() || "Chat";
      if (targetSpace) {
        run("space.select", { id: targetSpace.id });
        const argv =
          targetDir && normPath(targetSpace.folder) !== targetDir
            ? ["sh", "-c", 'cd "$1" && shift && exec "$@"', "_", targetDir, ...spec.argv]
            : spec.argv;
        const beforeTabs = tabIdsOf(targetSpace.id);
        run("tab.new", {
          space: targetSpace.id,
          name: tabName,
          focus: true,
          argv,
        });
        focusNewTabAfterLaunch(spawnCx, targetSpace.id, beforeTabs, tabName);
        const openMap = shared("james.openConversations") ?? {};
        setShared("james.openConversations", {
          ...openMap,
          [conv.id]: { spaceId: targetSpace.id, tabName, cwd: targetDir, at: Date.now() },
        });
      } else if (matchedProj) {
        setShared("james.projectLaunchReq", {
          projectId: matchedProj.id,
          folder: targetDir,
          spaceName: wsName || matchedProj.name,
          mode: "agent",
          argv: spec.argv,
          agentName: tabName,
          useAutoPrompt: false,
          at: Date.now(),
        });
        const openMap = shared("james.openConversations") ?? {};
        setShared("james.openConversations", {
          ...openMap,
          [conv.id]: { spaceId: null, tabName, cwd: targetDir, at: Date.now() },
        });
      } else if (targetDir) {
        run("space.new", {
          folder: targetDir,
          name: wsName,
          machine: "",
          tab: tabName,
          argv: spec.argv,
        });
        const openMap = shared("james.openConversations") ?? {};
        setShared("james.openConversations", {
          ...openMap,
          [conv.id]: { spaceId: null, tabName, cwd: targetDir, at: Date.now() },
        });
      }
      setShared("james.activeConversation", {
        id: conv.id,
        harness: conv.harness,
        title: conv.title,
        at: Date.now(),
      });
      spawnCx.notify();
      spawnCx.timer.after(900, (tCx) => this.refreshConversations(tCx, true));
    });
  }

  updateConversation(conv, flags, cx) {
    cx.spawn(async (spawnCx) => {
      await runJH([
        "harness",
        "conversations",
        "update",
        conv.id,
        "--harness",
        conv.harness || "antigravity",
        ...flags,
      ]);
      this.refreshConversations(spawnCx, true);
    });
  }

  deleteConversation(conv, cx) {
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw([
        "harness",
        "conversations",
        "delete",
        conv.id,
        "--harness",
        conv.harness || "antigravity",
      ]);
      if (!res?.ok) {
        dashNotify({
          title: "Cannot delete conversation",
          body: res?.error?.message || "Close the active session first.",
        });
      }
      this.refreshConversations(spawnCx, true);
    });
  }

  cycleTodoPriority(bucket, id, cx) {
    const order = ["high", "medium", "low"];
    const raw = shared("james-todos.data");
    const all = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
    const list = (all[bucket] ?? []).map((item) => {
      if (item.id !== id) return item;
      const cur = item.priority ?? "medium";
      return { ...item, priority: order[(order.indexOf(cur) + 1) % order.length] };
    });
    setShared("james-todos.data", { ...all, [bucket]: list });
    cx.notify();
  }

  toggleTodo(bucket, id, cx) {
    const raw = shared("james-todos.data");
    const all = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
    const list = (all[bucket] ?? []).map((item) =>
      item.id === id ? { ...item, done: !item.done } : item
    );
    setShared("james-todos.data", { ...all, [bucket]: list });
    cx.notify();
  }

  openGeneralPage(pageId) {
    run("layout.select", { stack: "center-stage", child: pageId });
  }

  focusProject(proj, allSpaces) {
    const firstSpaceId = (proj.spaceIds ?? []).find((sid) => allSpaces.some((s) => s.id === sid));
    run("layout.select", { stack: "center-stage", child: "work" });
    if (firstSpaceId) {
      run("space.select", { id: firstSpaceId });
    } else if (proj.folders?.[0]?.path) {
      const raw = proj.folders[0].path;
      const folder =
        raw === "~" ? home() : raw.startsWith("~/") ? `${home()}/${raw.slice(2)}` : raw;
      // Explicit machine ("" = local): never inherit a remote focused space.
      run("space.new", { folder, name: proj.name, machine: proj.machine ?? "" });
    }
  }

  launchDefaultAgentForProject(proj, allSpaces, cx = null) {
    const def = shared("james.defaultAgent");
    if (!def?.run?.length) {
      openOverlay({ mod: "james-settings", kind: "dialog", width: 940, height: 660 });
      return;
    }
    const firstSpaceId = (proj.spaceIds ?? []).find((sid) => allSpaces.some((s) => s.id === sid));
    const rawFolder = proj.folders?.[0]?.path || "";
    const folder =
      rawFolder === "~"
        ? home()
        : rawFolder.startsWith("~/")
          ? `${home()}/${rawFolder.slice(2)}`
          : rawFolder;
    run("layout.select", { stack: "center-stage", child: "work" });
    if (firstSpaceId) {
      run("space.select", { id: firstSpaceId });
      const beforeTabs = tabIdsOf(firstSpaceId);
      run("tab.new", {
        name: def.name || "Agent",
        space: firstSpaceId,
        focus: true,
        argv: def.run,
      });
      focusNewTabAfterLaunch(cx, firstSpaceId, beforeTabs, def.name || "Agent");
    } else {
      // No open project space: open one directly in the project (correct
      // machine, explicit) instead of a tab in whatever space is focused.
      // better-sidebar's folder sweep attaches it to the project.
      run("space.new", {
        name: proj.name,
        folder: folder || home(),
        machine: proj.machine ?? "",
        tab: def.name || "Agent",
        argv: def.run,
      });
    }
  }

  runRoutineNow(routine, cx) {
    const cur = shared("james-routines.data");
    if (!Array.isArray(cur)) return;
    setShared(
      "james-routines.data",
      cur.map((r) => (r.id === routine.id ? { ...r, enabled: true, nextRunAt: Date.now() - 1000 } : r))
    );
    cx.notify();
  }

  render(cx) {
    const t = theme();
    if (!checking() && !this.convQuery) {
      const snapConvs = shared("james.snapshot.conversations");
      if (Array.isArray(snapConvs)) {
        this.conversations = snapConvs;
      }
    }
    if (!checking()) {
      const sig = `${panes().length}|${agents().map((a) => `${a.address}:${a.status}`).join(",")}`;
      if (sig !== this.lastConvLiveSig && !this.convLiveTimerSet) {
        this.lastConvLiveSig = sig;
        this.convLiveTimerSet = true;
        cx.timer.after(650, (timerCx) => {
          this.convLiveTimerSet = false;
          this.refreshConversations(timerCx, true);
        });
      }
    }
    const allSpaces = spaces();
    const allAgents = agents();
    const projects = Array.isArray(shared("james.projects.v2")?.projects)
      ? shared("james.projects.v2").projects
      : [];
    const projById = new Map(projects.map((p) => [p.id, p]));
    const spaceById = new Map(allSpaces.map((s) => [s.id, s]));

    const workingAgents = allAgents.filter((a) => a.status === "working");
    const blockedAgents = allAgents.filter((a) => a.status === "blocked");
    const doneAgents = allAgents.filter((a) => a.status === "done");

    const allWorkers = Array.isArray(shared("james.workers")) ? shared("james.workers") : [];
    const attentionWorkers = allWorkers.filter(
      (w) =>
        w &&
        (w.workerStatus === "needs_input" ||
          w.workerStatus === "stuck" ||
          w.workerStatus === "blocked"),
    );
    const leadsMap = shared("james.leads") ?? {};
    const tokenSnap = shared("james.snapshot.tokens") ?? null;
    const harnessSnap = shared("james.snapshot.harness") ?? shared("james.harness.status") ?? null;
    const hasHarnessTok = Boolean(
      harnessSnap &&
        harnessSnap.status !== "none" &&
        ((harnessSnap.inputTokens ?? 0) > 0 ||
          (harnessSnap.outputTokens ?? 0) > 0 ||
          (harnessSnap.contextUsedTokens ?? 0) > 0)
    );
    const ctxUsed = hasHarnessTok ? Number(harnessSnap.contextUsedTokens) || 0 : 0;
    const ctxWin = hasHarnessTok ? Number(harnessSnap.contextWindowTokens) || 0 : 0;
    const ctxPct =
      ctxWin > 0 && ctxUsed > 0
        ? Math.min(100, Math.round(Number(harnessSnap.contextPercent) || (ctxUsed / ctxWin) * 100))
        : null;
    const ctxColor =
      ctxPct === null
        ? t.muted
        : ctxPct >= 92
          ? t.blocked
          : ctxPct >= 80
            ? (t.working ?? t.accent)
            : t.accent;
    const rtk = tokenSnap?.rtk ?? null;
    const rtkPct = rtk?.available ? Math.max(0, Math.min(100, Number(rtk.savedPct) || 0)) : 0;
    const rtkTop = Array.isArray(rtk?.topCommands) ? rtk.topCommands.slice(0, 3) : [];
    const tokenInstalled = Array.isArray(tokenSnap?.installed) ? tokenSnap.installed : [];
    const tokenMissing = Array.isArray(tokenSnap?.missing) ? tokenSnap.missing : [];
    const stuckLeads = Object.entries(leadsMap)
      .filter(([, l]) => l && l.status === "lead_stuck")
      .map(([projectId, l]) => ({ projectId, ...l }));
    const totalNeedsYou = blockedAgents.length + attentionWorkers.length + stuckLeads.length;

    const todoData = shared("james-todos.data") ?? {};
    const allOpenTodos = [];
    for (const [bucket, items] of Object.entries(todoData)) {
      if (!Array.isArray(items)) continue;
      for (const item of items) {
        if (!item || item.done) continue;
        let scopeLabel = "Space";
        if (bucket === GLOBAL_KEY) {
          scopeLabel = tr("todos.general");
        } else if (projById.has(bucket)) {
          scopeLabel = projById.get(bucket).name;
        } else {
          const sp = allSpaces.find((s) => s.folder === bucket || s.id === bucket);
          scopeLabel = sp?.name || bucket.split(/[\\/]/).pop() || "Space";
        }
        allOpenTodos.push({ bucket, scopeLabel, item });
      }
    }
    allOpenTodos.sort((a, b) => (PRIO_ORDER[a.item.priority] ?? 1) - (PRIO_ORDER[b.item.priority] ?? 1));
    const highPrioCount = allOpenTodos.filter((x) => x.item.priority === "high").length;

    const runbookData = shared("james-runbook.custom") ?? {};
    const totalRunbookCount = Object.values(runbookData).reduce(
      (sum, arr) => sum + (Array.isArray(arr) ? arr.length : 0),
      0
    );

    const routines = Array.isArray(shared("james-routines.data")) ? shared("james-routines.data") : [];
    const activeRoutines = routines.filter((r) => r.enabled);
    const failedRoutines = activeRoutines.filter((r) => r.lastStatus === "error");

    const notesData = shared("james-notes.data") ?? {};
    const externalNote = activeGeneralNoteContent(notesData);
    if (externalNote !== this.lastSyncedNote && externalNote !== this.notesEditor.value()) {
      this.lastSyncedNote = externalNote;
      this.suppressNoteChange = true;
      this.notesEditor.set_value(externalNote);
      this.suppressNoteChange = false;
    }

    const subtitle =
      totalNeedsYou > 0 || workingAgents.length > 0
        ? tr("dash.summary_busy", {
            blocked: totalNeedsYou,
            working: workingAgents.length,
          })
        : `${projects.length} projects · ${allSpaces.length} spaces · ${allOpenTodos.length} open to-dos`;

    const statCard = (id, iconPath, label, value, sub, valueColor, onClick) =>
      v_flex()
        .id(id)
        .flex_1()
        .min_w(0)
        .p(10)
        .gap(3)
        .rounded(8)
        .border_1()
        .border_color(t.border)
        .bg(t.background)
        .when(Boolean(onClick), (el) =>
          el
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              onClick(cx);
            })
        )
        .child(
          h_flex()
            .gap(6)
            .items_center()
            .child(svg(iconPath).size(13).text_color(t.dim))
            .child(
              div()
                .text_size(10.5)
                .font_weight(600)
                .text_color(t.dim)
                .child(label)
            )
        )
        .child(
          div()
            .text_size(18)
            .font_weight(700)
            .text_color(valueColor ?? t.foreground)
            .child(String(value))
        )
        .child(
          div()
            .text_size(11)
            .text_color(t.muted)
            .truncate()
            .child(sub)
        );

    const cardHeader = (title, actionLabel, onAction) =>
      h_flex()
        .h(38)
        .px(14)
        .items_center()
        .justify_between()
        .border_b(1)
        .border_color(t.border)
        .child(
          div()
            .text_size(11)
            .font_weight(600)
            .text_color(t.dim)
            .child(title)
        )
        .when(Boolean(actionLabel && onAction), (el) =>
          el.child(
            div()
              .px(6)
              .py(2)
              .rounded(4)
              .cursor_pointer()
              .text_size(11)
              .text_color(t.accent)
              .hover((s) => s.bg(t.hover))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                onAction(cx);
              })
              .child(actionLabel)
          )
        );

    const appRow = (id, iconPath, title, rightMeta, rightColor, onClick) =>
      h_flex()
        .id(id)
        .h(34)
        .px(10)
        .gap(10)
        .rounded(7)
        .items_center()
        .cursor_pointer()
        .hover((s) => s.bg(t.hover))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          onClick(cx);
        })
        .child(svg(iconPath).size(14).flex_none().text_color(t.muted))
        .child(
          div()
            .flex_1()
            .min_w(0)
            .truncate()
            .whitespace_nowrap()
            .text_size(12.2)
            .text_color(t.foreground)
            .child(title)
        )
        .child(
          div()
            .flex_none()
            .whitespace_nowrap()
            .text_size(11.5)
            .text_color(rightColor ?? t.dim)
            .child(rightMeta)
        );

    return v_flex()
      .id("james-dashboard")
      .size_full()
      .min_h(0)
      .bg(t.canvas ?? t.background)
      .text_color(t.foreground)
      .text_size(13)
      .when(Boolean(props()?.overlay), (e) =>
        e
          .on_key_down((ev) => {
            if (ev.key === "escape") closeOverlay(props().overlay);
          })
          .child(
            h_flex()
              .h(28)
              .flex_none()
              .px(10)
              .gap(8)
              .items_center()
              .border_b_1()
              .border_color(t.border)
              .child(div().flex_1().min_w(0).text_size(11).text_color(t.muted).child("Dashboard"))
              .child(
                div()
                  .id("overlay-close")
                  .px(8)
                  .h(22)
                  .flex()
                  .items_center()
                  .rounded(4)
                  .cursor_pointer()
                  .text_size(11)
                  .text_color(t.muted)
                  .hover((d) => d.bg(t.hover))
                  .tooltip("Close (Esc)")
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    closeOverlay(props().overlay);
                  })
                  .child("Close"),
              ),
          ),
      )
      .child(
        v_flex()
          .id("dashboard-scroll")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .px(20)
          .py(14)
          .gap(12)
          // Greeting Header + Quick Actions
          .child(
            h_flex()
              .w_full()
              .items_center()
              .justify_between()
              .gap(12)
              .child(
                v_flex()
                  .gap(2)
                  .child(div().text_size(11).text_color(t.dim).child(formattedDate()))
                  .child(
                    div()
                      .text_size(18)
                      .font_weight(700)
                      .text_color(t.foreground)
                      .child(tr(greetingKey()))
                  )
                  .child(div().text_size(12).text_color(t.muted).child(subtitle))
              )
              .child(
                h_flex()
                  .gap(8)
                  .items_center()
                  .child(
                    h_flex()
                      .id("dash-reconcile")
                      .h(32)
                      .px(12)
                      .gap(6)
                      .rounded(7)
                      .items_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .text_size(12)
                      .text_color(t.muted)
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        if (this.reconciling) return;
                        this.reconciling = true;
                        cx.notify();
                        cx.spawn(async (spawnCx) => {
                          try {
                            const res = await runJHRaw(["reconcile"]);
                            if (res?.ok && res.data) {
                              const d = res.data;
                              const changes = Number(d.changesCount) || 0;
                              const q = Number(d.quarantineCount) || 0;
                              const msg =
                                changes > 0 || q > 0
                                  ? `${changes} updated, ${q} quarantined`
                                  : "Workspace consistent";
                              dashNotify({
                                title: "Reconcile",
                                body: msg,
                                level: q > 0 ? "warning" : "info",
                              });
                              this.refreshProgressTails(spawnCx);
                            } else {
                              dashNotify({
                                title: "Reconcile failed",
                                body: res?.error?.message || "CLI error",
                                level: "error",
                              });
                            }
                          } finally {
                            this.reconciling = false;
                            spawnCx.notify();
                          }
                        });
                      })
                      .child(svg(ICON.refresh).size(13).text_color(t.dim))
                      .child(div().child(this.reconciling ? "Reconciling…" : "Reconcile"))
                  )
                  .child(
                    h_flex()
                      .id("dash-new-space")
                      .h(32)
                      .px(12)
                      .gap(6)
                      .rounded(7)
                      .items_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .text_size(12)
                      .text_color(t.muted)
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        run("layout.select", { stack: "center-stage", child: "work" });
                        run("space.new", { folder: home(), machine: "" });
                      })
                      .child(svg(ICON.plus).size(13).text_color(t.accent))
                      .child(div().child(tr("dash.new_space")))
                  )
                  .child(
                    h_flex()
                      .id("dash-open-settings")
                      .h(32)
                      .px(12)
                      .gap(6)
                      .rounded(7)
                      .items_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .text_size(12)
                      .text_color(t.muted)
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        openOverlay({ mod: "james-settings", kind: "dialog", width: 940, height: 660 });
                      })
                      .child(svg(ICON.sliders).size(13).text_color(t.dim))
                      .child(div().child("Settings"))
                  )
              )
          )
          // Row 1: 4 Cross-Project KPI Cards
          .child(
            h_flex()
              .w_full()
              .gap(12)
              .child(
                statCard(
                  "dash-kpi-projects",
                  ICON.folder,
                  "PROJECTS",
                  projects.length,
                  `${allSpaces.length} spaces active`,
                  t.foreground,
                  () => openOverlay({ mod: "james-settings", kind: "dialog", width: 940, height: 660, props: { section: "projects" } })
                )
              )
              .child(
                statCard(
                  "dash-kpi-agents",
                  ICON.sparkles,
                  tr("dash.agents_section"),
                  totalNeedsYou > 0
                    ? `${totalNeedsYou} ${tr("dash.needs_you").toLowerCase()}`
                    : `${workingAgents.length} ${tr("dash.working").toLowerCase()}`,
                  tr("dash.total_sub", {
                    total: allAgents.length,
                    done: doneAgents.length,
                  }),
                  totalNeedsYou > 0
                    ? t.blocked
                    : workingAgents.length > 0
                      ? t.working
                      : t.foreground,
                  null
                )
              )
              .child(
                statCard(
                  "dash-kpi-todos",
                  ICON.todos,
                  "OPEN TO-DOS",
                  allOpenTodos.length,
                  tr("dash.high_prio_sub", { high: highPrioCount }),
                  highPrioCount > 0 ? (t.blocked ?? t.ansi1) : allOpenTodos.length > 0 ? t.accent : t.dim,
                  () => this.openGeneralPage("todos-page")
                )
              )
              .child(
                statCard(
                  "dash-kpi-routines",
                  ICON.clock,
                  "ROUTINES",
                  failedRoutines.length > 0
                    ? `${failedRoutines.length} failed`
                    : `${activeRoutines.length} active`,
                  `${routines.length} total · ${totalRunbookCount} runbooks`,
                  failedRoutines.length > 0 ? (t.blocked ?? t.ansi1) : activeRoutines.length > 0 ? t.accent : t.dim,
                  () => this.openGeneralPage("routines-page")
                )
              )
          )
          // Row 2: 2:1 Asymmetric Cockpit Grid
          .child(
            h_flex()
              .w_full()
              .gap(16)
              .items_start()
              // Left Column (2/3): Needs You Spotlight + Projects Hub + Cross-Project Open To-dos
              .child(
                v_flex()
                  .flex_grow(2)
                  .min_w(0)
                  .gap(16)
                  // Needs You Spotlight (blocked agents + needs_input/stuck workers + lead_stuck)
                  .when(totalNeedsYou > 0, (col) =>
                    col.child(
                      v_flex()
                        .w_full()
                        .rounded(10)
                        .border_1()
                        .border_color(t.blocked)
                        .bg(t.background)
                        .child(
                          h_flex()
                            .h(38)
                            .px(14)
                            .items_center()
                            .justify_between()
                            .border_b(1)
                            .border_color(t.border)
                            .child(
                              h_flex()
                                .gap(7)
                                .items_center()
                                .child(div().size(8).rounded(4).bg(t.blocked))
                                .child(
                                  div()
                                    .text_size(11)
                                    .font_weight(700)
                                    .text_color(t.blocked)
                                    .child(`${tr("dash.needs_you_section")} (${totalNeedsYou})`)
                                )
                            )
                        )
                        .child(
                          v_flex()
                            .p(10)
                            .gap(6)
                            .children(
                              attentionWorkers.map((wk) => {
                                const proj = projById.get(wk.projectId);
                                const tail = this.progressTails[wk.workerKey] || "";
                                const addr = wk.address || wk.paneAddress || "";
                                const liveAg = addr ? allAgents.find((a) => a.address === addr) : null;
                                const liveHarnessStatus = liveAg?.status || "";
                                const busy = this.sendingNeedId === wk.workerKey;
                                return v_flex()
                                  .id(`dash-wk-need-${wk.workerKey}`)
                                  .px(12)
                                  .py(9)
                                  .gap(6)
                                  .rounded(8)
                                  .bg(t.raised)
                                  .border_1()
                                  .border_color(t.border)
                                  .child(
                                    h_flex()
                                      .w_full()
                                      .min_w(0)
                                      .gap(8)
                                      .items_center()
                                      .child(div().size(8).rounded(4).flex_none().bg(t.blocked))
                                      .child(
                                        div()
                                          .flex_1()
                                          .min_w(0)
                                          .truncate()
                                          .text_size(12)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .child(`${wk.role || "worker"} · ${wk.workerKey}${proj ? ` (${proj.name})` : ""}`)
                                      )
                                      .child(
                                        div()
                                          .px(6)
                                          .py(2)
                                          .rounded(4)
                                          .bg(t.blocked + "22")
                                          .text_size(10)
                                          .font_weight(600)
                                          .text_color(t.blocked)
                                          .child(wk.workerStatus)
                                      )
                                      .when(Boolean(liveHarnessStatus), (el) =>
                                        el.child(
                                          div()
                                            .px(6)
                                            .py(2)
                                            .rounded(4)
                                            .bg(t.selected)
                                            .text_size(10)
                                            .text_color(t.muted)
                                            .child(`harness: ${liveHarnessStatus}`)
                                        )
                                      )
                                      .when(Boolean(wk.branch), (el) =>
                                        el.child(
                                          div()
                                            .px(6)
                                            .py(2)
                                            .rounded(4)
                                            .bg(t.selected)
                                            .text_size(10)
                                            .text_color(t.muted)
                                            .child(wk.branch)
                                        )
                                      )
                                  )
                                  .when(Boolean(tail), (el) =>
                                    el.child(
                                      div()
                                        .w_full()
                                        .p(8)
                                        .rounded(6)
                                        .bg(t.background)
                                        .border_1()
                                        .border_color(t.border)
                                        .text_size(10.5)
                                        .text_color(t.muted)
                                        .child(tail)
                                    )
                                  )
                                  .child(
                                    h_flex()
                                      .w_full()
                                      .min_w(0)
                                      .gap(6)
                                      .items_center()
                                      .child(
                                        div()
                                          .id(`dash-wk-approve-${wk.workerKey}`)
                                          .px(9)
                                          .py(4)
                                          .rounded(5)
                                          .border_1()
                                          .border_color(t.accent)
                                          .bg(t.accent + "22")
                                          .text_size(10.5)
                                          .font_weight(600)
                                          .text_color(t.accent)
                                          .cursor_pointer()
                                          .hover((s) => s.bg(t.hover))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.sendAgentReply(wk.workerKey, addr, "Approved. Please proceed.", false, cx);
                                          })
                                          .child(busy ? "Sending..." : "Approve")
                                      )
                                      .child(
                                        div()
                                          .id(`dash-wk-send-${wk.workerKey}`)
                                          .px(9)
                                          .py(4)
                                          .rounded(5)
                                          .border_1()
                                          .border_color(t.border)
                                          .bg(t.selected)
                                          .text_size(10.5)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .cursor_pointer()
                                          .hover((s) => s.bg(t.hover))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.sendAgentReply(wk.workerKey, addr, this.needReplyInput.value(), true, cx);
                                          })
                                          .child("Send Reply")
                                      )
                                      .when(Boolean(addr), (el) =>
                                        el.child(
                                          div()
                                            .id(`dash-wk-focus-${wk.workerKey}`)
                                            .px(9)
                                            .py(4)
                                            .rounded(5)
                                            .border_1()
                                            .border_color(t.border)
                                            .bg(t.background)
                                            .text_size(10.5)
                                            .text_color(t.muted)
                                            .cursor_pointer()
                                            .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                            .on_mouse_down("left", (_ev, cx) => {
                                              cx.stop_propagation();
                                              run("layout.select", { stack: "center-stage", child: "work" });
                                              run("pane.focus", { terminal: addr });
                                            })
                                            .child(tr("dash.go_to_agent"))
                                        )
                                      )
                                  );
                              })
                            )
                            .children(
                              stuckLeads.map((ld) => {
                                const proj = projById.get(ld.projectId);
                                const addr = ld.leadAddress || "";
                                const leadId = `lead-${ld.projectId}`;
                                const busy = this.sendingNeedId === leadId;
                                return v_flex()
                                  .id(`dash-lead-stuck-${ld.projectId}`)
                                  .px(12)
                                  .py(9)
                                  .gap(6)
                                  .rounded(8)
                                  .bg(t.raised)
                                  .border_1()
                                  .border_color(t.border)
                                  .child(
                                    h_flex()
                                      .w_full()
                                      .min_w(0)
                                      .gap(8)
                                      .items_center()
                                      .child(div().size(8).rounded(4).flex_none().bg(t.blocked))
                                      .child(
                                        div()
                                          .flex_1()
                                          .min_w(0)
                                          .truncate()
                                          .text_size(12)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .child(`Project Lead · ${proj?.name || ld.projectId}`)
                                      )
                                      .child(
                                        div()
                                          .px(6)
                                          .py(2)
                                          .rounded(4)
                                          .bg(t.blocked + "22")
                                          .text_size(10)
                                          .font_weight(600)
                                          .text_color(t.blocked)
                                          .child("lead_stuck")
                                      )
                                  )
                                  .child(
                                    h_flex()
                                      .w_full()
                                      .min_w(0)
                                      .gap(6)
                                      .items_center()
                                      .child(
                                        div()
                                          .id(`dash-lead-approve-${ld.projectId}`)
                                          .px(9)
                                          .py(4)
                                          .rounded(5)
                                          .border_1()
                                          .border_color(t.accent)
                                          .bg(t.accent + "22")
                                          .text_size(10.5)
                                          .font_weight(600)
                                          .text_color(t.accent)
                                          .cursor_pointer()
                                          .hover((s) => s.bg(t.hover))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.sendAgentReply(leadId, addr, "Approved. Please continue.", false, cx);
                                          })
                                          .child(busy ? "Sending..." : "Approve")
                                      )
                                      .child(
                                        div()
                                          .id(`dash-lead-send-${ld.projectId}`)
                                          .px(9)
                                          .py(4)
                                          .rounded(5)
                                          .border_1()
                                          .border_color(t.border)
                                          .bg(t.selected)
                                          .text_size(10.5)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .cursor_pointer()
                                          .hover((s) => s.bg(t.hover))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.sendAgentReply(leadId, addr, this.needReplyInput.value(), true, cx);
                                          })
                                          .child("Send Reply")
                                      )
                                      .when(Boolean(addr), (el) =>
                                        el.child(
                                          div()
                                            .id(`dash-lead-focus-${ld.projectId}`)
                                            .px(9)
                                            .py(4)
                                            .rounded(5)
                                            .border_1()
                                            .border_color(t.border)
                                            .bg(t.background)
                                            .text_size(10.5)
                                            .text_color(t.muted)
                                            .cursor_pointer()
                                            .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                            .on_mouse_down("left", (_ev, cx) => {
                                              cx.stop_propagation();
                                              run("layout.select", { stack: "center-stage", child: "work" });
                                              run("pane.focus", { terminal: addr });
                                            })
                                            .child(tr("dash.go_to_agent"))
                                        )
                                      )
                                  );
                              })
                            )
                            .when(attentionWorkers.length > 0 || stuckLeads.length > 0, (box) =>
                              box.child(
                                div()
                                  .w_full()
                                  .min_w(0)
                                  .rounded(6)
                                  .border_1()
                                  .border_color(t.border)
                                  .bg(t.raised)
                                  .px(8)
                                  .py(4)
                                  .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
                                  .child(
                                    Input.new(this.needReplyInput)
                                      .w_full()
                                      .text_size(11)
                                      .text_color(t.foreground)
                                  )
                              )
                            )
                            .children(
                              blockedAgents.map((a) => {
                                const sp = spaceById.get(a.space);
                                return h_flex()
                                  .id(`dash-need-${a.address}`)
                                  .px(12)
                                  .py(9)
                                  .gap(10)
                                  .rounded(8)
                                  .items_center()
                                  .cursor_pointer()
                                  .bg(t.raised)
                                  .border_1()
                                  .border_color(t.border)
                                  .hover((s) => s.bg(t.hover).border_color(t.blocked))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    run("layout.select", { stack: "center-stage", child: "work" });
                                    run("pane.focus", { terminal: a.address });
                                  })
                                  .child(div().size(8).rounded(4).flex_none().bg(t.blocked))
                                  .child(
                                    v_flex()
                                      .flex_1()
                                      .min_w(0)
                                      .gap(2)
                                      .child(
                                        div()
                                          .text_size(12.5)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .truncate()
                                          .child(agentTitle(a))
                                      )
                                      .when(Boolean(sp?.name), (c) =>
                                        c.child(
                                          div()
                                            .text_size(11)
                                            .text_color(t.dim)
                                            .truncate()
                                            .child(sp.name)
                                        )
                                      )
                                  )
                                  .child(
                                    div()
                                      .px(8)
                                      .py(4)
                                      .rounded(5)
                                      .bg(t.selected)
                                      .text_size(11)
                                      .font_weight(600)
                                      .text_color(t.foreground)
                                      .child(tr("dash.go_to_agent"))
                                  );
                              })
                            )
                        )
                    )
                  )
                  // Projects Hub Card
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(
                        cardHeader("PROJECTS HUB", "Manage", () =>
                          openOverlay({ mod: "james-settings", kind: "dialog", width: 940, height: 660, props: { section: "projects" } })
                        )
                      )
                      .child(
                        v_flex()
                          .p(10)
                          .gap(8)
                          .when(projects.length === 0, (col) =>
                            col.child(
                              div()
                                .p(8)
                                .text_size(12)
                                .text_color(t.dim)
                                .child("No projects yet. Create one in Settings to group folders, spaces, to-dos, and notes.")
                            )
                          )
                          .children(
                            projects.map((proj) => {
                              const pSpaceIds = new Set(proj.spaceIds ?? []);
                              const pAgents = allAgents.filter((a) => pSpaceIds.has(a.space));
                              const pWorking = pAgents.filter((a) => a.status === "working").length;
                              const pBlocked = pAgents.filter((a) => a.status === "blocked").length;
                              const pTodos = (todoData[proj.id] ?? []).filter((x) => !x.done);
                              const pHigh = pTodos.filter((x) => x.priority === "high").length;
                              const pRunbooks = (runbookData[proj.id] ?? []).length;
                              const folderCount = (proj.folders ?? []).length;
                              const spaceCount = (proj.spaceIds ?? []).filter((sid) => spaceById.has(sid)).length;

                              return h_flex()
                                .id(`dash-proj-${proj.id}`)
                                .px(12)
                                .py(10)
                                .gap(12)
                                .rounded(8)
                                .items_center()
                                .bg(t.raised)
                                .border_1()
                                .border_color(pBlocked > 0 ? t.blocked : t.border)
                                .hover((s) => s.bg(t.hover))
                                .child(
                                  v_flex()
                                    .flex_1()
                                    .min_w(0)
                                    .gap(3)
                                    .cursor_pointer()
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.focusProject(proj, allSpaces);
                                    })
                                    .child(
                                      h_flex()
                                        .gap(8)
                                        .items_center()
                                        .child(
                                          div()
                                            .text_size(13)
                                            .font_weight(600)
                                            .text_color(t.foreground)
                                            .truncate()
                                            .child(proj.name)
                                        )
                                        .when(pBlocked > 0, (el) =>
                                          el.child(
                                            div()
                                              .px(6)
                                              .py(1)
                                              .rounded(4)
                                              .bg(t.selected)
                                              .text_size(10.5)
                                              .font_weight(600)
                                              .text_color(t.blocked)
                                              .child(`${pBlocked} blocked`)
                                          )
                                        )
                                        .when(pWorking > 0, (el) =>
                                          el.child(
                                            div()
                                              .px(6)
                                              .py(1)
                                              .rounded(4)
                                              .bg(t.selected)
                                              .text_size(10.5)
                                              .text_color(t.working)
                                              .child(`${pWorking} working`)
                                          )
                                        )
                                    )
                                    .child(
                                      div()
                                        .text_size(11)
                                        .text_color(t.dim)
                                        .truncate()
                                        .child(
                                          `${folderCount} folder${folderCount === 1 ? "" : "s"} · ${spaceCount} space${spaceCount === 1 ? "" : "s"} · ${pTodos.length} to-do${pTodos.length === 1 ? "" : "s"}${pHigh > 0 ? ` (${pHigh} high)` : ""} · ${pRunbooks} runbook${pRunbooks === 1 ? "" : "s"}`
                                        )
                                    )
                                )
                                .child(
                                  h_flex()
                                    .gap(6)
                                    .flex_none()
                                    .items_center()
                                    .child(
                                      h_flex()
                                        .id(`dash-proj-focus-${proj.id}`)
                                        .h(26)
                                        .px(9)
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
                                          this.focusProject(proj, allSpaces);
                                        })
                                        .child("Open")
                                    )
                                    .child(
                                      h_flex()
                                        .id(`dash-proj-agent-${proj.id}`)
                                        .h(26)
                                        .px(9)
                                        .gap(4)
                                        .rounded(6)
                                        .items_center()
                                        .cursor_pointer()
                                        .border_1()
                                        .border_color(t.accent)
                                        .bg(t.selected)
                                        .text_size(11)
                                        .text_color(t.foreground)
                                        .hover((s) => s.bg(t.hover))
                                        .on_mouse_down("left", (_ev, cx) => {
                                          cx.stop_propagation();
                                          this.launchDefaultAgentForProject(proj, allSpaces, cx);
                                        })
                                        .child(svg(ICON.plus).size(11).text_color(t.accent))
                                        .child("Agent")
                                    )
                                );
                            })
                          )
                      )
                  )
                  // Recent Conversations Card (Harness-Agnostic 1-Click Resume)
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(
                        cardHeader("RECENT CONVERSATIONS", "Refresh", (icx) =>
                          this.refreshConversations(icx)
                        )
                      )
                      .child(
                        v_flex()
                          .p(10)
                          .gap(8)
                          .child(
                            h_flex()
                              .gap(6)
                              .items_center()
                              .child(
                                Input.new(this.convSearchInput)
                                  .flex_1()
                                  .h(28)
                                  .px(10)
                                  .rounded(6)
                                  .border_1()
                                  .border_color(t.border)
                                  .bg(t.raised)
                                  .text_size(12)
                              )
                              .children(
                                [
                                  { id: "all", label: "All" },
                                  { id: "pinned", label: "Pinned" },
                                  { id: "archived", label: "Archived" },
                                ].map((f) => {
                                  const active = this.convFilter === f.id;
                                  return div()
                                    .id(`dash-conv-filter-${f.id}`)
                                    .px(8)
                                    .py(4)
                                    .rounded(5)
                                    .cursor_pointer()
                                    .text_size(11)
                                    .font_weight(active ? 600 : 500)
                                    .text_color(active ? t.foreground : t.dim)
                                    .when(active, (el) => el.bg(t.selected))
                                    .when(!active, (el) => el.hover((s) => s.bg(t.hover).text_color(t.foreground)))
                                    .on_mouse_down("left", (_ev, icx) => {
                                      icx.stop_propagation();
                                      this.convFilter = f.id;
                                      this.refreshConversations(icx);
                                    })
                                    .child(f.label);
                                })
                              )
                          )
                          .children(
                            (() => {
                              const list = (this.conversations ?? []).filter((c) => {
                                if (this.convFilter === "pinned") return Boolean(c.pinned);
                                if (this.convFilter === "archived") return Boolean(c.archived);
                                return !c.archived;
                              });
                              if (this.convLoading && list.length === 0) {
                                return [
                                  div()
                                    .p(8)
                                    .text_size(12)
                                    .text_color(t.dim)
                                    .child("Loading conversations..."),
                                ];
                              }
                              if (list.length === 0) {
                                return [
                                  div()
                                    .p(8)
                                    .text_size(12)
                                    .text_color(t.dim)
                                    .child("No conversations match this filter."),
                                ];
                              }
                              return list.slice(0, 8).map((c) => {
                                const ws = c.workspaces?.[0]
                                  ? c.workspaces[0].split("/").filter(Boolean).pop()
                                  : "";
                                const dotColor =
                                  c.status === "running"
                                    ? t.working
                                    : c.status === "error"
                                      ? t.blocked
                                      : c.open
                                        ? (t.done ?? t.accent)
                                        : t.dim;
                                const hLabel = c.harness === "antigravity" ? "agy" : c.harness || "agent";
                                const meta = [
                                  hLabel,
                                  ws,
                                  c.stepCount ? `${c.stepCount} steps` : "",
                                  relTime(c.updatedAt),
                                ]
                                  .filter(Boolean)
                                  .join(" · ");
                                return h_flex()
                                  .id(`dash-conv-${c.id}`)
                                  .px(10)
                                  .py(8)
                                  .gap(10)
                                  .rounded(8)
                                  .items_center()
                                  .bg(t.raised)
                                  .border_1()
                                  .border_color(c.pinned ? t.accent : t.border)
                                  .hover((s) => s.bg(t.hover))
                                  .child(div().size(7).rounded(4).flex_none().bg(dotColor))
                                  .child(
                                    v_flex()
                                      .flex_1()
                                      .min_w(0)
                                      .gap(2)
                                      .child(
                                        h_flex()
                                          .gap(6)
                                          .items_center()
                                          .child(
                                            div()
                                              .flex_1()
                                              .min_w(0)
                                              .text_size(12.2)
                                              .font_weight(c.pinned ? 600 : 500)
                                              .text_color(t.foreground)
                                              .truncate()
                                              .child(c.title || "(untitled)")
                                          )
                                          .when(Boolean(c.subagentCount > 0), (el) =>
                                            el.child(
                                              h_flex()
                                                .px(5)
                                                .py(1)
                                                .gap(3)
                                                .rounded(4)
                                                .bg(t.selected)
                                                .items_center()
                                                .flex_none()
                                                .cursor_pointer()
                                                .tooltip(`${c.subagentCount} subagent${c.subagentCount === 1 ? "" : "s"} — click to open Subagents & Tasks`)
                                                .on_mouse_down("left", (_e, icx) => {
                                                  icx.stop_propagation();
                                                  setShared("james.tasks.target", {
                                                    conversationId: c.id,
                                                    harness: c.harness || "antigravity",
                                                    title: c.title || "",
                                                    at: Date.now(),
                                                  });
                                                  run("layout.select", { stack: "center-stage", child: "work" });
                                                  run("layout.select", { stack: "panel-body", child: "tasks" });
                                                  run("layout.show", { id: "panel" });
                                                })
                                                .child(svg(ICON.tasks).size(10).text_color(t.accent))
                                                .child(
                                                  div()
                                                    .text_size(10)
                                                    .text_color(t.accent)
                                                    .child(`${c.subagentCount}`),
                                                ),
                                            ),
                                          )
                                          .when(Boolean(c.hasArtifacts), (el) =>
                                            el.child(
                                              h_flex()
                                                .px(5)
                                                .py(1)
                                                .gap(3)
                                                .rounded(4)
                                                .bg(t.selected)
                                                .items_center()
                                                .flex_none()
                                                .cursor_pointer()
                                                .tooltip(`${c.artifactCount} artifact${c.artifactCount === 1 ? "" : "s"} — click to open Artifacts panel`)
                                                .on_mouse_down("left", (_e, icx) => {
                                                  icx.stop_propagation();
                                                  setShared("james.artifacts.target", {
                                                    conversationId: c.id,
                                                    harness: c.harness || "antigravity",
                                                    title: c.title || "",
                                                    at: Date.now(),
                                                  });
                                                  run("layout.select", { stack: "center-stage", child: "work" });
                                                  run("layout.select", { stack: "panel-body", child: "artifacts" });
                                                  run("layout.show", { id: "panel" });
                                                })
                                                .child(svg(ICON.file).size(10).text_color(t.accent))
                                                .child(
                                                  div()
                                                    .text_size(10)
                                                    .text_color(t.accent)
                                                    .child(`${c.artifactCount}`)
                                                )
                                            )
                                          )
                                      )
                                      .child(
                                        div()
                                          .text_size(10.8)
                                          .text_color(t.dim)
                                          .truncate()
                                          .child(meta)
                                      )
                                  )
                                  .child(
                                    h_flex()
                                      .gap(4)
                                      .flex_none()
                                      .items_center()
                                      .child(
                                        div()
                                          .id(`dash-conv-pin-${c.id}`)
                                          .size(24)
                                          .flex()
                                          .items_center()
                                          .justify_center()
                                          .rounded(5)
                                          .cursor_pointer()
                                          .text_color(c.pinned ? t.accent : t.dim)
                                          .tooltip(c.pinned ? "Unpin" : "Pin")
                                          .hover((s) => s.bg(t.background).text_color(t.foreground))
                                          .on_mouse_down("left", (_ev, icx) => {
                                            icx.stop_propagation();
                                            this.updateConversation(c, [c.pinned ? "--unpin" : "--pin"], icx);
                                          })
                                          .child(svg(c.pinned ? ICON.pinOff : ICON.pin).size(12))
                                      )
                                      .child(
                                        div()
                                          .id(`dash-conv-arc-${c.id}`)
                                          .size(24)
                                          .flex()
                                          .items_center()
                                          .justify_center()
                                          .rounded(5)
                                          .cursor_pointer()
                                          .text_color(t.dim)
                                          .tooltip(c.archived ? "Unarchive" : "Archive")
                                          .hover((s) => s.bg(t.background).text_color(t.foreground))
                                          .on_mouse_down("left", (_ev, icx) => {
                                            icx.stop_propagation();
                                            this.updateConversation(
                                              c,
                                              [c.archived ? "--unarchive" : "--archive"],
                                              icx
                                            );
                                          })
                                          .child(svg(ICON.archive).size(12))
                                      )
                                      .child(
                                        div()
                                          .id(`dash-conv-del-${c.id}`)
                                          .size(24)
                                          .flex()
                                          .items_center()
                                          .justify_center()
                                          .rounded(5)
                                          .cursor_pointer()
                                          .text_color(t.dim)
                                          .tooltip("Delete")
                                          .hover((s) => s.bg(t.background).text_color(t.blocked ?? t.ansi1))
                                          .on_mouse_down("left", (_ev, icx) => {
                                            icx.stop_propagation();
                                            this.deleteConversation(c, icx);
                                          })
                                          .child(svg(ICON.x).size(12))
                                      )
                                      .child(
                                        h_flex()
                                          .id(`dash-conv-resume-${c.id}`)
                                          .h(26)
                                          .px(9)
                                          .rounded(6)
                                          .items_center()
                                          .cursor_pointer()
                                          .border_1()
                                          .border_color(t.accent)
                                          .bg(t.selected)
                                          .text_size(11)
                                          .font_weight(600)
                                          .text_color(t.foreground)
                                          .hover((s) => s.bg(t.hover))
                                          .on_mouse_down("left", (_ev, icx) => {
                                            icx.stop_propagation();
                                            this.resumeConversation(c, icx);
                                          })
                                          .child(c.open ? "Focus" : "Resume")
                                      )
                                  );
                              });
                            })()
                          )
                      )
                  )
                  // Cross-Project Open To-dos Card
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(
                        cardHeader("OPEN TO-DOS (ALL PROJECTS)", tr("dash.open_all"), () =>
                          this.openGeneralPage("todos-page")
                        )
                      )
                      .child(
                        v_flex()
                          .p(10)
                          .gap(8)
                          .child(
                            h_flex()
                              .gap(6)
                              .items_center()
                              .child(
                                Input.new(this.todoInput)
                                  .flex_1()
                                  .h(30)
                                  .px(10)
                                  .rounded(7)
                                  .border_1()
                                  .border_color(t.border)
                                  .bg(t.canvas ?? t.raised)
                                  .text_size(12)
                                  .text_color(t.foreground)
                              )
                              .child(
                                (() => {
                                  const order = ["high", "medium", "low"];
                                  const color = prioColor(this.newTodoPriority, t);
                                  return h_flex()
                                    .id("dash-todo-prio-pick")
                                    .h(30)
                                    .px(9)
                                    .gap(5)
                                    .rounded(7)
                                    .flex_none()
                                    .items_center()
                                    .cursor_pointer()
                                    .border_1()
                                    .border_color(t.border)
                                    .bg(t.raised)
                                    .hover((s) => s.bg(t.hover))
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.newTodoPriority =
                                        order[(order.indexOf(this.newTodoPriority) + 1) % order.length];
                                      cx.notify();
                                    })
                                    .child(div().size(7).rounded(4).bg(color))
                                    .child(
                                      div()
                                        .text_size(11)
                                        .text_color(t.foreground)
                                        .child(tr(`todos.prio_${this.newTodoPriority}`))
                                    );
                                })()
                              )
                              .child(
                                h_flex()
                                  .id("dash-todo-add")
                                  .w(30)
                                  .h(30)
                                  .rounded(7)
                                  .flex_none()
                                  .items_center()
                                  .justify_center()
                                  .cursor_pointer()
                                  .border_1()
                                  .border_color(t.accent)
                                  .bg(t.selected)
                                  .hover((s) => s.bg(t.hover))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.addGeneralTodo(cx);
                                  })
                                  .child(svg(ICON.plus).size(13).text_color(t.foreground))
                              )
                          )
                          .when(allOpenTodos.length === 0, (col) =>
                            col.child(
                              div()
                                .p(6)
                                .text_size(12)
                                .text_color(t.dim)
                                .child(tr("todos.empty"))
                            )
                          )
                          .children(
                            allOpenTodos.slice(0, 8).map(({ bucket, scopeLabel, item }) => {
                              const pColor = prioColor(item.priority, t);
                              return h_flex()
                                .id(`dash-todo-${bucket}-${item.id}`)
                                .px(10)
                                .py(7)
                                .gap(8)
                                .rounded(7)
                                .items_center()
                                .bg(t.raised)
                                .border_1()
                                .border_color(t.border)
                                .hover((s) => s.bg(t.hover))
                                .child(
                                  h_flex()
                                    .id(`dash-chk-${bucket}-${item.id}`)
                                    .w(15)
                                    .h(15)
                                    .rounded(4)
                                    .flex_none()
                                    .items_center()
                                    .justify_center()
                                    .cursor_pointer()
                                    .border_1()
                                    .border_color(t.muted)
                                    .bg(t.canvas ?? t.background)
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.toggleTodo(bucket, item.id, cx);
                                    })
                                )
                                .child(
                                  h_flex()
                                    .id(`dash-prio-${bucket}-${item.id}`)
                                    .w(12)
                                    .h(18)
                                    .flex_none()
                                    .items_center()
                                    .justify_center()
                                    .cursor_pointer()
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.cycleTodoPriority(bucket, item.id, cx);
                                    })
                                    .child(div().size(7).rounded(4).bg(pColor))
                                )
                                .child(
                                  div()
                                    .flex_1()
                                    .min_w(0)
                                    .text_size(12.2)
                                    .text_color(t.foreground)
                                    .truncate()
                                    .child(item.text)
                                )
                                .child(
                                  div()
                                    .px(6)
                                    .py(2)
                                    .rounded(4)
                                    .flex_none()
                                    .bg(t.background)
                                    .text_size(10.5)
                                    .text_color(t.dim)
                                    .child(scopeLabel)
                                );
                            })
                          )
                      )
                  )
              )
              // Right Column (1/3): Apps + Routines + General Notes
              .child(
                v_flex()
                  .flex_grow(1)
                  .min_w(220)
                  .gap(16)
                  // Apps Quick-Nav Card
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(cardHeader(tr("dash.apps_section"), null, null))
                      .child(
                        v_flex()
                          .p(6)
                          .gap(2)
                          .child(
                            appRow(
                              "dash-app-todos",
                              ICON.todos,
                              tr("act.todos"),
                              tr("dash.open_count", { count: allOpenTodos.length }),
                              allOpenTodos.length > 0 ? t.accent : t.dim,
                              () => this.openGeneralPage("todos-page")
                            )
                          )
                          .child(
                            appRow(
                              "dash-app-runbook",
                              ICON.play,
                              tr("act.runbook"),
                              tr("dash.saved_count", { count: totalRunbookCount }),
                              t.dim,
                              () => this.openGeneralPage("runbook-page")
                            )
                          )
                          .child(
                            appRow(
                              "dash-app-notes",
                              ICON.notes,
                              tr("act.notes"),
                              `${(this.notesEditor.value() ?? "").length} ch`,
                              t.dim,
                              () => this.openGeneralPage("notes-page")
                            )
                          )
                          .child(
                            appRow(
                              "dash-app-routines",
                              ICON.clock,
                              tr("routines.title"),
                              failedRoutines.length > 0
                                ? `${failedRoutines.length} ${tr("routines.status_error").toLowerCase()}`
                                : tr("routines.active_count", { count: activeRoutines.length }),
                              failedRoutines.length > 0 ? (t.blocked ?? t.ansi1) : activeRoutines.length > 0 ? t.accent : t.dim,
                              () => this.openGeneralPage("routines-page")
                            )
                          )
                          .child(
                            (() => {
                              const gh = shared("james-github.cache") ?? {};
                              const ghIgnored = new Set(
                                Array.isArray(shared("james-github.ignored")) ? shared("james-github.ignored") : []
                              );
                              const mine = (Array.isArray(gh.mine) ? gh.mine : []).filter((p) => !ghIgnored.has(p.id));
                              const revs = (Array.isArray(gh.reviews) ? gh.reviews : []).filter((p) => !ghIgnored.has(p.id));
                              const repoCi = (Array.isArray(gh.repoCi) ? gh.repoCi : []).filter((p) => !ghIgnored.has(p.id));
                              const failing = [...mine, ...revs, ...repoCi].filter(
                                (p) => (p.ciState ?? p.state) === "FAILURE" || (p.ciState ?? p.state) === "ERROR"
                              ).length;
                              const total = mine.length + revs.length;
                              return appRow(
                                "dash-app-github",
                                ICON.github,
                                tr("gh.title"),
                                failing > 0
                                  ? `${failing} ${tr("gh.ci_fail").toLowerCase()}`
                                  : revs.length > 0
                                    ? `${revs.length} ${tr("gh.reviews_short")}`
                                    : total > 0
                                      ? tr("dash.open_count", { count: total })
                                      : "→",
                                failing > 0 ? (t.blocked ?? t.ansi1) : revs.length > 0 ? t.accent : t.dim,
                                () => this.openGeneralPage("github-page")
                              );
                            })()
                          )
                      )
                  )
                  // Routines Card
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(
                        cardHeader("ROUTINES", tr("dash.open_all"), () =>
                          this.openGeneralPage("routines-page")
                        )
                      )
                      .child(
                        v_flex()
                          .p(10)
                          .gap(6)
                          .when(routines.length === 0, (col) =>
                            col.child(
                              div()
                                .p(6)
                                .text_size(12)
                                .text_color(t.dim)
                                .child("No routines configured yet.")
                            )
                          )
                          .children(
                            routines.slice(0, 5).map((r) => {
                              const dotColor =
                                r.lastStatus === "error"
                                  ? (t.blocked ?? t.ansi1)
                                  : r.enabled
                                    ? (t.done ?? t.ansi2)
                                    : t.dim;
                              return h_flex()
                                .id(`dash-rt-${r.id}`)
                                .px(10)
                                .py(7)
                                .gap(8)
                                .rounded(7)
                                .items_center()
                                .bg(t.raised)
                                .border_1()
                                .border_color(t.border)
                                .hover((s) => s.bg(t.hover))
                                .child(div().size(7).rounded(4).flex_none().bg(dotColor))
                                .child(
                                  v_flex()
                                    .flex_1()
                                    .min_w(0)
                                    .gap(1)
                                    .child(
                                      div()
                                        .text_size(12)
                                        .font_weight(500)
                                        .text_color(t.foreground)
                                        .truncate()
                                        .child(r.name || "Routine")
                                    )
                                    .child(
                                      div()
                                        .text_size(10.5)
                                        .text_color(t.dim)
                                        .truncate()
                                        .child(
                                          r.scheduleKind === "daily"
                                            ? `Daily ${r.dailyTime || "09:00"}`
                                            : `Every ${r.intervalMinutes || 30}m`
                                        )
                                    )
                                )
                                .child(
                                  h_flex()
                                    .id(`dash-rt-run-${r.id}`)
                                    .px(7)
                                    .py(3)
                                    .rounded(5)
                                    .flex_none()
                                    .cursor_pointer()
                                    .border_1()
                                    .border_color(t.border)
                                    .bg(t.background)
                                    .text_size(10.5)
                                    .text_color(t.muted)
                                    .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.runRoutineNow(r, cx);
                                    })
                                    .child("Run")
                                );
                            })
                          )
                      )
                  )
                  // General Notes Scratchpad Card
                  .child(
                    v_flex()
                      .w_full()
                      .rounded(10)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .child(
                        cardHeader(tr("dash.notes_section"), tr("dash.open_all"), () =>
                          this.openGeneralPage("notes-page")
                        )
                      )
                      .child(
                        div()
                          .h(180)
                          .p(8)
                          .child(Editor.new(this.notesEditor).size_full())
                      )
                  )
              )
          )
          // Row 1b: Tokens, Context & RTK Savings (from coordinator snapshot)
          .child(
            v_flex()
              .id("dash-tokens-rtk-card")
              .w_full()
              .p(12)
              .gap(10)
              .rounded(10)
              .border_1()
              .border_color(t.border)
              .bg(t.background)
              .child(
                h_flex()
                  .w_full()
                  .items_center()
                  .justify_between()
                  .gap(8)
                  .child(
                    h_flex()
                      .gap(8)
                      .items_center()
                      .child(svg(ICON.sliders).size(12).text_color(t.accent))
                      .child(
                        div()
                          .text_size(11)
                          .font_weight(700)
                          .text_color(t.dim)
                          .child("TOKENS & RTK SAVINGS")
                      )
                      .when(Boolean(tokenSnap), (el) =>
                        el.child(
                          div()
                            .px(6)
                            .py(1)
                            .rounded(4)
                            .border_1()
                            .border_color(tokenSnap.useRtk ? t.accent : t.border)
                            .bg(tokenSnap.useRtk ? t.selected : t.raised)
                            .text_size(10)
                            .font_weight(600)
                            .text_color(tokenSnap.useRtk ? t.accent : t.muted)
                            .child(tokenSnap.useRtk ? "RTK ON" : "RTK OFF")
                        )
                      )
                  )
                  .child(
                    div()
                      .id("dash-tokens-settings")
                      .px(7)
                      .py(2)
                      .rounded(4)
                      .cursor_pointer()
                      .text_size(11)
                      .text_color(t.accent)
                      .hover((s) => s.bg(t.hover))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        openOverlay({
                          mod: "james-settings",
                          kind: "dialog",
                          width: 940,
                          height: 660,
                          props: { section: "tokens" },
                        });
                      })
                      .child("Token Settings")
                  )
              )
              .when(!tokenSnap && !hasHarnessTok, (el) =>
                el.child(
                  div()
                    .text_size(11.5)
                    .text_color(t.dim)
                    .child("Waiting for coordinator snapshot (session tokens and RTK savings)...")
                )
              )
              .when(Boolean(tokenSnap || hasHarnessTok), (el) =>
                el.child(
                  h_flex()
                    .w_full()
                    .gap(12)
                    .items_start()
                    // Session Tokens & Context Window
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .p(10)
                        .gap(4)
                        .rounded(7)
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .child(div().text_size(10.5).font_weight(600).text_color(t.dim).child("ACTIVE SESSION"))
                        .when(hasHarnessTok, (s) =>
                          s
                            .child(
                              h_flex()
                                .gap(8)
                                .items_baseline()
                                .child(
                                  div()
                                    .text_size(16)
                                    .font_weight(700)
                                    .text_color(t.foreground)
                                    .child(`${formatTokens(harnessSnap.inputTokens)} in · ${formatTokens(harnessSnap.outputTokens)} out`)
                                )
                                .when((harnessSnap.cacheReadTokens ?? 0) > 0, (c) =>
                                  c.child(
                                    div()
                                      .text_size(11)
                                      .text_color(t.muted)
                                      .child(`${formatTokens(harnessSnap.cacheReadTokens)} cache`)
                                  )
                                )
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(ctxColor)
                                .child(
                                  ctxUsed > 0
                                    ? ctxWin > 0
                                      ? `Context ${formatTokens(ctxUsed)} / ${formatTokens(ctxWin)} (${ctxPct}%)`
                                      : `Context ${formatTokens(ctxUsed)} tokens`
                                    : harnessSnap.model || "No context window reported"
                                )
                            )
                            .when(ctxPct !== null, (c) =>
                              c.child(
                                div()
                                  .w_full()
                                  .h(4)
                                  .rounded(2)
                                  .bg(t.background)
                                  .overflow_hidden()
                                  .child(
                                    div()
                                      .h(4)
                                      .w(`${ctxPct}%`)
                                      .rounded(2)
                                      .bg(ctxColor)
                                  )
                              )
                            )
                        )
                        .when(!hasHarnessTok, (s) =>
                          s.child(div().text_size(11.5).text_color(t.muted).child("No active harness token telemetry"))
                        )
                    )
                    // RTK Compression Savings
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .p(10)
                        .gap(4)
                        .rounded(7)
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .child(div().text_size(10.5).font_weight(600).text_color(t.dim).child("RTK SAVINGS"))
                        .when(Boolean(rtk?.available), (s) =>
                          s
                            .child(
                              h_flex()
                                .gap(8)
                                .items_baseline()
                                .child(
                                  div()
                                    .text_size(16)
                                    .font_weight(700)
                                    .text_color(t.accent)
                                    .child(`${formatTokens(rtk.savedTokens)} saved`)
                                )
                                .child(
                                  div()
                                    .text_size(11.5)
                                    .font_weight(600)
                                    .text_color(t.foreground)
                                    .child(`${rtkPct.toFixed(1)}%`)
                                )
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(t.muted)
                                .child(
                                  `${rtk.totalCommands ?? 0} cmds · ${formatTokens(rtk.inputTokens)} raw → ${formatTokens(rtk.outputTokens)} out`
                                )
                            )
                            .when(rtkTop.length > 0, (c) =>
                              c.child(
                                h_flex()
                                  .gap(6)
                                  .flex_wrap()
                                  .pt(2)
                                  .children(
                                    rtkTop.map((cmd) =>
                                      div()
                                        .px(6)
                                        .py(1)
                                        .rounded(4)
                                        .bg(t.background)
                                        .border_1()
                                        .border_color(t.border)
                                        .text_size(10)
                                        .text_color(t.muted)
                                        .child(`${cmd.command} · ${cmd.savedDisplay} (${Number(cmd.savedPct || 0).toFixed(0)}%)`)
                                    )
                                  )
                              )
                            )
                        )
                        .when(!rtk?.available, (s) =>
                          s.child(div().text_size(11.5).text_color(t.muted).child("RTK not installed on PATH"))
                        )
                    )
                    // Tools & Quota Availability Note
                    .child(
                      v_flex()
                        .w(210)
                        .flex_none()
                        .p(10)
                        .gap(4)
                        .rounded(7)
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .child(div().text_size(10.5).font_weight(600).text_color(t.dim).child("TOKEN TOOLS"))
                        .child(
                          div()
                            .text_size(11.5)
                            .font_weight(600)
                            .text_color(t.foreground)
                            .child(`${tokenInstalled.length} installed · ${tokenMissing.length} missing`)
                        )
                        .child(
                          div()
                            .text_size(10.5)
                            .text_color(t.muted)
                            .truncate()
                            .child(tokenInstalled.length > 0 ? tokenInstalled.join(", ") : "None detected")
                        )
                        .child(
                          div()
                            .text_size(10)
                            .text_color(t.dim)
                            .child("Provider billing quota not reported by harness")
                        )
                    )
                )
              )
          )
          // Long-term memory (ai-memory) compact card via snapshot
          .child((() => {
            const mem = shared("james.snapshot.aiMemory") ?? null;
            if (!mem?.installed) {
              return h_flex()
                .id("dash-ai-memory-card")
                .w_full()
                .px(12)
                .py(7)
                .gap(8)
                .items_center()
                .rounded(8)
                .bg(t.surface)
                .border_1()
                .border_color(t.border)
                .child(div().text_size(10.5).font_weight(600).text_color(t.dim).child("AI-MEMORY"))
                .child(
                  div()
                    .text_size(11)
                    .text_color(t.muted)
                    .child("Not installed · install akitaonrails/ai-memory (https://aimemory.sh/install/) to enable shared agent memory")
                );
            }
            const statusText = mem.running ? "Running" : "Stopped";
            const statusColor = mem.running ? (t.done ?? t.accent) : t.muted;
            const wrapText = mem.enabled ? "Wrap: ON" : "Wrap: OFF";
            return h_flex()
              .id("dash-ai-memory-card")
              .w_full()
              .px(12)
              .py(9)
              .gap(10)
              .items_center()
              .rounded(8)
              .bg(t.surface)
              .border_1()
              .border_color(t.border)
              .child(div().text_size(10.5).font_weight(600).text_color(t.dim).child("AI-MEMORY"))
              .child(
                div()
                  .text_size(11.5)
                  .font_weight(600)
                  .text_color(statusColor)
                  .child(statusText)
              )
              .child(div().text_size(11).text_color(t.muted).child(wrapText))
              .when(Boolean(mem.version), (el) =>
                el.child(div().text_size(10.5).text_color(t.dim).child(mem.version))
              )
              .when(Boolean(mem.summary), (el) =>
                el.child(div().flex_1().min_w(0).truncate().text_size(10.5).text_color(t.muted).child(mem.summary.split("\n")[0]))
              );
          })())
      );
  }
}
