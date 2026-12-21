// Agentic To-do list mod inspired by over9k-todo:
// - Clean minimal UI with Space, General, and All tabs
// - Inline @due date (@today, @tomorrow, @mon..@sun, @HH:MM, @YYYY-MM-DD) and !high/!low priority parsing
// - Double-click to edit inline, expandable notes, collapsible Done section
// - Send to a running agent in this space (via `hc send`) or start a new Default Agent tab
// - Live synced with ~/.local/share/james-herdr/todos.json and the `james-todo` CLI
import { View, div, svg, image } from "gpui-kit";
import { fetchLaunchSpec } from "./launch-spec.js";
import { DAYS, parseQuickInput } from "./quick-parse.js";
import { v_flex, h_flex, Input, InputState, Textarea, TextareaState } from "gpui-base";
import {
  agents,
  spaces,
  panes,
  focused,
  run,
  exec,
  hc,
  openOverlay,
  theme,
  shared,
  setShared,
  props,
  home,
  appHome,
  readTextFile,
  watchFolder,
  notify as appNotify,
  checking,
} from "herdr";
import { tr } from "./i18n.js";

const UNDO_TTL_MS = 5000;
function pushUndo(entry) {
  const now = Date.now();
  const active = (Array.isArray(shared("james.undo")) ? shared("james.undo") : []).filter(
    (item) => item && typeof item.expiresAt === "number" && item.expiresAt > now
  );
  const next = { ...entry, id: `undo-${now}-${Math.random().toString(36).slice(2, 7)}`, expiresAt: now + UNDO_TTL_MS };
  setShared("james.undo", [next, ...active].slice(0, 10));
}

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

const ICON = {
  check: "mods/james-chrome/check.svg",
  close: "mods/james-chrome/x.svg",
  bot: "mods/james-todos/bot.svg",
  copy: "mods/better-files/icons/copy.svg",
  note: "mods/activity-bar/icons/notes.svg",
  move: "mods/james-chrome/layers.svg",
  sparkles: "mods/source-control/icons/sparkles.svg",
  chevronDown: "mods/workspace-chrome/chevron-down.svg",
  chevronRight: "mods/workspace-chrome/chevron-right.svg",
  plus: "mods/workspace-chrome/plus.svg",
};

const STORE_KEY = "james-todos.data";
const GLOBAL_KEY = "__global__";
const STORE_DIR = `${home()}/.local/share/james-herdr`;
const STORE_FILE = `${STORE_DIR}/todos.json`;
const GUIDE_FILE = `${STORE_DIR}/AGENT_GUIDE.md`;
const AGENT_BIN = `${home()}/.local/bin/jh`;

const PRIO_ORDER = ["medium", "high", "low"];
const PRIO_RANK = { high: 0, medium: 1, low: 2 };
const prioColor = (t, p) =>
  p === "high" ? t.ansi1 : p === "low" ? t.ansi2 : t.accent;

function formatDue(ts) {
  if (!ts) return null;
  const now = new Date();
  const d = new Date(ts);
  const overdue = ts < now.getTime();
  if (overdue) return { label: "overdue", overdue: true };
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const dayDiff = Math.floor((ts - startToday) / 86400000);
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  const hm = d.getHours() === 18 && d.getMinutes() === 0 ? "" : ` ${hh}:${mm}`;
  if (dayDiff === 0) return { label: `today${hm}`, overdue: false };
  if (dayDiff === 1) return { label: `tomorrow${hm}`, overdue: false };
  if (dayDiff < 7) return { label: `${DAYS[d.getDay()]}${hm}`, overdue: false };
  return { label: `${d.getMonth() + 1}/${d.getDate()}`, overdue: false };
}

function formatDoneAt(ts) {
  if (!ts) return "";
  const now = new Date();
  const d = new Date(ts);
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const dayDiff = Math.floor((startToday - new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()) / 86400000);
  if (dayDiff <= 0) {
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  }
  if (dayDiff === 1) return "yesterday";
  if (dayDiff < 7) return DAYS[d.getDay()];
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

function findProject(space, folder) {
  const projects = shared("james.projects.v2")?.projects ?? [];
  if (space?.id) {
    const bySpace = projects.find((p) => (p.spaceIds ?? []).includes(space.id));
    if (bySpace) return bySpace;
  }
  if (folder) {
    const norm = folder.replace(/\/+$/, "");
    const byFolder = projects.find((p) =>
      (p.folders ?? []).some((f) => {
        const fp = (f.path ?? "").replace(/\/+$/, "");
        return fp && (norm === fp || norm.startsWith(fp + "/"));
      })
    );
    if (byFolder) return byFolder;
  }
  return null;
}

function activeSpaceInfo() {
  const space = spaces().find((s) => s.active);
  const f = focused();
  const pane = f?.pane ? panes().find((p) => p.pane === f.pane) : null;
  const folder = space?.folder || pane?.cwd || f?.cwd || "";
  const proj = findProject(space, folder);
  const scopeId = proj?.id || folder || space?.id || GLOBAL_KEY;
  const label = proj?.name || space?.name || folder.split(/[\\/]/).pop() || "Space";
  return { space, scopeId, label, proj, folder };
}

function bucketLabel(bucketKey) {
  if (bucketKey === GLOBAL_KEY) return "General";
  const proj = (shared("james.projects.v2")?.projects ?? []).find((p) => p.id === bucketKey);
  if (proj) return proj.name;
  const match = spaces().find((s) => s.folder === bucketKey || s.id === bucketKey);
  return match?.name || bucketKey.split(/[\\/]/).pop() || "Space";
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

export default class JamesTodos extends View {
  init(_props, cx) {
    this.fixedGeneral = props()?.scope === "general";
    this.tab = this.fixedGeneral ? "general" : "space"; // "space" | "general" | "all"
    this.generalFilter = "all"; // fixedGeneral page: bucket key or "all"
    this.newPriority = "medium";
    this.expandedNoteId = null;
    this.botCardId = null;
    this.editingId = null;
    this.editingBucket = null;
    this.hotId = null;
    this.doneFolded = false;
    this.doneLimit = 5;
    this.agentCliReady = false;
    this.settingUpCli = false;
    this.lastDiskJson = null;
    this.lastDirtySeen = Number(shared("james-todos.dirty")) || 0;

    this.input = InputState.new({ placeholder: "Add a to-do (!high @tomorrow)" });
    this.input.on("submit", (_ev, cx) => this.addTodo(cx));

    this.searchQuery = "";
    this.searchInput = InputState.new({ placeholder: "Filter to-dos… (/)" });
    this.searchInput.on("change", (_ev, cx) => {
      this.searchQuery = this.searchInput.value() ?? "";
      cx.notify();
    });

    this.editInput = InputState.new({ placeholder: "Edit to-do…" });
    this.editInput.on("submit", (_ev, cx) => this.commitEdit(cx));

    this.noteInput = TextareaState.new({
      placeholder: tr("todos.note_placeholder"),
      value: "",
      rows: 3,
    });
    this.noteInput.on("change", (_ev, cx) => {
      if (!this.expandedNoteId) return;
      this.updateTodo(
        this.expandedNoteId.bucket,
        this.expandedNoteId.id,
        { note: this.noteInput.value() },
        cx,
        false
      );
    });

    if (checking()) return;
    this.checkAgentCli(cx);
    this.loadFromDisk(cx, true);
    this.watchDisk(cx);
    cx.timer.every(1500, (timerCx) => this.loadFromDisk(timerCx, false));
  }

  checkAgentCli(cx) {
    exec("test", ["-x", AGENT_BIN])
      .then((r) => {
        const ready = r.code === 0;
        if (ready !== this.agentCliReady) {
          this.agentCliReady = ready;
          cx.notify();
        }
      })
      .catch(() => {});
  }

  setupAgentCli(cx) {
    if (this.settingUpCli) return;
    this.settingUpCli = true;
    cx.notify();
    const script = `${appHome()}/mods/james-todos/setup.sh`;
    cx.spawn(async (spawnCx) => {
      try {
        const r = await exec("sh", [script]);
        if (r.code !== 0) throw new Error((r.stderr || r.stdout || "Setup failed").trim());
        this.agentCliReady = true;
        notify({
          title: "To-do Agent CLI enabled",
          body: "Agents can now run `jh todo` from any terminal.",
        });
      } catch (e) {
        notify({
          title: "To-do setup failed",
          body: String(e?.message ?? e),
          level: "error",
        });
      } finally {
        this.settingUpCli = false;
        spawnCx.notify();
      }
    });
  }

  watchDisk(cx) {
    if (this.watchingDisk) return;
    this.watchingDisk = true;
    cx.spawn(async (spawnCx) => {
      try {
        while (this.watchingDisk) {
          await watchFolder(STORE_DIR);
          if (this.watchingDisk) this.loadFromDisk(spawnCx, false);
        }
      } catch {
        this.watchingDisk = false;
      }
    });
  }

  loadFromDisk(cx, migrateIfMissing = false) {
    if (this.readingDisk) return;
    this.readingDisk = true;
    cx.spawn(async (spawnCx) => {
      try {
        const raw = await readTextFile(STORE_FILE).catch(() => null);
        if (raw && raw.trim()) {
          if (raw !== this.lastDiskJson) {
            const parsed = JSON.parse(raw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              const migrated = this.migrateLegacyBuckets(parsed);
              if (migrated.changed) {
                this.saveAll(migrated.data);
              } else {
                this.lastDiskJson = raw;
                setShared(STORE_KEY, parsed);
              }
              spawnCx.notify();
            }
          }
        } else if (migrateIfMissing) {
          const existing = this.getData();
          if (Object.keys(existing).length > 0) {
            const migrated = this.migrateLegacyBuckets(existing);
            this.saveAll(migrated.data);
          }
        }
      } catch {
        // ignore partial writes
      } finally {
        this.readingDisk = false;
      }
    });
  }

  persistToDisk(data) {
    const json = JSON.stringify(data, null, 2) + "\n";
    this.lastDiskJson = json;
    exec("env", [
      `JT_DIR=${STORE_DIR}`,
      `JT_FILE=${STORE_FILE}`,
      `JT_DATA=${json}`,
      "sh",
      "-c",
      'mkdir -p "$JT_DIR" && printf "%s" "$JT_DATA" > "$JT_FILE.tmp" && mv "$JT_FILE.tmp" "$JT_FILE"',
    ]).catch(() => {});
  }

  migrateLegacyBuckets(data) {
    const projects = shared("james.projects.v2")?.projects ?? [];
    if (!projects.length) return { data, changed: false };
    let next = null;
    for (const proj of projects) {
      const pid = proj.id;
      if (!pid) continue;
      const legacyKeys = new Set([
        ...(proj.spaceIds ?? []),
        ...(proj.folders ?? []).map((f) => f.path).filter(Boolean),
      ].filter((k) => k && k !== pid && k !== GLOBAL_KEY));
      for (const k of legacyKeys) {
        if (!(k in data)) continue;
        if (!next) next = { ...data };
        const existing = Array.isArray(next[pid]) ? next[pid] : [];
        const seen = new Set(existing.map((x) => x.id));
        const incoming = Array.isArray(next[k]) ? next[k] : [];
        const merged = [...existing];
        for (const item of incoming) {
          if (item && !seen.has(item.id)) {
            seen.add(item.id);
            merged.push(item);
          }
        }
        next[pid] = merged;
        delete next[k];
      }
    }
    return next ? { data: next, changed: true } : { data, changed: false };
  }

  getData() {
    const raw = shared(STORE_KEY);
    return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  }

  saveAll(nextData) {
    setShared(STORE_KEY, nextData);
    this.persistToDisk(nextData);
  }

  saveList(bucketKey, list) {
    this.saveAll({ ...this.getData(), [bucketKey]: list });
  }

  targetAddBucket() {
    if (this.tab === "general") return GLOBAL_KEY;
    return activeSpaceInfo().scopeId;
  }

  addTodo(cx) {
    const raw = (this.input.value() ?? "").trim();
    if (!raw) return;
    const { text, priority, due } = parseQuickInput(raw, this.newPriority);
    if (!text) return;
    const bucket = this.targetAddBucket();
    const list = [...(this.getData()[bucket] ?? [])];
    const samePrio = list.filter((x) => !x.done && (x.priority ?? "medium") === priority);
    const maxOrder = samePrio.reduce(
      (max, x, idx) => Math.max(max, typeof x.order === "number" ? x.order : idx),
      -1
    );
    list.push({
      id: `${Math.random().toString(36).slice(2, 6)}${Date.now().toString(36).slice(-4)}`,
      text,
      note: "",
      priority,
      order: maxOrder + 1,
      due,
      done: false,
      doneAt: null,
    });
    this.saveList(bucket, list);
    this.input.set_value("");
    cx.notify();
  }

  updateTodo(bucket, id, patch, cx, notifyNow = true) {
    const list = (this.getData()[bucket] ?? []).map((item) =>
      item.id === id ? { ...item, ...patch } : item
    );
    this.saveList(bucket, list);
    if (notifyNow) cx.notify();
  }

  toggleTodo(bucket, id, cx) {
    const prevList = this.getData()[bucket] ?? [];
    const target = prevList.find((item) => item.id === id);
    const list = prevList.map((item) =>
      item.id === id
        ? { ...item, done: !item.done, doneAt: !item.done ? Date.now() : null }
        : item
    );
    this.saveList(bucket, list);
    if (this.botCardId === id) this.botCardId = null;
    if (target && !target.done) {
      pushUndo({ kind: "todo.archive", label: target.text, payload: { bucket, todoId: id } });
      appNotify({
        title: "Archived to-do",
        body: `"${String(target.text ?? "").slice(0, 60)}" — Ctrl+Z or Undo within 5s`,
        level: "info",
        timeout: UNDO_TTL_MS,
        action: { name: "better-sidebar.undo" },
      });
    }
    cx.notify();
  }

  cyclePriority(bucket, item, cx) {
    const cur = item.priority ?? "medium";
    const next = PRIO_ORDER[(PRIO_ORDER.indexOf(cur) + 1) % PRIO_ORDER.length];
    this.updateTodo(bucket, item.id, { priority: next }, cx);
  }

  moveOrder(bucket, item, delta, cx) {
    const prio = item.priority ?? "medium";
    const list = [...(this.getData()[bucket] ?? [])];
    const group = list
      .map((x, idx) => ({ x, idx }))
      .filter(({ x }) => !x.done && (x.priority ?? "medium") === prio)
      .sort((a, b) => {
        const oa = typeof a.x.order === "number" ? a.x.order : a.idx;
        const ob = typeof b.x.order === "number" ? b.x.order : b.idx;
        return oa - ob || a.idx - b.idx;
      });
    const pos = group.findIndex(({ x }) => x.id === item.id);
    const targetPos = pos + delta;
    if (pos < 0 || targetPos < 0 || targetPos >= group.length) return;
    const reordered = group.map(({ x }) => x);
    const [moved] = reordered.splice(pos, 1);
    reordered.splice(targetPos, 0, moved);
    const orderById = new Map(reordered.map((x, idx) => [x.id, idx]));
    const nextList = list.map((x) =>
      orderById.has(x.id) ? { ...x, order: orderById.get(x.id) } : x
    );
    this.saveList(bucket, nextList);
    cx.notify();
  }

  startEdit(bucket, item, cx) {
    this.editingId = item.id;
    this.editingBucket = bucket;
    this.editInput.set_value(item.text ?? "");
    cx.timer.after(20, () => {
      if (this.editingId === item.id) this.editInput.focus();
    });
    cx.notify();
  }

  commitEdit(cx) {
    if (!this.editingId || !this.editingBucket) return;
    const raw = (this.editInput.value() ?? "").trim();
    const id = this.editingId;
    const bucket = this.editingBucket;
    this.editingId = null;
    this.editingBucket = null;
    if (raw) this.updateTodo(bucket, id, { text: raw }, cx);
    else cx.notify();
  }

  toggleNote(bucket, item, cx) {
    if (this.expandedNoteId?.id === item.id) {
      this.expandedNoteId = null;
    } else {
      this.expandedNoteId = { bucket, id: item.id };
      this.botCardId = null;
      this.noteInput.set_value(item.note ?? "");
      cx.timer.after(20, () => {
        if (this.expandedNoteId?.id === item.id) this.noteInput.focus();
      });
    }
    cx.notify();
  }

  moveScope(bucket, item, cx) {
    const info = activeSpaceInfo();
    const toBucket = bucket === GLOBAL_KEY ? info.scopeId : GLOBAL_KEY;
    if (bucket === toBucket) return;
    const data = this.getData();
    const fromList = (data[bucket] ?? []).filter((x) => x.id !== item.id);
    const toList = [item, ...(data[toBucket] ?? [])];
    this.saveAll({ ...data, [bucket]: fromList, [toBucket]: toList });
    if (this.expandedNoteId?.id === item.id) this.expandedNoteId = null;
    if (this.botCardId === item.id) this.botCardId = null;
    cx.notify();
  }

  deleteTodo(bucket, id, cx) {
    const prevList = this.getData()[bucket] ?? [];
    const idx = prevList.findIndex((item) => item.id === id);
    const target = idx >= 0 ? prevList[idx] : null;
    const list = prevList.filter((item) => item.id !== id);
    this.saveList(bucket, list);
    if (this.expandedNoteId?.id === id) this.expandedNoteId = null;
    if (this.botCardId === id) this.botCardId = null;
    if (target) {
      pushUndo({ kind: "todo.delete", label: target.text, payload: { bucket, item: target, index: idx } });
      appNotify({
        title: "Deleted to-do",
        body: `"${String(target.text ?? "").slice(0, 60)}" — Ctrl+Z or Undo within 5s`,
        level: "info",
        timeout: UNDO_TTL_MS,
        action: { name: "better-sidebar.undo" },
      });
    }
    cx.notify();
  }

  clearDone(entries, cx) {
    const data = { ...this.getData() };
    const touched = new Set(entries.filter((e) => e.item.done).map((e) => e.bucket));
    for (const b of touched) {
      data[b] = (data[b] ?? []).filter((x) => !x.done);
    }
    this.saveAll(data);
    cx.notify();
  }

  buildPrompt(todo) {
    const shortId = String(todo.id ?? "").slice(0, 8);
    const body = todo.note?.trim() ? `${todo.text}\n\n${todo.note.trim()}` : todo.text;
    const activeSpace = spaces().find((s) => s.active);
    const bucket = this.bucketOf(todo.id);
    const targetSpaceId = bucket && bucket !== GLOBAL_KEY ? bucket : activeSpace?.id;
    const proj = targetSpaceId
      ? (shared("james.projects.v2")?.projects ?? []).find((p) => (p.spaceIds ?? []).includes(targetSpaceId)) ?? null
      : null;
    const parts = [body];
    if (this.agentCliReady) {
      parts.push(`(Herdr To-do ID: ${shortId} — run \`jh todo done ${shortId}\` when completed. CLI guide: ${GUIDE_FILE})`);
    }
    if (proj && (proj.instructions?.trim() || (proj.folders?.length ?? 0) > 0)) {
      const linked = (proj.folders ?? [])
        .map((f) => `${f.path}${f.role ? ` (${f.role})` : ""}`)
        .join(", ");
      parts.push(
        `Project "${proj.name}" context: ${STORE_DIR}/projects/${proj.id}.md` +
          (linked ? ` | Linked folders: ${linked}` : "")
      );
    }
    return parts.join("\n\n");
  }

  copyPrompt(todo, cx) {
    cx.write_to_clipboard(this.buildPrompt(todo));
    this.copiedTodoId = todo.id;
    cx.notify();
    cx.timer.after(1500, (timerCx) => {
      if (this.copiedTodoId === todo.id) {
        this.copiedTodoId = null;
        timerCx.notify();
      }
    });
  }

  sendToRunningAgent(agent, todo, cx) {
    this.botCardId = null;
    const prompt = this.buildPrompt(todo);
    hc(["send", agent.address, prompt]).catch(() => null);
    run("pane.focus", { terminal: agent.address });
    notify({
      title: `Sent to ${agentTitle(agent)}`,
      body: todo.text,
    });
    cx.notify();
  }

  startNewAgent(bucket, todo, cx) {
    this.botCardId = null;
    const def = shared("james.defaultAgent");
    if (!def?.run) {
      openOverlay({
        mod: "james-settings",
        kind: "dialog",
        width: 600,
        height: 500,
        props: { section: "default-agent" },
      });
      cx.notify();
      return;
    }
    const allSpaces = spaces();
    const targetSpace =
      allSpaces.find((s) => s.folder === bucket || s.id === bucket) ??
      allSpaces.find((s) => s.active) ??
      allSpaces[0];
    const prompt = this.buildPrompt(todo);
    const bin = (def.run?.[0] ?? "").split("/").pop();
    cx.spawn(async (spawnCx) => {
      const spec = await fetchLaunchSpec({
        harness: bin,
        baseBin: def.run?.[0],
        prompt,
        extraArgs: def.run.slice(1),
      });
      const finalArgv = spec?.argv ?? def.run;
      const finalTask = spec ? spec.promptArg : prompt;
      const sid = targetSpace?.id || spaces().find((s) => s.active)?.id;
      const beforeTabs = new Set((spaces().find((s) => s.id === sid)?.tabs ?? []).map((t) => t.id));
      run("layout.select", { stack: "center-stage", child: "work" });
      run("tab.new", {
        name: todo.text.slice(0, 28),
        space: targetSpace?.id,
        focus: true,
        argv: finalArgv,
        ...(finalTask ? { task: finalTask } : {}),
      });
      if (sid) focusNewTabAfterLaunch(spawnCx, sid, beforeTabs, todo.text.slice(0, 28));
      spawnCx.notify();
    });
  }

  runningAgentsFor(bucket) {
    const all = agents();
    const allSpaces = spaces();
    const targetSpace =
      allSpaces.find((s) => s.folder === bucket || s.id === bucket) ??
      allSpaces.find((s) => s.active);
    const tabIds = new Set((targetSpace?.tabs ?? []).map((tb) => tb.id));
    const inSpace = all.filter((a) => tabIds.has(a.tab));
    return (inSpace.length > 0 ? inSpace : all).slice(0, 4);
  }

  renderBotCard(bucket, item, t) {
    const running = this.runningAgentsFor(bucket);
    const def = shared("james.defaultAgent");
    const statusDot = (st) =>
      st === "working"
        ? t.working
        : st === "blocked"
        ? t.blocked
        : st === "done"
        ? t.done
        : t.dim;

    return v_flex()
      .id(`todo-botcard-${item.id}`)
      .ml(22)
      .mr(4)
      .mb(6)
      .p(8)
      .gap(6)
      .rounded(8)
      .border_1()
      .border_color(t.border)
      .bg(t.raised)
      .when(running.length > 0, (card) =>
        card
          .child(
            div()
              .px(4)
              .text_size(10.5)
              .text_color(t.dim)
              .child("Current conversation")
          )
          .children(
            running.map((a) =>
              h_flex()
                .id(`todo-send-ag-${item.id}-${a.address}`)
                .h(26)
                .px(6)
                .gap(7)
                .rounded(6)
                .items_center()
                .cursor_pointer()
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  this.sendToRunningAgent(a, item, cx);
                })
                .when(Boolean(a.program?.icon), (el) =>
                  el.child(
                    a.program.tint
                      ? svg(a.program.icon).size(13).flex_none().text_color(t.muted)
                      : image(a.program.icon).size(13).flex_none()
                  )
                )
                .child(
                  div()
                    .flex_1()
                    .min_w(0)
                    .truncate()
                    .text_size(12)
                    .text_color(t.foreground)
                    .child(agentTitle(a))
                )
                .child(div().size(6).rounded_full().flex_none().bg(statusDot(a.status)))
            )
          )
      )
      .child(
        div()
          .px(4)
          .when(running.length > 0, (e) => e.pt(2))
          .text_size(10.5)
          .text_color(t.dim)
          .child("New conversation")
      )
      .child(
        h_flex()
          .id(`todo-new-ag-${item.id}`)
          .h(26)
          .px(6)
          .gap(6)
          .rounded(6)
          .items_center()
          .cursor_pointer()
          .hover((s) => s.bg(t.hover))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            this.startNewAgent(bucket, item, cx);
          })
          .child(svg(ICON.plus).size(12).flex_none().text_color(t.muted))
          .child(
            div()
              .flex_1()
              .min_w(0)
              .truncate()
              .text_size(12)
              .text_color(t.foreground)
              .child("Start a new one")
          )
          .child(
            h_flex()
              .px(6)
              .h(20)
              .gap(4)
              .rounded(5)
              .items_center()
              .border_1()
              .border_color(t.border)
              .bg(t.background)
              .text_size(10.5)
              .text_color(t.muted)
              .child(def?.name || "Choose agent")
          )
      )
      .child(
        (() => {
          const copied = this.copiedTodoId === item.id;
          return h_flex()
            .id(`todo-copy-prompt-${item.id}`)
            .h(26)
            .px(6)
            .gap(6)
            .rounded(6)
            .items_center()
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.copyPrompt(item, cx);
            })
            .child(
              svg(copied ? ICON.check : ICON.copy)
                .size(12)
                .flex_none()
                .text_color(copied ? t.accent : t.muted)
            )
            .child(
              div()
                .flex_1()
                .min_w(0)
                .truncate()
                .text_size(12)
                .text_color(copied ? t.accent : t.muted)
                .child(copied ? "Prompt copied!" : "Copy prompt with instructions")
            );
        })()
      );
  }

  renderRow(entry, t, showProjectTag, { canMoveUp = false, canMoveDown = false } = {}) {
    const { bucket, item } = entry;
    const color = prioColor(t, item.priority);
    const hovered = this.hotId === item.id;
    const botOpen = this.botCardId === item.id;
    const noteOpen = this.expandedNoteId?.id === item.id;
    const editing = this.editingId === item.id;
    const due = !item.done ? formatDue(item.due) : null;
    const doneTime = item.done ? formatDoneAt(item.doneAt) : "";
    const hasNote = Boolean((item.note ?? "").trim());

    const iconBtn = (id, iconPath, tip, fn, active = false, danger = false) =>
      div()
        .id(id)
        .size(22)
        .flex_none()
        .flex()
        .items_center()
        .justify_center()
        .rounded(5)
        .cursor_pointer()
        .when(active, (e) => e.bg(t.selected))
        .text_color(active ? t.accent : t.dim)
        .hover((s) => s.bg(danger ? t.ansi1 + "22" : t.hover).text_color(danger ? t.ansi1 : t.foreground))
        .tooltip(tip)
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          fn(cx);
        })
        .child(svg(iconPath).size(12));

    return v_flex()
      .id(`todo-wrap-${item.id}`)
      .w_full()
      .flex_none()
      .child(
        h_flex()
          .id(`todo-row-${item.id}`)
          .h(30)
          .px(6)
          .gap(8)
          .items_center()
          .rounded(7)
          .when(botOpen || noteOpen, (e) => e.bg(t.raised))
          .when(!botOpen && !noteOpen, (e) => e.hover((s) => s.bg(t.hover)))
          .on_hover((on, cx) => {
            const next = on ? item.id : this.hotId === item.id ? null : this.hotId;
            if (next !== this.hotId) {
              this.hotId = next;
              cx.notify();
            }
          })
          // 14px priority-colored circular checkbox
          .child(
            div()
              .id(`todo-chk-${item.id}`)
              .size(15)
              .flex_none()
              .flex()
              .items_center()
              .justify_center()
              .rounded_full()
              .border_1()
              .border_color(color)
              .when(item.done, (e) => e.bg(color))
              .cursor_pointer()
              .tooltip(item.done ? "Mark pending" : `Mark done (${item.priority ?? "medium"} priority)`)
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                this.toggleTodo(bucket, item.id, cx);
              })
              .when(item.done, (e) =>
                e.child(svg(ICON.check).size(10).text_color(t.background))
              )
          )
          // Title (double-click to edit inline)
          .child(
            editing
              ? div()
                  .flex_1()
                  .min_w(0)
                  .h(24)
                  .px(6)
                  .flex()
                  .items_center()
                  .rounded(5)
                  .border_1()
                  .border_color(t.accent)
                  .bg(t.canvas ?? t.background)
                  .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
                  .child(
                    Input.new(this.editInput)
                      .w_full()
                      .text_size(12.5)
                      .text_color(t.foreground)
                  )
              : h_flex()
                  .id(`todo-txt-${item.id}`)
                  .flex_1()
                  .min_w(0)
                  .gap(5)
                  .items_center()
                  .cursor_pointer()
                  .on_mouse_down("left", (ev, cx) => {
                    cx.stop_propagation();
                    if (ev.click_count >= 2) this.startEdit(bucket, item, cx);
                    else this.toggleNote(bucket, item, cx);
                  })
                  .child(
                    div()
                      .min_w(0)
                      .truncate()
                      .text_size(13)
                      .text_color(item.done ? t.dim : t.foreground)
                      .when(item.done, (e) => e.line_through())
                      .child(item.text)
                  )
                  .when(hasNote && !hovered && !noteOpen, (e) =>
                    e.child(div().size(5).rounded_full().flex_none().bg(t.accent + "99"))
                  )
          )
          // Idle right-hand metadata (due date / done time / project label)
          .when(!hovered && !botOpen && !editing, (row) =>
            row
              .when(Boolean(due), (e) =>
                e.child(
                  div()
                    .flex_none()
                    .text_size(11)
                    .text_color(due.overdue ? t.ansi1 : t.dim)
                    .child(due.label)
                )
              )
              .when(Boolean(doneTime), (e) =>
                e.child(div().flex_none().text_size(11).text_color(t.dim).child(doneTime))
              )
              .when(showProjectTag, (e) =>
                e.child(
                  div()
                    .flex_none()
                    .max_w(80)
                    .truncate()
                    .text_size(11)
                    .text_color(bucket === GLOBAL_KEY ? t.muted : t.accent)
                    .child(bucketLabel(bucket))
                )
              )
          )
          // Hover actions
          .when((hovered || botOpen) && !editing, (row) =>
            row
              .when(!item.done && canMoveUp, (el) =>
                el.child(
                  div()
                    .id(`todo-up-${item.id}`)
                    .size(18)
                    .flex_none()
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded(4)
                    .cursor_pointer()
                    .text_size(11)
                    .text_color(t.muted)
                    .hover((s) => s.bg(t.hover).text_color(t.foreground))
                    .tooltip("Move up")
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.moveOrder(bucket, item, -1, cx);
                    })
                    .child("↑")
                )
              )
              .when(!item.done && canMoveDown, (el) =>
                el.child(
                  div()
                    .id(`todo-down-${item.id}`)
                    .size(18)
                    .flex_none()
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded(4)
                    .cursor_pointer()
                    .text_size(11)
                    .text_color(t.muted)
                    .hover((s) => s.bg(t.hover).text_color(t.foreground))
                    .tooltip("Move down")
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.moveOrder(bucket, item, 1, cx);
                    })
                    .child("↓")
                )
              )
              .child(
                div()
                  .id(`todo-prio-${item.id}`)
                  .size(18)
                  .flex_none()
                  .flex()
                  .items_center()
                  .justify_center()
                  .rounded(4)
                  .cursor_pointer()
                  .hover((s) => s.bg(t.hover))
                  .tooltip(`Priority: ${item.priority ?? "medium"} (click to cycle)`)
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.cyclePriority(bucket, item, cx);
                  })
                  .child(div().size(7).rounded_full().bg(color))
              )
              .child(
                iconBtn(
                  `todo-note-${item.id}`,
                  ICON.note,
                  tr("todos.notes"),
                  (cx) => this.toggleNote(bucket, item, cx),
                  noteOpen || hasNote
                )
              )
              .when(!item.done, (el) =>
                el.child(
                  iconBtn(
                    `todo-bot-${item.id}`,
                    ICON.bot,
                    "Send to agent",
                    (cx) => {
                      this.botCardId = botOpen ? null : item.id;
                      if (this.botCardId) this.expandedNoteId = null;
                      cx.notify();
                    },
                    botOpen
                  )
                )
              )
              .when(!this.fixedGeneral, (el) =>
                el.child(
                  iconBtn(
                    `todo-move-${item.id}`,
                    ICON.move,
                    bucket === GLOBAL_KEY ? tr("todos.move_to_space") : tr("todos.move_to_general"),
                    (cx) => this.moveScope(bucket, item, cx)
                  )
                )
              )
              .child(
                iconBtn(
                  `todo-del-${item.id}`,
                  ICON.close,
                  tr("todos.delete"),
                  (cx) => this.deleteTodo(bucket, item.id, cx),
                  false,
                  true
                )
              )
          )
      )
      .when(botOpen, (el) => el.child(this.renderBotCard(bucket, item, t)))
      .when(noteOpen, (el) =>
        el.child(
          div()
            .ml(22)
            .mr(4)
            .mb(6)
            .p(8)
            .rounded(7)
            .border_1()
            .border_color(t.border)
            .bg(t.canvas ?? t.background)
            .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
            .child(
              Textarea.new(this.noteInput)
                .w_full()
                .h(68)
                .text_size(12)
                .text_color(t.foreground)
            )
        )
      );
  }

  render() {
    const t = theme();
    const info = activeSpaceInfo();
    const data = this.getData();
    const dirty = Number(shared("james-todos.dirty")) || 0;
    if (!checking() && dirty !== this.lastDirtySeen) {
      this.lastDirtySeen = dirty;
      this.persistToDisk(data);
    }
    const spaceItems = (data[info.scopeId] ?? []).map((item) => ({ bucket: info.scopeId, item }));
    const generalItems = (data[GLOBAL_KEY] ?? []).map((item) => ({ bucket: GLOBAL_KEY, item }));
    const allItems = Object.entries(data).flatMap(([bucket, list]) =>
      Array.isArray(list) ? list.map((item) => ({ bucket, item })) : []
    );

    const spaceOpenCount = spaceItems.filter((x) => !x.item.done).length;
    const generalOpenCount = generalItems.filter((x) => !x.item.done).length;
    const allOpenCount = allItems.filter((x) => !x.item.done).length;

    // The full-page general view has no Project/All pills, so it lists every
    // bucket (general + projects) with project tags, narrowable via the
    // bucket filter chips; adding still targets the general bucket.
    const generalFilter =
      this.fixedGeneral && this.generalFilter !== "all" && Array.isArray(data[this.generalFilter])
        ? this.generalFilter
        : "all";
    const fixedItems =
      generalFilter === "all"
        ? allItems
        : (data[generalFilter] ?? []).map((item) => ({ bucket: generalFilter, item }));
    const entries = this.fixedGeneral
      ? fixedItems
      : this.tab === "all"
      ? allItems
      : this.tab === "general"
      ? generalItems
      : spaceItems;

    const q = (this.searchQuery ?? "").trim().toLowerCase();
    const matchesQuery = (x) => {
      if (!q) return true;
      const text = `${x.item.text ?? ""} ${x.item.note ?? ""} ${x.item.priority ?? ""} ${x.bucket ?? ""}`.toLowerCase();
      return text.includes(q);
    };

    const openEntries = entries
      .filter((x) => !x.item.done && matchesQuery(x))
      .map((x, idx) => ({ ...x, _idx: idx }))
      .sort((a, b) => {
        const pa = PRIO_RANK[a.item.priority ?? "medium"] ?? 1;
        const pb = PRIO_RANK[b.item.priority ?? "medium"] ?? 1;
        if (pa !== pb) return pa - pb;
        const oa = typeof a.item.order === "number" ? a.item.order : a._idx;
        const ob = typeof b.item.order === "number" ? b.item.order : b._idx;
        return oa - ob || a._idx - b._idx;
      });
    const highOpenCount = entries.filter((x) => !x.item.done && (x.item.priority ?? "medium") === "high").length;
    const doneEntries = entries.filter((x) => x.item.done && matchesQuery(x));
    const showProjectTag = this.tab === "all" || this.fixedGeneral;

    const tabPill = (id, label, count, colored = false) => {
      const active = this.tab === id;
      return h_flex()
        .id(`todos-tab-${id}`)
        .h(22)
        .px(7)
        .gap(5)
        .rounded(5)
        .items_center()
        .cursor_pointer()
        .when(active, (e) => e.bg(t.raised))
        .hover((s) => s.bg(t.hover))
        .text_size(11.5)
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.tab = id;
          this.expandedNoteId = null;
          this.botCardId = null;
          this.editingId = null;
          cx.notify();
        })
        .child(
          div()
            .max_w(110)
            .truncate()
            .font_weight(active ? 500 : 400)
            .text_color(colored ? t.accent : active ? t.foreground : t.muted)
            .child(label)
        )
        .when(count > 0, (e) =>
          e.child(div().text_size(10.5).text_color(t.dim).child(String(count)))
        );
    };

    const filterChip = (bk, label, count) => {
      const active = generalFilter === bk;
      return h_flex()
        .id(`todos-filter-${bk}`)
        .h(22)
        .px(7)
        .gap(5)
        .rounded(5)
        .items_center()
        .cursor_pointer()
        .when(active, (e) => e.bg(t.raised))
        .hover((s) => s.bg(t.hover))
        .text_size(11.5)
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.generalFilter = bk;
          this.expandedNoteId = null;
          this.botCardId = null;
          this.editingId = null;
          cx.notify();
        })
        .child(
          div()
            .max_w(110)
            .truncate()
            .font_weight(active ? 500 : 400)
            .text_color(active ? t.foreground : t.muted)
            .child(label)
        )
        .when(count > 0, (e) => e.child(div().text_size(10.5).text_color(t.dim).child(String(count))));
    };
    const filterChips = this.fixedGeneral
      ? [
          filterChip("all", tr("todos.filter_all"), allOpenCount),
          ...Object.keys(data)
            .filter((bk) => Array.isArray(data[bk]) && data[bk].length > 0)
            .sort((a, b) =>
              a === GLOBAL_KEY ? -1 : b === GLOBAL_KEY ? 1 : bucketLabel(a).localeCompare(bucketLabel(b))
            )
            .map((bk) =>
              filterChip(bk, bucketLabel(bk), (data[bk] ?? []).filter((x) => !x.done).length)
            ),
        ]
      : [];

    return v_flex()
      .id("james-todos")
      .size_full()
      .min_h(0)
      .when(!this.fixedGeneral, (el) =>
        el.rounded(10).overflow_hidden().border_1().border_color(t.border)
      )
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .on_key_down((e, cx) => {
        if (e.key === "/") {
          this.searchInput.focus();
          cx.stop_propagation();
          return;
        }
        if (e.key === "escape") {
          if (this.searchQuery) {
            this.searchQuery = "";
            this.searchInput.set_value("");
            cx.stop_propagation();
            cx.notify();
            return;
          }
          if (this.editingId || this.botCardId || this.expandedNoteId) {
            this.editingId = null;
            this.editingBucket = null;
            this.botCardId = null;
            this.expandedNoteId = null;
            cx.stop_propagation();
            cx.notify();
          }
        }
      })
      // Consistent Panel Header
      .child(
        h_flex()
          .h(this.fixedGeneral ? 44 : 36)
          .flex_none()
          .px(this.fixedGeneral ? 16 : 12)
          .gap(8)
          .items_center()
          .when(!this.fixedGeneral, (el) => el.rounded_t(9))
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(div().font_semibold().text_size(this.fixedGeneral ? 14 : 13).child(tr("todos.title")))
          .child(
            div()
              .px(6)
              .py(1)
              .rounded(999)
              .border_1()
              .border_color(t.border)
              .bg(t.background)
              .text_size(10.5)
              .text_color(highOpenCount > 0 ? (t.blocked ?? t.accent) : t.muted)
              .child(
                highOpenCount > 0
                  ? `${highOpenCount} high · ${openEntries.length} open`
                  : `${openEntries.length} open`
              )
          )
          .child(div().flex_1())
          .when(this.fixedGeneral, (el) =>
            el.child(
              div()
                .text_size(11)
                .text_color(t.dim)
                .child("/ search · Enter add")
            )
          )
          .when(!this.fixedGeneral, (el) =>
            el.child(
              h_flex()
                .id("todos-agent-cli-setup")
                .h(22)
                .px(7)
                .gap(4)
                .flex_none()
                .rounded(5)
                .items_center()
                .cursor_pointer()
                .when(this.agentCliReady, (b) => b.bg(t.raised))
                .when(!this.agentCliReady, (b) => b.bg(t.selected))
                .text_size(10.5)
                .text_color(this.agentCliReady ? t.accent : t.foreground)
                .hover((s) => s.bg(t.hover))
                .tooltip("Install jh CLI & global agent rules")
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  this.setupAgentCli(cx);
                })
                .child(
                  svg(this.agentCliReady ? ICON.check : ICON.sparkles)
                    .size(10)
                    .text_color(t.accent)
                )
                .child(div().child(this.settingUpCli ? "…" : this.agentCliReady ? "Agents" : "Set up"))
            )
          )
      )
      // Minimal inline pill tabs (Project / General / All)
      .when(!this.fixedGeneral, (el) =>
        el.child(
          h_flex()
            .flex_none()
            .px(10)
            .pt(8)
            .pb(4)
            .gap(4)
            .items_center()
            .child(tabPill("space", info.label, spaceOpenCount, true))
            .child(tabPill("general", tr("todos.general"), generalOpenCount, false))
            .child(tabPill("all", tr("todos.filter_all"), allOpenCount, false))
        )
      )
      .when(this.fixedGeneral, (el) =>
        el.child(
          h_flex()
            .id("todos-general-filter")
            .flex_none()
            .px(10)
            .pt(8)
            .pb(4)
            .gap(4)
            .items_center()
            .children(filterChips)
        )
      )
      // Clean raised Add box + instant filter
      .child(
        h_flex()
          .flex_none()
          .px(10)
          .when(this.fixedGeneral, (el) => el.pt(10))
          .py(6)
          .gap(8)
          .items_center()
          .child(
            h_flex()
              .flex_1()
              .h(32)
              .px(10)
              .gap(8)
              .rounded(8)
              .items_center()
              .bg(t.raised)
              .child(
                div()
                  .id("todos-new-prio")
                  .size(14)
                  .flex_none()
                  .rounded_full()
                  .border_1()
                  .border_color(prioColor(t, this.newPriority))
                  .cursor_pointer()
                  .tooltip(`Default priority: ${this.newPriority} (click to cycle)`)
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.newPriority =
                      PRIO_ORDER[(PRIO_ORDER.indexOf(this.newPriority) + 1) % PRIO_ORDER.length];
                    cx.notify();
                  })
              )
              .child(
                Input.new(this.input)
                  .flex_1()
                  .text_size(12.5)
                  .text_color(t.foreground)
              )
          )
          .when(this.fixedGeneral || entries.length > 0, (el) =>
            el.child(
              h_flex()
                .w(this.fixedGeneral ? 240 : 120)
                .flex_none()
                .h(32)
                .px(8)
                .gap(6)
                .rounded(8)
                .items_center()
                .border_1()
                .border_color(t.border)
                .bg(t.background)
                .child(
                  Input.new(this.searchInput)
                    .flex_1()
                    .text_size(12)
                    .text_color(t.foreground)
                )
                .when(Boolean(q), (c) =>
                  c.child(
                    div()
                      .id("todos-search-clear")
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
      )
      // Hint banner when CLI not installed yet
      .when(!this.agentCliReady && !this.fixedGeneral, (el) =>
        el.child(
          h_flex()
            .id("todos-setup-hint")
            .mx(10)
            .mb(6)
            .px(10)
            .py(6)
            .gap(6)
            .rounded(7)
            .bg(t.accent + "18")
            .items_center()
            .cursor_pointer()
            .hover((s) => s.bg(t.accent + "28"))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.setupAgentCli(cx);
            })
            .child(
              div()
                .flex_1()
                .text_size(11.5)
                .text_color(t.foreground)
                .child("Let agents manage these lists")
            )
            .child(
              div()
                .text_size(11.5)
                .font_weight(600)
                .text_color(t.accent)
                .child("Set up")
            )
        )
      )
      // Scrollable open list + collapsible Done section
      .child(
        v_flex()
          .id("todos-list-scroll")
          .flex_1()
          .min_h(0)
          .px(6)
          .pb(10)
          .gap(1)
          .overflow_y_scrollbar()
          .children(
            openEntries.map((entry) => {
              const prio = entry.item.priority ?? "medium";
              const sameGroup = openEntries.filter(
                (e) => e.bucket === entry.bucket && (e.item.priority ?? "medium") === prio
              );
              const gIdx = sameGroup.findIndex((e) => e.item.id === entry.item.id);
              return this.renderRow(entry, t, showProjectTag, {
                canMoveUp: gIdx > 0,
                canMoveDown: gIdx >= 0 && gIdx < sameGroup.length - 1,
              });
            })
          )
          .when(openEntries.length === 0 && doneEntries.length === 0, (el) =>
            el.child(
              v_flex()
                .mx(4)
                .mt(8)
                .p(16)
                .gap(6)
                .rounded(8)
                .bg(t.raised)
                .border_1()
                .border_color(t.border)
                .child(
                  div()
                    .text_size(13)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .child(q ? "No matching to-dos" : "No to-dos yet")
                )
                .child(
                  div()
                    .text_size(12)
                    .text_color(t.muted)
                    .child(
                      q
                        ? `Nothing matches "${this.searchQuery.trim()}". Press Esc to clear the filter.`
                        : "Type a task above and press Enter. Use !high, !med, !low or @tomorrow."
                    )
                )
            )
          )
          .when(doneEntries.length > 0, (el) =>
            el
              .child(
                h_flex()
                  .id("todos-done-header")
                  .mt(openEntries.length > 0 ? 10 : 2)
                  .h(26)
                  .px(6)
                  .gap(6)
                  .items_center()
                  .child(
                    h_flex()
                      .id("todos-done-toggle")
                      .flex_1()
                      .gap(6)
                      .items_center()
                      .cursor_pointer()
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.doneFolded = !this.doneFolded;
                        cx.notify();
                      })
                      .child(
                        svg(this.doneFolded ? ICON.chevronRight : ICON.chevronDown)
                          .size(11)
                          .text_color(t.dim)
                      )
                      .child(div().text_size(11.5).text_color(t.muted).child("Done"))
                      .child(div().text_size(11).text_color(t.dim).child(String(doneEntries.length)))
                  )
                  .child(
                    div()
                      .id("todos-clear-done")
                      .px(5)
                      .py(2)
                      .rounded(4)
                      .text_size(11)
                      .text_color(t.dim)
                      .cursor_pointer()
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.clearDone(entries, cx);
                      })
                      .child("Clear")
                  )
              )
              .when(!this.doneFolded, (dEl) =>
                dEl
                  .children(
                    doneEntries
                      .slice(0, this.doneLimit)
                      .map((entry) => this.renderRow(entry, t, showProjectTag))
                  )
                  .when(doneEntries.length > this.doneLimit, (mEl) =>
                    mEl.child(
                      div()
                        .id("todos-done-more")
                        .px(28)
                        .py(4)
                        .text_size(11)
                        .text_color(t.dim)
                        .cursor_pointer()
                        .hover((s) => s.text_color(t.foreground))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.doneLimit += 10;
                          cx.notify();
                        })
                        .child(`Show ${Math.min(10, doneEntries.length - this.doneLimit)} more`)
                    )
                  )
              )
          )
      );
  }
}
