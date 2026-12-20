// The diff tab: a centre tab that shows one file's diff (working tree, staged, or a commit),
// opened from the Source Control panel. One reusable tab per space, like Better Changes:
// the panel publishes what to show in shared("james-changes.diff-tabs")[space], and the
// tab's own copy of this mod follows it.
import { div, svg, image } from "gpui-kit";
import { expandTabs, diffRows, splitDiffRows } from "./diff-parse.js";
import { h_flex, v_flex, Scrollbar, v_virtual_list, VirtualListScrollHandle } from "gpui-base";
import {
  spaces,
  panes,
  exec,
  readTextFile,
  theme,
  settings,
  shared,
  setShared,
  run,
  checking,
  hc,
  agents,
} from "herdr";
import { InputState, Input } from "gpui-base";
import { tr } from "./i18n.js";
import { openInBetterFiles } from "./open-files.js";
import { followFileIcons, fileIcon, isLight } from "./file-icons.js";
import { WHOLE_FILE_LINES, languageOf, syntaxColors, tokenizeLine } from "./syntax.js";

const TABS_KEY = "james-changes.diff-tabs";
const CHIPS_KEY = "james.reviewChips";
const reviewChips = () => (Array.isArray(shared(CHIPS_KEY)) ? shared(CHIPS_KEY) : []);

// One structured message per file: `path:line` (or `path:a-b`), a short snippet, the comment.
export function reviewMessage(chips) {
  const byFile = new Map();
  for (const c of chips) byFile.set(c.path, [...(byFile.get(c.path) ?? []), c]);
  const out = ["Review comments:"];
  for (const [path, list] of byFile) {
    out.push("", `## ${path}`);
    for (const c of list.sort((a, b) => a.start - b.start)) {
      const loc = c.end > c.start ? `${c.start}-${c.end}` : `${c.start}`;
      out.push(`- ${path}:${loc}`);
      if (c.snippet) out.push(`  > ${c.snippet}`);
      out.push(`  ${c.comment}`);
    }
  }
  return out.join("\n");
}
const MOD = "source-control";
const SOURCES = [
  ["turn", "Last turn"],
  ["uncommitted", "Uncommitted"],
  ["base", "Branch vs base"],
  ["commit", "Commit"],
];
const VIEWED_KEY = "diff.viewed";
const hashText = (text) => {
  let h = 5381;
  for (let i = 0; i < text.length; i++) h = ((h << 5) + h + text.charCodeAt(i)) | 0;
  return String(h >>> 0);
};
const readViewed = () => {
  try {
    return JSON.parse(localStorage.getItem(VIEWED_KEY) ?? "{}") ?? {};
  } catch {
    return {};
  }
};
const TAB_OPEN_TIMEOUT_MS = 1500;
const SYNC_MS = 300;
const LIVE_MS = 2500;
const MAX_LINES = 1500;
const MAX_LENGTH = 4000;
const CHAR_WIDTH = 0.62;
const GUTTERS = 10;

const READ = ["--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "diff.autoRefreshIndex=false"];

const ICON = {
  diff: "mods/source-control/icons/diff.svg",
  split: "mods/source-control/icons/diff-split.svg",
  file: "mods/source-control/icons/file.svg",
  open: "mods/workspace-chrome/file-text.svg",
};

const codeFont = () => settings().font_family ?? "JetBrains Mono";
const codeSize = () => Math.max(11, Math.min(16, (settings().font_size ?? 14) - 1));
const rowHeight = () => Math.round(codeSize() * 1.5);
const baseName = (path) => String(path ?? "").split("/").pop() || "";

function diffTabOf(space) {
  const ids = new Set((spaces().find((s) => s.id === space)?.tabs ?? []).map((t) => t.id));
  return panes().find((p) => p.mod === MOD && ids.has(p.tab))?.tab;
}

// From the panel: show `target` in this space's diff tab, opening it when there is none.
// target: { root, on, path, staged, fresh, status, commit?, subject? }
export function openDiffTab(target) {
  const space = spaces().find((s) => s.active);
  if (!space || !target?.root || !target?.path) return;
  const entries = shared(TABS_KEY) ?? {};
  const old = entries[space.id];
  const tab = diffTabOf(space.id);
  const selected = { ...target, at: Date.now() };
  const name = baseName(target.path);
  // Published before the tab opens so its copy sees the latest pick; the pending time keeps
  // rapid clicks from opening two tabs.
  setShared(TABS_KEY, {
    ...entries,
    [space.id]: { target: selected, pending: tab ? null : old?.pending ?? Date.now() },
  });
  if (tab) {
    run("tab.rename", { id: tab, name });
    run("tab.select", { id: tab });
  } else if (!old?.pending || Date.now() - old.pending > TAB_OPEN_TIMEOUT_MS) {
    run("tab.new", {
      space: space.id,
      name,
      mod: MOD,
      props: { mode: "diff", space: space.id, target: selected },
    });
  }
}

export const diffTabMethods = {
  initDiffTab(p, cx) {
    this.mode = "diff";
    this.diffSpace = p.space;
    this.diffLayout = localStorage.getItem("diff-layout") === "split" ? "split" : "inline";
    this.diffFull = localStorage.getItem("diff-full") === "1";
    this.stagingInDiff = false;
    this.target = null;
    this.targetId = null;
    this.rows = [];
    this.pairedRows = [];
    this.diffWidth = 300;
    this.splitOffset = 0;
    this.diffToken = 0;
    this.lastRaw = null;
    this.hoverKey = null;
    this.draft = null; // { path, root, start, end, snippet }
    this.reviewError = null;
    this.commentInput = InputState.new({ placeholder: "Comment… (Enter adds, Esc cancels)" });
    this.commentInput.on("submit", (_e, cx) => this.addChip(cx));
    this.diffSource = "uncommitted";
    this.ignoreWs = localStorage.getItem("diff-ignore-ws") === "1";
    this.diffFocus = cx.focus_handle();
    this.diffScroll = VirtualListScrollHandle.new();
    this.searchOpen = false;
    this.matches = [];
    this.matchAt = -1;
    this.hunkAt = -1;
    this.hunkBusy = false;
    this.searchInput = InputState.new({ placeholder: "Find in diff (Enter next, Shift+Enter previous)" });
    this.searchInput.on("change", (_e, cx) => {
      this.runSearch();
      this.revealMatch();
      cx.notify();
    });
    this.searchInput.on("submit", (e, cx) => this.stepMatch(e?.shift ? -1 : 1, cx));
    if (checking()) return;

    setShared("mod-icons", { ...(shared("mod-icons") ?? {}), [MOD]: ICON.diff });
    // A reopened tab (after a restart) shows what it last showed.
    const entries = shared(TABS_KEY) ?? {};
    if (this.diffSpace && !entries[this.diffSpace]) {
      let target = p.target ?? null;
      try {
        const saved = JSON.parse(localStorage.getItem(`diff.target.${this.diffSpace}`) ?? "null");
        if (saved?.root && saved?.path) target = saved;
      } catch {
        // Bad saved state: the props still say what to show.
      }
      if (target) setShared(TABS_KEY, { ...entries, [this.diffSpace]: { target, pending: null } });
    }
    followFileIcons(this, cx);
    this.syncTarget(cx);
    cx.timer.every(SYNC_MS, (timerCx) => this.syncTarget(timerCx));
    // Working-tree and staged diffs change under you; commits never do.
    cx.timer.every(LIVE_MS, (timerCx) => {
      if (this.target && this.diffSource !== "commit" && !this.diffLoading) this.loadDiff(timerCx, true);
    });
  },

  syncTarget(cx) {
    const entry = (shared(TABS_KEY) ?? {})[this.diffSpace];
    const target = entry?.target;
    if (!target) return;
    const id = JSON.stringify(target);
    if (id === this.targetId) return;
    if (entry.pending && diffTabOf(this.diffSpace))
      setShared(TABS_KEY, { ...shared(TABS_KEY), [this.diffSpace]: { ...entry, pending: null } });
    localStorage.setItem(`diff.target.${this.diffSpace}`, JSON.stringify(target));
    this.targetId = id;
    this.target = target;
    if (target.commit) this.diffSource = "commit";
    else if (this.diffSource === "commit") this.diffSource = "uncommitted";
    this.hunkAt = -1;
    this.rows = [];
    this.pairedRows = [];
    this.syntaxFor = null;
    this.splitOffset = 0;
    this.diffNote = null;
    this.lastRaw = null;
    this.add = 0;
    this.del = 0;
    this.loadDiff(cx);
    cx.notify();
  },

  loadDiff(cx, quiet = false) {
    const target = this.target;
    if (!target) return;
    const token = ++this.diffToken;
    const { root, on } = target;
    const git = (args) => exec("git", [...READ, ...args], { cwd: root, on: on ?? undefined });
    if (!quiet) this.diffLoading = true;
    cx.spawn(async (cx) => {
      let lines = null;
      let note = null;
      let fresh = false;
      let header = [];
      try {
        const ctxArg = [...(this.diffFull ? ["-U99999"] : []), ...(this.ignoreWs ? ["-w"] : [])];
        const source = this.diffSource;
        if (source === "turn" || source === "base") {
          let ref = "";
          if (source === "turn") {
            const r = await git([
              "for-each-ref", "--sort=-committerdate", "--count=1", "--format=%(objectname)",
              "refs/james-checkpoints/",
            ]);
            ref = r.code === 0 ? r.stdout.trim() : "";
            if (!ref) note = "No checkpoint yet in this repo · nothing to compare the last turn against";
          } else {
            const up = await git(["rev-parse", "--abbrev-ref", "origin/HEAD"]);
            const names = [up.code === 0 ? up.stdout.trim() : "", "main", "master"].filter(Boolean);
            for (const name of names) {
              const mb = await git(["merge-base", "HEAD", name]);
              if (mb.code === 0 && mb.stdout.trim()) {
                ref = mb.stdout.trim();
                break;
              }
            }
            if (!ref) note = "No base branch found (origin/HEAD, main, master)";
          }
          if (ref) {
            const r = await git(["diff", ...ctxArg, "--no-ext-diff", "--no-color", ref, "--", target.path]);
            if (r.code !== 0) throw new Error(r.stderr || "git diff failed");
            lines = r.stdout.replace(/\n$/, "").split("\n");
          }
        } else if (target.commit && source === "commit") {
          const r = await git([
            "show", ...ctxArg, "--no-ext-diff", "--no-color", "--diff-merges=first-parent",
            "--format=", target.commit, "--", target.path,
          ]);
          if (r.code !== 0) throw new Error(r.stderr || "git show failed");
          lines = r.stdout.replace(/\n$/, "").split("\n");
        } else {
          fresh = Boolean(target.fresh);
          if (!target.staged && !fresh) {
            const tracked = await git(["ls-files", "--error-unmatch", "--", target.path]);
            fresh = tracked.code !== 0;
          }
          if (fresh) {
            const text = await readTextFile(`${root}/${target.path}`, { on }).catch(() => null);
            if (text === null) note = "Cannot preview this file (binary, too large, or unreadable)";
            else if (text.includes("\0")) note = "Binary file · no text diff";
            else {
              const body = text.slice(0, 400000).replace(/\n$/, "").split("\n");
              lines = [`@@ -0,0 +1,${body.length} @@`, ...body.map((l) => `+${l}`)];
            }
          } else {
            const r = await git([
              "diff", ...ctxArg, ...(target.staged ? ["--cached"] : []),
              "--no-ext-diff", "--no-color", "--", target.path,
            ]);
            if (r.code !== 0) throw new Error(r.stderr || "git diff failed");
            lines = r.stdout.replace(/\n$/, "").split("\n");
          }
        }
      } catch (e) {
        note = String(e?.message ?? e).trim();
      }
      if (token !== this.diffToken) return;
      this.diffLoading = false;
      const raw = JSON.stringify([lines, note]);
      if (raw === this.lastRaw) return;
      this.lastRaw = raw;
      if (lines) {
        const first = lines.findIndex((l) => l.startsWith("@@"));
        if (first < 0) {
          note = lines.some((l) => l.startsWith("Binary files"))
            ? "Binary file changed"
            : target.commit || lines.join("").trim()
            ? "No text diff (mode or rename only)"
            : "No changes";
          lines = [];
        } else {
          header = lines.slice(0, first);
          lines = lines.slice(first);
        }
      }
      this.patchHeader = fresh ? [] : header;
      this.showLines(lines ?? []);
      this.diffNote = note;
      cx.notify();
    });
    if (!quiet) cx.notify();
  },

  showLines(lines) {
    this.truncated = lines.length > MAX_LINES;
    const visible = lines
      .slice(0, MAX_LINES)
      .map((l) => (l.length > MAX_LENGTH ? `${l.slice(0, MAX_LENGTH)}…` : l));
    this.rawLines = visible;
    this.rows = diffRows(visible);
    this.pairedRows = splitDiffRows(this.rows);
    this.hunkRows = this.rows.filter((r) => r.kind === "@");
    this.runSearch();
    this.syntaxFor = null;
    this.add = this.rows.filter((r) => r.kind === "+").length;
    this.del = this.rows.filter((r) => r.kind === "-").length;
    this.diffWidth = Math.max(
      300,
      ...this.rows.map((r) => ((r.text?.length ?? 0) * CHAR_WIDTH + GUTTERS) * codeSize())
    );
  },

  setDiffLayout(layout, cx) {
    this.diffLayout = layout;
    localStorage.setItem("diff-layout", layout);
    this.splitOffset = 0;
    cx.notify();
  },

  toggleDiffFull(cx) {
    this.diffFull = !this.diffFull;
    localStorage.setItem("diff-full", this.diffFull ? "1" : "0");
    this.lastRaw = null;
    this.loadDiff(cx);
    cx.notify();
  },

  stepPeer(delta, cx) {
    const target = this.target;
    const peers = target?.peers ?? [];
    if (peers.length < 2) return;
    const idx = peers.findIndex((p) => p.path === target.path);
    const nextIdx = idx < 0 ? 0 : (idx + delta + peers.length) % peers.length;
    const next = peers[nextIdx];
    const updated = {
      ...target,
      path: next.path,
      staged: target.commit ? false : Boolean(next.staged),
      fresh: Boolean(next.fresh),
      status: next.status ?? null,
      at: Date.now(),
    };
    const entries = shared(TABS_KEY) ?? {};
    setShared(TABS_KEY, {
      ...entries,
      [this.diffSpace]: { target: updated, pending: null },
    });
    const tab = diffTabOf(this.diffSpace);
    if (tab) run("tab.rename", { id: tab, name: baseName(next.path) });
    this.syncTarget(cx);
  },

  toggleStageFromDiff(cx) {
    const target = this.target;
    if (!target || target.commit || this.stagingInDiff) return;
    this.stagingInDiff = true;
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        const { root, on } = target;
        const opts = { cwd: root, on: on ?? undefined };
        if (target.staged) {
          const head = await exec("git", [...READ, "rev-parse", "--verify", "HEAD"], opts);
          const args =
            head.code === 0
              ? ["reset", "HEAD", "--", target.path]
              : ["rm", "--cached", "--", target.path];
          const r = await exec("git", args, opts);
          if (r.code !== 0) throw new Error((r.stderr || r.stdout || "Unstage failed").trim());
        } else {
          const r = await exec("git", ["add", "--", target.path], opts);
          if (r.code !== 0) throw new Error((r.stderr || r.stdout || "Stage failed").trim());
        }
        const nextStaged = !target.staged;
        const updated = {
          ...target,
          staged: nextStaged,
          fresh: nextStaged ? false : target.fresh,
          at: Date.now(),
        };
        const entries = shared(TABS_KEY) ?? {};
        setShared(TABS_KEY, {
          ...entries,
          [this.diffSpace]: { target: updated, pending: null },
        });
        this.syncTarget(cx);
      } catch (e) {
        this.diffNote = String(e?.message ?? e).trim();
      } finally {
        this.stagingInDiff = false;
        cx.notify();
      }
    });
  },

  // ── Header tools: source, whitespace, viewed, search, hunks ─────────────
  setDiffSource(source, cx) {
    if (source === this.diffSource || (source === "commit" && !this.target?.commit)) return;
    this.diffSource = source;
    this.lastRaw = null;
    this.hunkAt = -1;
    this.loadDiff(cx);
    cx.notify();
  },

  toggleIgnoreWs(cx) {
    this.ignoreWs = !this.ignoreWs;
    localStorage.setItem("diff-ignore-ws", this.ignoreWs ? "1" : "0");
    this.lastRaw = null;
    this.loadDiff(cx);
    cx.notify();
  },

  viewedKey() {
    return this.target ? `${this.target.on ?? ""}|${this.target.root}|${this.target.path}` : null;
  },

  // Viewed holds while the diff text is the same; a new change brings the file back.
  isViewed() {
    const key = this.viewedKey();
    return Boolean(key && this.lastRaw && readViewed()[key] === hashText(this.lastRaw));
  },

  toggleViewed(cx) {
    const key = this.viewedKey();
    if (!key || !this.lastRaw) return;
    const all = readViewed();
    const nowViewed = !this.isViewed();
    if (nowViewed) all[key] = hashText(this.lastRaw);
    else delete all[key];
    const keys = Object.keys(all);
    for (const k of keys.slice(0, Math.max(0, keys.length - 500))) delete all[k];
    localStorage.setItem(VIEWED_KEY, JSON.stringify(all));
    if (nowViewed && (this.target?.peers?.length ?? 0) > 1) this.stepPeer(1, cx);
    cx.notify();
  },

  visibleRows() {
    return this.diffLayout === "split" ? this.pairedRows : this.rows;
  },

  runSearch() {
    const q = this.searchOpen ? this.searchInput.value().trim().toLowerCase() : "";
    const rows = this.visibleRows();
    const hit = (r) => Boolean(r && String(r.text ?? "").toLowerCase().includes(q));
    this.matches = q ? rows.flatMap((r, i) => (hit(r) || hit(r.left) || hit(r.right) ? [i] : [])) : [];
    this.matchSet = new Set(this.matches.map((i) => rows[i]));
    this.matchAt = this.matches.length ? Math.max(0, Math.min(this.matchAt, this.matches.length - 1)) : -1;
  },

  revealMatch() {
    if (this.matchAt >= 0) this.diffScroll.scroll_to_item(this.matches[this.matchAt], "center");
  },

  stepMatch(delta, cx) {
    if (!this.matches.length) return;
    this.matchAt = (this.matchAt + delta + this.matches.length) % this.matches.length;
    this.revealMatch();
    cx.notify();
  },

  openSearch(cx) {
    this.searchOpen = true;
    this.searchInput.focus();
    this.runSearch();
    cx.notify();
  },

  closeSearch(cx) {
    this.searchOpen = false;
    this.runSearch();
    this.diffFocus.focus();
    cx.notify();
  },

  stepHunk(delta, cx) {
    const hunks = this.hunkRows ?? [];
    if (!hunks.length) return;
    this.hunkAt = this.hunkAt < 0 && delta < 0 ? hunks.length - 1 : (this.hunkAt + delta + hunks.length) % hunks.length;
    const rows = this.visibleRows();
    const idx = rows.indexOf(hunks[this.hunkAt]);
    if (idx >= 0) this.diffScroll.scroll_to_item(idx, "top");
    cx.notify();
  },

  canStageHunks() {
    const t = this.target;
    return Boolean(
      t && this.diffSource === "uncommitted" && !t.commit && !this.ignoreWs && !this.truncated &&
        (this.patchHeader?.length ?? 0) > 0
    );
  },

  // Stage (or unstage, on a staged diff) one hunk with `git apply --cached`.
  stageHunk(row, cx) {
    const target = this.target;
    const n = (this.hunkRows ?? []).indexOf(row);
    if (!this.canStageHunks() || n < 0 || this.hunkBusy) return;
    const raw = this.rawLines ?? [];
    const starts = raw.flatMap((l, i) => (l.startsWith("@@") ? [i] : []));
    const body = raw.slice(starts[n], starts[n + 1] ?? raw.length);
    const patch = [...this.patchHeader, ...body].join("\n") + "\n";
    this.hunkBusy = true;
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        // exec has no stdin: hand the patch to git through sh, on the repo's own machine.
        const reverse = target.staged ? " -R" : "";
        const r = await exec(
          "sh",
          ["-c", `printf '%s' "$1" | git apply --cached --recount${reverse} -`, "sh", patch],
          { cwd: target.root, on: target.on ?? undefined }
        );
        if (r.code !== 0) throw new Error((r.stderr || r.stdout || "git apply failed").trim());
        this.diffNote = null;
        this.lastRaw = null;
        this.loadDiff(cx, true);
      } catch (e) {
        this.diffNote = String(e?.message ?? e).trim();
      } finally {
        this.hunkBusy = false;
        cx.notify();
      }
    });
  },

  onDiffKey(e, cx) {
    const ks = e.keystroke;
    if (ks === "ctrl-f" || ks === "cmd-f") {
      cx.stop_propagation();
      this.openSearch(cx);
      return;
    }
    if (ks === "escape" && this.searchOpen) {
      cx.stop_propagation();
      this.closeSearch(cx);
      return;
    }
    // Single keys only while the diff itself (not an input) has the keyboard.
    if (!this.diffFocus.is_focused()) return;
    const act = {
      "]": () => this.stepPeer(1, cx),
      "[": () => this.stepPeer(-1, cx),
      n: () => this.stepHunk(1, cx),
      "shift-n": () => this.stepHunk(-1, cx),
      p: () => this.stepHunk(-1, cx),
      v: () => this.toggleViewed(cx),
      w: () => this.toggleIgnoreWs(cx),
      s: () => {
        const row = this.hunkRows?.[this.hunkAt];
        if (row) this.stageHunk(row, cx);
      },
    }[ks];
    if (!act) return;
    cx.stop_propagation();
    act();
  },

  renderDiffTools(t) {
    const target = this.target;
    const seg = (id, label, active, enabled, fn) =>
      div()
        .id(id)
        .h(22)
        .px(7)
        .flex()
        .items_center()
        .rounded(5)
        .text_size(11.5)
        .text_color(active ? t.foreground : enabled ? t.muted : t.dim)
        .when(active, (el) => el.bg(t.raised))
        .when(enabled && !active, (el) =>
          el
            .cursor_pointer()
            .hover((s) => s.text_color(t.foreground))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              fn(cx);
            })
        )
        .child(label);
    const toggle = (id, label, on, fn) =>
      h_flex()
        .id(id)
        .h(24)
        .px(7)
        .gap(5)
        .flex_none()
        .items_center()
        .rounded(5)
        .border_1()
        .border_color(on ? t.accent : t.border)
        .when(on, (el) => el.bg(t.selected))
        .cursor_pointer()
        .text_size(11.5)
        .text_color(on ? t.foreground : t.muted)
        .hover((s) => s.bg(t.hover).text_color(t.foreground))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          fn(cx);
        })
        .child(div().text_color(on ? t.accent : t.dim).child(on ? "☑" : "☐"))
        .child(div().child(label));
    const hunks = this.hunkRows?.length ?? 0;
    return h_flex()
      .h(32)
      .flex_none()
      .px(12)
      .gap(8)
      .items_center()
      .border_b(1)
      .border_color(t.border)
      .bg(t.chrome ?? t.background)
      .child(
        h_flex()
          .flex_none()
          .p(2)
          .gap(2)
          .rounded(7)
          .border_1()
          .border_color(t.border)
          .children(
            SOURCES.map(([id, label]) =>
              seg(`sc-diff-src-${id}`, label, this.diffSource === id, id !== "commit" || Boolean(target?.commit), (cx) =>
                this.setDiffSource(id, cx)
              )
            )
          )
      )
      .child(toggle("sc-diff-ws", "Ignore whitespace", this.ignoreWs, (cx) => this.toggleIgnoreWs(cx)))
      .child(toggle("sc-diff-viewed", "Viewed", this.isViewed(), (cx) => this.toggleViewed(cx)))
      .child(div().flex_1())
      .when(hunks > 0, (el) =>
        el.child(
          div()
            .flex_none()
            .text_size(11)
            .text_color(t.dim)
            .child(`${this.hunkAt >= 0 ? `${this.hunkAt + 1}/` : ""}${hunks} hunk${hunks === 1 ? "" : "s"}`)
        )
      )
      .child(
        div()
          .flex_none()
          .text_size(11)
          .text_color(t.dim)
          .child("Ctrl+F find · n/p hunk · [ ] file · v viewed · w spaces" + (this.canStageHunks() ? " · s stage hunk" : ""))
      );
  },

  renderSearchBar(t) {
    const count = this.matches.length;
    return h_flex()
      .flex_none()
      .px(12)
      .py(5)
      .gap(8)
      .items_center()
      .border_b(1)
      .border_color(t.border)
      .bg(t.chrome ?? t.background)
      .child(
        div()
          .flex_1()
          .min_w(0)
          .h(24)
          .px(6)
          .flex()
          .items_center()
          .rounded(5)
          .border_1()
          .border_color(t.accent)
          .bg(t.background)
          .child(Input.new(this.searchInput).w_full().text_size(11.5).text_color(t.foreground))
      )
      .child(
        div()
          .flex_none()
          .text_size(11.5)
          .text_color(count || !this.searchInput.value().trim() ? t.muted : t.ansi1)
          .child(count ? `${this.matchAt + 1} of ${count}` : this.searchInput.value().trim() ? "No matches" : "")
      )
      .child(
        div()
          .id("sc-find-close")
          .w(22)
          .h(22)
          .flex()
          .items_center()
          .justify_center()
          .rounded(5)
          .cursor_pointer()
          .text_color(t.muted)
          .hover((s) => s.bg(t.hover).text_color(t.foreground))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            this.closeSearch(cx);
          })
          .child("×")
      );
  },

  matchBg(row, t) {
    if (!this.matchSet?.has(row)) return null;
    const rows = this.visibleRows();
    return rows[this.matches[this.matchAt]] === row ? `${t.accent}66` : `${t.accent}26`;
  },

  // ── Review chips ──────────────────────────────────────────────────────────
  // Click `+` on a line to start a comment; Shift+click another line extends the range.
  startComment(line, text, extend, cx) {
    const target = this.target;
    if (!target || !line) return;
    const d = this.draft;
    if (extend && d && d.path === target.path) {
      d.start = Math.min(d.start, line);
      d.end = Math.max(d.end, line);
    } else {
      this.draft = { root: target.root, path: target.path, start: line, end: line, snippet: String(text ?? "").trim().slice(0, 120) };
    }
    this.commentInput.focus();
    cx.notify();
  },

  addChip(cx) {
    const d = this.draft;
    const comment = this.commentInput.value().trim();
    if (!d || !comment) return;
    setShared(CHIPS_KEY, [...reviewChips(), { ...d, comment, id: `${Date.now()}-${Math.random()}` }]);
    this.draft = null;
    this.commentInput.set_value("");
    this.reviewError = null;
    cx.notify();
  },

  cancelComment(cx) {
    this.draft = null;
    this.commentInput.set_value("");
    cx.notify();
  },

  sendChips(cx) {
    const chips = reviewChips();
    if (!chips.length) return;
    const list = agents().filter((a) => a.space === this.diffSpace);
    const focusedPane = new Set(panes().filter((p) => p.focused).map((p) => p.id));
    const target = list.find((a) => focusedPane.has(a.pane)) ?? list[0];
    if (!target?.address) {
      this.reviewError = "No agent in this space to send to";
      cx.notify();
      return;
    }
    hc(["send", target.address, reviewMessage(chips)]).then((r) => {
      if (r.code !== 0) {
        this.reviewError = (r.stderr || "Send failed").trim();
        cx.notify();
        return;
      }
      setShared(CHIPS_KEY, []);
      run("pane.focus", { terminal: target.address });
    }).catch((e) => {
      this.reviewError = String(e?.message ?? e);
      cx.notify();
    });
  },

  inDraft(line) {
    const d = this.draft;
    return Boolean(d && line && d.path === this.target?.path && line >= d.start && line <= d.end);
  },

  commentGutter(key, line, text, t) {
    const show = Boolean(line) && this.hoverKey === key;
    return div()
      .id(`sc-cm-${key}`)
      .w(codeSize() + 4)
      .h_full()
      .flex_none()
      .flex()
      .items_center()
      .justify_center()
      .text_color(t.accent)
      .when(show, (el) =>
        el
          .cursor_pointer()
          .rounded(4)
          .hover((s) => s.bg(t.hover))
          .on_mouse_down("left", (ev, cx) => {
            cx.stop_propagation();
            this.startComment(line, text, Boolean(ev.modifiers?.shift), cx);
          })
          .child("+")
      );
  },

  hoverable(el, key) {
    return el.id(`sc-row-${key}`).on_hover((hovered, cx) => {
      if (hovered) this.hoverKey = key;
      else if (this.hoverKey === key) this.hoverKey = null;
      cx.notify();
    });
  },

  renderDraftBox(t) {
    const d = this.draft;
    const loc = d.end > d.start ? `${d.start}-${d.end}` : `${d.start}`;
    const btn = (id, label, primary, fn) =>
      div()
        .id(id)
        .h(24)
        .px(8)
        .flex()
        .items_center()
        .rounded(5)
        .border_1()
        .border_color(primary ? t.accent : t.border)
        .bg(t.raised)
        .cursor_pointer()
        .text_size(11.5)
        .text_color(primary ? t.foreground : t.muted)
        .hover((s) => s.bg(t.hover).text_color(t.foreground))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          fn(cx);
        })
        .child(label);
    return h_flex()
      .flex_none()
      .px(12)
      .py(6)
      .gap(8)
      .items_center()
      .border_b(1)
      .border_color(t.border)
      .bg(t.chrome ?? t.background)
      .on_key_down((ev, cx) => {
        if (ev.keystroke === "escape") this.cancelComment(cx);
      })
      .child(div().flex_none().text_size(11.5).text_color(t.muted).child(`${baseName(d.path)}:${loc}`))
      .child(
        div()
          .flex_1()
          .min_w(0)
          .h(24)
          .px(6)
          .flex()
          .items_center()
          .rounded(5)
          .border_1()
          .border_color(t.accent)
          .bg(t.background)
          .child(Input.new(this.commentInput).w_full().text_size(11.5).text_color(t.foreground))
      )
      .child(btn("sc-cm-add", "Add", true, (cx) => this.addChip(cx)))
      .child(btn("sc-cm-cancel", "Cancel", false, (cx) => this.cancelComment(cx)));
  },

  renderChipsBar(t) {
    const chips = reviewChips();
    const files = new Set(chips.map((c) => c.path)).size;
    const action = (id, label, primary, fn) =>
      div()
        .id(id)
        .h(22)
        .px(8)
        .flex()
        .flex_none()
        .items_center()
        .rounded(5)
        .border_1()
        .border_color(primary ? t.accent : t.border)
        .cursor_pointer()
        .text_size(11)
        .text_color(primary ? t.foreground : t.muted)
        .hover((s) => s.bg(t.hover).text_color(t.foreground))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          fn(cx);
        })
        .child(label);
    const chip = (c) => {
      const loc = c.end > c.start ? `${c.start}-${c.end}` : `${c.start}`;
      return h_flex()
        .flex_none()
        .max_w(260)
        .h(22)
        .pl(8)
        .gap(4)
        .items_center()
        .rounded(5)
        .border_1()
        .border_color(t.border)
        .bg(t.raised)
        .text_size(11)
        .child(div().flex_none().text_color(t.muted).child(`${baseName(c.path)}:${loc}`))
        .child(div().flex_1().min_w(0).truncate().text_color(t.foreground).child(c.comment))
        .child(
          div()
            .id(`sc-chip-x-${c.id}`)
            .w(20)
            .h_full()
            .flex()
            .flex_none()
            .items_center()
            .justify_center()
            .cursor_pointer()
            .text_color(t.dim)
            .hover((s) => s.text_color(t.ansi1))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              setShared(CHIPS_KEY, reviewChips().filter((x) => x.id !== c.id));
              cx.notify();
            })
            .child("×")
        );
    };
    return h_flex()
      .id("sc-review-chips")
      .flex_none()
      .px(12)
      .py(5)
      .gap(6)
      .items_center()
      .border_b(1)
      .border_color(t.border)
      .child(
        div()
          .flex_none()
          .text_size(11.5)
          .font_weight(500)
          .text_color(t.foreground)
          .child(`${chips.length} comment${chips.length === 1 ? "" : "s"} in ${files} file${files === 1 ? "" : "s"}`)
      )
      .child(h_flex().id("sc-chips-scroll").flex_1().min_w(0).gap(4).overflow_x_scrollbar().children(chips.map(chip)))
      .when(Boolean(this.reviewError), (el) =>
        el.child(div().flex_none().text_size(11).text_color(t.ansi1).child(this.reviewError))
      )
      .child(action("sc-chips-clear", "Clear all", false, (cx) => {
        setShared(CHIPS_KEY, []);
        this.reviewError = null;
        cx.notify();
      }))
      .child(action("sc-chips-send", "Send to agent", true, (cx) => this.sendChips(cx)));
  },

  // ── Syntax colours, worked out once per diff ──────────────────────────────
  highlightRows() {
    const language = languageOf(this.target?.path);
    const runs = new Map();
    let before = null;
    let after = null;
    try {
      if (this.rows.length <= WHOLE_FILE_LINES)
        for (const row of this.rows) {
          if (row.kind === "@") {
            before = after = null;
            continue;
          }
          if (!["+", "-", " "].includes(row.kind)) continue;
          const result = tokenizeLine(row.text ?? "", language, row.kind === "-" ? before : after);
          runs.set(row, result.runs);
          if (row.kind === "-") before = result.state;
          else if (row.kind === " ") before = after = result.state;
          else after = result.state;
        }
    } catch {
      runs.clear();
    }
    this.syntaxFor = this.rows;
    this.syntaxRuns = runs;
  },

  runsOf(row) {
    if (!row || ["@", ""].includes(row.kind)) return null;
    if (this.syntaxFor !== this.rows) this.highlightRows();
    const runs = this.syntaxRuns.get(row);
    if (runs) return runs;
    try {
      return tokenizeLine(row.text ?? "", languageOf(this.target?.path)).runs;
    } catch {
      return null;
    }
  },

  codeText(row, color, t) {
    const runs = this.runsOf(row);
    if (!runs) return div().text_color(color).child(row?.text || " ");
    const colors = syntaxColors(t);
    return h_flex().children(
      runs.map((r) =>
        div()
          .flex_none()
          .whitespace_nowrap()
          .text_color(colors[r.kind] ?? t.foreground)
          .child(r.text || " ")
      )
    );
  },

  rowLook(kind, t) {
    if (kind === "+") return { color: t.ansi2, background: `${t.ansi2}26` };
    if (kind === "-") return { color: t.ansi1, background: `${t.ansi1}26` };
    return { color: t.foreground, background: null };
  },

  gutter(value, t) {
    return div()
      .w(codeSize() * 3.2)
      .flex_none()
      .text_right()
      .text_color(t.dim)
      .child(value === undefined || value === null ? "" : String(value));
  },

  hunkRow(row, t) {
    const n = row.kind === "@" ? (this.hunkRows ?? []).indexOf(row) : -1;
    const current = n >= 0 && n === this.hunkAt;
    const match = this.matchBg(row, t);
    return h_flex()
      .h(rowHeight())
      .px(12)
      .gap(8)
      .w_full()
      .items_center()
      .bg(match ?? (current ? t.selected : t.raised))
      .text_color(row.kind === "@" ? t.accent : t.dim)
      .whitespace_nowrap()
      .child(div().flex_1().min_w(0).child(row.text))
      .when(n >= 0 && this.canStageHunks(), (el) =>
        el.child(
          div()
            .id(`sc-hunk-stage-${n}`)
            .flex_none()
            .px(6)
            .rounded(4)
            .cursor_pointer()
            .text_size(11)
            .text_color(t.muted)
            .hover((s) => s.bg(t.hover).text_color(t.foreground))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.hunkAt = n;
              this.stageHunk(row, cx);
            })
            .child(this.hunkBusy ? "…" : this.target?.staged ? "Unstage hunk" : "Stage hunk")
        )
      );
  },

  inlineRow(row, t) {
    if (row.kind === "@" || row.kind === "") return this.hunkRow(row, t);
    const { color, background } = this.rowLook(row.kind, t);
    const sign = row.kind === "+" || row.kind === "-" ? row.kind : "";
    const line = row.next ?? row.old;
    const key = `i${row.old ?? ""}-${row.next ?? ""}`;
    return this.hoverable(h_flex(), key)
      .h(rowHeight())
      .w_full()
      .gap(8)
      .items_center()
      .when(Boolean(background), (el) => el.bg(background))
      .when(Boolean(this.matchBg(row, t)), (el) => el.bg(this.matchBg(row, t)))
      .when(this.inDraft(line), (el) => el.bg(t.selected))
      .child(this.commentGutter(key, line, row.text, t))
      .child(this.gutter(row.old, t))
      .child(this.gutter(row.next, t))
      .child(div().w(codeSize()).flex_none().text_color(color).child(sign))
      .child(div().flex_1().min_w(0).whitespace_nowrap().child(this.codeText(row, color, t)));
  },

  splitRow(row, t) {
    if (row.kind !== "pair") return this.hunkRow(row, t);
    const side = (entry, line, right) => {
      const { color, background } = this.rowLook(entry?.kind, t);
      const sign = entry?.kind === "+" || entry?.kind === "-" ? entry.kind : "";
      return h_flex()
        .flex_1()
        .min_w(0)
        .h_full()
        .gap(6)
        .items_center()
        .overflow_hidden()
        .when(right, (el) => el.border_l(1).border_color(t.border))
        .when(Boolean(background), (el) => el.bg(background))
        .when(!entry, (el) => el.bg(t.raised))
        .child(this.gutter(entry ? line : null, t))
        .child(div().w(codeSize()).flex_none().text_color(color).child(sign))
        .child(
          div()
            .flex_1()
            .min_w(0)
            .overflow_hidden()
            .child(
              div()
                .w(this.diffWidth)
                .flex_none()
                .ml(-this.splitOffset)
                .whitespace_nowrap()
                .when(Boolean(entry), (el) => el.child(this.codeText(entry, color, t)))
            )
        );
    };
    const entry = row.right ?? row.left;
    const line = row.right?.next ?? row.left?.old;
    const key = `s${row.left?.old ?? ""}-${row.right?.next ?? ""}`;
    return this.hoverable(h_flex(), key)
      .h(rowHeight())
      .w_full()
      .when(Boolean(this.matchBg(row, t)), (el) => el.bg(this.matchBg(row, t)))
      .when(this.inDraft(line), (el) => el.bg(t.selected))
      .child(this.commentGutter(key, line, entry?.text, t))
      .child(side(row.left, row.left?.old, false))
      .child(side(row.right, row.right?.next, true));
  },

  // ── Drawing ───────────────────────────────────────────────────────────────
  diffFileIcon(path, t, size = 14) {
    const picture = fileIcon(this.fileIcons, path, { light: isLight(t.background) });
    if (picture) return image(picture).size(size).flex_none();
    return svg(ICON.file).size(size).flex_none().text_color(t.dim);
  },

  layoutToggle(t) {
    const option = (id, icon, label) => {
      const active = this.diffLayout === id;
      return h_flex()
        .id(`sc-diff-layout-${id}`)
        .h(22)
        .px(7)
        .gap(5)
        .items_center()
        .rounded(5)
        .cursor_pointer()
        .text_size(11.5)
        .text_color(active ? t.foreground : t.muted)
        .when(active, (el) => el.bg(t.raised))
        .hover((s) => s.text_color(t.foreground))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.setDiffLayout(id, cx);
        })
        .child(svg(icon).size(12).text_color(active ? t.accent : t.muted))
        .child(div().child(label));
    };
    return h_flex()
      .flex_none()
      .p(2)
      .gap(2)
      .rounded(7)
      .border_1()
      .border_color(t.border)
      .child(option("inline", ICON.diff, tr("sc.diff_inline")))
      .child(option("split", ICON.split, tr("sc.diff_split")));
  },

  renderDiffHeader(t) {
    const target = this.target;
    const parts = String(target?.path ?? "").split("/");
    const name = parts.pop() || tr("sc.no_file");
    const scope = target?.commit
      ? target.short || target.commit.slice(0, 7)
      : target?.staged
      ? tr("sc.staged_badge")
      : tr("sc.working_tree_badge");
    const canOpen = Boolean(target?.root) && target?.status !== "D";

    return h_flex()
      .h(36)
      .flex_none()
      .px(12)
      .gap(8)
      .items_center()
      .border_b(1)
      .border_color(t.border)
      .bg(t.chrome ?? t.background)
      .child(this.diffFileIcon(target ? `${target.root}/${target.path}` : "", t))
      .child(
        div()
          .flex_none()
          .max_w(280)
          .truncate()
          .text_size(13)
          .font_weight(500)
          .text_color(t.foreground)
          .child(name)
      )
      .child(
        div()
          .flex_none()
          .px(6)
          .py(1)
          .rounded(4)
          .border_1()
          .border_color(target?.commit ? (t.ansi5 ?? t.accent) + "66" : t.border)
          .text_size(10.5)
          .font_weight(600)
          .text_color(target?.commit ? t.ansi5 ?? t.accent : t.muted)
          .child(scope)
      )
      .child(
        div()
          .flex_1()
          .min_w(0)
          .truncate()
          .text_size(11.5)
          .text_color(t.dim)
          .child([parts.join("/"), target?.subject].filter(Boolean).join(" · "))
      )
      .when(this.add > 0, (el) =>
        el.child(div().text_size(11.5).text_color(t.ansi2).child(`+${this.add}`))
      )
      .when(this.del > 0, (el) =>
        el.child(div().text_size(11.5).text_color(t.ansi1).child(`−${this.del}`))
      )
      .when((target?.peers?.length ?? 0) > 1, (el) => {
        const peers = target.peers;
        const idx = Math.max(0, peers.findIndex((p) => p.path === target.path));
        const navBtn = (id, label, delta) =>
          div()
            .id(id)
            .w(22)
            .h(22)
            .flex()
            .items_center()
            .justify_center()
            .rounded(5)
            .cursor_pointer()
            .text_size(12)
            .text_color(t.muted)
            .hover((s) => s.bg(t.hover).text_color(t.foreground))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.stepPeer(delta, cx);
            })
            .child(label);
        return el.child(
          h_flex()
            .flex_none()
            .gap(2)
            .px(2)
            .items_center()
            .rounded(7)
            .border_1()
            .border_color(t.border)
            .child(navBtn("sc-diff-prev", "←", -1))
            .child(
              div()
                .px(3)
                .text_size(10.5)
                .text_color(t.dim)
                .child(`${idx + 1}/${peers.length}`)
            )
            .child(navBtn("sc-diff-next", "→", 1))
        );
      })
      .child(
        div()
          .id("sc-diff-full-toggle")
          .h(26)
          .px(8)
          .flex()
          .items_center()
          .rounded(6)
          .border_1()
          .border_color(this.diffFull ? t.accent : t.border)
          .bg(this.diffFull ? t.selected : t.raised)
          .cursor_pointer()
          .text_size(11.5)
          .text_color(this.diffFull ? t.foreground : t.muted)
          .hover((s) => s.bg(t.hover).text_color(t.foreground))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            this.toggleDiffFull(cx);
          })
          .child("Full file")
      )
      .when(Boolean(target && !target.commit), (el) =>
        el.child(
          div()
            .id("sc-diff-stage-toggle")
            .h(26)
            .px(8)
            .flex()
            .items_center()
            .rounded(6)
            .border_1()
            .border_color(t.border)
            .bg(t.raised)
            .cursor_pointer()
            .text_size(11.5)
            .text_color(t.foreground)
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.toggleStageFromDiff(cx);
            })
            .child(
              this.stagingInDiff
                ? "…"
                : target.staged
                ? "Unstage"
                : "Stage"
            )
        )
      )
      .child(this.layoutToggle(t))
      .when(canOpen, (el) =>
        el.child(
          h_flex()
            .id("sc-diff-open-file")
            .h(26)
            .px(8)
            .gap(5)
            .items_center()
            .rounded(6)
            .border_1()
            .border_color(t.border)
            .bg(t.raised)
            .cursor_pointer()
            .text_size(11.5)
            .text_color(t.muted)
            .hover((s) => s.bg(t.hover).text_color(t.foreground))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              openInBetterFiles({ root: target.root, relative: target.path, on: target.on });
              cx.notify();
            })
            .child(svg(ICON.open).size(12).text_color(t.muted))
            .child(div().child(tr("sc.open_file")))
        )
      );
  },

  renderDiffBody(t) {
    const split = this.diffLayout === "split";
    const rows = split ? this.pairedRows : this.rows;
    const listId = `sc-diff-${this.targetId}-${this.diffLayout}`;
    const list = v_virtual_list(
      listId,
      rows.length,
      rowHeight(),
      (i) => String(i),
      (range) =>
        rows
          .slice(range.start, range.end)
          .map((row) => (split ? this.splitRow(row, t) : this.inlineRow(row, t)))
    )
      .track_scroll(this.diffScroll)
      .size_full();

    const scroller = split
      ? div()
          .id("sc-diff-split")
          .size_full()
          .child(list)
          .on_scroll_wheel((e, cx) => {
          const delta = e.delta.x || (e.modifiers?.shift ? e.delta.y : 0);
          if (!delta) return;
          const furthest = Math.max(0, (this.diffWidth || 300) - 160);
          this.splitOffset = Math.max(0, Math.min(furthest, this.splitOffset - delta));
          cx.stop_propagation();
          cx.notify();
        })
      : div()
          .id("sc-diff-x")
          .size_full()
          .overflow_x_scrollbar()
          .child(div().w_full().min_w(this.diffWidth).h_full().child(list));

    return div()
      .flex_1()
      .min_h(0)
      .relative()
      .bg(t.canvas ?? t.background)
      .font_family(codeFont())
      .text_size(codeSize())
      .child(scroller)
      .child(Scrollbar.vertical(listId).viewport_from_layout().absolute().inset_0());
  },

  renderDiffTab() {
    const t = theme();
    const message = (text, error = false) =>
      div()
        .px(14)
        .py(10)
        .flex_none()
        .text_size(12)
        .text_color(error ? t.ansi1 : t.dim)
        .child(text);
    const split = this.diffLayout === "split";
    const viewed = this.isViewed();
    return v_flex()
      .id("sc-diff-tab")
      .size_full()
      .min_h(0)
      .overflow_hidden()
      .bg(t.background)
      .text_color(t.foreground)
      .track_focus(this.diffFocus)
      .on_mouse_down("left", () => {
        if (!this.diffFocus.is_focused()) this.diffFocus.focus();
      })
      .on_key_down((e, cx) => this.onDiffKey(e, cx))
      .child(this.renderDiffHeader(t))
      .when(Boolean(this.target), (el) => el.child(this.renderDiffTools(t)))
      .when(this.searchOpen, (el) => el.child(this.renderSearchBar(t)))
      .when(reviewChips().length > 0, (el) => el.child(this.renderChipsBar(t)))
      .when(Boolean(this.draft), (el) => el.child(this.renderDraftBox(t)))
      .when(!this.target, (el) => el.child(message(tr("sc.no_file"))))
      .when(Boolean(this.diffNote), (el) =>
        el.child(message(this.diffNote, /fatal|error|failed/i.test(this.diffNote)))
      )
      .when(this.diffLoading && !this.rows.length && !this.diffNote, (el) =>
        el.child(message(tr("sc.loading_diff")))
      )
      .when(viewed && this.rows.length > 0, (el) =>
        el.child(message("Viewed · collapsed. Press v or untick Viewed to expand."))
      )
      .when(split && !viewed && this.rows.length > 0, (el) =>
        el.child(
          h_flex()
            .h(24)
            .flex_none()
            .border_b(1)
            .border_color(t.border)
            .text_size(11)
            .text_color(t.muted)
            .child(div().flex_1().px(12).child(tr("sc.diff_before")))
            .child(
              div()
                .flex_1()
                .h_full()
                .flex()
                .items_center()
                .px(12)
                .border_l(1)
                .border_color(t.border)
                .child(tr("sc.diff_after"))
            )
        )
      )
      .when(!viewed && this.rows.length > 0, (el) => el.child(this.renderDiffBody(t)))
      .when(Boolean(this.truncated), (el) =>
        el.child(message(tr("sc.diff_truncated", { count: MAX_LINES.toLocaleString() })))
      );
  },
};
