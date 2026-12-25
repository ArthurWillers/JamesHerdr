import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, Popup } from "gpui-base";
import { layout, run, theme, shared, keys, window } from "herdr";
import { tr } from "./i18n.js";

const DEFAULT_PANELS = ["files", "source-control", "todos", "runbook", "artifacts", "tasks"];
const CODE_PANELS = new Set(["files", "source-control"]);

const ITEMS = [
  {
    id: "files",
    labelKey: "act.files",
    icon: "mods/activity-bar/icons/folder.svg",
  },
  {
    id: "source-control",
    labelKey: "act.source_control",
    icon: "mods/source-control/icons/source-control.svg",
  },
  {
    id: "todos",
    labelKey: "act.todos",
    icon: "mods/activity-bar/icons/todos.svg",
  },
  {
    id: "runbook",
    labelKey: "act.runbook",
    icon: "mods/activity-bar/icons/runbook.svg",
  },
  {
    id: "notes",
    labelKey: "act.notes",
    icon: "mods/activity-bar/icons/notes.svg",
  },
  {
    id: "artifacts",
    labelKey: "act.artifacts",
    icon: "mods/james-chrome/layers.svg",
  },
  {
    id: "tasks",
    labelKey: "act.tasks",
    icon: "mods/activity-bar/icons/tasks.svg",
  },
];

function find(node, id) {
  if (node?.id === id) return node;
  for (const child of node?.children ?? []) {
    const found = find(child, id);
    if (found) return found;
  }
  return null;
}

function formatKey(b) {
  if (!b?.keys) return "";
  const mac = window()?.platform === "macos";
  const mod = {
    cmd: mac ? "⌘" : "Ctrl+",
    ctrl: mac ? "⌃" : "Ctrl+",
    shift: mac ? "⇧" : "Shift+",
    alt: mac ? "⌥" : "Alt+",
    option: mac ? "⌥" : "Alt+",
  };
  const parts = b.keys.endsWith("--") ? [...b.keys.slice(0, -2).split("-"), "-"] : b.keys.split("-");
  return parts.map((p) => mod[p.toLowerCase()] ?? p.toUpperCase()).join("");
}

function panelKeyHint(id) {
  const list = keys();
  if (!Array.isArray(list)) return "";
  const b = list.find(
    (k) =>
      k?.action === `show-panel-${id}` ||
      k?.action === `layout.select:panel-body:${id}` ||
      k?.action === `activity-bar.${id}`,
  );
  return formatKey(b);
}

const ACTIVE_OR_BLOCKED_WORKER_STATUS = new Set([
  "running",
  "active",
  "in_progress",
  "working",
  "blocked",
  "interrupted",
  "stuck",
  "failed",
  "error",
]);

function badgeCountFor(id) {
  if (id === "tasks") {
    const workers = shared("james.snapshot.workers");
    if (!Array.isArray(workers)) return 0;
    return workers.filter((w) => ACTIVE_OR_BLOCKED_WORKER_STATUS.has(w?.workerStatus)).length;
  }
  if (id === "source-control") {
    const n = Number(shared("james.sourceControl.changedCount")) || 0;
    return n > 0 ? n : 0;
  }
  if (id === "todos") {
    const data = shared("james-todos.data");
    if (!data || typeof data !== "object") return 0;
    let n = 0;
    for (const list of Object.values(data)) {
      if (!Array.isArray(list)) continue;
      for (const item of list) {
        if (item && !item.done && item.priority === "high") n++;
      }
    }
    return n;
  }
  return 0;
}

export default class ActivityBar extends View {
  init() {
    this.hoveredTip = null;
  }

  render() {
    const t = theme();
    const root = layout();
    const panel = find(root, "panel");
    const body = find(root, "panel-body");
    const activeId = panel && !panel.hidden ? body?.active : null;

    const enabledRaw = shared("workspace.panels");
    const enabledSet = new Set(
      Array.isArray(enabledRaw) && enabledRaw.length > 0
        ? enabledRaw.map((p) => (p === "changes" ? "source-control" : p))
        : DEFAULT_PANELS,
    );
    const visibleItems = ITEMS.filter((item) => enabledSet.has(item.id));
    let seenCode = false;
    let dividerAdded = false;

    return v_flex()
      .id("activity-bar")
      .size_full()
      .py(4)
      .px(4)
      .gap(4)
      .items_center()
      .rounded(0)
      .bg(t.chrome ?? t.background)
      .border_1()
      .border_color(t.border)
      .children(
        visibleItems.flatMap((item) => {
          const isCode = CODE_PANELS.has(item.id);
          const needDivider = seenCode && !isCode && !dividerAdded;
          if (isCode) seenCode = true;
          if (needDivider) dividerAdded = true;
          const on = activeId === item.id;
          const badge = badgeCountFor(item.id);
          const badgeLabel = badge > 99 ? "99+" : String(badge);
          const keyHint = panelKeyHint(item.id);
          const tipText = keyHint ? `${keyHint}  ${tr(item.labelKey)}` : tr(item.labelKey);
          const btn = h_flex()
            .id(`activity-${item.id}`)
            .w(30)
            .h(30)
            .rounded(0)
            .relative()
            .items_center()
            .justify_center()
            .cursor_pointer()
            .when(on, (e) => e.bg(t.selected))
            .hover((s) => s.bg(on ? t.selected : t.hover))
            .on_hover((hovered, cx) => {
              const next = hovered ? item.id : (this.hoveredTip === item.id ? null : this.hoveredTip);
              if (next !== this.hoveredTip) {
                this.hoveredTip = next;
                cx.notify();
              }
            })
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.hoveredTip = null;
              if (on) {
                run("layout.hide", { id: "panel" });
              } else {
                run("layout.select", { stack: "panel-body", child: item.id });
                run("layout.show", { id: "panel" });
              }
            })
            .when(on, (e) =>
              e.child(
                div()
                  .absolute()
                  .left(-4)
                  .w(2)
                  .h(16)
                  .rounded(1)
                  .bg(t.accent)
              )
            )
            .child(
              svg(item.icon)
                .size(16)
                .text_color(on ? t.foreground : t.muted)
            )
            .when(badge > 0, (e) =>
              e.child(
                div()
                  .absolute()
                  .top(1)
                  .right(1)
                  .min_w(13)
                  .h(13)
                  .px(3)
                  .rounded(7)
                  .flex()
                  .items_center()
                  .justify_center()
                  .bg(item.id === "todos" ? (t.blocked ?? "#f14c4c") : (t.accent ?? t.selected))
                  .text_size(8.5)
                  .font_weight(700)
                  .text_color(t.background ?? "#111")
                  .child(badgeLabel)
              )
            );

          const popup = Popup.new(`tip-act-${item.id}`, btn)
            .anchor("bottom_right")
            .when(this.hoveredTip === item.id, (el) =>
              el.content(
                div()
                  .px(8)
                  .py(4)
                  .mb(6)
                  .rounded(0)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.popover ?? t.surface)
                  .text_size(11.5)
                  .text_color(t.foreground)
                  .child(tipText)
              )
            );
          return needDivider
            ? [div().w(18).h(1).my(2).flex_none().bg(t.border), popup]
            : [popup];
        })
      );
  }
}
