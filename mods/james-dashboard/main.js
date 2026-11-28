// Cockpit-inspired Project-First & Agent-Agnostic Dashboard:
// Greeting header + quick actions, 4 cross-project KPI cards, 2:1 asymmetric grid with
// Needs You spotlight, Projects Hub, Cross-Project Open To-dos, Apps quick-nav, Routines, and General Notes.
import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState, Editor, EditorState } from "gpui-base";
import { spaces, agents, run, openOverlay, theme, settings, shared, setShared, home } from "herdr";
import { tr, currentLang } from "./i18n.js";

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
};

const GLOBAL_KEY = "__global__";
const PRIO_ORDER = { high: 0, medium: 1, low: 2 };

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

function prioColor(priority) {
  if (priority === "high") return "#f14c4c";
  if (priority === "low") return "#73c991";
  return "#4daafc";
}

export default class JamesDashboard extends View {
  init() {
    this.todoInput = InputState.new({ placeholder: tr("todos.placeholder") });
    this.todoInput.on("submit", (_ev, cx) => this.addGeneralTodo(cx));
    this.newTodoPriority = "medium";

    const t = theme();
    const notesData = shared("james-notes.data") ?? {};
    this.lastSyncedNote = notesData[GLOBAL_KEY] ?? "";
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
        setShared("james-notes.data", { ...all, [GLOBAL_KEY]: val });
        timerCx.notify();
      });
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
      run("space.new", { folder: proj.folders[0].path, name: proj.name });
    }
  }

  launchDefaultAgentForProject(proj, allSpaces) {
    const def = shared("james.defaultAgent");
    if (!def?.run?.length) {
      openOverlay({ mod: "james-settings", kind: "dialog", width: 720, height: 580 });
      return;
    }
    const firstSpaceId = (proj.spaceIds ?? []).find((sid) => allSpaces.some((s) => s.id === sid));
    const folder = proj.folders?.[0]?.path;
    run("layout.select", { stack: "center-stage", child: "work" });
    if (firstSpaceId) run("space.select", { id: firstSpaceId });
    run("tab.new", {
      name: def.name || "Agent",
      ...(firstSpaceId ? { space: firstSpaceId } : {}),
      ...(folder ? { folder } : {}),
      argv: def.run,
    });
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

  render() {
    const t = theme();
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
    const externalNote = notesData[GLOBAL_KEY] ?? "";
    if (externalNote !== this.lastSyncedNote && externalNote !== this.notesEditor.value()) {
      this.lastSyncedNote = externalNote;
      this.suppressNoteChange = true;
      this.notesEditor.set_value(externalNote);
      this.suppressNoteChange = false;
    }

    const subtitle =
      blockedAgents.length > 0 || workingAgents.length > 0
        ? tr("dash.summary_busy", {
            blocked: blockedAgents.length,
            working: workingAgents.length,
          })
        : `${projects.length} projects · ${allSpaces.length} spaces · ${allOpenTodos.length} open to-dos`;

    const statCard = (id, iconPath, label, value, sub, valueColor, onClick) =>
      v_flex()
        .id(id)
        .flex_1()
        .min_w(0)
        .p(14)
        .gap(6)
        .rounded(10)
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
            .text_size(22)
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
            .text_size(12.2)
            .text_color(t.foreground)
            .child(title)
        )
        .child(
          div()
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
      .child(
        v_flex()
          .id("dashboard-scroll")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .px(24)
          .py(20)
          .gap(18)
          // Greeting Header + Quick Actions
          .child(
            h_flex()
              .w_full()
              .items_end()
              .justify_between()
              .gap(12)
              .child(
                v_flex()
                  .gap(3)
                  .child(div().text_size(11.5).text_color(t.dim).child(formattedDate()))
                  .child(
                    div()
                      .text_size(24)
                      .font_weight(700)
                      .text_color(t.foreground)
                      .child(tr(greetingKey()))
                  )
                  .child(div().text_size(12.5).text_color(t.muted).child(subtitle))
              )
              .child(
                h_flex()
                  .gap(8)
                  .items_center()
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
                        run("space.new", { folder: home() });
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
                        openOverlay({ mod: "james-settings", kind: "dialog", width: 720, height: 580 });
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
                  () => openOverlay({ mod: "james-settings", kind: "dialog", width: 720, height: 580, props: { section: "projects" } })
                )
              )
              .child(
                statCard(
                  "dash-kpi-agents",
                  ICON.sparkles,
                  tr("dash.agents_section"),
                  blockedAgents.length > 0
                    ? `${blockedAgents.length} ${tr("dash.needs_you").toLowerCase()}`
                    : `${workingAgents.length} ${tr("dash.working").toLowerCase()}`,
                  tr("dash.total_sub", {
                    total: allAgents.length,
                    done: doneAgents.length,
                  }),
                  blockedAgents.length > 0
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
                  highPrioCount > 0 ? "#f14c4c" : allOpenTodos.length > 0 ? t.accent : t.dim,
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
                  failedRoutines.length > 0 ? "#f14c4c" : activeRoutines.length > 0 ? t.accent : t.dim,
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
                  // Needs You Spotlight (only when agents are blocked)
                  .when(blockedAgents.length > 0, (col) =>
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
                                    .child(`${tr("dash.needs_you_section")} (${blockedAgents.length})`)
                                )
                            )
                        )
                        .child(
                          v_flex()
                            .p(10)
                            .gap(6)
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
                          openOverlay({ mod: "james-settings", kind: "dialog", width: 720, height: 580, props: { section: "projects" } })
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
                                          this.launchDefaultAgentForProject(proj, allSpaces);
                                        })
                                        .child(svg(ICON.plus).size(11).text_color(t.accent))
                                        .child("Agent")
                                    )
                                );
                            })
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
                                  const color = prioColor(this.newTodoPriority);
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
                              const pColor = prioColor(item.priority);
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
                  .min_w(0)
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
                              failedRoutines.length > 0 ? "#f14c4c" : activeRoutines.length > 0 ? t.accent : t.dim,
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
                                failing > 0 ? "#f14c4c" : revs.length > 0 ? t.accent : t.dim,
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
                                  ? "#f14c4c"
                                  : r.enabled
                                    ? "#73c991"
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
      );
  }
}
