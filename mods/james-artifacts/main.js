// Harness-agnostic Artifacts & Plans Panel for JamesHerdr.
// Lists and renders Markdown plans, walkthroughs, reports, Mermaid diagrams, and images
// via `james-herdr --agent harness artifacts ...`, with live auto-refresh and TUFFUI-inspired
// quick Approve / Request Changes feedback controls straight to the active agent pane.
import { View, div, svg, image } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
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
  file: "mods/james-chrome/layers.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  check: "mods/james-chrome/check.svg",
  copy: "mods/better-files/icons/copy.svg",
  sparkles: "mods/source-control/icons/sparkles.svg",
  x: "mods/james-chrome/x.svg",
};

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

async function runJH(args) {
  const res = await exec(JH_BIN(), ["--agent", ...args]).catch(() => null);
  if (!res || res.code !== 0 || !res.stdout) return null;
  try {
    const parsed = JSON.parse(res.stdout);
    return parsed?.ok ? parsed.data : null;
  } catch {
    return null;
  }
}

function kindMeta(kind, t) {
  switch (kind) {
    case "plan":
      return { label: "Plan", color: t.accent };
    case "walkthrough":
      return { label: "Walkthrough", color: t.done ?? t.ansi2 ?? "#73c991" };
    case "mermaid":
      return { label: "Mermaid", color: t.ansi5 ?? t.accent };
    case "image":
      return { label: "Image", color: t.ansi6 ?? t.accent };
    case "markdown":
      return { label: "Doc", color: t.muted };
    default:
      return { label: "File", color: t.dim };
  }
}

function formatBytes(n) {
  if (!n || n < 1024) return `${n || 0} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

// Parse Markdown into structured blocks for clean GPUI rendering.
function parseMarkdownBlocks(md) {
  const lines = String(md || "").replace(/\r\n/g, "\n").split("\n");
  const blocks = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code or Mermaid block
    if (trimmed.startsWith("```")) {
      const lang = trimmed.slice(3).trim().toLowerCase();
      const codeLines = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({
        type: lang === "mermaid" ? "mermaid" : "code",
        lang: lang || "text",
        text: codeLines.join("\n"),
      });
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      blocks.push({ type: "hr" });
      i++;
      continue;
    }

    // Headings
    const hMatch = /^(#{1,4})\s+(.*)$/.exec(trimmed);
    if (hMatch) {
      blocks.push({ type: "heading", level: hMatch[1].length, text: hMatch[2].trim() });
      i++;
      continue;
    }

    // GitHub Alert / Blockquote
    if (trimmed.startsWith(">")) {
      const quoteLines = [];
      while (i < lines.length && lines[i].trim().startsWith(">")) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ""));
        i++;
      }
      const first = quoteLines[0] || "";
      const alertMatch = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/i.exec(first);
      if (alertMatch) {
        const body = [alertMatch[2], ...quoteLines.slice(1)].filter(Boolean).join("\n");
        blocks.push({ type: "alert", kind: alertMatch[1].toUpperCase(), text: body });
      } else {
        blocks.push({ type: "quote", text: quoteLines.join("\n") });
      }
      continue;
    }

    // Checklist item
    const checkMatch = /^[-*]\s+\[([ xX])\]\s+(.*)$/.exec(trimmed);
    if (checkMatch) {
      blocks.push({
        type: "check",
        checked: checkMatch[1].toLowerCase() === "x",
        text: checkMatch[2].trim(),
      });
      i++;
      continue;
    }

    // Bullet or numbered list item
    const listMatch = /^([-*]|\d+\.)\s+(.*)$/.exec(trimmed);
    if (listMatch) {
      blocks.push({ type: "list", marker: listMatch[1], text: listMatch[2].trim() });
      i++;
      continue;
    }

    // Paragraph (collect consecutive plain lines)
    const para = [trimmed];
    i++;
    while (i < lines.length) {
      const next = lines[i].trim();
      if (
        !next ||
        next.startsWith("```") ||
        next.startsWith("#") ||
        next.startsWith(">") ||
        /^[-*]\s+/.test(next) ||
        /^\d+\.\s+/.test(next) ||
        /^(-{3,}|\*{3,}|_{3,})$/.test(next)
      ) {
        break;
      }
      para.push(next);
      i++;
    }
    blocks.push({ type: "paragraph", text: para.join(" ") });
  }
  return blocks;
}

// Clean inline markdown syntax for readable GPUI text.
function cleanInline(s) {
  return String(s || "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/`([^`]+)`/g, "$1");
}

function alertAccent(kind, t) {
  switch (kind) {
    case "IMPORTANT":
      return t.ansi5 ?? t.accent;
    case "WARNING":
      return t.ansi3 ?? "#cca700";
    case "CAUTION":
      return t.ansi1 ?? "#f14c4c";
    case "TIP":
      return t.ansi2 ?? "#73c991";
    default:
      return t.accent;
  }
}

export default class JamesArtifacts extends View {
  init(_props, cx) {
    this.convId = "";
    this.convTitle = "";
    this.harness = "antigravity";
    this.artifacts = [];
    this.selectedPath = "";
    this.selectedContent = null;
    this.selectedUpdatedAt = "";
    this.loading = false;
    this.copied = false;
    this.lastTargetAt = 0;
    this.lastSpaceKey = "";

    this.feedbackInput = InputState.new({ placeholder: "Send feedback to agent..." });
    this.feedbackInput.on("submit", (_ev, icx) => this.sendCustomFeedback(icx));

    if (!checking()) {
      this.syncFromSnapshot(cx);
    }
  }

  syncFromSnapshot(cx) {
    const explicit = shared("james.artifacts.target");
    if (explicit?.conversationId && explicit.at === this.lastTargetAt && this.convId === explicit.conversationId) {
      return;
    }
    const snap = shared("james.snapshot.artifacts");
    if (!snap || typeof snap !== "object") return;
    const hSnap = shared("james.snapshot.harness");
    const nextConvId = snap.conversationId || hSnap?.conversationId || "";
    if (!nextConvId) return;
    const changed = nextConvId !== this.convId;
    this.convId = nextConvId;
    this.convTitle = hSnap?.title || this.convTitle || "";
    this.harness = snap.harness || hSnap?.harness || this.harness || "antigravity";
    const list = Array.isArray(snap.artifacts) ? snap.artifacts : [];
    this.artifacts = list;
    this.loading = false;
    if (changed) {
      this.selectedPath = "";
      this.selectedContent = null;
      this.selectedUpdatedAt = "";
    }
    const current = list.find((a) => a.relPath === this.selectedPath) || list[0];
    if (current && (current.relPath !== this.selectedPath || current.updatedAt !== this.selectedUpdatedAt)) {
      this.selectedPath = current.relPath;
      this.selectedUpdatedAt = current.updatedAt;
      cx.timer.after(0, (timerCx) => this.selectArtifact(current.relPath, timerCx));
    }
  }

  activeSpaceFolder() {
    const sp = spaces().find((s) => s.active);
    return { id: sp?.id ?? "", folder: sp?.folder ?? "" };
  }

  resolveAndRefresh(cx, silent = false) {
    if (this.loading && silent) return;
    const explicit = shared("james.artifacts.target");
    if (explicit?.conversationId && explicit.at !== this.lastTargetAt) {
      this.lastTargetAt = explicit.at;
      this.convId = explicit.conversationId;
      this.convTitle = explicit.title || "";
      this.harness = explicit.harness || "antigravity";
      this.selectedPath = "";
      this.selectedContent = null;
      this.selectedUpdatedAt = "";
      this.loadArtifacts(cx, false);
      return;
    }

    const sp = this.activeSpaceFolder();
    const spaceKey = `${sp.id}|${sp.folder}`;
    if (!this.convId || spaceKey !== this.lastSpaceKey) {
      this.lastSpaceKey = spaceKey;
      if (!silent) {
        this.loading = true;
        cx.notify();
      }
      cx.spawn(async (spawnCx) => {
        const args = ["harness", "status"];
        if (sp.folder) args.push("--folder", sp.folder);
        const st = await runJH(args);
        if (st?.conversationId) {
          const changed = st.conversationId !== this.convId;
          this.convId = st.conversationId;
          this.convTitle = st.title || "";
          this.harness = st.harness || "antigravity";
          if (changed) {
            this.selectedPath = "";
            this.selectedContent = null;
            this.selectedUpdatedAt = "";
          }
          await this.fetchArtifactsAsync(spawnCx);
        } else {
          this.loading = false;
          spawnCx.notify();
        }
      });
      return;
    }

    this.loadArtifacts(cx, silent);
  }

  loadArtifacts(cx, silent = false) {
    if (!this.convId) return;
    if (!silent) {
      this.loading = true;
      cx.notify();
    }
    cx.spawn(async (spawnCx) => {
      await this.fetchArtifactsAsync(spawnCx);
    });
  }

  async fetchArtifactsAsync(cx) {
    const data = await runJH([
      "harness",
      "artifacts",
      "list",
      this.convId,
      "--harness",
      this.harness || "antigravity",
    ]);
    this.loading = false;
    if (data && Array.isArray(data.artifacts)) {
      this.artifacts = data.artifacts;
      const current = this.artifacts.find((a) => a.relPath === this.selectedPath) || this.artifacts[0];
      if (current) {
        const needsRead =
          current.relPath !== this.selectedPath ||
          current.updatedAt !== this.selectedUpdatedAt ||
          !this.selectedContent;
        this.selectedPath = current.relPath;
        if (needsRead) {
          const read = await runJH([
            "harness",
            "artifacts",
            "read",
            this.convId,
            current.relPath,
            "--harness",
            this.harness || "antigravity",
          ]);
          if (read) {
            this.selectedContent = read;
            this.selectedUpdatedAt = current.updatedAt || "";
          }
        }
      } else {
        this.selectedPath = "";
        this.selectedContent = null;
        this.selectedUpdatedAt = "";
      }
    }
    cx.notify();
  }

  selectArtifact(art, cx) {
    if (!art || art.relPath === this.selectedPath) return;
    this.selectedPath = art.relPath;
    this.selectedUpdatedAt = "";
    this.selectedContent = null;
    cx.notify();
    this.loadArtifacts(cx, true);
  }

  findTargetAgent() {
    const allAgents = agents();
    const activeSpace = spaces().find((s) => s.active);
    const allPanes = panes();
    // 1. Focused agent pane in active space
    const focusedPane = allPanes.find((p) => p.focused && p.program?.agent && p.terminal);
    if (focusedPane) return { address: focusedPane.terminal };
    // 2. Any agent in active space
    if (activeSpace) {
      const inSpace = allAgents.find((a) => a.space === activeSpace.id);
      if (inSpace) return inSpace;
    }
    // 3. First available agent
    return allAgents[0] || null;
  }

  sendToAgent(message, toastTitle, cx) {
    const text = (message || "").trim();
    if (!text) return;
    const target = this.findTargetAgent();
    if (!target?.address) {
      notify({ title: "No active agent pane", body: "Open or focus an agent session first." });
      return;
    }
    hc(["send", target.address, text]).catch(() => null);
    run("pane.focus", { terminal: target.address });
    cx.notify();
  }

  sendCustomFeedback(cx) {
    const text = (this.feedbackInput.value() ?? "").trim();
    if (!text) return;
    const artName = this.selectedContent?.name || this.selectedPath || "artifact";
    this.feedbackInput.set_value("");
    this.sendToAgent(`Feedback on ${artName}: ${text}`, "Feedback sent", cx);
  }

  copyCurrent(cx) {
    const text = this.selectedContent?.content || "";
    if (!text) return;
    cx.write_to_clipboard(text);
    this.copied = true;
    cx.notify();
    cx.timer.after(1500, (timerCx) => {
      this.copied = false;
      timerCx.notify();
    });
  }

  deleteCurrent(cx) {
    if (!this.convId || !this.selectedPath) return;
    const relPath = this.selectedPath;
    const name = this.selectedContent?.name || relPath;
    cx.spawn(async (spawnCx) => {
      const res = await runJH([
        "harness",
        "artifacts",
        "delete",
        this.convId,
        relPath,
        "--harness",
        this.harness || "antigravity",
      ]);
      if (res) {
        this.selectedPath = "";
        this.selectedContent = null;
        this.selectedUpdatedAt = "";
        await this.fetchArtifactsAsync(spawnCx);
      } else {
        notify({ title: "Delete failed", body: `Could not delete ${name}` });
        spawnCx.notify();
      }
    });
  }

  renderMarkdown(content, t) {
    const blocks = parseMarkdownBlocks(content);
    return v_flex()
      .gap(8)
      .children(
        blocks.map((b, idx) => {
          switch (b.type) {
            case "heading": {
              const size = b.level === 1 ? 16 : b.level === 2 ? 14 : 12.8;
              return div()
                .id(`art-h-${idx}`)
                .pt(b.level === 1 ? 2 : 6)
                .text_size(size)
                .font_weight(700)
                .text_color(t.foreground)
                .when(b.level <= 2, (el) => el.pb(4).border_b(1).border_color(t.border))
                .child(cleanInline(b.text));
            }
            case "hr":
              return div().h(1).w_full().my(4).bg(t.border);
            case "alert": {
              const accent = alertAccent(b.kind, t);
              return v_flex()
                .id(`art-alert-${idx}`)
                .px(10)
                .py(8)
                .gap(4)
                .rounded(7)
                .bg(t.raised)
                .border_1()
                .border_color(accent)
                .child(div().text_size(10.5).font_weight(700).text_color(accent).child(b.kind))
                .child(div().text_size(12).text_color(t.foreground).child(cleanInline(b.text)));
            }
            case "quote":
              return div()
                .id(`art-q-${idx}`)
                .pl(10)
                .py(3)
                .border_l(2)
                .border_color(t.accent)
                .text_size(12)
                .text_color(t.muted)
                .child(cleanInline(b.text));
            case "check":
              return h_flex()
                .id(`art-chk-${idx}`)
                .gap(7)
                .items_start()
                .child(
                  div()
                    .mt(2)
                    .size(13)
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded(3)
                    .border_1()
                    .border_color(b.checked ? (t.done ?? t.accent) : t.dim)
                    .when(b.checked, (el) => el.bg(t.done ?? t.accent))
                    .when(b.checked, (el) =>
                      el.child(svg(ICON.check).size(9).text_color(t.accent_foreground ?? "#ffffff")),
                    ),
                )
                .child(
                  div()
                    .flex_1()
                    .min_w(0)
                    .text_size(12.2)
                    .text_color(b.checked ? t.dim : t.foreground)
                    .child(cleanInline(b.text)),
                );
            case "list":
              return h_flex()
                .id(`art-li-${idx}`)
                .gap(6)
                .items_start()
                .pl(4)
                .child(
                  div()
                    .text_size(12)
                    .text_color(t.accent)
                    .child(b.marker === "-" || b.marker === "*" ? "•" : b.marker),
                )
                .child(
                  div()
                    .flex_1()
                    .min_w(0)
                    .text_size(12.2)
                    .text_color(t.foreground)
                    .child(cleanInline(b.text)),
                );
            case "mermaid":
              return v_flex()
                .id(`art-mmd-${idx}`)
                .rounded(7)
                .border_1()
                .border_color(t.accent)
                .bg(t.canvas ?? t.raised)
                .overflow_hidden()
                .child(
                  h_flex()
                    .px(10)
                    .py(5)
                    .items_center()
                    .justify_between()
                    .bg(t.raised)
                    .border_b(1)
                    .border_color(t.border)
                    .child(
                      h_flex()
                        .gap(5)
                        .items_center()
                        .child(svg(ICON.sparkles).size(11).text_color(t.accent))
                        .child(div().text_size(10.5).font_weight(600).text_color(t.accent).child("MERMAID DIAGRAM")),
                    )
                    .child(
                      div()
                        .id(`art-mmd-copy-${idx}`)
                        .px(6)
                        .py(2)
                        .rounded(4)
                        .cursor_pointer()
                        .text_size(10)
                        .text_color(t.dim)
                        .hover((s) => s.bg(t.hover).text_color(t.foreground))
                        .on_click((_e, icx) => {
                          icx.write_to_clipboard(b.text);
                        })
                        .child("Copy"),
                    ),
                )
                .child(
                  div()
                    .p(10)
                    .text_size(11.2)
                    .text_color(t.foreground)
                    .child(b.text),
                );
            case "code":
              return v_flex()
                .id(`art-code-${idx}`)
                .rounded(7)
                .border_1()
                .border_color(t.border)
                .bg(t.canvas ?? t.raised)
                .overflow_hidden()
                .child(
                  h_flex()
                    .px(9)
                    .py(4)
                    .items_center()
                    .justify_between()
                    .bg(t.raised)
                    .border_b(1)
                    .border_color(t.border)
                    .child(div().text_size(10).text_color(t.dim).child(b.lang))
                    .child(
                      div()
                        .id(`art-code-copy-${idx}`)
                        .px(5)
                        .py(1)
                        .rounded(4)
                        .cursor_pointer()
                        .text_size(10)
                        .text_color(t.dim)
                        .hover((s) => s.bg(t.hover).text_color(t.foreground))
                        .on_click((_e, icx) => {
                          icx.write_to_clipboard(b.text);
                        })
                        .child("Copy"),
                    ),
                )
                .child(div().p(9).text_size(11.2).text_color(t.foreground).child(b.text));
            default:
              return div()
                .id(`art-p-${idx}`)
                .text_size(12.2)
                .text_color(t.foreground)
                .child(cleanInline(b.text));
          }
        }),
      );
  }

  render(cx) {
    const t = theme();
    const explicit = shared("james.artifacts.target");
    if (!checking()) {
      if (explicit?.conversationId && explicit.at !== this.lastTargetAt) {
        cx.timer.after(10, (timerCx) => this.resolveAndRefresh(timerCx));
      } else {
        this.syncFromSnapshot(cx);
      }
    }

    const cur = this.selectedContent;
    const isPlanLike = cur?.kind === "plan" || cur?.requestFeedback;

    return v_flex()
      .id("james-artifacts")
      .size_full()
      .min_h(0)
      .rounded(10)
      .overflow_hidden()
      .border_1()
      .border_color(t.border)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(12.5)
      // Header
      .child(
        h_flex()
          .h(36)
          .flex_none()
          .px(12)
          .gap(8)
          .items_center()
          .rounded_t(9)
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(svg(ICON.file).size(14).text_color(t.accent).flex_none())
          .child(div().font_semibold().text_size(13).child("Artifacts"))
          .when(this.artifacts.length > 0, (el) =>
            el.child(
              div()
                .px(6)
                .py(1)
                .rounded(4)
                .bg(t.raised)
                .text_size(10.5)
                .text_color(t.muted)
                .child(String(this.artifacts.length)),
            ),
          )
          .child(div().flex_1())
          .when(Boolean(cur && !cur.isBinary), (el) =>
            el.child(
              div()
                .id("art-copy-all")
                .px(7)
                .py(3)
                .rounded(5)
                .cursor_pointer()
                .text_size(11)
                .text_color(this.copied ? t.accent : t.dim)
                .hover((s) => s.bg(t.hover).text_color(t.foreground))
                .on_click((_e, icx) => this.copyCurrent(icx))
                .child(this.copied ? "Copied" : "Copy"),
            ),
          )
          .when(Boolean(cur), (el) =>
            el.child(
              div()
                .id("art-delete-btn")
                .size(24)
                .flex()
                .items_center()
                .justify_center()
                .rounded(5)
                .cursor_pointer()
                .text_color(t.dim)
                .tooltip("Delete artifact")
                .hover((s) => s.bg(t.hover).text_color("#f14c4c"))
                .on_click((_e, icx) => this.deleteCurrent(icx))
                .child(svg(ICON.x).size(13)),
            ),
          )
          .child(
            div()
              .id("art-refresh")
              .size(24)
              .flex()
              .items_center()
              .justify_center()
              .rounded(5)
              .cursor_pointer()
              .text_color(t.dim)
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_click((_e, icx) => this.resolveAndRefresh(icx, false))
              .child(svg(ICON.refresh).size(13)),
          ),
      )
      // Conversation subtitle + artifact switcher tabs
      .when(this.artifacts.length > 0, (el) =>
        el.child(
          v_flex()
            .flex_none()
            .px(10)
            .py(8)
            .gap(6)
            .border_b(1)
            .border_color(t.border)
            .bg(t.raised)
            .when(Boolean(this.convTitle), (c) =>
              c.child(
                div()
                  .text_size(10.5)
                  .text_color(t.dim)
                  .truncate()
                  .child(this.convTitle),
              ),
            )
            .child(
              h_flex()
                .gap(5)
                .flex_wrap()
                .children(
                  this.artifacts.map((art) => {
                    const active = art.relPath === this.selectedPath;
                    const km = kindMeta(art.kind, t);
                    return h_flex()
                      .id(`art-tab-${art.relPath}`)
                      .px(8)
                      .py(4)
                      .gap(5)
                      .rounded(6)
                      .items_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(active ? t.accent : t.border)
                      .bg(active ? t.selected : t.background)
                      .hover((s) => s.bg(active ? t.selected : t.hover))
                      .on_click((_e, icx) => this.selectArtifact(art, icx))
                      .child(div().size(6).rounded(3).flex_none().bg(km.color))
                      .child(
                        div()
                          .text_size(11)
                          .font_weight(active ? 600 : 500)
                          .text_color(active ? t.foreground : t.muted)
                          .child(art.name),
                      );
                  }),
                ),
            ),
        ),
      )
      // Main content viewer
      .child(
        v_flex()
          .id("art-body-scroll")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .p(12)
          .gap(10)
          .when(this.loading && !cur, (el) =>
            el.child(div().text_size(12).text_color(t.dim).child("Loading artifacts...")),
          )
          .when(!this.loading && this.artifacts.length === 0, (el) =>
            el.child(
              v_flex()
                .p(14)
                .gap(6)
                .rounded(8)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(div().text_size(12.5).font_weight(600).text_color(t.foreground).child("No artifacts yet"))
                .child(
                  div()
                    .text_size(11.5)
                    .text_color(t.dim)
                    .child(
                      "Plans, walkthroughs, reports, and diagrams created by your agent in this session will appear here automatically.",
                    ),
                ),
            ),
          )
          .when(Boolean(cur), (el) => {
            const km = kindMeta(cur.kind, t);
            return el
              // Metadata bar
              .child(
                h_flex()
                  .gap(6)
                  .items_center()
                  .child(
                    div()
                      .px(6)
                      .py(2)
                      .rounded(4)
                      .bg(t.selected)
                      .text_size(10)
                      .font_weight(600)
                      .text_color(km.color)
                      .child(km.label.toUpperCase()),
                  )
                  .child(div().text_size(10.5).text_color(t.dim).child(formatBytes(cur.sizeBytes)))
                  .when(Boolean(cur.requestFeedback), (c) =>
                    c.child(
                      div()
                        .px(6)
                        .py(2)
                        .rounded(4)
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.accent)
                        .text_size(10)
                        .font_weight(600)
                        .text_color(t.accent)
                        .child("Awaiting feedback"),
                    ),
                  ),
              )
              .when(Boolean(cur.summary), (c) =>
                c.child(
                  div()
                    .px(10)
                    .py(7)
                    .rounded(7)
                    .bg(t.raised)
                    .border_1()
                    .border_color(t.border)
                    .text_size(11.5)
                    .text_color(t.muted)
                    .child(cur.summary),
                ),
              )
              .when(cur.isBinary && cur.kind === "image", (c) =>
                c.child(
                  div()
                    .rounded(8)
                    .overflow_hidden()
                    .border_1()
                    .border_color(t.border)
                    .child(image(cur.absPath).w_full()),
                ),
              )
              .when(!cur.isBinary, (c) => c.child(this.renderMarkdown(cur.content, t)));
          }),
      )
      // TUFFUI-inspired Quick Approval & Feedback Footer
      .when(Boolean(cur), (el) =>
        el.child(
          v_flex()
            .flex_none()
            .p(10)
            .gap(7)
            .rounded_b(9)
            .border_t(1)
            .border_color(t.border)
            .bg(t.chrome ?? t.raised)
            .when(isPlanLike, (f) =>
              f.child(
                h_flex()
                  .gap(6)
                  .child(
                    h_flex()
                      .id("art-approve-btn")
                      .flex_1()
                      .h(28)
                      .px(10)
                      .gap(5)
                      .rounded(6)
                      .items_center()
                      .justify_center()
                      .cursor_pointer()
                      .bg(t.accent)
                      .text_size(11.5)
                      .font_weight(600)
                      .text_color(t.accent_foreground ?? "#ffffff")
                      .hover((s) => s.opacity(0.9))
                      .on_click((_e, icx) =>
                        this.sendToAgent(
                          `Approved ${cur.name}. Please proceed with implementation.`,
                          "Plan approved",
                          icx,
                        ),
                      )
                      .child(svg(ICON.check).size(12).text_color(t.accent_foreground ?? "#ffffff"))
                      .child("Approve & Proceed"),
                  )
                  .child(
                    h_flex()
                      .id("art-revise-btn")
                      .h(28)
                      .px(10)
                      .rounded(6)
                      .items_center()
                      .justify_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(t.border)
                      .bg(t.background)
                      .text_size(11.5)
                      .text_color(t.muted)
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_click((_e, icx) => {
                        this.feedbackInput.focus();
                        icx.notify();
                      })
                      .child("Revise"),
                  ),
              ),
            )
            .child(
              h_flex()
                .gap(6)
                .items_center()
                .child(
                  Input.new(this.feedbackInput)
                    .flex_1()
                    .h(28)
                    .px(9)
                    .rounded(6)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.background)
                    .text_size(11.5),
                )
                .child(
                  h_flex()
                    .id("art-send-feedback")
                    .h(28)
                    .px(10)
                    .rounded(6)
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .text_size(11.5)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .hover((s) => s.bg(t.hover))
                    .on_click((_e, icx) => this.sendCustomFeedback(icx))
                    .child("Send"),
                ),
            ),
        ),
      );
  }
}
