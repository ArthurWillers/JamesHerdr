import { View, div, svg } from "gpui-kit";
import { h_flex } from "gpui-base";
import { spaces, agents, theme, run, window, keys, shared, home, notify as appNotify, setShared } from "herdr";
import { tr } from "./i18n.js";

function formatKey(b) {
  if (!b?.keys) return "";
  const mac = window()?.platform === "macos";
  const mod = { cmd: mac ? "⌘" : "Ctrl+", ctrl: mac ? "⌃" : "Ctrl+", shift: mac ? "⇧" : "Shift+", alt: mac ? "⌥" : "Alt+", option: mac ? "⌥" : "Alt+" };
  const parts = b.keys.endsWith("--") ? [...b.keys.slice(0, -2).split("-"), "-"] : b.keys.split("-");
  return parts.map((p) => mod[p.toLowerCase()] ?? p.toUpperCase()).join("");
}

export default class WorkspaceStatus extends View {
  init() {
    this.copied = false;
  }

  // The palette key as actually bound, not a hardcoded one; without a
  // binding the hint stays useful ("commands") instead of lying.
  hint() {
    const b = keys().find((k) => k.section === "global" && k.action === "app.palette");
    const key = formatKey(b);
    return key ? `${key}  ${tr("status.commands")}` : tr("status.commands");
  }

  copyPromptHint() {
    const b = keys().find((k) => k.action === "james-tabs.copy_prompt");
    const key = formatKey(b);
    return key ? `${key}  copy prompt` : "copy prompt";
  }

  copyInitialPrompt(cx) {
    const dir = `${home()}/.local/share/james-herdr`;
    const space = spaces().find((s) => s.active);
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = space?.id
      ? projects.find((p) => (p.spaceIds ?? []).includes(space.id))
      : null;
    const parts = [
      `Live workspace context (git, to-dos, notes, agents): run \`jh --agent context\``,
      `Workspace CLI guide (\`jh\`): ${dir}/HERDR_AGENT.md`,
    ];
    if (proj) {
      const folders = (proj.folders ?? [])
        .map((f) => `- ${f.path}${f.role ? ` (${f.role})` : ""}`)
        .join("\n");
      const extra = proj.instructions?.trim();
      parts.push(
        `You are working on project "${proj.name}".\n` +
          `Project context & instructions: ${dir}/projects/${proj.id}.md` +
          (folders ? `\nProject folders:\n${folders}` : "") +
          (extra ? `\n\nInstructions:\n${extra}` : "")
      );
    }
    cx.write_to_clipboard(parts.join("\n"));
    this.copied = true;
    cx.notify();
    const msg = {
      title: "Initial prompt copied",
      body: proj ? `Project: ${proj.name}` : "Workspace CLI guides copied",
    };
    appNotify(msg);
    const q = shared("better-alerts.queue");
    setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), msg]);
    cx.timer.after(1500, (timerCx) => {
      this.copied = false;
      timerCx.notify();
    });
  }

  render() {
    const t = theme();
    const space = spaces().find(s => s.active);
    const list = agents();
    const needs = list.filter(a => a.status === "blocked").length;
    const label = (icon, text) => h_flex().gap(6).items_center().child(svg(`mods/workspace-chrome/${icon}.svg`).size(13)).child(text);
    return h_flex().size_full().px(14).gap(16).items_center().bg(t.chrome).border_t(1).border_color(t.border).text_size(11.8).text_color(t.muted)
      .child(label(space?.machine ? "server" : "monitor", space?.machine ?? tr("sb.this_computer")))
      .when(Boolean(space?.branch), el => el.child(label("branch", space.branch)))
      .child(h_flex().gap(6).items_center().child(div().size(6).rounded(3).bg(t.dim)).child(tr(list.length === 1 ? "status.agent" : "status.agents", { count: list.length }))
        .when(needs > 0, el => el.child(div().text_color(t.blocked).child(tr("status.needs_you", { count: needs })))))
      .child(div().flex_1())
      .child(
        div()
          .id("status-copy-prompt")
          .cursor_pointer()
          .text_color(this.copied ? t.accent : t.dim)
          .hover((s) => s.text_color(t.foreground))
          .tooltip("Copy initial workspace/project prompt for an existing agent session")
          .on_click((_e, cx) => this.copyInitialPrompt(cx))
          .child(this.copied ? "Copied prompt!" : this.copyPromptHint())
      )
      .child(div().id("palette").cursor_pointer().text_color(t.dim).hover((s) => s.text_color(t.foreground)).on_click(() => run("app.palette")).child(this.hint()));
  }
}
