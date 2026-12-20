// A pane's header, for layouts that frame their panes:
//   { "tab": "active", "pane": { "header": { "content": { "mod": "pane" } } } }
// Shows the program's icon (the app's program table), the agent's name or
// the terminal's title, the folder, and the agent's status; buttons split, zoom and close
// this pane. Props from the app: { pane, terminal }. Click: focus the pane.

import { View, div, svg, image } from "gpui-kit";
import { h_flex } from "gpui-base";
import { panes, props, run, theme, home, layout, shared, setShared } from "herdr";
import { tr } from "./i18n.js";

// Match the first visible tab frame, including the active child of a stack.
function paneFrame(node) {
  if (!node || node.hidden) return null;
  if (node.content?.tab && node.content.pane) return node.content.pane;
  let children = node.children ?? [];
  if (node.type === "stack") {
    const visible = children.filter(child => !child.hidden);
    children = [visible.find(child => child.id === node.active) ?? visible[0]];
  }
  for (const child of children) {
    const frame = paneFrame(child);
    if (frame) return frame;
  }
  return null;
}

function icon(p, size, color) {
  if (!p?.icon) return null;
  return p.tint ? svg(p.icon).size(size).flex_none().text_color(color) : image(p.icon).w(size).h(size).flex_none();
}

function folder(cwd) {
  if (!cwd) return "";
  const h = home();
  return cwd === h ? "~" : cwd.startsWith(h + "/") ? "~" + cwd.slice(h.length) : cwd;
}

function programInk(base, background) {
  const rgb = [1, 3, 5].map((i) => parseInt(background.slice(i, i + 2), 16));
  const linear = (channel) => {
    const srgb = channel / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
  };
  const light = 0.2126 * linear(rgb[0]) + 0.7152 * linear(rgb[1]) + 0.0722 * linear(rgb[2]);
  const black = (light + 0.05) / 0.05;
  const white = 1.05 / (light + 0.05);
  const ink = black >= white ? 0 : 255;
  const mix = (weight) =>
    "#" +
    rgb
      .map((channel) => Math.round(channel + (ink - channel) * weight).toString(16).padStart(2, "0"))
      .join("");
  const foreground = mix(1);
  return {
    ...base,
    foreground,
    muted: foreground,
    dim: mix(0.78),
    hover: mix(0.12),
    accent: foreground,
    working: foreground,
    blocked: foreground,
    done: foreground,
  };
}

export default class Pane extends View {
  init() {
    this.hovered = false;
  }

  me() {
    return panes().find((p) => p.pane === props()?.pane);
  }

  detachToTab(terminal) {
    if (!terminal) return;
    setShared("james.detachRequest", { terminal, at: Date.now() });
  }

  button(t, id, iconPath, tip, fn) {
    return div()
      .id(id)
      .p(3)
      .rounded(4)
      .text_color(t.dim)
      .tooltip(tip)
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => {
        cx.stop_propagation();
        fn(cx);
      })
      .child(svg(iconPath).size(14));
  }

  render(cx) {
    const base = theme();
    const p = this.me();
    if (!p) return div();
    const background = p.program_background;
    const t = background ? programInk(base, background) : base;
    const name = ((p.program?.agent || p.program?.shell) && p.program.name) || p.title || p.program?.name || "shell";
    const pic = icon(p.program, 14, background || p.focused ? t.foreground : t.dim);
    const st = p.status;
    const pane = p.pane;
    const scrolledUp = Boolean(p.terminal && p.scroll && p.scroll.from_bottom > 0);
    const siblings = panes().filter((x) => x.tab === p.tab);
    const canDetach = siblings.length > 1 && Boolean(p.terminal);
    const bottom = paneFrame(layout())?.header?.position === "bottom";
    const place = p.branch ? `${folder(p.cwd)} · ${p.branch}` : folder(p.cwd);
    return h_flex()
      .id(`pane-head-${pane}`)
      .size_full()
      .px(10)
      .gap(8)
      .items_center()
      .when(!background, (el) => el.bg(t.background).border_color(t.border))
      .when(bottom && !background, (el) => el.border_t(1).rounded_b(9))
      .when(!bottom && !background, (el) => el.border_b(1).rounded_t(9))
      .when(bottom && Boolean(background), (el) => el.rounded_b(9))
      .when(!bottom && Boolean(background), (el) => el.rounded_t(9))
      .text_size(12)
      .on_hover((hovered, cx) => { this.hovered = hovered; cx.notify(); })
      .on_click(() => run("pane.focus", { pane }))
      .when(Boolean(pic), (el) => el.child(pic))
      .child(div().flex_none().truncate().max_w(260).font_medium().text_color(t.foreground).child(name))
      .child(div().flex_1().truncate().text_color(t.dim).child(place))
      .when(st === "working", el => el.child(svg("mods/workspace-chrome/spinner.svg").size(12).flex_none().text_color(t.working).spin(900)))
      .when(st === "blocked", el => el.child(div().flex_none().px(6).h(18).flex().items_center().rounded(5).bg(t.blocked + "26").text_size(10.5).font_semibold().text_color(t.blocked).child(tr("pane.needs_you"))))
      .when(st === "done", el => el.child(div().size(7).flex_none().rounded(4).bg(t.done)))
      .when(scrolledUp, (el) =>
        el.child(
          div()
            .id(`ph-bottom-${pane}`)
            .flex_none()
            .px(6)
            .h(18)
            .flex()
            .items_center()
            .rounded(4)
            .cursor_pointer()
            .border_1()
            .border_color(st === "working" ? t.accent : t.border)
            .when(st === "working", (d) => d.bg(t.accent + "22"))
            .text_size(10.5)
            .text_color(st === "working" ? t.accent : t.muted)
            .hover((s) => s.bg(t.hover).text_color(t.foreground))
            .tooltip("Scroll to bottom")
            .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
            .on_click((_e, cx) => {
              cx.stop_propagation();
              run("terminal.scroll", { to: "bottom", terminal: p.terminal });
            })
            .child(`↓ ${tr("pane.scroll_bottom")}`),
        ),
      )
      .when(this.hovered, el => el
        .when(canDetach, (d) =>
          d.child(this.button(t, `ph-detach-${pane}`, "mods/james-pane/detach.svg", tr("pane.detach_tab"), () => this.detachToTab(p.terminal)))
        )
        .child(this.button(t, `ph-r-${pane}`, "mods/pane/split-right.svg", "Split right", () => run("pane.split", { direction: "right", pane })))
        .child(this.button(t, `ph-d-${pane}`, "mods/pane/split-down.svg", "Split down", () => run("pane.split", { direction: "down", pane })))
        .child(this.button(t, `ph-z-${pane}`, p.zoomed ? "mods/pane/unzoom.svg" : "mods/pane/zoom.svg", p.zoomed ? "Unzoom" : "Zoom", () => run("pane.zoom", { pane })))
        .child(this.button(t, `ph-x-${pane}`, "mods/pane/close.svg", "Close", () => run("pane.close", { pane }))));
  }
}
