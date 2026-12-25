// Adapted from Herdr's shipped agents mod, with grouping by main space and by
// name prefix. Agents in grouped or priority views; parents take their most urgent sub-agent's place.

import { div, image, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
import {
  agents,
  terminals,
  panes,
  focused,
  spaces,
  run,
  exec,
  hc,
  home,
  notify,
  theme,
  shared,
  setShared,
  setAgentOrder,
  window,
  layout,
} from "herdr";
import { findNode } from "./find-node.js";
import { loadSettings } from "../settings.js";
import { DEFAULT_SETTINGS } from "../defaults.js";
import { TEXT, Icon, IconButton, GroupHeader, Menu, MenuLabel, MenuOption, Rail } from "./ui.js";
import {
  SESSION_STATES,
  deriveSessionState,
  stateMeta,
  stateColor,
} from "../session-state.js";

// The sidebar's rail goes by its width, not a flag: dragging its edge narrows it too.
const narrow = () => (findNode(layout(), "sidebar")?.size?.px ?? Infinity) < 160;

// To the rail (on macOS wide enough for the traffic lights), or back to the width it had.
function toggleSidebar() {
  const width = findNode(layout(), "sidebar")?.size?.px;
  if (!narrow()) setShared("sidebar.width", width);
  // Mods edited before the rail went by width still read the flag.
  setShared("sidebar.collapsed", !narrow());
  run("layout.resize", {
    id: "sidebar",
    px: narrow() ? (shared("sidebar.width") ?? 268) : window()?.platform === "macos" ? 76 : 44,
  });
}

// Drops what an agent puts before its title: a status glyph or spinner and the
// separator after it ("✦  Working", "⠋ - Thinking"), and Codex's blinking
// "[ ! ] " / "[ . ] " mark. Stops at an opening bracket or quote, so a title
// that starts with one ("[web] login") keeps it.
const clean = (s) =>
  (s ?? "")
    .replace(/^[^\p{L}\p{N}\p{Ps}\p{Pi}]+/u, "")
    .replace(/^\[ [!.] \] /, "")
    .trim();

function lead(tab, all) {
  const mine = all.filter((p) => p.tab === tab.id && p.terminal);
  return mine.find((p) => p.program?.agent) ?? mine.find((p) => p.focused) ?? mine[0];
}

function title(tab, l) {
  const prog = l?.program?.name;
  const live = clean(l?.title);
  // clean() would strip a path's leading ~ or /: test the title with only its status glyph gone.
  const path = /^[~/]|^[A-Za-z]:\\/.test((l?.title ?? "").replace(/^[^\p{L}\p{N}~/]+/u, ""));
  const telling =
    live &&
    live !== (l?.terminal ?? l?.address) &&
    live !== prog &&
    !path &&
    !live.includes("@") &&
    live.toLowerCase() !== l?.program?.key;
  // A tab nobody named takes the agent's own title, as Herdr's tab bar does.
  return (tab.name === prog || !tab.named) && telling ? live : tab.name;
}
const RANK = { blocked: 4, done: 3, working: 2, idle: 1 };
// A sub-agent without a pane isn't in agents(): its raw word, error counting as
// blocked. It's never done: it reports to its parent, and the parent's done is the news.
const kidStatus = (k, listed) => {
  const s = listed.get(k.address) ?? k.status;
  return s === "error" ? "blocked" : s === "done" ? "idle" : s;
};
const SORTS = [
  { id: "priority", label: "Priority", icon: "clock" },
  { id: "grouped", label: "Grouped by space", icon: "layers" },
  { id: "parent", label: "Grouped by main space", icon: "git-branch" },
  { id: "prefix", label: "Grouped by prefix", icon: "tag" },
];
const sortOf = () => SORTS.find((s) => s.id === shared("agents.sort")) ?? SORTS[0];
const SECTION = { 4: "Needs you", 3: "Done", 2: "Working", 1: "Idle" };
const SECTION_STATUS = { 4: "blocked", 3: "done", 2: "working" };

// PR-12, INS-4 and PLAT-work, also after a folder such as feature/INS-4: capitals
// need nothing more, while lower case needs a number so herdr-mods is no prefix.
const PREFIX = /(?:^|\/)(?:([A-Z][A-Z0-9]*)-\S|([A-Za-z][A-Za-z0-9]*)-\d)/;
export function namePrefix(...names) {
  for (const name of names) {
    const match = PREFIX.exec(name ?? "");
    if (match) return (match[1] ?? match[2]).toUpperCase();
  }
  return null;
}

// How `sort` gathers agents: a group's key and heading. Null keeps priority's sections.
function grouping(sort, tabName) {
  if (sort === "grouped") return (a) => ({ id: `sp-${a.space}`, label: a.space_name || "" });
  if (sort === "parent") {
    const parents = shared("better-sidebar.space-parents") ?? {};
    return (a) => {
      const parent = parents[a.space];
      return parent
        ? { id: `repo-${parent.key}`, label: parent.label }
        : { id: `sp-${a.space}`, label: a.space_name || "" };
    };
  }
  if (sort === "prefix")
    return (a) => {
      const prefix = namePrefix(a.space_name, tabName(a));
      return prefix
        ? { id: `prefix-${prefix}`, label: `${prefix}-` }
        : { id: "prefix-none", label: "No prefix" };
    };
  return null;
}

function duration(ms) {
  const m = Math.floor(ms / 60000);
  if (m < 1) return "<1m";
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  return h < 24 ? `${h}h` : `${Math.floor(h / 24)}d`;
}

// The agent's icon from the app's program table: a one-color glyph or a picture.
function icon(p, size, color) {
  if (!p?.icon) return null;
  return p.tint
    ? svg(p.icon).size(size).flex_none().text_color(color)
    : image(p.icon).w(size).h(size).flex_none();
}

// What a row calls an agent: its tab's title, or failing that its own.
function agentLabel(paneByTab = new Map(), tabCounts = new Map()) {
  const tabs = spaces().flatMap((s) => s.tabs);
  return (a) => {
    const tab = tabs.find((candidate) => candidate.id === a.tab);
    if (!tab) return a.title || a.program?.name || "";
    const pane = paneByTab.get(tab.id);
    const many = tabCounts.get(tab.id) > 1;
    return title(many ? { ...tab, named: false } : tab, many ? a : pane);
  };
}

// Same group next to each other, so the list reads, and next-agent keys move, in order.
function gatherGroups(list, groupOf, sortId) {
  const gathered = new Map();
  for (const a of list) {
    const { id } = groupOf(a);
    gathered.set(id, [...(gathered.get(id) ?? []), a]);
  }
  const ids = [...gathered.keys()];
  if (sortId === "prefix")
    ids.sort((x, y) => (x === "prefix-none") - (y === "prefix-none") || x.localeCompare(y));
  return ids.flatMap((id) => gathered.get(id));
}

export class Agents {
  init(_props, cx) {
    this.sortOpen = false;
    this.sortFocus = cx.focus_handle();
    this.menuFor = null;
    this.menuFocus = cx.focus_handle();
    this.folded = new Set();
    // Each agent's last state and when it changed (ms), kept across restarts.
    try {
      this.changed = JSON.parse(localStorage.getItem("changed") ?? "{}");
    } catch {
      this.changed = {};
    }
    if (!this.changed || typeof this.changed !== "object" || Array.isArray(this.changed)) this.changed = {};
    // Pins kept by this mod before Herdr kept them with the terminal: they are
    // handed over once, then the core holds them.
    try {
      this.pendingPins = JSON.parse(localStorage.getItem("pins") ?? "[]");
    } catch {
      this.pendingPins = [];
    }
    if (!Array.isArray(this.pendingPins)) this.pendingPins = [];
    this.migratingPins = new Set();
    this.replyFor = null;
    this.replySending = false;
    this.replyError = "";
    this.replyInput = InputState.new({ placeholder: "Short reply… (Enter sends, Esc closes)" });
    this.replyInput.on("submit", (_ev, icx) => this.sendReply(icx));
    this.nameBy = DEFAULT_SETTINGS.agent_name;
    this.reducedMotion = Boolean(DEFAULT_SETTINGS.reduced_motion);
    cx.timer.every(30000, (cx) => cx.notify());
    // The spaces view reports problems with the settings; this one only needs the name.
    cx.spawn(async (cx) => {
      const { settings } = await loadSettings("better-sidebar", DEFAULT_SETTINGS);
      this.nameBy = settings.agent_name;
      this.reducedMotion = Boolean(settings.reduced_motion);
      cx.notify();
    });
  }

  // Stamps agents whose state changed. Done and idle count as one: looking at a
  // finished agent turns done into idle, and looking isn't the agent doing anything.
  track(list, now) {
    let dirty = false;
    for (const a of list) {
      const s = a.status === "done" ? "idle" : a.status;
      if (this.changed[a.address]?.s === s) continue;
      this.changed[a.address] = { s, at: now };
      dirty = true;
    }
    if (!dirty) return;
    // Gone and old: the list alone is empty right after a start.
    const listed = new Set(list.map((a) => a.address));
    for (const [k, c] of Object.entries(this.changed))
      if (!listed.has(k) && now - c.at > 30 * 86400000) delete this.changed[k];
    localStorage.setItem("changed", JSON.stringify(this.changed));
  }

  // Hands the pins this mod kept over to the core, which keeps them with the
  // terminal: every Herdr client shows them, and they end with the agent.
  migratePins(all) {
    const listed = new Map(all.filter((t) => t.state === "live").map((t) => [t.address, t]));
    const pending = this.pendingPins.filter((address) => {
      const terminal = listed.get(address);
      if (!terminal) return true;
      if (terminal.labels?.["herdr.pinned"]) return false;
      if (!this.migratingPins.has(address)) {
        this.migratingPins.add(address);
        run("terminal.pin", { terminal: address, pinned: true });
      }
      return true;
    });
    if (pending.length === this.pendingPins.length) return;
    this.pendingPins = pending;
    if (pending.length) localStorage.setItem("pins", JSON.stringify(pending));
    else localStorage.removeItem("pins");
  }

  since(a) {
    return this.changed[a.address]?.at ?? 0;
  }

  rank(a) {
    return RANK[a.status] ?? 0;
  }

  // Sort menu for the lists view's tab bar.
  sortMenu() {
    return this.renderSortMenu(sortOf());
  }

  sortOptions() {
    const on = sortOf().id;
    return SORTS.map((s) =>
      MenuOption({
        id: `sort-${s.id}`,
        icon: s.icon,
        label: s.label,
        selected: s.id === on,
        onClick: (cx) => {
          setShared("agents.sort", s.id);
          this.sortOpen = false;
          cx.notify();
        },
      }),
    );
  }

  renderSortMenu(sort) {
    return Menu({
      id: "ag-sort-menu",
      open: this.sortOpen,
      focus: this.sortFocus,
      onOpenChange: (open, cx) => {
        this.sortOpen = open;
        cx.notify();
      },
      trigger: IconButton({
        id: "ag-sort",
        icon: sort.icon,
        label: `Sort agents: ${sort.label}`,
        iconSize: 14,
        muted: true,
      }),
      children: [MenuLabel("Sort agents"), ...this.sortOptions()],
    });
  }

  peek(addr) {
    run("terminal.peek", { terminal: addr });
  }

  // Live sub-agents of `addr`, depth first, each with the tree lines in front of it.
  tree(all, addr, lead = []) {
    const kids = all.filter((k) => k.parent === addr && k.state === "live");
    return kids.flatMap((k, i) => {
      const last = i === kids.length - 1;
      return [
        { t: k, lines: [...lead, last ? "└" : "├"] },
        ...this.tree(all, k.address, [...lead, last ? "" : "│"]),
      ];
    });
  }

  subRow(t, s, shown, compact) {
    const k = s.t;
    const st = kidStatus(k, this.listed);
    const pic = icon(k.program, 14, t.foreground);
    const on = k.address === shown;
    return h_flex()
      .id(`sub-${k.address}`)
      .pl(39)
      .pr(8)
      .rounded(8)
      .h(26)
      .flex_none()
      .gap(0)
      .items_center()
      .text_size(12.5)
      .when(on, (el) => el.bg(t.raised))
      .hover((s) => s.bg(t.hover))
      .on_click(() => {
        run("layout.select", { stack: "center-stage", child: "work" });
        if (this.listed.has(k.address)) run("pane.focus", { terminal: k.address });
        else this.peek(k.address);
      })
      .children(
        s.lines.map((l) =>
          div()
            .self_start()
            .mt(-4)
            .w(9)
            .h(17)
            .mr(4)
            .flex_none()
            .when(Boolean(l), (el) => el.border_l(1.5).border_color(t.input))
            .when(l === "└" || l === "├", (el) => el.border_b(1.5).rounded_bl(6)),
        ),
      )
      .when(Boolean(pic), (el) => el.child(div().mr(8).child(pic)))
      .child(
        div()
          .flex_1()
          .truncate()
          .text_color(on ? t.foreground : t.muted)
          .child(k.name || k.template || k.program?.name || k.address),
      )
      .child(this.status(t, { address: k.address, status: st }, compact, (cx) => this.openReply(k.address, cx)));
  }

  openReply(address, cx) {
    if (!address) return;
    if (this.replyFor === address) {
      this.closeReply(cx);
      return;
    }
    this.replyFor = address;
    this.replySending = false;
    this.replyError = "";
    this.replyInput.set_value("");
    this.replyInput.focus();
    cx.notify();
  }

  closeReply(cx) {
    this.replyFor = null;
    this.replySending = false;
    this.replyError = "";
    this.replyInput.set_value("");
    cx.notify();
  }

  sendReply(cx) {
    const address = this.replyFor;
    if (!address || this.replySending) return;
    const text = (this.replyInput.value() ?? "").trim();
    if (!text) return;
    this.replySending = true;
    this.replyError = "";
    cx.notify();
    cx.spawn(async (spawnCx) => {
      try {
        const r = await hc(["send", address, text]);
        if (r?.code === 0) {
          if (this.replyFor === address) {
            this.replyFor = null;
            this.replyInput.set_value("");
          }
          this.replySending = false;
          this.replyError = "";
        } else {
          this.replySending = false;
          this.replyError = (r?.stderr || r?.stdout || "Send failed").trim().slice(0, 140);
        }
      } catch (err) {
        this.replySending = false;
        this.replyError = String(err?.message ?? err).slice(0, 140);
      }
      spawnCx.notify();
    });
  }

  replyRow(t, address, nested = false) {
    const busy = this.replySending;
    return v_flex()
      .id(`reply-row-${address}`)
      .pl(nested ? 44 : 32)
      .pr(8)
      .pt(2)
      .pb(6)
      .gap(3)
      .flex_none()
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => cx.stop_propagation())
      .on_key_down((e, cx) => {
        if (e.key === "escape") {
          cx.stop_propagation();
          this.closeReply(cx);
        }
      })
      .child(
        h_flex()
          .w_full()
          .min_w(0)
          .gap(4)
          .items_center()
          .child(
            div()
              .flex_1()
              .min_w(0)
              .child(
                Input.new(this.replyInput)
                  .h(24)
                  .px(6)
                  .rounded(5)
                  .border_1()
                  .border_color(t.blocked)
                  .bg(t.background)
                  .text_size(TEXT.small)
                  .text_color(t.foreground),
              ),
          )
          .child(
            div()
              .id(`reply-send-${address}`)
              .min_w(48)
              .px(8)
              .py(4)
              .flex_none()
              .rounded(5)
              .bg(busy ? t.raised : t.accent)
              .text_size(TEXT.caption)
              .font_medium()
              .text_color(busy ? t.dim : (t.accent_foreground ?? t.background))
              .flex()
              .items_center()
              .justify_center()
              .when(!busy, (el) => el.cursor_pointer().hover((s) => s.opacity(0.9)))
              .on_click((_e, cx) => {
                cx.stop_propagation();
                this.sendReply(cx);
              })
              .child(busy ? "…" : "Send"),
          )
          .child(
            div()
              .id(`reply-close-${address}`)
              .size(22)
              .flex_none()
              .rounded(5)
              .text_size(TEXT.body)
              .text_color(t.muted)
              .flex()
              .items_center()
              .justify_center()
              .cursor_pointer()
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_click((_e, cx) => {
                cx.stop_propagation();
                this.closeReply(cx);
              })
              .child("×"),
          ),
      )
      .when(Boolean(this.replyError), (el) =>
        el.child(
          div()
            .text_size(TEXT.caption)
            .text_color(t.blocked)
            .truncate()
            .child(this.replyError),
        ),
      );
  }

  derivedStateOf(a, view) {
    const pre = view?.derivedStates?.get(a.address);
    if (pre) return pre.state;
    const readings = [
      {
        source: "agent",
        rawStatus: a.status,
        updatedAt: this.since(a),
        since: this.since(a),
        detail: a.title || "",
        seen: Boolean(a.focused),
      },
    ];
    return deriveSessionState(readings, { seen: Boolean(a.focused) }).state;
  }

  // Unified state indicator: icon/shape + color (never color alone).
  // Only awaiting-* and error get prominent highlight; working is a discrete
  // spinner (static when reduced motion is enabled); idle renders nothing.
  status(t, a, compact = false, onBlockedClick = null, derivedState = null) {
    const st =
      derivedState ??
      deriveSessionState(
        [{ source: "agent", rawStatus: a.status, detail: a.title || "", seen: Boolean(a.focused) }],
        { seen: Boolean(a.focused) },
      ).state;
    if (st === SESSION_STATES.IDLE) return div().size(0).flex_none();

    const color = stateColor(t, st);
    const reduced = Boolean(this.reducedMotion || shared("james.reducedMotion"));
    const interactive =
      (st === SESSION_STATES.AWAITING_INPUT || st === SESSION_STATES.AWAITING_APPROVAL) &&
      typeof onBlockedClick === "function";
    const wireBlocked = (el) =>
      interactive
        ? el
            .id(`reply-badge-${a.address}`)
            .cursor_pointer()
            .tooltip(this.replyFor === a.address ? "Close reply" : "Reply inline")
            .hover((s) => s.bg(color + "40"))
            .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
            .on_click((_e, cx) => {
              cx.stop_propagation();
              onBlockedClick(cx);
            })
        : el;

    if (st === SESSION_STATES.WORKING) {
      const iconEl = Icon("spinner").size(12).mx(1).flex_none().text_color(color);
      return reduced ? iconEl : iconEl.spin(900);
    }

    if (st === SESSION_STATES.READY) {
      return div().size(7).mx(3).flex_none().rounded(4).bg(color);
    }

    const meta = stateMeta(st);
    const badgeBg = color.startsWith("#") && color.length === 7 ? `${color}26` : t.selected;
    if (compact || st === SESSION_STATES.ERROR || st === SESSION_STATES.AWAITING_APPROVAL) {
      return wireBlocked(
        div()
          .size(16)
          .flex_none()
          .rounded(4)
          .bg(badgeBg)
          .text_size(TEXT.avatar)
          .font_bold()
          .text_color(color)
          .flex()
          .items_center()
          .justify_center()
          .tooltip(meta.label)
          .child(meta.glyph),
      );
    }
    return wireBlocked(
      div()
        .flex_none()
        .px(6)
        .h(18)
        .rounded(5)
        .bg(badgeBg)
        .text_size(TEXT.avatar)
        .font_semibold()
        .text_color(color)
        .flex()
        .items_center()
        .tooltip(meta.label)
        .child(meta.shortLabel),
    );
  }

  // opts, from the lists view: `view` already read, `heading: false` under its tabs.
  render(opts = {}) {
    const t = theme();
    const view = opts.view ?? this.readView();
    setAgentOrder(view.list.map((a) => a.address));
    const rows = view.collapsed
      ? view.list.flatMap((a, i) => this.agentWithSubs(a, i, view, t))
      : view.groups.flatMap((group, index) => this.groupRows(group, index, view, t));

    return v_flex()
      .size_full()
      .min_h(0)
      .bg(t.chrome)
      // Under the lists view's tabs, the tab bar's space divides it instead.
      .when(opts.heading !== false, (el) => el.border_t(1).border_color(t.border))
      .text_size(TEXT.body)
      .when(!view.collapsed && opts.heading !== false, (el) => el.child(this.heading(view.sort, t)))
      .when(view.list.length === 0 && !view.collapsed, (el) => el.child(this.emptyMessage(t)))
      .child(
        v_flex()
          .id("ag-list")
          .flex_1()
          .min_h(0)
          .px(view.collapsed ? 0 : 8)
          .overflow_y_scrollbar()
          .mode("always")
          .children(rows),
      )
      .when(view.collapsed, (el) => el.child(this.expandRow(t)));
  }

  // ── What to show ──────────────────────────────────────────────────────────

  // Everything one render needs: the agents in order, in their groups.
  readView() {
    const sort = sortOf();
    const all = terminals();
    const now = Date.now();
    const unordered = agents();
    this.listed = new Map(unordered.map((a) => [a.address, a.status]));
    this.track(unordered, now);
    this.migratePins(all);
    // A kept sub-agent (one with a pane) is in agents() too: where a tree shows
    // it, it gets no row of its own, unless it's pinned.
    const nested = new Set(unordered.flatMap((a) => this.tree(all, a.address).map((s) => s.t.address)));
    const shown = unordered.filter((a) => a.pinned || !nested.has(a.address));

    const byPriority = sort.id === "priority";
    const urgency = this.urgencies(shown, all);
    const ordered = byPriority ? this.byUrgency(shown, urgency) : shown;
    const pinned = ordered.filter((a) => a.pinned);
    const unpinned = ordered.filter((a) => !a.pinned);

    const allPanes = panes();
    const paneByTab = new Map();
    for (const tab of spaces().flatMap((s) => s.tabs)) {
      const p = lead(tab, allPanes);
      if (p) paneByTab.set(tab.id, p);
    }
    const tabCounts = new Map();
    for (const a of shown) tabCounts.set(a.tab, (tabCounts.get(a.tab) ?? 0) + 1);
    const label = agentLabel(paneByTab, tabCounts);
    const groupOf = grouping(sort.id, label);
    const rest = groupOf ? gatherGroups(unpinned, groupOf, sort.id) : unpinned;
    const list = [...pinned, ...rest];
    return {
      sort,
      count: shown.length,
      all,
      model: shown,
      now,
      byPriority,
      collapsed: narrow(),
      shown: focused()?.agent,
      list,
      label,
      groups: this.makeGroups(pinned, rest, groupOf, byPriority, urgency),
    };
  }

  // An agent's urgency is its own or its most urgent sub-agent's.
  urgencies(list, all) {
    const kids = (a) =>
      this.tree(all, a.address).map((s) => RANK[kidStatus(s.t, this.listed)] ?? 0);
    return new Map(list.map((a) => [a.address, Math.max(this.rank(a), ...kids(a))]));
  }

  byUrgency(list, urgency) {
    const rankOf = (a) => urgency.get(a.address);
    return [...list].sort(
      (x, y) => rankOf(y) - rankOf(x) || this.since(y) - this.since(x) || y.seq - x.seq,
    );
  }

  // Groups in list order: spaces (grouped) or priority sections. Agents of a
  // space are next to each other in agents(), so neighbours make a group.
  makeGroups(pinned, rest, groupOf, byPriority, urgency) {
    const groups = pinned.length
      ? [{ id: "pinned", label: "Pinned", status: null, members: pinned }]
      : [];
    for (const a of rest) {
      const rank = urgency.get(a.address) || RANK.idle;
      const group = groupOf ? groupOf(a) : { id: `sec-${rank}`, label: SECTION[rank] };
      if (groups.at(-1)?.id === group.id) groups.at(-1).members.push(a);
      else
        groups.push({ ...group, status: byPriority ? SECTION_STATUS[rank] : null, members: [a] });
    }
    return groups;
  }

  toggleFold(id, cx) {
    if (!this.folded.delete(id)) this.folded.add(id);
    cx.notify();
  }

  // ── Drawing ───────────────────────────────────────────────────────────────

  heading(sort, t) {
    return h_flex()
      .px(16)
      .h(41)
      .pt(14)
      .pb(5)
      .flex_none()
      .items_center()
      .justify_between()
      .child(div().text_size(TEXT.label).font_medium().text_color(t.dim).child("Agents"))
      .child(this.renderSortMenu(sort));
  }

  emptyMessage(t) {
    return div()
      .px(12)
      .text_size(TEXT.small)
      .text_color(t.dim)
      .child(
        "No agent status yet. Agents show up here when they report their status. Older versions and agents inside tmux may not.",
      );
  }

  // Under the compact rail, the way back to the full sidebar.
  expandRow(t) {
    return h_flex()
      .h(28)
      .items_center()
      .justify_center()
      .child(
        div()
          .id("collapse")
          .text_size(TEXT.body)
          .text_color(t.dim)
          .hover((s) => s.text_color(t.foreground))
          .on_click(toggleSidebar)
          .child("»"),
      );
  }

  groupRows(group, index, view, t) {
    const members = this.folded.has(group.id)
      ? []
      : group.members.flatMap((a, i) => this.agentWithSubs(a, i, view, t));
    return [this.groupHeader(group, index, view, t), ...members];
  }

  // Folded, a group's header also says its most urgent state.
  groupHeader(group, index, view, t) {
    const folded = this.folded.has(group.id);
    const top = group.members.reduce(
      (most, a) => ((RANK[a.status] ?? 0) > (RANK[most] ?? 0) ? a.status : most),
      null,
    );
    const showTop = folded && !view.byPriority && top && top !== "idle";
    return GroupHeader({
      id: group.id,
      label: group.label,
      count: group.members.length,
      labelColor: t[group.status],
      folded,
      divided: index > 0,
      action: showTop ? this.status(t, { status: top }, true) : null,
      onClick: (cx) => this.toggleFold(group.id, cx),
    });
  }

  workersForLead(a, view) {
    const allWorkers = shared("james.workers");
    if (!Array.isArray(allWorkers) || allWorkers.length === 0) return [];
    const activeWorkers = allWorkers.filter(
      (w) => w && w.workerKey && w.workerStatus !== "cleaned" && w.workerStatus !== "discarded",
    );
    if (activeWorkers.length === 0) return [];
    const leads = shared("james.leads") ?? {};
    const label = typeof view?.label === "function" ? view.label(a) : a.tab_name || a.title || "";
    const isLeadLabel = /^lead\s*[·:-]/i.test(label);
    const projects = shared("james.projects.v2")?.projects ?? [];
    const agentProj = projects.find(
      (p) => Array.isArray(p?.spaceIds) && p.spaceIds.includes(a.space),
    );
    const leadProjId = Object.keys(leads).find(
      (pid) => leads[pid]?.leadAddress && leads[pid].leadAddress === a.address,
    );
    const ownedProjId = leadProjId || (isLeadLabel ? agentProj?.id : null);
    return activeWorkers.filter((w) => {
      if (w.parentAddress && w.parentAddress === a.address) return true;
      if (ownedProjId && w.projectId === ownedProjId && !w.parentAddress) return true;
      return false;
    });
  }

  workerRankStatus(status) {
    const s = String(status || "").toLowerCase();
    if (s === "needs_input" || s === "stuck" || s === "failed" || s === "quarantined") return "blocked";
    if (s === "done" || s === "merged") return "done";
    if (s === "working" || s === "spawning") return "working";
    return "idle";
  }

  workerStatusColor(status, t) {
    const key = this.workerRankStatus(status);
    if (key === "blocked") return t.blocked ?? "#f14c4c";
    if (key === "done") return t.done ?? t.accent ?? t.foreground;
    if (key === "working") return t.working ?? t.accent ?? t.foreground;
    return t.muted ?? t.dim ?? t.foreground;
  }

  runWorkerDiff(wk) {
    if (!wk?.worktreePath) return;
    const base = wk.baseBranch || "HEAD~1";
    const diffCmd = `git -C ${JSON.stringify(wk.worktreePath)} status -sb; echo ""; git -C ${JSON.stringify(wk.worktreePath)} diff ${JSON.stringify(base)}...HEAD`;
    run("layout.select", { stack: "center-stage", child: "work" });
    run("tab.new", {
      name: `Diff · ${wk.branch || wk.workerKey}`.slice(0, 32),
      ...(wk.spaceId ? { space: wk.spaceId } : {}),
      folder: wk.worktreePath,
      argv: ["sh", "-c", `${diffCmd}; echo ""; exec "\${SHELL:-bash}"`],
    });
  }

  runWorkerMergeCleanup(wk, cx) {
    if (!wk?.workerKey) return;
    const jhBin = `${home()}/.local/bin/james-herdr`;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(jhBin, [
          "--agent",
          "agent",
          "merge-worker",
          wk.workerKey,
          "--cleanup",
        ]);
        const parsed = res?.stdout ? JSON.parse(res.stdout) : null;
        if (parsed?.ok) {
          notify({ title: "Worker merged & cleaned up", body: `${wk.branch || wk.workerKey}` });
        } else {
          const msg = parsed?.error?.message || res?.stderr || "Merge failed";
          notify({ title: "Merge blocked", body: String(msg).slice(0, 180) });
        }
      } catch (err) {
        notify({ title: "Merge failed", body: String(err?.message || err).slice(0, 180) });
      }
      spawnCx.notify();
    });
  }

  runWorkerDiscard(wk, cx) {
    if (!wk?.workerKey) return;
    if (this.confirmDiscardKey !== wk.workerKey) {
      this.confirmDiscardKey = wk.workerKey;
      cx.notify();
      cx.timer.after(5000, (timerCx) => {
        if (this.confirmDiscardKey === wk.workerKey) {
          this.confirmDiscardKey = null;
          timerCx.notify();
        }
      });
      return;
    }
    this.confirmDiscardKey = null;
    const jhBin = `${home()}/.local/bin/james-herdr`;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(jhBin, [
          "--agent",
          "agent",
          "discard-worker",
          wk.workerKey,
          "--confirm",
        ]);
        const parsed = res?.stdout ? JSON.parse(res.stdout) : null;
        if (res && res.code === 0 && parsed?.ok) {
          const bRef = parsed?.data?.backupRef;
          notify({
            title: "Worktree discarded",
            body: bRef ? `Backup saved at ${bRef}` : wk.worktreePath || wk.workerKey,
          });
        } else {
          const msg = parsed?.error?.message || res?.stderr || "Discard failed";
          notify({ title: "Discard blocked", body: String(msg).slice(0, 180) });
        }
      } catch (err) {
        notify({ title: "Discard failed", body: String(err?.message || err).slice(0, 180) });
      }
      spawnCx.notify();
    });
  }

  workerRow(t, wk) {
    const st = String(wk.workerStatus || "working");
    const stColor = this.workerStatusColor(st, t);
    const badgeBg = stColor.startsWith("#") && stColor.length === 7 ? `${stColor}22` : t.selected;
    const wtName = (wk.worktreePath || "").split("/").filter(Boolean).pop() || "";
    const actionBtn = (id, label, color, onClick) =>
      div()
        .id(id)
        .px(5)
        .py(1)
        .rounded(4)
        .border_1()
        .border_color(t.border)
        .bg(t.raised)
        .text_size(9.5)
        .font_weight(600)
        .text_color(color)
        .cursor_pointer()
        .hover((s) => s.bg(t.hover).border_color(color))
        .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
        .on_mouse_up("left", (_e, cx) => {
          cx.stop_propagation();
          onClick(cx);
        })
        .child(label);

    const liveAddr = wk.address || wk.paneAddress || "";
    return v_flex()
      .id(`wk-${wk.workerKey}`)
      .pl(28)
      .pr(8)
      .py(4)
      .gap(3)
      .rounded(7)
      .flex_none()
      .hover((s) => s.bg(t.hover))
      .when(Boolean(liveAddr), (el) =>
        el.cursor_pointer().on_click(() => {
          run("layout.select", { stack: "center-stage", child: "work" });
          run("pane.focus", { terminal: liveAddr });
        }),
      )
      .child(
        h_flex()
          .w_full()
          .min_w(0)
          .gap(5)
          .items_center()
          .child(div().size(6).rounded(3).flex_none().bg(stColor))
          .child(
            div()
              .flex_1()
              .min_w(0)
              .truncate()
              .text_size(11.5)
              .font_weight(600)
              .text_color(t.foreground)
              .child(wk.role ? `${wk.role} · ${wk.workerKey}` : wk.workerKey),
          )
          .child(
            div()
              .px(5)
              .py(1)
              .rounded(4)
              .bg(badgeBg)
              .text_size(9.5)
              .font_weight(600)
              .text_color(stColor)
              .child(st),
          ),
      )
      .child(
        h_flex()
          .w_full()
          .min_w(0)
          .gap(4)
          .items_center()
          .flex_wrap()
          .when(Boolean(wk.branch), (el) =>
            el.child(
              div()
                .px(5)
                .py(1)
                .rounded(4)
                .bg(t.selected)
                .text_size(9.5)
                .text_color(t.muted)
                .truncate()
                .child(wk.branch),
            ),
          )
          .when(Boolean(wtName), (el) =>
            el.child(
              div()
                .px(5)
                .py(1)
                .rounded(4)
                .border_1()
                .border_color(t.border)
                .text_size(9.5)
                .text_color(t.dim)
                .truncate()
                .child(wtName),
            ),
          ),
      )
      .child(
        h_flex()
          .w_full()
          .min_w(0)
          .gap(4)
          .items_center()
          .child(
            actionBtn(`wk-diff-${wk.workerKey}`, "View Diff", t.foreground, () =>
              this.runWorkerDiff(wk),
            ),
          )
          .child(
            actionBtn(`wk-merge-${wk.workerKey}`, "Merge & Cleanup", t.accent, (cx) =>
              this.runWorkerMergeCleanup(wk, cx),
            ),
          )
          .child(
            actionBtn(
              `wk-discard-${wk.workerKey}`,
              this.confirmDiscardKey === wk.workerKey ? "Confirm Discard?" : "Discard",
              t.blocked ?? "#f14c4c",
              (cx) => this.runWorkerDiscard(wk, cx),
            ),
          ),
      );
  }

  harnessSubagentsFor(a) {
    if (!a?.address) return [];
    if (!this.harnessSubsByAgent) this.harnessSubsByAgent = new Map();
    if (!this.harnessConvOwner) this.harnessConvOwner = new Map();
    if (!this.userToggledFold) this.userToggledFold = new Set();

    // Never attach parent subagents to a tab that was opened as a subagent session itself.
    const openMap = shared("james.openConversations") ?? {};
    const isOpenedSubagent = Object.values(openMap).some(
      (entry) =>
        entry?.isSubagent &&
        ((entry.tabId && entry.tabId === a.tab) || (entry.tabName && entry.tabName === a.tab_name)),
    );
    if (isOpenedSubagent) {
      this.harnessSubsByAgent.delete(a.address);
      return [];
    }

    const snap = shared("james.snapshot.subagents");
    if (a.focused && snap && typeof snap === "object") {
      const progKey = (a.program?.key ?? "").toLowerCase();
      const progName = (a.program?.name ?? "").toLowerCase();
      const snapHarness = (snap.harness ?? "").toLowerCase();
      const harnessMatches =
        !snapHarness ||
        progKey.includes(snapHarness) ||
        progName.includes(snapHarness) ||
        (snapHarness === "antigravity" && (progKey === "agy" || progName.includes("antigravity")));
      const items = Array.isArray(snap.items)
        ? snap.items.filter((it) => !it.kind || it.kind === "subagent")
        : [];
      const tabMatchesChild =
        Boolean(a.tab_name) &&
        items.some((it) => (it.role || it.title || "").slice(0, 36) === a.tab_name);
      const convId = snap.conversationId || "";
      const liveAddrs = new Set(agents().map((x) => x.address));
      const existingOwner = convId ? this.harnessConvOwner.get(convId) : null;
      const ownedByOther = existingOwner && existingOwner !== a.address && liveAddrs.has(existingOwner);

      if (harnessMatches && !tabMatchesChild && !ownedByOther) {
        if (items.length > 0) {
          if (convId) this.harnessConvOwner.set(convId, a.address);
          this.harnessSubsByAgent.set(a.address, items);
        } else {
          this.harnessSubsByAgent.delete(a.address);
        }
      }
    }
    return this.harnessSubsByAgent.get(a.address) ?? [];
  }

  openHarnessSubagent(item, parentAgent, cx) {
    const convId = item.conversationId || item.id;
    const harness = item.harness || "antigravity";
    const title = (item.role || item.title || item.typeName || "Subagent").slice(0, 36);
    if (!convId) {
      run("layout.select", { stack: "panel-body", child: "tasks" });
      run("layout.show", { id: "panel" });
      return;
    }

    // 1. If already open in a tab, focus it instead of opening a duplicate.
    const openMap = shared("james.openConversations") ?? {};
    const tracked = openMap[convId];
    const allSpaces = spaces();
    if (tracked) {
      const sp = allSpaces.find((s) => s.id === tracked.spaceId);
      const tb = sp?.tabs?.find((x) => !x.settled && (x.id === tracked.tabId || x.name === tracked.tabName));
      if (sp && tb) {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: sp.id });
        run("tab.select", { id: tb.id });
        return;
      }
    }

    // 2. Otherwise open the subagent's real conversation as a normal tab in the parent's project space.
    cx.spawn(async (spawnCx) => {
      try {
        const jhBin = `${home()}/.local/bin/james-herdr`;
        const res = await exec(jhBin, [
          "--agent",
          "harness",
          "conversations",
          "resume-cmd",
          convId,
          "--harness",
          harness,
        ]);
        const parsed = res?.code === 0 ? JSON.parse(res.stdout || "{}") : null;
        const spec = parsed?.ok ? parsed.data : null;
        if (!spec || !Array.isArray(spec.argv) || spec.argv.length === 0) {
          run("layout.select", { stack: "panel-body", child: "tasks" });
          run("layout.show", { id: "panel" });
          return;
        }
        const targetSpace =
          spaces().find((s) => s.id === parentAgent?.space) ??
          spaces().find((s) => s.active) ??
          spaces()[0];
        if (!targetSpace) return;
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: targetSpace.id });
        const beforeTabs = new Set((targetSpace.tabs ?? []).map((tb) => tb.id));
        run("tab.new", {
          space: targetSpace.id,
          name: title,
          focus: true,
          ...(spec.cwd ? { folder: spec.cwd } : {}),
          argv: spec.argv,
        });
        const curMap = shared("james.openConversations") ?? {};
        setShared("james.openConversations", {
          ...curMap,
          [convId]: { spaceId: targetSpace.id, tabName: title, cwd: spec.cwd || "", isSubagent: true, at: Date.now() },
        });
        // Focus the newly created tab once Herdr registers it.
        let attempts = 0;
        const focusNew = (timerCx) => {
          attempts++;
          const sp = spaces().find((s) => s.id === targetSpace.id);
          const created = sp?.tabs?.find((tb) => !beforeTabs.has(tb.id) && (tb.name === title || attempts >= 4));
          if (created) {
            run("tab.select", { id: created.id });
            const m = shared("james.openConversations") ?? {};
            setShared("james.openConversations", {
              ...m,
              [convId]: { ...(m[convId] ?? {}), spaceId: targetSpace.id, tabId: created.id, tabName: created.name, isSubagent: true, at: Date.now() },
            });
            return;
          }
          if (attempts < 15) timerCx.timer.after(100, focusNew);
        };
        spawnCx.timer.after(100, focusNew);
      } catch {
        run("layout.select", { stack: "panel-body", child: "tasks" });
        run("layout.show", { id: "panel" });
      }
    });
  }

  harnessSubRow(t, item, parentAgent, isLast) {
    const st = (item.status ?? "").toLowerCase();
    const isRunning = ["running", "active", "in_progress", "working", "scheduled"].includes(st);
    const isError = ["error", "failed", "killed", "cancelled"].includes(st);
    const title = item.role || item.title || item.typeName || "Subagent";
    const shortModel = (() => {
      const m = String(item.model ?? "");
      if (!m) return "";
      const hit = m.match(/(helium|neon|carbon|hydrogen|argon|flash|pro|sonnet|opus|haiku)/i);
      return hit ? hit[1][0].toUpperCase() + hit[1].slice(1).toLowerCase() : "";
    })();
    return h_flex()
      .id(`hsub-${parentAgent.address}-${item.id}`)
      .h(24)
      .pl(12)
      .pr(8)
      .gap(6)
      .rounded(0)
      .flex_none()
      .items_center()
      .cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .tooltip(`Open "${title}" as a live session`)
      .on_click((_e, cx) => {
        cx.stop_propagation();
        this.openHarnessSubagent(item, parentAgent, cx);
      })
      .child(Rail(isLast ? "└" : "├"))
      .child(
        h_flex()
          .w(14)
          .flex_none()
          .items_center()
          .justify_center()
          .child(
            isRunning
              ? svg("mods/better-sidebar/icons/spinner.svg")
                  .size(11)
                  .flex_none()
                  .text_color(t.working ?? t.accent)
                  .when(shared("james.reducedMotion") !== true, (el) => el.spin(900))
              : div()
                  .size(6)
                  .rounded(3)
                  .flex_none()
                  .bg(isError ? (t.blocked ?? "#f14c4c") : (t.done ?? t.ansi2 ?? t.accent)),
          ),
      )
      .child(
        div()
          .flex_1()
          .min_w(0)
          .truncate()
          .text_size(TEXT.small)
          .text_color(isRunning ? t.foreground : t.muted)
          .child(title),
      )
      .when(Boolean(shortModel), (el) =>
        el.child(
          div()
            .flex_none()
            .text_size(TEXT.caption)
            .text_color(t.dim)
            .child(shortModel),
        ),
      );
  }

  agentWithSubs(a, i, view, t) {
    if (view.collapsed) return [this.railRow(a, i, t)];
    const subs = this.tree(view.all, a.address);
    const workers = this.workersForLead(a, view);
    const harnessSubs = this.harnessSubagentsFor(a);
    // Keep completed harness subagents collapsed by default unless any is running or user toggled.
    if (harnessSubs.length > 0 && subs.length === 0 && workers.length === 0 && !this.userToggledFold?.has(a.address)) {
      const anyRunning = harnessSubs.some((it) =>
        ["running", "active", "in_progress", "working", "scheduled"].includes((it.status ?? "").toLowerCase()),
      );
      if (anyRunning) this.folded.delete(a.address);
      else this.folded.add(a.address);
    }
    const row = this.agentRow(a, subs, view, t, workers, harnessSubs);
    const out = [row];
    if (this.replyFor === a.address) out.push(this.replyRow(t, a.address, false));
    if (this.folded.has(a.address)) return out;
    for (const s of subs) {
      out.push(this.subRow(t, s, view.shown, view.byPriority));
      if (this.replyFor === s.t.address) out.push(this.replyRow(t, s.t.address, true));
    }
    for (let idx = 0; idx < harnessSubs.length; idx++) {
      const isLast = idx === harnessSubs.length - 1 && workers.length === 0;
      out.push(this.harnessSubRow(t, harnessSubs[idx], a, isLast));
    }
    for (const wk of workers) out.push(this.workerRow(t, wk));
    return out;
  }

  railRow(a, i, t) {
    return h_flex()
      .id(`ag-${a.address}`)
      .h(26)
      .px(8)
      .flex_none()
      .items_center()
      .gap(4)
      .hover((s) => s.bg(t.hover))
      .on_click(() => {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("pane.focus", { pane: a.pane });
      })
      .child(
        div()
          .flex_1()
          .min_w(0)
          .whitespace_nowrap()
          .text_right()
          .text_color(t.muted)
          .child(String(i + 1)),
      )
      .child(
        h_flex()
          .w(14)
          .flex_none()
          .items_center()
          .justify_center()
          .child(this.status(t, a, true)),
      );
  }

  agentRow(a, subs, view, t, workers = [], harnessSubs = []) {
    const pic = icon(a.program, 16, t.foreground);
    const hovered = this.hovered === a.address;
    const when = this.since(a);
    const hasChildren = subs.length > 0 || workers.length > 0 || harnessSubs.length > 0;
    const derived = this.derivedStateOf(a, view);
    const acts = view.sessionActions;
    const sp = acts?.prefs;
    const isPinned = Boolean(sp?.pinned?.includes(a.address) || a.pinned);
    const snoozeUntil = Number(sp?.snoozed?.[a.address]) || 0;
    const isSnoozed = snoozeUntil > view.now;
    const menuOpen = this.menuFor === a.address;
    // An agent on another machine (`vps/t7`) says which.
    const machine = a.address.includes("/") ? a.address.split("/")[0] : null;
    return h_flex()
      .id(`ag-${a.address}`)
      .px(8)
      .h(30)
      .flex_none()
      .rounded(0)
      .items_center()
      .gap(7)
      .when(a.focused, (el) => el.bg(t.selected))
      .cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .on_hover((on, cx) => {
        if (on) this.hovered = a.address;
        else if (hovered) this.hovered = null;
        cx.notify();
      })
      .on_mouse_down("right", (_e, cx) => {
        if (!acts) return;
        cx.stop_propagation();
        this.menuFor = menuOpen ? null : a.address;
        cx.notify();
      })
      .on_click((_e, cx) => {
        acts?.onFocusSession?.(a.address, cx);
        run("layout.select", { stack: "center-stage", child: "work" });
        run("pane.focus", { pane: a.pane });
      })
      .when(Boolean(pic), (el) => el.child(this.agentIcon(a, pic, hasChildren)))
      .child(this.agentName(a, view, t, derived))
      .when(Boolean(machine) && !view.narrowMeta, (el) =>
        el.child(div().text_size(TEXT.badge).text_color(t.dim).child(machine)),
      )
      .when(isPinned && !hovered && !menuOpen, (el) =>
        el.child(Icon("pin", 11).text_color(t.accent).tooltip("Pinned")),
      )
      .when(isSnoozed && !hovered && !menuOpen, (el) =>
        el.child(
          Icon("clock", 11)
            .text_color(t.dim)
            .tooltip(`Snoozed until ${new Date(snoozeUntil).toLocaleString()}`),
        ),
      )
      .when(hasChildren, (el) => el.child(this.foldButton(a, subs, t, workers, harnessSubs)))
      .when((hovered || menuOpen) && Boolean(acts), (el) =>
        el.child(this.sessionMenu(a, view, t)),
      )
      .when(hovered && !acts, (el) => el.child(this.pinButton(a, t)))
      .when(!hovered && !menuOpen && !view.narrowMeta && Boolean(when), (el) =>
        el.child(
          div()
            .flex_none()
            .text_size(TEXT.caption)
            .text_color(t.dim)
            .child(duration(view.now - when)),
        ),
      )
      .when(derived !== SESSION_STATES.IDLE, (el) =>
        el.child(
          h_flex()
            .w(16)
            .flex_none()
            .items_center()
            .justify_center()
            .child(
              this.status(
                t,
                a,
                view.nested || (view.byPriority && !a.pinned),
                (cx) => this.openReply(a.address, cx),
                derived,
              ),
            ),
        ),
      );
  }

  sessionMenu(a, view, t) {
    const acts = view.sessionActions;
    const sp = acts?.prefs;
    const id = a.address;
    const isPinned = Boolean(sp?.pinned?.includes(id));
    const isSettled = Boolean(sp?.settled?.[id]);
    const snoozeUntil = Number(sp?.snoozed?.[id]) || 0;
    const isSnoozed = snoozeUntil > view.now;
    const isUnread = Boolean(sp?.unread?.[id]);
    const open = this.menuFor === id;
    const close = (cx) => {
      this.menuFor = null;
      this.hovered = null;
      cx.notify();
    };
    const trigger = div()
      .id(`ag-menu-btn-${id}`)
      .size(20)
      .flex_none()
      .rounded(4)
      .flex()
      .items_center()
      .justify_center()
      .text_size(TEXT.small)
      .text_color(open ? t.foreground : t.dim)
      .when(open, (el) => el.bg(t.selected))
      .cursor_pointer()
      .tooltip("Session actions")
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => {
        cx.stop_propagation();
        this.menuFor = open ? null : id;
        cx.notify();
      })
      .child("⋯");

    const items = [
      MenuOption({
        id: `sm-pin-${id}`,
        icon: isPinned ? "pin-off" : "pin",
        label: isPinned ? "Unpin" : "Pin to project",
        selected: false,
        onClick: (cx) => {
          acts.onTogglePin(id, cx);
          close(cx);
        },
      }),
      MenuOption({
        id: `sm-settle-${id}`,
        icon: "check",
        label: isSettled ? "Unsettle" : "Settle",
        selected: false,
        onClick: (cx) => {
          if (isSettled) acts.onUnsettle(id, cx);
          else acts.onSettle(id, this.rowName(a, view.label(a)), cx);
          close(cx);
        },
      }),
      MenuOption({
        id: `sm-unread-${id}`,
        icon: "tag",
        label: isUnread ? "Mark read" : "Mark unread",
        selected: false,
        onClick: (cx) => {
          if (isUnread) acts.onMarkRead(id, cx);
          else acts.onMarkUnread(id, cx);
          close(cx);
        },
      }),
      MenuLabel("Snooze"),
      ...(isSnoozed
        ? [
            MenuOption({
              id: `sm-snooze-clear-${id}`,
              icon: "clock",
              label: "Clear snooze",
              selected: true,
              onClick: (cx) => {
                acts.onClearSnooze(id, cx);
                close(cx);
              },
            }),
          ]
        : [
            MenuOption({
              id: `sm-snooze-1h-${id}`,
              icon: "clock",
              label: "1 hour",
              selected: false,
              onClick: (cx) => {
                acts.onSnooze(id, "1h", cx);
                close(cx);
              },
            }),
            MenuOption({
              id: `sm-snooze-tom-${id}`,
              icon: "clock",
              label: "Tomorrow 9:00",
              selected: false,
              onClick: (cx) => {
                acts.onSnooze(id, "tomorrow_9", cx);
                close(cx);
              },
            }),
            MenuOption({
              id: `sm-snooze-mon-${id}`,
              icon: "clock",
              label: "Next Monday 9:00",
              selected: false,
              onClick: (cx) => {
                acts.onSnooze(id, "next_monday_9", cx);
                close(cx);
              },
            }),
          ]),
      MenuLabel("Session"),
      ...(a.tab
        ? [
            MenuOption({
              id: `sm-rename-${id}`,
              icon: "sliders",
              label: "Rename",
              selected: false,
              onClick: (cx) => {
                run("tab.rename", { id: a.tab });
                close(cx);
              },
            }),
          ]
        : []),
      MenuOption({
        id: `sm-new-${id}`,
        icon: "plus",
        label: "New session in project",
        selected: false,
        onClick: (cx) => {
          acts.onNewInProject(a.space, cx);
          close(cx);
        },
      }),
    ];

    return Menu({
      id: `ag-session-menu-${id}`,
      open,
      focus: this.menuFocus,
      width: 210,
      onOpenChange: (next, cx) => {
        this.menuFor = next ? id : null;
        cx.notify();
      },
      trigger,
      children: items,
    });
  }

  // A tab with no agent, under its space in the lists view: its program and its name.
  tabRow(w, tab, lit, t) {
    const all = panes();
    const l = lead(tab, all);
    // The tab's title, as Herdr's tab bar shows it.
    const name = tab.name;
    const prog = l?.program?.name;
    // A mod's pane runs no program, but any of them may publish its own icon in
    // shared("pane-heads"), as a file tab does, else the mod may publish one, as Better Tabs reads them.
    const mods = all.filter((p) => p.tab === tab.id && p.mod);
    const heads = shared("pane-heads") ?? {};
    const head = heads[mods.find((p) => heads[p.pane]?.icon)?.pane];
    const pub = head
      ? { icon: head.icon, tint: !head.color }
      : { icon: shared("mod-icons")?.[mods[0]?.mod], tint: true };
    const pic = icon(l?.program, 16, t.dim) ?? icon(pub, 16, t.dim);
    return h_flex()
      .id(`tab-${tab.id}`)
      .px(8)
      .h(30)
      .flex_none()
      .rounded(0)
      .items_center()
      .gap(9)
      .when(lit, (el) => el.bg(t.selected))
      .cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .on_click(() => {
        run("layout.select", { stack: "center-stage", child: "work" });
        run("space.select", { id: w.id });
        run("tab.select", { id: tab.id });
      })
      .child(pic ?? div().w(16).flex_none())
      .child(
        h_flex()
          .flex_1()
          .min_w(0)
          .gap(5)
          .items_center()
          .child(div().min_w(0).truncate().text_color(lit ? t.foreground : t.muted).child(name)),
      );
  }

  // The program, quietly after a row's name under its space.
  programName(prog, t) {
    return div().flex_1().min_w(0).truncate().text_size(TEXT.caption).text_color(t.dim).child(prog);
  }

  // With sub-agents or delegated workers, clicking the icon folds them.
  agentIcon(a, pic, hasChildren) {
    return div()
      .id(`agent-fold-${a.address}`)
      .when(Boolean(hasChildren), (el) =>
        el.on_click((_e, cx) => {
          cx.stop_propagation();
          this.toggleFold(a.address, cx);
        }),
      )
      .child(pic);
  }

  // What a row is called: its tab's title, as Herdr's tab bar shows it, or with
  // `agent_name: "title"` the terminal's live title, what the agent says it's doing.
  // Either falls back to the other. The icon says which agent it is.
  rowName(a, label) {
    const tab = a.tab_name || label;
    return this.nameBy === "title" ? clean(a.title) || tab : tab;
  }

  // The row's name, then quietly its space; nested under its space's row, its program.
  agentName(a, view, t, derivedState = null) {
    const label = view.label(a);
    const namesSpace = !view.nested;
    const name = this.rowName(a, label);
    const prog = a.program?.name;
    const st = derivedState ?? this.derivedStateOf(a, view);
    const meta = stateMeta(st);
    const idle = st === SESSION_STATES.IDLE && !a.focused;
    return h_flex()
      .flex_1()
      .min_w(0)
      .gap(5)
      .items_center()
      .child(
        div()
          .min_w(0)
          .max_w(namesSpace ? 140 : 200)
          .truncate()
          .when(meta.unreadWeight, (el) => el.font_semibold())
          .text_color(idle ? t.muted : t.foreground)
          .child(name),
      )
      // The space, quietly after the name in the flat Agents view.
      .when(namesSpace && Boolean(a.space_name), (el) =>
        el.child(div().flex_1().min_w(0).truncate().text_size(TEXT.caption).text_color(t.dim).child(a.space_name)),
      );
  }

  // The fold chevron; folded, the count too, colored by the most urgent one.
  foldButton(a, subs, t, workers = [], harnessSubs = []) {
    const subList = Array.isArray(subs) ? subs : [];
    const workerList = Array.isArray(workers) ? workers : [];
    const hList = Array.isArray(harnessSubs) ? harnessSubs : [];
    const statuses = [
      ...subList.map((s) => kidStatus(s.t, this.listed)),
      ...workerList.map((w) => this.workerRankStatus(w.workerStatus)),
      ...hList.map((it) => {
        const st = (it.status ?? "").toLowerCase();
        if (["error", "failed"].includes(st)) return "blocked";
        if (["running", "active", "in_progress", "working", "scheduled"].includes(st)) return "working";
        return "done";
      }),
    ];
    const top = statuses.reduce((m, s) => ((RANK[s] ?? 0) > (RANK[m] ?? 0) ? s : m), null);
    const count = subList.length + workerList.length + hList.length || (typeof subs?.length === "number" ? subs.length : 0);
    const open = !this.folded.has(a.address);
    return div()
      .id(`fold-${a.address}`)
      .h(18)
      .px(4)
      .gap(3)
      .flex()
      .items_center()
      .rounded(0)
      .text_size(TEXT.caption)
      .text_color(open ? t.dim : (t[top] ?? t.dim))
      .cursor_pointer()
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .on_click((_e, cx) => {
        cx.stop_propagation();
        if (!this.userToggledFold) this.userToggledFold = new Set();
        this.userToggledFold.add(a.address);
        this.toggleFold(a.address, cx);
      })
      .child(Icon(`chevron-${open ? "down" : "right"}`, 11))
      .when(!open, (el) => el.child(String(count)));
  }

  pinButton(a, t) {
    const pinned = a.pinned;
    return div()
      .id(`pin-${a.address}`)
      .flex_none()
      .p(2)
      .rounded(4)
      .text_color(t.dim)
      .cursor_pointer()
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .tooltip(pinned ? "Unpin" : "Pin to the top")
      .on_click((_e, cx) => {
        cx.stop_propagation();
        run("terminal.pin", { terminal: a.address, pinned: !pinned });
        // The row moves away from under the pointer, and no hover-out comes.
        this.hovered = null;
        cx.notify();
      })
      .child(Icon(pinned ? "pin-off" : "pin", 13));
  }
}
