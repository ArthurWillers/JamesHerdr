// Harness-agnostic Monitor for Subagents, Workflows, and Background Tasks.
// Consumes `james-herdr --agent harness subagents ...` and live Herdr workspace agents.
import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex } from "gpui-base";
import {
  spaces,
  agents,
  panes,
  theme,
  run,
  exec,
  hc,
  home,
  shared,
  setShared,
  notify as appNotify,
  checking,
} from "herdr";

const JH_BIN = () => `${home()}/.local/bin/james-herdr`;

const ICON = {
  tasks: "mods/activity-bar/icons/tasks.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  artifacts: "mods/james-chrome/layers.svg",
  stop: "mods/james-chrome/square.svg",
  back: "mods/james-chrome/chevron-left.svg",
  copy: "mods/better-files/icons/copy.svg",
  chevronDown: "mods/james-chrome/chevron-down.svg",
  chevronRight: "mods/james-chrome/chevron-right.svg",
};

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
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

async function runJHRaw(args) {
  const res = await exec(JH_BIN(), ["--agent", ...args]).catch(() => null);
  if (!res || res.code !== 0 || !res.stdout) {
    return { ok: false, error: { message: res?.stderr || "CLI execution failed" } };
  }
  try {
    return JSON.parse(res.stdout);
  } catch {
    return { ok: false, error: { message: "Invalid CLI output" } };
  }
}

async function runJH(args) {
  const parsed = await runJHRaw(args);
  return parsed?.ok ? parsed.data : null;
}

function kindMeta(kind, t) {
  switch (kind) {
    case "subagent":
      return { label: "Subagent", color: t.accent };
    case "workflow":
      return { label: "Workflow", color: t.ansi5 ?? t.accent };
    case "task":
      return { label: "Task", color: t.ansi6 ?? t.accent };
    case "schedule":
      return { label: "Schedule", color: t.ansi3 ?? "#cca700" };
    default:
      return { label: "Run", color: t.muted };
  }
}

function statusMeta(status, t) {
  switch (status) {
    case "running":
    case "active":
    case "in_progress":
    case "working":
      return { label: status === "in_progress" ? "In progress" : "Running", color: t.working ?? t.accent };
    case "scheduled":
      return { label: "Scheduled", color: t.ansi3 ?? "#cca700" };
    case "error":
    case "failed":
    case "blocked":
    case "interrupted":
    case "stuck":
      return {
        label: status.charAt(0).toUpperCase() + status.slice(1),
        color: t.blocked ?? "#f14c4c",
      };
    case "stopped":
    case "cleaned":
      return { label: status.charAt(0).toUpperCase() + status.slice(1), color: t.muted };
    case "idle":
    case "pending":
      return { label: status.charAt(0).toUpperCase() + status.slice(1), color: t.done ?? t.ansi2 ?? "#73c991" };
    case "done":
    case "merged":
      return { label: status.charAt(0).toUpperCase() + status.slice(1), color: t.done ?? t.ansi2 ?? "#73c991" };
    default:
      return { label: status || "Unknown", color: t.dim };
  }
}

function liveAgentTitle(a) {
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

export default class JamesTasks extends View {
  init(_props, cx) {
    this.convId = "";
    this.convTitle = "";
    this.convStatus = "";
    this.convModel = "";
    this.harness = "antigravity";
    this.items = [];
    this.filter = "all"; // all | active | subagent | workflow | task
    this.hideDone = false;
    this.loading = false;
    this.unsupported = false;
    this.lastTargetAt = 0;
    this.lastSpaceKey = "";
    this.manualTarget = false;
    this.lastSnapKey = "";
    this._inspectRefreshQueued = false;
    this._explicitTargetQueued = false;

    // Inline TUFFUI-inspired Thread / Log inspector state
    this.inspectItem = null;
    this.messages = [];
    this.messagesLoading = false;
    this.expandedTools = {};
    this.copiedKey = "";

    // Worker one-click action state
    this.workerBusy = {};
    this.mergeConfirm = null;

    if (!checking()) {
      this.syncFromSnapshot(cx);
    }
  }

  syncFromSnapshot(cx) {
    const sp = this.activeSpaceFolder();
    const spaceKey = `${sp.id}|${sp.folder}`;
    if (!this.lastSpaceKey) {
      this.lastSpaceKey = spaceKey;
    } else if (spaceKey !== this.lastSpaceKey) {
      this.lastSpaceKey = spaceKey;
      this.manualTarget = false;
      this.convId = "";
      this.convTitle = "";
      this.convStatus = "";
      this.convModel = "";
      this.items = [];
      this.inspectItem = null;
      this.messages = [];
      this.lastSnapKey = "";
    }

    const explicit = shared("james.tasks.target");
    if (explicit?.conversationId && explicit.at !== this.lastTargetAt) {
      if (cx && !this._explicitTargetQueued) {
        this._explicitTargetQueued = true;
        cx.timer.after(0, (timerCx) => {
          this._explicitTargetQueued = false;
          this.resolveAndRefresh(timerCx, false);
        });
      }
      return;
    }
    if (explicit?.conversationId && explicit.at === this.lastTargetAt && this.convId === explicit.conversationId) {
      return;
    }

    const snap = shared("james.snapshot.subagents");
    if (!snap || typeof snap !== "object") return;

    // Do not clobber an active manual refresh or open inspector when the snapshot points to a different conversation.
    if ((this.manualTarget || this.inspectItem) && this.convId && snap.conversationId && snap.conversationId !== this.convId) {
      return;
    }

    const snapItems = Array.isArray(snap.items) ? snap.items : [];
    const snapKey = `${snap.conversationId || ""}|${snap.status || ""}|${snapItems.length}|${snapItems.map((i) => `${i.id}:${i.status}`).join(",")}`;
    this.loading = false;
    this.unsupported = false;
    this.convId = snap.conversationId || this.convId || "";
    this.convTitle = snap.title || this.convTitle || "";
    this.convStatus = snap.status || "";
    this.convModel = snap.model || "";
    this.harness = snap.harness || this.harness || "antigravity";
    this.items = snapItems;
    if (this.inspectItem) {
      const updated = this.items.find((it) => it.id === this.inspectItem.id);
      if (updated) this.inspectItem = updated;
      const isRunning = ["running", "active", "in_progress", "working", "scheduled"].includes(
        this.inspectItem?.status,
      );
      if (isRunning && snapKey !== this.lastSnapKey && cx && !this._inspectRefreshQueued) {
        this._inspectRefreshQueued = true;
        cx.timer.after(0, (timerCx) => {
          this._inspectRefreshQueued = false;
          if (this.inspectItem) this.loadMessages(this.inspectItem, timerCx, true);
        });
      }
    }
    this.lastSnapKey = snapKey;
  }

  activeSpaceFolder() {
    const sp = spaces().find((s) => s.active);
    return { id: sp?.id ?? "", folder: sp?.folder ?? "", name: sp?.name ?? "" };
  }

  resolveAndRefresh(cx, silent = false) {
    if (this.loading && silent) return;

    const explicit = shared("james.tasks.target");
    if (explicit?.conversationId && explicit.at !== this.lastTargetAt) {
      this.lastTargetAt = explicit.at;
      this.convId = explicit.conversationId;
      this.convTitle = explicit.title || "";
      this.harness = explicit.harness || "antigravity";
      this.inspectItem = null;
      this.messages = [];
      this.fetchSubagents(cx, false, false);
      return;
    }

    const sp = this.activeSpaceFolder();
    const spaceKey = `${sp.id}|${sp.folder}`;
    const spaceChanged = spaceKey !== this.lastSpaceKey;
    if (spaceChanged) {
      this.lastSpaceKey = spaceKey;
      this.convId = "";
      this.convTitle = "";
      this.convStatus = "";
      this.convModel = "";
      this.inspectItem = null;
      this.messages = [];
      this.fetchSubagents(cx, silent, true);
      return;
    }

    this.fetchSubagents(cx, silent, !this.convId);
  }

  fetchSubagents(cx, silent = false, byFolder = false) {
    if (!silent) {
      this.loading = true;
      cx.notify();
    }
    const sp = this.activeSpaceFolder();
    const args = ["harness", "subagents"];
    if (!byFolder && this.convId) {
      args.push(this.convId);
    } else if (sp.folder) {
      args.push("--folder", sp.folder);
    }
    if (this.harness) {
      args.push("--harness", this.harness);
    }

    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(args);
      this.loading = false;
      if (res?.ok && res.data) {
        this.unsupported = false;
        this.manualTarget = true;
        this.convId = res.data.conversationId || this.convId || "";
        this.convTitle = res.data.title || this.convTitle || "";
        this.convStatus = res.data.status || "";
        this.convModel = res.data.model || "";
        this.harness = res.data.harness || this.harness || "antigravity";
        this.items = Array.isArray(res.data.items) ? res.data.items : [];
        if (this.inspectItem) {
          const updated = this.items.find((it) => it.id === this.inspectItem.id);
          if (updated) this.inspectItem = updated;
        }
      } else if (res?.error?.code === "not_supported") {
        this.unsupported = true;
        this.items = [];
      }
      spawnCx.notify();
    });
  }

  openInspector(item, cx) {
    this.inspectItem = item;
    this.messages = [];
    this.expandedTools = {};
    this.loadMessages(item, cx, false);
  }

  loadMessages(item, cx, silent = false) {
    if (!item || !this.convId) return;
    if (!silent) {
      this.messagesLoading = true;
      cx.notify();
    }
    const targetId = item.conversationId && item.conversationId !== this.convId ? item.conversationId : (item.taskId || item.id);
    cx.spawn(async (spawnCx) => {
      const data = await runJH([
        "harness",
        "subagents",
        "messages",
        this.convId,
        targetId,
        "--harness",
        item.harness || this.harness || "antigravity",
      ]);
      this.messagesLoading = false;
      if (data && Array.isArray(data.messages)) {
        this.messages = data.messages;
      }
      spawnCx.notify();
    });
  }

  copyText(key, text, cx) {
    if (!text) return;
    cx.write_to_clipboard(text);
    this.copiedKey = key;
    cx.notify();
    cx.timer.after(1400, (timerCx) => {
      if (this.copiedKey === key) {
        this.copiedKey = "";
        timerCx.notify();
      }
    });
  }

  findParentAgentPane() {
    const allAgents = agents();
    const allPanes = panes();
    const activeSpace = spaces().find((s) => s.active);

    const focused = allPanes.find((p) => p.focused && p.program?.agent && p.terminal);
    if (focused) {
      const sp = allSpacesFind(activeSpace, focused.tab);
      return { address: focused.terminal, tabId: focused.tab, spaceId: sp?.id ?? activeSpace?.id };
    }
    if (activeSpace) {
      const inSpace = allAgents.find((a) => a.space === activeSpace.id);
      if (inSpace) {
        const p = allPanes.find((pn) => pn.terminal === inSpace.address);
        return { address: inSpace.address, tabId: p?.tab, spaceId: activeSpace.id };
      }
    }
    if (allAgents[0]) {
      const p = allPanes.find((pn) => pn.terminal === allAgents[0].address);
      return { address: allAgents[0].address, tabId: p?.tab, spaceId: allAgents[0].space };
    }
    return null;
  }

  focusAgentAddress(address, spaceId, tabId) {
    run("layout.select", { stack: "center-stage", child: "work" });
    if (spaceId) run("space.select", { id: spaceId });
    if (tabId) run("tab.select", { id: tabId });
    if (address) run("pane.focus", { terminal: address });
  }

  findLiveWorkerTerminal(w) {
    const allAgents = agents();
    const allPanes = panes();
    if (w?.address) {
      const ag = allAgents.find((a) => a.address === w.address);
      if (ag) {
        const p = allPanes.find((pn) => pn.terminal === ag.address);
        return { address: ag.address, spaceId: ag.space, tabId: p?.tab };
      }
      const p = allPanes.find((pn) => pn.terminal === w.address);
      if (p) {
        const sp = allSpacesFind(null, p.tab);
        return { address: p.terminal, spaceId: sp?.id ?? w.spaceId, tabId: p.tab };
      }
    }
    return null;
  }

  focusWorkerTerminal(w) {
    const target = this.findLiveWorkerTerminal(w);
    if (!target) {
      notify({ title: "Worker terminal not live", body: `Use Resume to reopen ${w.workerKey}.` });
      return;
    }
    this.focusAgentAddress(target.address, target.spaceId, target.tabId);
  }

  openWorkerDiff(w) {
    const dir = w.worktreePath || w.repoRoot || "";
    if (!dir) {
      notify({ title: "No worktree path", body: `Worker ${w.workerKey} has no worktree or repo path.` });
      return;
    }
    const sp = spaces().find((s) => s.active);
    if (sp?.id) {
      setShared("james.focusFolder", { spaceId: sp.id, path: dir, at: Date.now() });
    }
    run("layout.select", { stack: "panel-body", child: "source-control" });
    run("layout.show", { id: "panel" });
  }

  resumeWorker(w, cx) {
    const key = w.workerKey;
    if (this.workerBusy[key]) return;
    this.workerBusy = { ...this.workerBusy, [key]: "resume" };
    cx.notify();
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(["agent", "resume", key]);
      const next = { ...this.workerBusy };
      delete next[key];
      this.workerBusy = next;
      if (res?.ok) {
        notify({ title: "Worker resumed", body: key });
      } else {
        notify({ title: "Resume failed", body: res?.error?.message || key });
      }
      spawnCx.notify();
    });
  }

  handoffWorker(w, cx) {
    const key = w.workerKey;
    if (this.workerBusy[key]) return;
    const rawDefault = shared("james.defaultAgent");
    const defaultAgent =
      typeof rawDefault === "string"
        ? rawDefault.trim()
        : (typeof rawDefault?.id === "string" ? rawDefault.id.trim() : "");
    const toHarness = defaultAgent || this.harness || w.cli || "";
    if (!toHarness) {
      notify({ title: "Handoff failed", body: "No target harness available." });
      return;
    }
    this.workerBusy = { ...this.workerBusy, [key]: "handoff" };
    cx.notify();
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(["agent", "handoff", key, "--to", toHarness]);
      const next = { ...this.workerBusy };
      delete next[key];
      this.workerBusy = next;
      if (res?.ok) {
        notify({ title: "Handoff prepared", body: `${key} → ${toHarness}` });
      } else {
        notify({ title: "Handoff failed", body: res?.error?.message || key });
      }
      spawnCx.notify();
    });
  }

  requestMergeConfirm(w, cx) {
    const key = w.workerKey;
    if (this.mergeConfirm?.workerKey === key) {
      this.mergeConfirm = null;
      cx.notify();
      return;
    }
    this.mergeConfirm = {
      workerKey: key,
      loading: true,
      ok: false,
      error: "",
      branch: w.branch || "",
      integrationBranch: w.integrationBranch || "",
      worktreePath: w.worktreePath || "",
      gate: w.gate || "",
      boundary: w.boundary || "",
      checklist: [],
    };
    cx.notify();
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(["agent", "merge-worker", key, "--dry-run"]);
      if (!this.mergeConfirm || this.mergeConfirm.workerKey !== key) return;
      const d = res?.data ?? {};
      const errDetails = res?.error?.details ?? {};
      const checklist = Array.isArray(d.checklist)
        ? d.checklist
        : (Array.isArray(errDetails.checklist) ? errDetails.checklist : []);
      this.mergeConfirm = {
        ...this.mergeConfirm,
        loading: false,
        ok: Boolean(res?.ok),
        error: res?.ok ? "" : (res?.error?.message || "Dry-run failed"),
        integrationBranch: d.integrationBranch || this.mergeConfirm.integrationBranch,
        checklist,
      };
      spawnCx.notify();
    });
  }

  confirmMergeWorker(cx) {
    const mc = this.mergeConfirm;
    if (!mc || this.workerBusy[mc.workerKey]) return;
    const key = mc.workerKey;
    this.workerBusy = { ...this.workerBusy, [key]: "merge" };
    cx.notify();
    cx.spawn(async (spawnCx) => {
      const res = await runJHRaw(["agent", "merge-worker", key]);
      const next = { ...this.workerBusy };
      delete next[key];
      this.workerBusy = next;
      if (res?.ok) {
        this.mergeConfirm = null;
        notify({ title: "Worker merged", body: key });
      } else {
        this.mergeConfirm = {
          ...mc,
          loading: false,
          ok: false,
          error: res?.error?.message || "Merge failed",
        };
        notify({ title: "Merge failed", body: res?.error?.message || key });
      }
      spawnCx.notify();
    });
  }

  focusItem(item, cx) {
    if (item.conversationId && item.conversationId !== this.convId) {
      const allSpaces = spaces();
      const expectedTitle = (item.title || "").slice(0, 40).trim().toLowerCase();
      for (const sp of allSpaces) {
        const tab = (sp.tabs ?? []).find(
          (t) => !t.settled && expectedTitle && (t.name || "").trim().toLowerCase() === expectedTitle,
        );
        if (tab) {
          this.focusAgentAddress(null, sp.id, tab.id);
          return;
        }
      }
      cx.spawn(async (spawnCx) => {
        const spec = await runJH([
          "harness",
          "conversations",
          "resume-cmd",
          item.conversationId,
          "--harness",
          item.harness || this.harness || "antigravity",
        ]);
        if (!spec || !Array.isArray(spec.argv) || spec.argv.length === 0) {
          const target = this.findParentAgentPane();
          if (target) this.focusAgentAddress(target.address, target.spaceId, target.tabId);
          return;
        }
        const sp = spaces().find((s) => s.active) || spaces()[0];
        if (!sp) return;
        const tabName = (item.title || item.role || "Subagent").slice(0, 40);
        const targetDir = normPath(spec.cwd || sp.folder || "");
        const argv =
          targetDir && normPath(sp.folder) !== targetDir
            ? ["sh", "-c", 'cd "$1" && shift && exec "$@"', "_", targetDir, ...spec.argv]
            : spec.argv;
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: sp.id });
        const beforeTabs = new Set((sp.tabs ?? []).map((t) => t.id));
        run("tab.new", { space: sp.id, name: tabName, focus: true, argv });
        focusNewTabAfterLaunch(spawnCx, sp.id, beforeTabs, tabName);
        spawnCx.notify();
      });
      return;
    }

    const target = this.findParentAgentPane();
    if (!target?.address) {
      notify({ title: "No active agent pane", body: "Open or focus an agent session first." });
      return;
    }
    this.focusAgentAddress(target.address, target.spaceId, target.tabId);
  }

  stopItem(item, cx) {
    const target = this.findParentAgentPane();
    if (!target?.address) {
      notify({ title: "No active agent pane", body: "Cannot send stop signal without an active agent pane." });
      return;
    }
    const realID = item.taskId || item.id;
    let msg = `Stop ${item.kind} "${item.title}" (${realID}).`;
    if (item.kind === "task" || item.kind === "schedule") {
      msg = `Stop background ${item.kind} "${item.title}" (${realID}) using manage_task.`;
    } else if (item.kind === "subagent") {
      msg = `Stop subagent "${item.title}" (${realID}) using manage_subagents.`;
    }
    hc(["send", target.address, msg]).catch(() => null);
    notify({ title: "Stop requested", body: `Sent stop request for ${item.title}` });
    cx.timer.after(1200, (timerCx) => this.resolveAndRefresh(timerCx, true));
  }

  openChildArtifacts(item) {
    if (!item.conversationId) return;
    setShared("james.artifacts.target", {
      conversationId: item.conversationId,
      harness: item.harness || this.harness || "antigravity",
      title: item.title || "",
      at: Date.now(),
    });
    run("layout.select", { stack: "center-stage", child: "work" });
    run("layout.select", { stack: "panel-body", child: "artifacts" });
    run("layout.show", { id: "panel" });
  }

  filteredItems() {
    let list = this.items;
    if (this.hideDone) {
      list = list.filter((i) => i.status === "running" || i.status === "scheduled" || i.status === "error");
    }
    switch (this.filter) {
      case "active":
        return list.filter((i) => i.status === "running" || i.status === "scheduled");
      case "subagent":
        return list.filter((i) => i.kind === "subagent");
      case "workflow":
        return list.filter((i) => i.kind === "workflow");
      case "task":
        return list.filter((i) => i.kind === "task" || i.kind === "schedule");
      default:
        return list;
    }
  }

  liveWorkspaceAgents() {
    const activeSpace = spaces().find((s) => s.active);
    const allAgents = agents();
    const allPanes = panes();
    return allAgents
      .filter((a) => !activeSpace || a.space === activeSpace.id)
      .map((a) => {
        const p = allPanes.find((pn) => pn.terminal === a.address);
        return {
          address: a.address,
          space: a.space,
          tab: p?.tab ?? "",
          status: a.status || "idle",
          title: liveAgentTitle(a),
          program: a.program?.name || "Agent",
        };
      });
  }

  renderInspector(t) {
    const item = this.inspectItem;
    const km = kindMeta(item.kind, t);
    const sm = statusMeta(item.status, t);
    const isActive = item.status === "running" || item.status === "scheduled";
    const metaParts = [
      km.label,
      item.model,
      item.duration,
      item.exitCode !== undefined && item.exitCode !== null ? `exit ${item.exitCode}` : "",
      item.stepCount ? `${item.stepCount} steps` : "",
    ].filter(Boolean);

    return v_flex()
      .id("james-tasks-inspector")
      .size_full()
      .min_h(0)
      .rounded(0)
      .overflow_hidden()
      .border_l(1)
      .border_color(t.border)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(12.5)
      // Header (36px, rounded_t(9))
      .child(
        h_flex()
          .h(36)
          .flex_none()
          .px(10)
          .gap(6)
          .items_center()
          .rounded_t(0)
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(
            h_flex()
              .id("tasks-insp-back")
              .px(6)
              .py(3)
              .gap(4)
              .rounded(0)
              .items_center()
              .cursor_pointer()
              .text_size(11.5)
              .text_color(t.muted)
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_click((_e, icx) => {
                this.inspectItem = null;
                this.messages = [];
                icx.notify();
              })
              .child(svg(ICON.back).size(12))
              .child("Back"),
          )
          .child(
            div()
              .flex_1()
              .min_w(0)
              .font_semibold()
              .text_size(12.5)
              .truncate()
              .child(item.title || km.label),
          )
          .child(
            div()
              .px(6)
              .py(1)
              .rounded(0)
              .bg(t.selected)
              .text_size(10)
              .font_weight(600)
              .text_color(sm.color)
              .child(sm.label),
          )
          .child(
            div()
              .id("tasks-insp-refresh")
              .size(24)
              .flex()
              .items_center()
              .justify_center()
              .rounded(0)
              .cursor_pointer()
              .text_color(t.dim)
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_click((_e, icx) => this.loadMessages(item, icx, false))
              .child(svg(ICON.refresh).size(13)),
          ),
      )
      // Subheader metadata & actions
      .child(
        h_flex()
          .flex_none()
          .px(10)
          .py(6)
          .gap(6)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .bg(t.raised)
          .child(
            div()
              .flex_1()
              .min_w(0)
              .text_size(10.5)
              .text_color(t.dim)
              .truncate()
              .child(metaParts.join(" · ")),
          )
          .child(
            div()
              .id("tasks-insp-focus")
              .px(7)
              .py(2)
              .rounded(0)
              .border_1()
              .border_color(t.border)
              .bg(t.background)
              .cursor_pointer()
              .text_size(10.5)
              .text_color(t.foreground)
              .hover((s) => s.bg(t.hover))
              .on_click((_e, icx) => this.focusItem(item, icx))
              .child("Focus"),
          )
          .when(isActive, (el) =>
            el.child(
              h_flex()
                .id("tasks-insp-stop")
                .px(7)
                .py(2)
                .gap(3)
                .rounded(0)
                .border_1()
                .border_color(t.border)
                .bg(t.background)
                .items_center()
                .cursor_pointer()
                .hover((s) => s.bg(t.hover).border_color("#f14c4c"))
                .on_click((_e, icx) => this.stopItem(item, icx))
                .child(svg(ICON.stop).size(9).text_color("#f14c4c"))
                .child(div().text_size(10.5).text_color("#f14c4c").child("Stop")),
            ),
          ),
      )
      // TUFFUI-inspired Thread / Tool Call / Log stream
      .child(
        v_flex()
          .id("tasks-insp-messages")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .p(10)
          .gap(8)
          .when(this.messagesLoading && this.messages.length === 0, (el) =>
            el.child(div().py(14).text_size(11.5).text_color(t.dim).child("Loading thread & logs…")),
          )
          .when(!this.messagesLoading && this.messages.length === 0, (el) =>
            el.child(
              v_flex()
                .p(12)
                .gap(4)
                .rounded(0)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(div().text_size(12).font_weight(600).child("No messages or log output yet"))
                .child(
                  div()
                    .text_size(11)
                    .text_color(t.dim)
                    .child("Output and replies will appear here as the run progresses."),
                ),
            ),
          )
          .children(
            this.messages.map((m, idx) => {
              const key = `${m.stepIndex}-${idx}`;
              if (m.kind === "prompt") {
                return v_flex()
                  .id(`msg-${key}`)
                  .p(9)
                  .gap(4)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.raised)
                  .child(
                    div()
                      .text_size(9.5)
                      .font_weight(700)
                      .text_color(t.accent)
                      .child("PROMPT / COMMAND"),
                  )
                  .child(div().text_size(11.5).text_color(t.foreground).child(m.text));
              }

              if (m.kind === "thinking") {
                return v_flex()
                  .id(`msg-${key}`)
                  .px(9)
                  .py(6)
                  .gap(3)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.background)
                  .child(div().text_size(9.5).font_weight(600).text_color(t.dim).child("REASONING"))
                  .child(div().text_size(11).text_color(t.muted).child(m.text));
              }

              if (m.kind === "tool") {
                const open = Boolean(this.expandedTools[key]);
                const smTool = statusMeta(m.status || "done", t);
                return v_flex()
                  .id(`msg-${key}`)
                  .p(8)
                  .gap(5)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.raised)
                  .cursor_pointer()
                  .hover((s) => s.bg(t.hover))
                  .on_click((_e, icx) => {
                    this.expandedTools = { ...this.expandedTools, [key]: !open };
                    icx.notify();
                  })
                  .child(
                    h_flex()
                      .gap(6)
                      .items_center()
                      .child(div().size(6).rounded(3).flex_none().bg(smTool.color))
                      .child(
                        div()
                          .text_size(11)
                          .font_weight(600)
                          .text_color(t.foreground)
                          .child(m.toolName || "tool"),
                      )
                      .when(Boolean(m.toolSummary), (el) =>
                        el.child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .text_size(10.5)
                            .text_color(t.dim)
                            .truncate()
                            .child(m.toolSummary),
                        ),
                      )
                      .when(!m.toolSummary, (el) => el.child(div().flex_1()))
                      .when(Boolean(m.text), (el) =>
                        el.child(
                          svg(open ? ICON.chevronDown : ICON.chevronRight).size(11).text_color(t.dim),
                        ),
                      ),
                  )
                  .when(open && Boolean(m.text), (el) =>
                    el.child(
                      div()
                        .p(7)
                        .rounded(0)
                        .bg(t.background)
                        .border_1()
                        .border_color(t.border)
                        .text_size(10.5)
                        .text_color(t.muted)
                        .child(m.text),
                    ),
                  );
              }

              if (m.kind === "log") {
                return v_flex()
                  .id(`msg-${key}`)
                  .p(9)
                  .gap(5)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.raised)
                  .child(
                    h_flex()
                      .items_center()
                      .child(div().text_size(9.5).font_weight(700).text_color(t.ansi6 ?? t.accent).child("TASK LOG"))
                      .child(div().flex_1())
                      .child(
                        div()
                          .px(5)
                          .py(1)
                          .rounded(0)
                          .cursor_pointer()
                          .text_size(10)
                          .text_color(this.copiedKey === key ? t.accent : t.dim)
                          .hover((s) => s.bg(t.hover).text_color(t.foreground))
                          .on_mouse_down("left", (_e, icx) => {
                            icx.stop_propagation();
                            this.copyText(key, m.text, icx);
                          })
                          .child(this.copiedKey === key ? "Copied" : "Copy"),
                      ),
                  )
                  .child(
                    div()
                      .p(8)
                      .rounded(0)
                      .bg(t.background)
                      .border_1()
                      .border_color(t.border)
                      .text_size(10.5)
                      .text_color(t.foreground)
                      .child(m.text),
                  );
              }

              // Assistant reply / completion message
              const tok =
                m.inputTokens || m.outputTokens
                  ? `${m.inputTokens || 0} in · ${m.outputTokens || 0} out`
                  : "";
              const label = m.toolName === "send_message" ? "SUBAGENT REPLY" : "MESSAGE";
              return v_flex()
                .id(`msg-${key}`)
                .p(9)
                .gap(5)
                .rounded(0)
                .border_1()
                .border_color(m.toolName === "send_message" ? t.accent : t.border)
                .bg(t.raised)
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .child(
                      div()
                        .text_size(9.5)
                        .font_weight(700)
                        .text_color(m.toolName === "send_message" ? t.accent : t.muted)
                        .child(label),
                    )
                    .when(Boolean(m.model), (el) =>
                      el.child(div().text_size(9.5).text_color(t.dim).child(m.model)),
                    )
                    .child(div().flex_1())
                    .when(Boolean(tok), (el) =>
                      el.child(div().text_size(9.5).text_color(t.dim).child(tok)),
                    )
                    .child(
                      div()
                        .px(5)
                        .py(1)
                        .rounded(0)
                        .cursor_pointer()
                        .text_size(10)
                        .text_color(this.copiedKey === key ? t.accent : t.dim)
                        .hover((s) => s.bg(t.hover).text_color(t.foreground))
                        .on_mouse_down("left", (_e, icx) => {
                          icx.stop_propagation();
                          this.copyText(key, m.text, icx);
                        })
                        .child(this.copiedKey === key ? "Copied" : "Copy"),
                    ),
                )
                .child(div().text_size(11.5).text_color(t.foreground).child(m.text));
            }),
          ),
      );
  }

  renderEventInbox(t, inboxItems) {
    const labelOf = (type) => {
      switch (type) {
        case "worker_pergunta":
          return { label: "Question", color: t.blocked ?? "#f14c4c" };
        case "worker_escalacao":
          return { label: "Escalation", color: t.blocked ?? "#f14c4c" };
        case "task_falhou":
          return { label: "Failed", color: t.blocked ?? "#f14c4c" };
        case "run_concluida":
          return { label: "Run complete", color: t.done ?? t.ansi2 ?? "#73c991" };
        default:
          return { label: type, color: t.accent };
      }
    };
    return v_flex()
      .id("tasks-event-inbox")
      .gap(6)
      .p(10)
      .rounded(0)
      .border_1()
      .border_color(t.border)
      .bg(t.raised)
      .child(
        h_flex()
          .items_center()
          .justify_between()
          .child(
            div()
              .text_size(11.5)
              .font_weight(600)
              .text_color(t.foreground)
              .child(`Event Inbox (${inboxItems.length})`),
          ),
      )
      .children(
        inboxItems.map((ev) => {
          const meta = labelOf(ev.type);
          const target = `${ev.runId || ""}${ev.taskId ? "/" + ev.taskId : ""}`;
          return v_flex()
            .id(`tasks-inbox-${ev.id}`)
            .p(8)
            .gap(4)
            .rounded(0)
            .border_1()
            .border_color(t.border)
            .bg(t.background)
            .child(
              h_flex()
                .items_center()
                .justify_between()
                .gap(6)
                .child(
                  h_flex()
                    .items_center()
                    .gap(6)
                    .child(
                      div()
                        .px(5)
                        .py(1)
                        .rounded(0)
                        .bg(meta.color + "24")
                        .text_size(9.5)
                        .font_weight(600)
                        .text_color(meta.color)
                        .child(meta.label),
                    )
                    .child(div().text_size(10.5).font_weight(600).text_color(t.foreground).child(target)),
                )
                .child(div().text_size(10).text_color(t.dim).child(relTime(ev.at))),
            )
            .child(
              div()
                .text_size(11)
                .text_color(t.foreground)
                .child(String(ev.summary || ev.detail || ev.type)),
            )
            .when(Boolean(ev.detail && ev.detail !== ev.summary), (el) =>
              el.child(div().text_size(10).text_color(t.dim).child(String(ev.detail).slice(0, 200))),
            )
            .child(
              h_flex()
                .gap(6)
                .pt(2)
                .when(Boolean(ev.address || ev.spaceId), (el) =>
                  el.child(
                    div()
                      .id(`tasks-inbox-open-${ev.id}`)
                      .px(7)
                      .py(3)
                      .rounded(0)
                      .bg(t.selected ?? t.hover)
                      .cursor_pointer()
                      .text_size(10)
                      .text_color(t.foreground)
                      .on_click(() => {
                        if (ev.spaceId) run("space.select", { id: ev.spaceId });
                        if (ev.address) run("terminal.focus", { address: ev.address });
                      })
                      .child(ev.type === "worker_pergunta" ? "Open & Reply" : "Open Session"),
                  ),
                )
                .child(
                  div()
                    .id(`tasks-inbox-dismiss-${ev.id}`)
                    .px(7)
                    .py(3)
                    .rounded(0)
                    .border_1()
                    .border_color(t.border)
                    .cursor_pointer()
                    .text_size(10)
                    .text_color(t.dim)
                    .on_click((_e, icx) => {
                      icx.spawn(async () => {
                        await runJHRaw(["events", "resolve", ev.id, "--reason", "dismissed"]);
                        const cur = shared("james.events.inbox");
                        if (Array.isArray(cur)) {
                          setShared("james.events.inbox", cur.filter((x) => x.id !== ev.id));
                        }
                      });
                    })
                    .child("Dismiss"),
                ),
            );
        }),
      );
  }

  renderLeadWorkersSection(t) {
    const workers = Array.isArray(shared("james.snapshot.workers")) ? shared("james.snapshot.workers") : [];
    const lead = shared("james.snapshot.lead") ?? null;
    const workerMeta = shared("james.snapshot.workerMeta") ?? {};
    const tails = workerMeta.progressTails ?? {};
    const portsMap = workerMeta.ports ?? {};
    const trips = Array.isArray(lead?.breakersTripped) ? lead.breakersTripped : [];
    const leadTasks = Array.isArray(lead?.tasks) ? lead.tasks : [];

    const hasLeadAlerts = trips.length > 0 || Boolean(lead?.checkpointRequired);
    if (workers.length === 0 && !hasLeadAlerts) return null;

    const depsByWorker = {};
    for (const lt of leadTasks) {
      if (lt?.workerKey && Array.isArray(lt.depends_on) && lt.depends_on.length > 0) {
        depsByWorker[lt.workerKey] = lt.depends_on;
      }
    }
    const filteredWorkers =
      this.filter === "subagent" || this.filter === "workflow" || this.filter === "task"
        ? []
        : this.filter === "active"
          ? workers.filter((w) => ["working", "spawning", "running", "active", "in_progress"].includes(w.workerStatus))
          : this.hideDone
            ? workers.filter((w) => !["merged", "cleaned", "done"].includes(w.workerStatus))
            : workers;

    if (filteredWorkers.length === 0 && !hasLeadAlerts) return null;

    return v_flex()
      .id("tasks-unified-workers")
      .gap(6)
      .when(Boolean(lead?.checkpointRequired), (el) =>
        el.child(
          h_flex()
            .px(8)
            .py(5)
            .gap(6)
            .items_center()
            .rounded(0)
            .border_1()
            .border_color(t.ansi3 ?? "#cca700")
            .bg(t.raised)
            .child(
              div()
                .text_size(10)
                .font_weight(600)
                .text_color(t.ansi3 ?? "#cca700")
                .child(lead?.checkpointReason ? `Checkpoint: ${lead.checkpointReason}` : "Checkpoint required"),
            ),
        ),
      )
      .when(trips.length > 0, (el) =>
        el.child(
          v_flex()
            .p(6)
            .gap(2)
            .rounded(0)
            .border_1()
            .border_color(t.blocked ?? "#f14c4c")
            .bg(t.raised)
            .children(
              trips.slice(0, 3).map((tr, idx) =>
                div()
                  .id(`breaker-trip-${idx}`)
                  .text_size(10)
                  .text_color(t.blocked ?? "#f14c4c")
                  .truncate()
                  .child(`Breaker: ${tr.kind}${tr.target ? ` (${tr.target})` : ""} — ${tr.detail}`),
              ),
            ),
        ),
      )
      .children(
        filteredWorkers.map((w) => {
          const sm = statusMeta(w.workerStatus, t);
          const port = portsMap[w.workerKey] ?? (w.portStart > 0 && w.portEnd > 0 ? { start: w.portStart, end: w.portEnd } : null);
          const tail = Array.isArray(tails[w.workerKey]) ? tails[w.workerKey] : [];
          const workerTrip = trips.find((tr) => tr.target === w.workerKey);
          const deps = depsByWorker[w.workerKey] ?? [];
          const meta = [
            w.role,
            w.branch,
            deps.length > 0 ? `after ${deps.join(",")}` : "",
            port ? `${port.start}-${port.end}` : "",
          ].filter(Boolean).join(" · ");
          const busy = this.workerBusy[w.workerKey] || "";
          const canMerge = Boolean(w.branch) && w.workerStatus !== "merged" && w.workerStatus !== "cleaned";
          const isConfirming = this.mergeConfirm?.workerKey === w.workerKey;
          const mc = isConfirming ? this.mergeConfirm : null;
          const isLive = Boolean(this.findLiveWorkerTerminal(w));

          const wBtn = (id, label, onClick, opts = {}) =>
            div()
              .id(id)
              .px(6)
              .py(2)
              .rounded(0)
              .border_1()
              .border_color(opts.borderColor ?? t.border)
              .bg(opts.bg ?? t.raised)
              .cursor_pointer()
              .text_size(9.5)
              .font_weight(opts.bold ? 600 : 500)
              .text_color(opts.color ?? t.foreground)
              .hover((s) => s.bg(t.hover))
              .on_mouse_down("left", (_e, icx) => {
                icx.stop_propagation();
                onClick(icx);
              })
              .child(label);

          return v_flex()
            .id(`worker-card-${w.workerKey}`)
            .p(9)
            .gap(5)
            .rounded(0)
            .border_1()
            .border_color(workerTrip ? (t.blocked ?? "#f14c4c") : t.border)
            .bg(t.raised)
            .child(
              h_flex()
                .gap(5)
                .items_center()
                .child(div().size(7).rounded(0).flex_none().bg(sm.color))
                .child(
                  div()
                    .px(5)
                    .py(1)
                    .rounded(0)
                    .bg(t.selected)
                    .text_size(9.5)
                    .font_weight(600)
                    .text_color(t.accent)
                    .child("jh Worker"),
                )
                .child(
                  div()
                    .flex_1()
                    .min_w(0)
                    .text_size(11.5)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .truncate()
                    .child(w.workerKey),
                )
                .when(Boolean(workerTrip), (el) =>
                  el.child(
                    div()
                      .px(4)
                      .py(1)
                      .rounded(0)
                      .bg(t.selected)
                      .text_size(9)
                      .font_weight(700)
                      .text_color(t.blocked ?? "#f14c4c")
                      .child(workerTrip.kind),
                  ),
                )
                .child(
                  div()
                    .px(5)
                    .py(1)
                    .rounded(0)
                    .bg(t.raised)
                    .text_size(9.5)
                    .font_weight(600)
                    .text_color(sm.color)
                    .child(sm.label),
                ),
            )
            .when(Boolean(meta), (el) =>
              el.child(
                div()
                  .text_size(10)
                  .text_color(t.dim)
                  .truncate()
                  .child(meta),
              ),
            )
            .when(tail.length > 0, (el) =>
              el.child(
                v_flex()
                  .p(5)
                  .gap(1)
                  .rounded(0)
                  .bg(t.raised)
                  .border_1()
                  .border_color(t.border)
                  .children(
                    tail.map((line, li) =>
                      div()
                        .id(`worker-tail-${w.workerKey}-${li}`)
                        .text_size(9.5)
                        .text_color(t.muted)
                        .truncate()
                        .child(line),
                    ),
                  ),
              ),
            )
            // One-click worker actions
            .child(
              h_flex()
                .gap(4)
                .flex_wrap()
                .items_center()
                .when(isLive, (el) =>
                  el.child(
                    wBtn(`worker-focus-${w.workerKey}`, "Focus", () => this.focusWorkerTerminal(w)),
                  ),
                )
                .when(Boolean(w.worktreePath || w.repoRoot), (el) =>
                  el.child(
                    wBtn(`worker-diff-${w.workerKey}`, "Diff", () => this.openWorkerDiff(w)),
                  ),
                )
                .child(
                  wBtn(
                    `worker-resume-${w.workerKey}`,
                    busy === "resume" ? "Resuming…" : "Resume",
                    (icx) => this.resumeWorker(w, icx),
                  ),
                )
                .child(
                  wBtn(
                    `worker-handoff-${w.workerKey}`,
                    busy === "handoff" ? "Handing off…" : "Handoff",
                    (icx) => this.handoffWorker(w, icx),
                  ),
                )
                .when(canMerge, (el) =>
                  el.child(
                    wBtn(
                      `worker-merge-${w.workerKey}`,
                      isConfirming ? "Cancel" : "Merge",
                      (icx) => this.requestMergeConfirm(w, icx),
                      { color: isConfirming ? t.muted : t.accent, bold: !isConfirming },
                    ),
                  ),
                ),
            )
            // Inline merge confirmation with dry-run checklist preview
            .when(isConfirming, (el) =>
              el.child(
                v_flex()
                  .id(`worker-merge-confirm-${w.workerKey}`)
                  .p(6)
                  .gap(4)
                  .rounded(0)
                  .border_1()
                  .border_color(mc.ok ? t.accent : (t.ansi3 ?? "#cca700"))
                  .bg(t.raised)
                  .child(
                    div()
                      .text_size(9.5)
                      .font_weight(600)
                      .text_color(t.foreground)
                      .truncate()
                      .child(
                        `Merge ${mc.branch || w.workerKey}` +
                          (mc.integrationBranch ? ` → ${mc.integrationBranch}` : ""),
                      ),
                  )
                  .when(Boolean(mc.worktreePath || mc.gate || mc.boundary), (b) =>
                    b.child(
                      div()
                        .text_size(9)
                        .text_color(t.dim)
                        .truncate()
                        .child(
                          [
                            mc.gate ? `gate: ${mc.gate}` : "",
                            mc.boundary ? `boundary: ${mc.boundary}` : "",
                          ].filter(Boolean).join(" · ") || mc.worktreePath,
                        ),
                    ),
                  )
                  .when(mc.loading, (b) =>
                    b.child(
                      div()
                        .text_size(9.5)
                        .text_color(t.muted)
                        .child("Running merge dry-run checklist…"),
                    ),
                  )
                  .when(!mc.loading && mc.checklist.length > 0, (b) =>
                    b.child(
                      v_flex()
                        .gap(2)
                        .children(
                          mc.checklist.map((ck, ci) => {
                            const cColor =
                              ck.status === "pass"
                                ? (t.done ?? t.ansi2 ?? "#73c991")
                                : ck.status === "fail"
                                  ? (t.blocked ?? "#f14c4c")
                                  : ck.status === "warn" || ck.status === "unverified"
                                    ? (t.ansi3 ?? "#cca700")
                                    : t.dim;
                            return h_flex()
                              .id(`merge-ck-${w.workerKey}-${ci}`)
                              .gap(4)
                              .items_center()
                              .child(div().size(5).rounded(3).flex_none().bg(cColor))
                              .child(
                                div()
                                  .text_size(9)
                                  .font_weight(600)
                                  .text_color(cColor)
                                  .child(ck.status || "?"),
                              )
                              .child(
                                div()
                                  .flex_1()
                                  .min_w(0)
                                  .text_size(9)
                                  .text_color(t.muted)
                                  .truncate()
                                  .child(`${ck.name}: ${ck.message || ""}`),
                              );
                          }),
                        ),
                    ),
                  )
                  .when(!mc.loading && Boolean(mc.error), (b) =>
                    b.child(
                      div()
                        .text_size(9.5)
                        .text_color(t.blocked ?? "#f14c4c")
                        .child(mc.error),
                    ),
                  )
                  .child(
                    h_flex()
                      .gap(5)
                      .items_center()
                      .child(
                        wBtn(
                          `worker-merge-go-${w.workerKey}`,
                          busy === "merge" ? "Merging…" : "Confirm merge",
                          (icx) => this.confirmMergeWorker(icx),
                          {
                            bg: t.selected,
                            borderColor: mc.ok ? t.accent : (t.blocked ?? "#f14c4c"),
                            color: mc.ok ? t.foreground : (t.blocked ?? "#f14c4c"),
                            bold: true,
                          },
                        ),
                      )
                      .child(
                        wBtn(
                          `worker-merge-cancel-${w.workerKey}`,
                          "Cancel",
                          (icx) => {
                            this.mergeConfirm = null;
                            icx.notify();
                          },
                          { color: t.muted },
                        ),
                      ),
                  ),
              ),
            );
        }),
      );
  }

  render(cx) {
    if (!checking()) {
      this.syncFromSnapshot(cx);
    }
    const t = theme();
    if (this.inspectItem) {
      return this.renderInspector(t);
    }

    const activeCount = this.items.filter((i) => i.status === "running" || i.status === "scheduled").length;
    const subCount = this.items.filter((i) => i.kind === "subagent").length;
    const wfCount = this.items.filter((i) => i.kind === "workflow").length;
    const taskCount = this.items.filter((i) => i.kind === "task" || i.kind === "schedule").length;
    const visible = this.filter === "worker" ? [] : this.filteredItems();
    const workersList = Array.isArray(shared("james.snapshot.workers")) ? shared("james.snapshot.workers") : [];
    const inboxItems = Array.isArray(shared("james.events.inbox")) ? shared("james.events.inbox") : [];
    const liveAgents = this.liveWorkspaceAgents();
    const parentPane = this.findParentAgentPane();
    const leadSection = this.renderLeadWorkersSection(t);

    const pill = (id, label, count, active) =>
      h_flex()
        .id(`tasks-filter-${id}`)
        .px(7)
        .py(3)
        .gap(4)
        .rounded(0)
        .items_center()
        .cursor_pointer()
        .text_size(10.5)
        .font_weight(active ? 600 : 500)
        .text_color(active ? t.foreground : t.dim)
        .when(active, (el) => el.bg(t.selected))
        .when(!active, (el) => el.hover((s) => s.bg(t.hover).text_color(t.foreground)))
        .on_click((_e, icx) => {
          this.filter = id;
          icx.notify();
        })
        .child(label)
        .when(count > 0, (el) =>
          el.child(
            div()
              .text_size(9.5)
              .text_color(active ? t.accent : t.dim)
              .child(String(count)),
          ),
        );

    return v_flex()
      .id("james-tasks")
      .size_full()
      .min_h(0)
      .rounded(0)
      .overflow_hidden()
      .border_l(1)
      .border_color(t.border)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(12.5)
      // Header (36px, rounded_t(9))
      .child(
        h_flex()
          .h(36)
          .flex_none()
          .px(12)
          .gap(8)
          .items_center()
          .rounded_t(0)
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(svg(ICON.tasks).size(14).text_color(t.accent).flex_none())
          .child(div().font_semibold().text_size(13).child("Delegations & Tasks"))
          .when(activeCount > 0, (el) =>
            el.child(
              div()
                .px(6)
                .py(1)
                .rounded(0)
                .bg(t.selected)
                .text_size(10)
                .font_weight(600)
                .text_color(t.working ?? t.accent)
                .child(`${activeCount} live`),
            ),
          )
          .when(activeCount === 0 && this.items.length > 0, (el) =>
            el.child(
              div()
                .px(6)
                .py(1)
                .rounded(0)
                .bg(t.raised)
                .text_size(10)
                .text_color(t.muted)
                .child(String(this.items.length)),
            ),
          )
          .child(div().flex_1())
          .child(
            div()
              .id("tasks-refresh")
              .size(24)
              .flex()
              .items_center()
              .justify_center()
              .rounded(0)
              .cursor_pointer()
              .text_color(t.dim)
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_click((_e, icx) => this.resolveAndRefresh(icx, false))
              .child(svg(ICON.refresh).size(13)),
          ),
      )
      // Active conversation summary strip
      .when(Boolean(this.convId || this.convTitle), (el) => {
        const sm = statusMeta(this.convStatus || "idle", t);
        return el.child(
          h_flex()
            .flex_none()
            .px(10)
            .py(7)
            .gap(6)
            .items_center()
            .border_b(1)
            .border_color(t.border)
            .bg(t.raised)
            .child(div().size(7).rounded(0).flex_none().bg(sm.color))
            .child(
              v_flex()
                .flex_1()
                .min_w(0)
                .gap(1)
                .child(
                  div()
                    .text_size(11.5)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .truncate()
                    .child(this.convTitle || "Active Session"),
                )
                .child(
                  div()
                    .text_size(10)
                    .text_color(t.dim)
                    .truncate()
                    .child([this.harness, this.convModel, sm.label].filter(Boolean).join(" · ")),
                ),
            )
            .when(Boolean(parentPane?.address), (b) =>
              b.child(
                div()
                  .id("tasks-focus-session")
                  .px(7)
                  .py(3)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.background)
                  .cursor_pointer()
                  .text_size(10.5)
                  .text_color(t.foreground)
                  .hover((s) => s.bg(t.hover))
                  .on_click(() =>
                    this.focusAgentAddress(parentPane.address, parentPane.spaceId, parentPane.tabId),
                  )
                  .child("Focus"),
              ),
            ),
        );
      })
      // Filter bar + Hide done toggle
      .child(
        h_flex()
          .flex_none()
          .px(10)
          .py(6)
          .gap(4)
          .flex_wrap()
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .child(pill("all", "All", this.items.length + workersList.length + inboxItems.length, this.filter === "all"))
          .child(pill("inbox", "Inbox", inboxItems.length, this.filter === "inbox"))
          .child(pill("active", "Active", activeCount, this.filter === "active"))
          .child(pill("subagent", "Subagents", subCount, this.filter === "subagent"))
          .child(pill("worker", "Workers", workersList.length, this.filter === "worker"))
          .child(pill("workflow", "Workflows", wfCount, this.filter === "workflow"))
          .child(pill("task", "Tasks", taskCount, this.filter === "task"))
          .child(div().flex_1())
          .child(
            div()
              .id("tasks-hide-done")
              .px(6)
              .py(3)
              .rounded(0)
              .cursor_pointer()
              .text_size(10)
              .font_weight(this.hideDone ? 600 : 500)
              .text_color(this.hideDone ? t.accent : t.dim)
              .when(this.hideDone, (el) => el.bg(t.selected))
              .when(!this.hideDone, (el) => el.hover((s) => s.bg(t.hover).text_color(t.foreground)))
              .on_click((_e, icx) => {
                this.hideDone = !this.hideDone;
                icx.notify();
              })
              .child(this.hideDone ? "Active only" : "Hide done"),
          ),
      )
      // Scrollable items list
      .child(
        v_flex()
          .id("tasks-list")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .p(10)
          .gap(8)
          .when((this.filter === "all" || this.filter === "inbox") && inboxItems.length > 0, (el) =>
            el.child(this.renderEventInbox(t, inboxItems)),
          )
          .when(Boolean(leadSection), (el) =>
            el.child(leadSection),
          )
          .when(this.loading && this.items.length === 0, (el) =>
            el.child(div().py(14).text_size(11.5).text_color(t.dim).child("Loading subagents and tasks…")),
          )
          .when(this.unsupported, (el) =>
            el.child(
              v_flex()
                .p(12)
                .gap(4)
                .rounded(0)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(div().text_size(12).font_weight(600).child("Transcript inspection not supported"))
                .child(
                  div()
                    .text_size(11)
                    .text_color(t.dim)
                    .child(`The "${this.harness}" harness does not expose subagent transcripts yet. Live workspace agents are still shown below.`),
                ),
            ),
          )
          .when(!this.loading && !this.unsupported && visible.length === 0 && !leadSection, (el) =>
            el.child(
              v_flex()
                .p(12)
                .gap(4)
                .rounded(0)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(
                  div()
                    .text_size(12)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .child(this.items.length === 0 ? "No subagents, workflows, or tasks" : "No matching items"),
                )
                .child(
                  div()
                    .text_size(11)
                    .text_color(t.dim)
                    .child(
                      this.items.length === 0
                        ? "When the agent launches subagents, workflows, daemons, or schedules in this session, they appear here in real time."
                        : "Switch filter or disable Hide done to view completed runs.",
                    ),
                ),
            ),
          )
          .children(
            visible.map((item) => {
              const km = kindMeta(item.kind, t);
              const sm = statusMeta(item.status, t);
              const isActive = item.status === "running" || item.status === "scheduled";
              const isChildConv = Boolean(item.conversationId && item.conversationId !== this.convId);
              const roleText = [item.role, item.typeName].filter(Boolean).join(" · ");
              const previewText = item.output || item.summary || "";
              const metaChips = [
                item.model,
                item.duration,
                item.exitCode !== undefined && item.exitCode !== null ? `exit ${item.exitCode}` : "",
                item.stepCount ? `${item.stepCount} steps` : "",
                item.cronExpression ? `cron: ${item.cronExpression}` : "",
                relTime(item.updatedAt || item.startedAt),
              ].filter(Boolean);

              return v_flex()
                .id(`task-card-${item.id}`)
                .p(9)
                .gap(6)
                .rounded(0)
                .border_1()
                .border_color(isActive ? sm.color : t.border)
                .bg(t.raised)
                .cursor_pointer()
                .hover((s) => s.bg(t.hover))
                .on_click((_e, icx) => this.openInspector(item, icx))
                // Top row: Kind + Role + Status
                .child(
                  h_flex()
                    .gap(5)
                    .items_center()
                    .child(div().size(7).rounded(0).flex_none().bg(sm.color))
                    .child(
                      div()
                        .px(5)
                        .py(1)
                        .rounded(0)
                        .bg(t.selected)
                        .text_size(9.5)
                        .font_weight(600)
                        .text_color(km.color)
                        .child(km.label),
                    )
                    .when(Boolean(roleText && roleText !== item.title), (el) =>
                      el.child(
                        div()
                          .flex_1()
                          .min_w(0)
                          .text_size(10)
                          .text_color(t.dim)
                          .truncate()
                          .child(roleText),
                      ),
                    )
                    .when(!roleText || roleText === item.title, (el) => el.child(div().flex_1()))
                    .child(
                      div()
                        .px(5)
                        .py(1)
                        .rounded(0)
                        .bg(t.background)
                        .text_size(9.5)
                        .font_weight(600)
                        .text_color(sm.color)
                        .child(sm.label),
                    ),
                )
                // Title
                .child(
                  div()
                    .text_size(12)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .child(item.title || km.label),
                )
                // Output / Reply or Summary preview
                .when(Boolean(previewText), (el) =>
                  el.child(
                    div()
                      .text_size(11)
                      .text_color(item.output ? t.foreground : t.muted)
                      .truncate()
                      .child(previewText),
                  ),
                )
                // Metadata + actions footer
                .child(
                  h_flex()
                    .gap(5)
                    .items_center()
                    .child(
                      div()
                        .flex_1()
                        .min_w(0)
                        .text_size(10)
                        .text_color(t.dim)
                        .truncate()
                        .child(metaChips.join(" · ")),
                    )
                    .when(Boolean(item.hasMessages || isChildConv), (el) =>
                      el.child(
                        div()
                          .id(`task-msg-${item.id}`)
                          .px(6)
                          .py(2)
                          .rounded(0)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.background)
                          .cursor_pointer()
                          .text_size(10)
                          .text_color(t.accent)
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_e, icx) => {
                            icx.stop_propagation();
                            this.openInspector(item, icx);
                          })
                          .child(item.kind === "subagent" ? "Messages" : "Logs"),
                      ),
                    )
                    .when(isChildConv, (el) =>
                      el.child(
                        h_flex()
                          .id(`task-art-${item.id}`)
                          .px(6)
                          .py(2)
                          .gap(3)
                          .rounded(0)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.background)
                          .items_center()
                          .cursor_pointer()
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_e, icx) => {
                            icx.stop_propagation();
                            this.openChildArtifacts(item);
                          })
                          .child(svg(ICON.artifacts).size(10).text_color(t.accent))
                          .child(div().text_size(10).text_color(t.foreground).child("Artifacts")),
                      ),
                    )
                    .child(
                      div()
                        .id(`task-focus-${item.id}`)
                        .px(6)
                        .py(2)
                        .rounded(0)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.background)
                        .cursor_pointer()
                        .text_size(10)
                        .text_color(t.foreground)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_e, icx) => {
                          icx.stop_propagation();
                          this.focusItem(item, icx);
                        })
                        .child("Focus"),
                    )
                    .when(isActive, (el) =>
                      el.child(
                        h_flex()
                          .id(`task-stop-${item.id}`)
                          .px(6)
                          .py(2)
                          .gap(3)
                          .rounded(0)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.background)
                          .items_center()
                          .cursor_pointer()
                          .hover((s) => s.bg(t.hover).border_color("#f14c4c"))
                          .on_mouse_down("left", (_e, icx) => {
                            icx.stop_propagation();
                            this.stopItem(item, icx);
                          })
                          .child(svg(ICON.stop).size(9).text_color("#f14c4c"))
                          .child(div().text_size(10).text_color("#f14c4c").child("Stop")),
                      ),
                    ),
                );
            }),
          ),
      )
      // Live workspace agents companion section
      .when(liveAgents.length > 0, (el) =>
        el.child(
          v_flex()
            .flex_none()
            .px(10)
            .py(8)
            .gap(5)
            .border_t(1)
            .border_color(t.border)
            .bg(t.chrome ?? t.raised)
            .child(
              h_flex()
                .items_center()
                .child(
                  div()
                    .text_size(10)
                    .font_weight(600)
                    .text_color(t.dim)
                    .child("LIVE WORKSPACE AGENTS"),
                )
                .child(div().flex_1())
                .child(div().text_size(10).text_color(t.dim).child(String(liveAgents.length))),
            )
            .children(
              liveAgents.slice(0, 4).map((ag) => {
                const sm = statusMeta(ag.status === "working" ? "running" : ag.status, t);
                return h_flex()
                  .id(`live-ag-${ag.address}`)
                  .px(7)
                  .py(4)
                  .gap(6)
                  .rounded(0)
                  .bg(t.raised)
                  .border_1()
                  .border_color(t.border)
                  .items_center()
                  .cursor_pointer()
                  .hover((s) => s.bg(t.hover))
                  .on_click(() => this.focusAgentAddress(ag.address, ag.space, ag.tab))
                  .child(div().size(6).rounded(3).flex_none().bg(sm.color))
                  .child(
                    div()
                      .flex_1()
                      .min_w(0)
                      .text_size(11)
                      .text_color(t.foreground)
                      .truncate()
                      .child(ag.title),
                  )
                  .child(div().text_size(10).text_color(sm.color).child(sm.label));
              }),
            ),
        ),
      );
  }
}

function allSpacesFind(activeSpace, tabId) {
  if (!tabId) return activeSpace;
  return spaces().find((s) => (s.tabs ?? []).some((t) => t.id === tabId)) ?? activeSpace;
}
