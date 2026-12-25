// Unified footer for JamesHerdr: Herdr Settings, JamesHerdr Settings, and Add machine.
import { div } from "gpui-kit";
import { h_flex } from "gpui-base";
import { theme, run, updates, openOverlay, layout } from "herdr";
import { Icon, SIZE } from "./ui.js";
import { findNode } from "./find-node.js";

export class Footer {
  init() {}

  button(id, label, action, t, icons) {
    return h_flex()
      .id(id)
      .h(22)
      .px(6)
      .gap(3)
      .flex_none()
      .items_center()
      .rounded(6)
      .text_color(t.muted)
      .cursor_pointer()
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .accessibility_label(label)
      .tooltip(label)
      .on_click(action)
      .children(icons);
  }

  render() {
    const t = theme();
    const collapsed = (findNode(layout(), "sidebar")?.size?.px ?? Infinity) < 160;
    const updateDot = updates().app.ready ? [div().size(6).rounded_full().bg(t.accent)] : [];
    if (collapsed) {
      return h_flex()
        .id("sidebar-footer")
        .size_full()
        .items_center()
        .justify_center()
        .bg(t.chrome)
        .border_t(1)
        .border_color(t.border)
        .child(
          this.button(
            "james-settings",
            "JamesHerdr Settings",
            () =>
              openOverlay({
                mod: "james-settings",
                kind: "dialog",
                width: 720,
                height: 580,
              }),
            t,
            [Icon("settings"), ...updateDot],
          ),
        );
    }
    return h_flex()
      .id("sidebar-footer")
      .size_full()
      .px(8)
      .gap(2)
      .items_center()
      .bg(t.chrome)
      .border_t(1)
      .border_color(t.border)
      .child(
        this.button("settings", "Herdr Settings", () => run("app.settings"), t, [
          Icon("settings"),
          ...updateDot,
        ]),
      )
      .child(
        this.button(
          "james-settings",
          "JamesHerdr Settings",
          () =>
            openOverlay({
              mod: "james-settings",
              kind: "dialog",
              width: 720,
              height: 580,
            }),
          t,
          [
            Icon("sliders"),
            div().text_size(11.5).child("Prefs"),
          ],
        ),
      )
      .child(div().flex_1())
      .child(
        this.button("machine", "Add machine", () => run("mod.open", { name: "machine-add" }), t, [
          Icon("plus", 11),
          div().text_size(11.5).child("Machine"),
        ]),
      );
  }
}
