// Harness-agnostic Conversation History & 1-click Resume view for Better Sidebar.
// Consumes `~/.local/bin/james-herdr --agent harness conversations ...` so it works
// identically across Antigravity and any future CLI harness adapter.
import { div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
import {
  spaces,
  panes,
  agents,
  theme,
  run,
  exec,
  home,
  shared,
  setShared,
  notify as appNotify,
  checking,
} from "herdr";
import { TEXT } from "./ui.js";

const JH_BIN = () => `${home()}/.local/bin/james-herdr`;
const CACHE_KEY = "james.conversations.cache";

const ICON = {
  pin: "mods/james-chrome/pin.svg",
  pinOff: "mods/james-chrome/pin-off.svg",
  archive: "mods/james-chrome/archive.svg",
  edit: "mods/james-chrome/edit.svg",
  x: "mods/james-chrome/x.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  search: "mods/james-chrome/search.svg",
  file: "mods/james-chrome/file-text.svg",
  tasks: "mods/activity-bar/icons/tasks.svg",
  check: "mods/james-chrome/check.svg",
};

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

// See lists.js: a sidebar-launched tab.new can lose the focus race, so
// re-select the tab created after `beforeTabIds` and focus its pane.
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
  const diff = Math.max(0, Date.now() - ts);
  const m = Math.floor(diff / 60000);
  if (m < 1) return "now";
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  const d = Math.floor(h / 24);
  return d < 30 ? `${d}d` : `${Math.floor(d / 30)}mo`;
}

function harnessBadge(h) {
  if (h === "antigravity") return "agy";
  return h || "agent";
}

function folderLabel(workspaces) {
  const ws = Array.isArray(workspaces) && workspaces.length > 0 ? workspaces[0] : "";
  if (!ws) return "";
  const h = home();
  if (ws === h) return "~";
  return ws.split("/").filter(Boolean).pop() || ws;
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

  // 1. Exact match from tracked resumed tabs
  if (tracked?.tabName) {
    for (const sp of allSpaces) {
      if (tracked.spaceId && sp.id !== tracked.spaceId) continue;
      const tab = (sp.tabs ?? []).find((t) => !t.settled && t.name === tracked.tabName);
      if (tab) return { spaceId: sp.id, tabId: tab.id };
    }
  }

  // 2. Match by non-settled tab name (e.g. already resumed earlier)
  if (expectedTitle) {
    for (const sp of allSpaces) {
      const tab = (sp.tabs ?? []).find(
        (t) => !t.settled && (t.name || "").trim().toLowerCase() === expectedTitle,
      );
      if (tab) return { spaceId: sp.id, tabId: tab.id };
    }
  }

  // 3. Match a live agent pane in the same workspace & harness (whether running or idle-but-open)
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
function statusColor(conv, t) {
  if (conv.status === "running") return t.working ?? t.accent;
  if (conv.status === "error") return t.blocked ?? "#f14c4c";
  if (conv.open) return t.done ?? t.accent;
  if (conv.status === "cancelling") return t.muted;
  return t.dim;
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

export class Conversations {
  init(_given, cx) {
    this.scope = localStorage.getItem("sidebar.convs.scope") || "current"; // "current" | "all"
    this.includeArchived = false;
    this.query = "";
    this.loading = false;
    this.items = Array.isArray(shared(CACHE_KEY)) ? shared(CACHE_KEY) : [];
    this.editingId = null;
    this.lastContextKey = "";
    this.lastLiveSig = "";
    this.liveRefreshTimerSet = false;
    this.searchSeq = 0;

    this.searchInput = InputState.new({ placeholder: "Search chats..." });
    this.searchInput.on("change", (_ev, icx) => {
      this.query = (this.searchInput.value() ?? "").trim();
      const seq = ++this.searchSeq;
      icx.timer.after(220, (timerCx) => {
        if (this.searchSeq !== seq) return;
        this.refresh(timerCx);
      });
    });

    this.renameInput = InputState.new({ placeholder: "Conversation title..." });
    this.renameInput.on("submit", (_ev, icx) => this.commitRename(icx));

    if (!checking()) {
      this.refresh(cx);
      // `syncIfDirty` already refreshes when agents or panes change, so the
      // timer is only a safety net for updates made outside Herdr. Polling
      // slower keeps the shell quiet: every tick spawns `jh` and, for
      // OpenCode, the CLI itself.
      const scheduleNext = (timerCx) => {
        const busy = agents().some((a) => a.status && a.status !== "idle");
        timerCx.timer.after(busy ? 8000 : 25000, (nextCx) => {
          if (!this.editingId) this.refresh(nextCx, true);
          scheduleNext(nextCx);
        });
      };
      scheduleNext(cx);
    }
  }

  liveSignature() {
    const ag = agents()
      .map((a) => `${a.address}:${a.status}`)
      .join(",");
    const pCount = panes().length;
    return `${pCount}|${ag}`;
  }

  syncIfDirty(cx) {
    if (checking() || this.editingId) return;
    const ctx = this.activeFilterContext();
    const sig = this.liveSignature();
    if (ctx.key !== this.lastContextKey && !this.loading) {
      this.lastContextKey = ctx.key;
      this.lastLiveSig = sig;
      cx.timer.after(20, (timerCx) => this.refresh(timerCx, true));
      return;
    }
    if (sig !== this.lastLiveSig && !this.liveRefreshTimerSet) {
      this.lastLiveSig = sig;
      this.liveRefreshTimerSet = true;
      cx.timer.after(650, (timerCx) => {
        this.liveRefreshTimerSet = false;
        this.refresh(timerCx, true);
      });
    }
  }

  activeFilterContext() {
    const sp = spaces().find((s) => s.active);
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = sp?.id
      ? projects.find((p) => (p.spaceIds ?? []).includes(sp.id))
      : null;
    return {
      space: sp,
      project: proj,
      key: `${this.scope}|${this.includeArchived}|${proj?.id ?? ""}|${sp?.folder ?? ""}`,
    };
  }

  refresh(cx, silent = false) {
    if (this.loading && silent) return;
    const ctx = this.activeFilterContext();
    this.lastContextKey = ctx.key;
    if (!silent) {
      this.loading = true;
      cx.notify();
    }

    const args = ["harness", "conversations", "list", "--limit", "40"];
    if (this.includeArchived) args.push("--include-archived");
    if (this.query) args.push("--query", this.query);
    if (this.scope === "current") {
      if (ctx.project?.id) {
        args.push("--project", ctx.project.id);
      } else if (ctx.space?.folder) {
        args.push("--folder", ctx.space.folder);
      }
    }

    cx.spawn(async (spawnCx) => {
      const data = await runJH(args);
      this.loading = false;
      if (data && Array.isArray(data.conversations)) {
        this.items = data.conversations;
        if (this.scope === "all" && !this.query && !this.includeArchived) {
          setShared(CACHE_KEY, data.conversations);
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
        notify({ title: "Resume failed", body: `Could not build resume command for ${conv.title}` });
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
      if (targetSpace) {
        run("space.select", { id: targetSpace.id });
        const argv =
          targetDir && normPath(targetSpace.folder) !== targetDir
            ? ["sh", "-c", 'cd "$1" && shift && exec "$@"', "_", targetDir, ...spec.argv]
            : spec.argv;
        const beforeTabs = new Set((targetSpace.tabs ?? []).map((t) => t.id));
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
          spaceName: folderLabel([targetDir]) || matchedProj.name,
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
          name: folderLabel([targetDir]) || "Chat",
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
      spawnCx.timer.after(900, (tCx) => this.refresh(tCx, true));
    });
  }

  updateConv(conv, flags, cx) {
    cx.spawn(async (spawnCx) => {
      const args = [
        "harness",
        "conversations",
        "update",
        conv.id,
        "--harness",
        conv.harness || "antigravity",
        ...flags,
      ];
      await runJH(args);
      this.refresh(spawnCx, true);
    });
  }

  deleteConv(conv, cx) {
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
        notify({
          title: "Cannot delete conversation",
          body: res?.error?.message || "Close the active session first.",
        });
      }
      this.refresh(spawnCx, true);
    });
  }

  startRename(conv, cx) {
    this.editingId = conv.id;
    this.renameInput.set_value(conv.title || "");
    this.renameInput.focus();
    cx.notify();
  }

  commitRename(cx) {
    const id = this.editingId;
    const title = (this.renameInput.value() ?? "").trim();
    this.editingId = null;
    if (!id || !title) {
      cx.notify();
      return;
    }
    const conv = this.items.find((x) => x.id === id);
    if (conv) {
      this.updateConv(conv, ["--title", title], cx);
    } else {
      cx.notify();
    }
  }

  headerButtons() {
    const t = theme();
    return h_flex()
      .gap(2)
      .items_center()
      .child(
        div()
          .id("convs-refresh-btn")
          .size(22)
          .flex()
          .items_center()
          .justify_center()
          .rounded(0)
          .cursor_pointer()
          .text_color(t.dim)
          .hover((s) => s.bg(t.hover).text_color(t.foreground))
          .on_click((_e, cx) => this.refresh(cx))
          .child(svg(ICON.refresh).size(13)),
      );
  }

  count() {
    return this.items.length;
  }

  render(cx) {
    const t = theme();
    const ctx = this.activeFilterContext();
    this.syncIfDirty(cx);

    const filterPill = (id, label, active, onClick) =>
      div()
        .id(`conv-filter-${id}`)
        .px(7)
        .py(2)
        .rounded(0)
        .cursor_pointer()
        .text_size(10.5)
        .font_weight(active ? 600 : 500)
        .text_color(active ? t.foreground : t.dim)
        .when(active, (el) => el.bg(t.selected))
        .when(!active, (el) => el.hover((s) => s.bg(t.hover).text_color(t.foreground)))
        .on_mouse_down("left", (_e, icx) => {
          icx.stop_propagation();
          onClick(icx);
        })
        .child(label);

    const iconAct = (id, iconPath, tip, color, onClick) =>
      div()
        .id(id)
        .size(20)
        .flex()
        .items_center()
        .justify_center()
        .rounded(0)
        .cursor_pointer()
        .text_color(color ?? t.dim)
        .tooltip(tip)
        .hover((s) => s.bg(t.hover).text_color(t.foreground))
        .on_mouse_down("left", (_e, icx) => {
          icx.stop_propagation();
          onClick(icx);
        })
        .child(svg(iconPath).size(11));

    const scopeLabel = ctx.project?.name
      ? ctx.project.name.slice(0, 14)
      : ctx.space?.name
        ? ctx.space.name.slice(0, 14)
        : "Current";

    return v_flex()
      .id("sidebar-conversations")
      .flex_1()
      .min_h(0)
      .px(8)
      .pb(8)
      .gap(6)
      // Filter bar + search
      .child(
        h_flex()
          .gap(4)
          .items_center()
          .flex_none()
          .child(
            filterPill("current", scopeLabel, this.scope === "current", (icx) => {
              this.scope = "current";
              localStorage.setItem("sidebar.convs.scope", "current");
              this.refresh(icx);
            }),
          )
          .child(
            filterPill("all", "All", this.scope === "all", (icx) => {
              this.scope = "all";
              localStorage.setItem("sidebar.convs.scope", "all");
              this.refresh(icx);
            }),
          )
          .child(div().flex_1())
          .child(
            filterPill("archived", "Archived", this.includeArchived, (icx) => {
              this.includeArchived = !this.includeArchived;
              this.refresh(icx);
            }),
          ),
      )
      .child(
        Input.new(this.searchInput)
          .h(26)
          .px(8)
          .rounded(0)
          .border_1()
          .border_color(t.border)
          .bg(t.background)
          .text_size(11.5)
          .flex_none(),
      )
      // Conversation list
      .child(
        v_flex()
          .id("sidebar-conversations-list")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .gap(4)
          .when(this.loading && this.items.length === 0, (el) =>
            el.child(div().px(6).py(10).text_size(11.5).text_color(t.dim).child("Loading conversations...")),
          )
          .when(!this.loading && this.items.length === 0, (el) =>
            el.child(
              div()
                .px(6)
                .py(12)
                .text_size(11.5)
                .text_color(t.dim)
                .child(
                  this.scope === "current"
                    ? "No conversations for this project yet. Switch to All to browse every chat."
                    : "No saved conversations found.",
                ),
            ),
          )
          .children(
            this.items.map((c) => {
              const isEditing = this.editingId === c.id;
              const wsLabel = folderLabel(c.workspaces);
              const metaParts = [
                harnessBadge(c.harness),
                c.stepCount ? `${c.stepCount} steps` : "",
                relTime(c.updatedAt),
              ].filter(Boolean);

              return v_flex()
                .id(`sb-conv-${c.id}`)
                .px(8)
                .py(7)
                .gap(4)
                .rounded(0)
                .border_1()
                .border_color(c.pinned ? t.accent : t.border)
                .bg(t.raised)
                .cursor_pointer()
                .hover((s) => s.bg(t.hover))
                .on_click((_e, icx) => {
                  if (!isEditing) this.resumeConversation(c, icx);
                })
                // Top row: status dot + title (or rename input) + quick actions
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .child(div().size(7).rounded(0).flex_none().bg(statusColor(c, t)))
                    .when(isEditing, (el) =>
                      el
                        .child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .on_mouse_down("left", (_e, icx) => icx.stop_propagation())
                            .child(
                              Input.new(this.renameInput)
                                .h(22)
                                .px(6)
                                .rounded(0)
                                .border_1()
                                .border_color(t.accent)
                                .bg(t.background)
                                .text_size(12),
                            ),
                        )
                        .child(iconAct(`sb-conv-save-${c.id}`, ICON.check, "Save title", t.accent, (icx) => this.commitRename(icx)))
                        .child(
                          iconAct(`sb-conv-cancel-${c.id}`, ICON.x, "Cancel", t.dim, (icx) => {
                            this.editingId = null;
                            icx.notify();
                          }),
                        ),
                    )
                    .when(!isEditing, (el) =>
                      el
                        .child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .text_size(TEXT.small)
                            .font_weight(c.pinned ? 600 : 500)
                            .text_color(c.archived ? t.dim : t.foreground)
                            .truncate()
                            .child(c.title || "(untitled)"),
                        )
                        .child(
                          h_flex()
                            .gap(1)
                            .flex_none()
                            .child(
                              iconAct(
                                `sb-conv-pin-${c.id}`,
                                c.pinned ? ICON.pinOff : ICON.pin,
                                c.pinned ? "Unpin" : "Pin",
                                c.pinned ? t.accent : t.dim,
                                (icx) => this.updateConv(c, [c.pinned ? "--unpin" : "--pin"], icx),
                              ),
                            )
                            .child(
                              iconAct(`sb-conv-ren-${c.id}`, ICON.edit, "Rename", t.dim, (icx) =>
                                this.startRename(c, icx),
                              ),
                            )
                            .child(
                              iconAct(
                                `sb-conv-arc-${c.id}`,
                                ICON.archive,
                                c.archived ? "Unarchive" : "Archive",
                                t.dim,
                                (icx) => this.updateConv(c, [c.archived ? "--unarchive" : "--archive"], icx),
                              ),
                            )
                            .child(
                              iconAct(`sb-conv-del-${c.id}`, ICON.x, "Delete", t.dim, (icx) =>
                                this.deleteConv(c, icx),
                              ),
                            ),
                        ),
                    ),
                )
                // Bottom metadata chips (TUFFUI-inspired compact telemetry strip)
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
                        .child(
                          wsLabel && this.scope === "all"
                            ? `${metaParts.join(" · ")} · ${wsLabel}`
                            : metaParts.join(" · "),
                        ),
                    )
                    .when(Boolean(c.open), (el) =>
                      el.child(
                        div()
                          .px(4)
                          .py(1)
                          .rounded(0)
                          .bg(t.selected)
                          .text_size(9.5)
                          .font_weight(600)
                          .text_color(t.done ?? t.accent)
                          .child("Open"),
                      ),
                    )
                    .when(Boolean(c.subagentCount > 0), (el) =>
                      el.child(
                        h_flex()
                          .px(4)
                          .py(1)
                          .gap(3)
                          .rounded(0)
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
                          .child(svg(ICON.tasks).size(9).text_color(t.accent))
                          .child(div().text_size(9.5).text_color(t.accent).child(String(c.subagentCount))),
                      ),
                    )
                    .when(Boolean(c.hasArtifacts), (el) =>
                      el.child(
                        h_flex()
                          .px(4)
                          .py(1)
                          .gap(3)
                          .rounded(0)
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
                          .child(svg(ICON.file).size(9).text_color(t.accent))
                          .child(div().text_size(9.5).text_color(t.accent).child(String(c.artifactCount))),
                      ),
                    ),
                );
            }),
          ),
      );
  }
}
