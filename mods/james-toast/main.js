// Custom toast mod for JamesHerdr:
// 1. Suppresses Herdr's duplicate in-app agent.focus toast when the user is outside Herdr
//    (better-alerts handles the native OS notification in that case).
// 2. Adds a "Copy" button on error toasts inside Herdr.

import { View, div, image } from "gpui-kit";
import { v_flex, h_flex } from "gpui-base";
import { props, closeOverlay, run, theme, window, exec, checking } from "herdr";

const DOT = { error: "blocked", warning: "working", success: "done", info: "accent" };

export default class JamesToast extends View {
  init(_props, cx) {
    this.copied = false;
    this.suppressed = false;
    if (checking()) return;
    const p = props() ?? {};
    if (p.action?.name === "agent.focus") {
      const plat = window()?.platform;
      if (plat === "linux") {
        this.suppressed = true;
        cx.spawn(async (spawnCx) => {
          let focusedHere = false;
          try {
            const res = await exec("sh", [
              "-c",
              'command -v hyprctl >/dev/null 2>&1 || exit 2; hyprctl activewindow -j 2>/dev/null',
            ]);
            if (res.code === 0 && res.stdout?.trim()) {
              const win = JSON.parse(res.stdout);
              const cls = String(win?.class ?? win?.initialClass ?? "").toLowerCase();
              focusedHere = cls === "herdr-app" || cls.includes("herdr");
            } else {
              focusedHere = Boolean(window()?.active);
            }
          } catch {
            focusedHere = Boolean(window()?.active);
          }
          if (!focusedHere) {
            closeOverlay(p.overlay);
            return;
          }
          this.suppressed = false;
          spawnCx.notify();
        });
      } else if (!window()?.active) {
        this.suppressed = true;
        closeOverlay(p.overlay);
      }
    }
  }

  render() {
    if (this.suppressed) return div();
    const t = theme();
    const p = props() ?? {};
    const login = /^([a-z0-9][a-z0-9_.-]{0,31}) needs login; run hc machine login \1$/.exec(p.body ?? "");
    const command = login ? `hc machine login ${login[1]}` : null;
    const isError = p.level === "error";
    const isUndo = p.action?.name === "better-sidebar.undo";
    const errText = p.body ? `${p.title ? p.title + ": " : ""}${p.body}` : String(p.title ?? "");
    const text = (value) =>
      p.fitHeight
        ? div().child(value)
        : div().truncate().child(typeof value === "string" ? value.split("\n", 1)[0] : value);

    return h_flex()
      .id("toast")
      .when(p.fitHeight, (el) => el.w_full().min_h(70).flex_none().py(12))
      .when(!p.fitHeight, (el) => el.size_full())
      .px(18)
      .gap(12)
      .items_center()
      .bg(t.popover)
      .cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .on_click(() => {
        if (p.action?.name) {
          run(p.action.name, p.action.args ?? {});
          if (p.action.name === "layout.select" && p.action.args?.stack === "panel-body") {
            run("layout.show", { id: "panel" });
          }
        }
        closeOverlay(p.overlay);
      })
      .child(
        p.icon
          ? image(p.icon).w(18).h(18).flex_none()
          : div().size(8).rounded(4).flex_none().bg(t[DOT[p.level] ?? "accent"])
      )
      .child(
        v_flex()
          .flex_1()
          .min_w(0)
          .overflow_hidden()
          .child(
            text(login ? `${login[1]} needs a login: run` : p.title ?? "")
              .font_semibold()
              .text_size(13)
              .text_color(t.foreground)
          )
          .when(!login && Boolean(p.body), (el) =>
            el.child(text(p.body).text_size(12).text_color(t.muted))
          )
          .when(Boolean(login), (el) =>
            el.child(
              h_flex()
                .gap(8)
                .items_center()
                .child(
                  div()
                    .flex_1()
                    .min_w(0)
                    .truncate()
                    .tooltip(command)
                    .text_size(12)
                    .text_color(t.muted)
                    .child(command)
                )
                .child(
                  div()
                    .id("toast-login-copy")
                    .flex_none()
                    .px(6)
                    .py(3)
                    .rounded(4)
                    .bg(t.raised)
                    .text_size(12)
                    .text_color(t.foreground)
                    .cursor_pointer()
                    .hover((s) => s.bg(t.hover))
                    .on_click((_e, cx) => {
                      cx.stop_propagation();
                      cx.write_to_clipboard(command);
                      this.copied = true;
                      cx.notify();
                    })
                    .child(this.copied ? "Copied" : "Copy")
                )
            )
          )
      )
      .when(isUndo, (el) =>
        el.child(
          div()
            .id("toast-undo-btn")
            .flex_none()
            .px(8)
            .py(4)
            .rounded(5)
            .border_1()
            .border_color(t.accent)
            .bg(t.raised)
            .text_size(11.5)
            .font_medium()
            .text_color(t.foreground)
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_e, cx) => {
              cx.stop_propagation();
              run(p.action.name, p.action.args ?? {});
              closeOverlay(p.overlay);
            })
            .child("Undo")
        )
      )
      .when(isError && !login && Boolean(errText), (el) =>
        el.child(
          div()
            .id("toast-error-copy")
            .flex_none()
            .px(8)
            .py(4)
            .rounded(5)
            .border_1()
            .border_color(t.border)
            .bg(t.raised)
            .text_size(11.5)
            .text_color(t.foreground)
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_e, cx) => {
              cx.stop_propagation();
              cx.write_to_clipboard(errText);
              this.copied = true;
              cx.notify();
            })
            .child(this.copied ? "Copied" : "Copy")
        )
      );
  }
}
