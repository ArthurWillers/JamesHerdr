import { View, div, svg } from "gpui-kit";
import { h_flex } from "gpui-base";
import {
  spaces,
  agents,
  panes,
  focused,
  theme,
  run,
  window,
  keys,
  shared,
  home,
  exec,
  readTextFile,
  checking,
  notify as appNotify,
  setShared,
} from "herdr";
import { tr } from "./i18n.js";

const JH_BIN = () => `${home()}/.local/bin/james-herdr`;
const POLL_MS = 5000;
const CHECKPOINT_RATE_LIMIT_MS = 60_000;

function slugifySpace(name) {
  const s = String(name || "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return s || "space";
}

const HARNESS_NAMES = {
  antigravity: "Antigravity",
  claude: "Claude",
  codex: "Codex",
  opencode: "OpenCode",
  gemini: "Gemini",
  cursor: "Cursor",
  pi: "Pi",
  kimi: "Kimi",
  qwen: "Qwen",
};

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

function formatHarnessName(id) {
  if (!id) return "";
  const k = String(id).toLowerCase();
  return HARNESS_NAMES[k] ?? (k.charAt(0).toUpperCase() + k.slice(1));
}

function normalizeHarnessId(app) {
  if (!app) return "";
  const k = String(app).toLowerCase().trim();
  if (!k) return "";
  if (k === "agy" || k === "antigravity-cli") return "antigravity";
  if (k === "claude-code" || k === "claude_code") return "claude";
  if (k === "open-code" || k === "open_code") return "opencode";
  if (HARNESS_NAMES[k]) return k;
  return "";
}

function formatModelBadge(model) {
  if (!model) return "";
  const raw = String(model).trim();
  const effortMap = { low: "Low", medium: "Med", high: "High", xhigh: "XHigh", max: "Max" };
  const parts = raw.split("-").filter(Boolean);
  let effort = "";
  if (parts.length > 2 && effortMap[parts[parts.length - 1].toLowerCase()]) {
    effort = effortMap[parts.pop().toLowerCase()];
  }
  const nice = parts
    .map((p) => {
      const low = p.toLowerCase();
      if (low === "gpt") return "GPT";
      if (low === "o1" || low === "o3" || low === "o4") return low;
      if (/^\d+(\.\d+)?$/.test(p)) return p;
      return p.charAt(0).toUpperCase() + p.slice(1);
    })
    .join(" ");
  const out = effort ? `${nice} · ${effort}` : nice;
  if (out.length <= 34) return out;
  // Keep the effort/variant suffix visible: trim the model name instead.
  const room = 34 - (effort ? effort.length + 3 : 0);
  const trimmed = nice.length > room ? `${nice.slice(0, Math.max(1, room - 1))}…` : nice;
  return effort ? `${trimmed} · ${effort}` : trimmed;
}

function formatTokens(n) {
  const num = Number(n) || 0;
  if (num >= 1_000_000) return `${(num / 1_000_000).toFixed(1)}M`;
  if (num >= 1_000) return `${(num / 1_000).toFixed(1)}k`;
  return String(num);
}

function turnStateMeta(st, t) {
  if (st.needsApproval) {
    return {
      label: tr("status.state_approval"),
      dot: t.blocked,
      text: t.blocked,
      active: true,
    };
  }
  switch (st.status) {
    case "running":
      return {
        label: tr("status.state_running"),
        dot: t.working ?? t.accent,
        text: t.foreground,
        active: true,
      };
    case "cancelling":
      return {
        label: tr("status.state_cancelling"),
        dot: t.working ?? t.accent,
        text: t.muted,
        active: true,
      };
    case "error":
      return {
        label: tr("status.state_error"),
        dot: t.blocked,
        text: t.blocked,
        active: false,
      };
    default:
      return {
        label: tr("status.state_idle"),
        dot: t.done ?? t.dim,
        text: t.muted,
        active: false,
      };
  }
}

function buildWorkSummary(st) {
  const activeParts = [];
  if (st.activeSubagents > 0) {
    activeParts.push(`${st.activeSubagents} ${st.activeSubagents === 1 ? "subagent" : "subagents"}`);
  }
  if (st.activeWorkflows > 0) {
    activeParts.push(`${st.activeWorkflows} ${st.activeWorkflows === 1 ? "workflow" : "workflows"}`);
  }
  if (st.activeTasks > 0) {
    activeParts.push(`${st.activeTasks} ${st.activeTasks === 1 ? "task" : "tasks"}`);
  }
  if (activeParts.length > 0) {
    return { text: activeParts.join(" · "), active: true };
  }
  const passiveParts = [];
  if (st.totalSubagents > 0) {
    passiveParts.push(`${st.totalSubagents} ${st.totalSubagents === 1 ? "sub" : "subs"}`);
  }
  if (st.totalWorkflows > 0) {
    passiveParts.push(`${st.totalWorkflows} wf`);
  }
  if (st.totalTasks > 0) {
    passiveParts.push(`${st.totalTasks} ${st.totalTasks === 1 ? "task" : "tasks"}`);
  }
  if (st.activeSchedules > 0) {
    passiveParts.push(`${st.activeSchedules} ${st.activeSchedules === 1 ? "cron" : "crons"}`);
  }
  if (passiveParts.length > 0) {
    return { text: passiveParts.join(" · "), active: false };
  }
  return null;
}

export default class WorkspaceStatus extends View {
  init(_props, cx) {
    this.copied = false;
    this.harnessStatus = shared("james.harness.status") ?? null;
    this.snapshotRev = "";
    this.inFlight = false;
    this.pendingRefresh = false;
    this.lastSpaceKey = "";
    this.checkpointsEnabled = true;
    this.modSettingsMtime = "";
    this.prevAgentStates = new Map();
    this.lastCheckpointBySpace = new Map();
    this.lastTerminalBySpace = new Map();
    if (checking()) return;
    for (const a of agents()) {
      this.prevAgentStates.set(this.agentKey(a), a.status || "");
    }
    this.loadCheckpointSetting(cx);
    cx.spawn(async () => {
      try {
        await exec(JH_BIN(), ["--agent", "reconcile"]);
      } catch {
        // Best-effort startup reconciliation never blocks the status bar.
      }
    });
    this.refreshSnapshot(cx);
    cx.timer.every(POLL_MS, (timerCx) => {
      // Herdr exposes window()?.visible instead of isWindowAwake().
      if (window()?.visible === false) return;
      this.loadCheckpointSetting(timerCx);
      this.checkAgentCheckpoints(timerCx);
      this.refreshSnapshot(timerCx);
    });
  }

  agentKey(a) {
    return a?.pane || a?.address || `${a?.space ?? ""}:${a?.name ?? a?.app ?? ""}`;
  }

  loadCheckpointSetting(cx) {
    cx.spawn(async () => {
      try {
        const path = `${home()}/.local/share/james-herdr/mod-settings.json`;
        const st = await exec("stat", ["-c", "%Y", path]).catch(() => ({ code: 1, stdout: "" }));
        const mtime = st.code === 0 ? String(st.stdout ?? "").trim() : "";
        if (!mtime) {
          this.modSettingsMtime = "";
          this.checkpointsEnabled = true;
          return;
        }
        if (mtime === this.modSettingsMtime) return;
        this.modSettingsMtime = mtime;
        const raw = await readTextFile(path);
        const ov = JSON.parse(raw ?? "{}")?.["james-status"];
        if (typeof ov?.checkpoints === "boolean") {
          this.checkpointsEnabled = ov.checkpoints;
        } else {
          this.checkpointsEnabled = true;
        }
      } catch {
        // Default stays enabled when override file is missing or unreadable.
      }
    });
  }

  checkAgentCheckpoints(cx) {
    const list = agents();
    const allSpaces = spaces();
    const seen = new Set();
    const now = Date.now();
    for (const a of list) {
      const key = this.agentKey(a);
      seen.add(key);
      const prev = this.prevAgentStates.get(key);
      const curr = a.status || "";
      this.prevAgentStates.set(key, curr);
      if (!this.checkpointsEnabled) continue;
      const wasActive = prev === "working" || prev === "blocked";
      const isFinished = curr === "idle" || curr === "done";
      if (!wasActive || !isFinished) continue;
      const space = allSpaces.find((s) => s.id === a.space);
      if (!space || space.machine) continue;
      const folder = a.cwd || space.folder;
      if (!folder) continue;
      const lastAt = this.lastCheckpointBySpace.get(space.id) ?? 0;
      if (now - lastAt < CHECKPOINT_RATE_LIMIT_MS) continue;
      this.lastCheckpointBySpace.set(space.id, now);
      const id = `${slugifySpace(space.name)}-${Math.floor(now / 1000)}`;
      cx.spawn(async () => {
        try {
          await exec(JH_BIN(), ["--agent", "checkpoint", "capture", "--repo", folder, "--id", id]);
        } catch {
          // Non-git repos or transient errors fail silently.
        }
      });
    }
    for (const key of this.prevAgentStates.keys()) {
      if (!seen.has(key)) this.prevAgentStates.delete(key);
    }
  }

  activeProjectForSpace(space) {
    const projects = shared("james.projects.v2")?.projects ?? [];
    if (!space?.id) return null;
    return projects.find((p) => (p.spaceIds ?? []).includes(space.id)) ?? null;
  }

  resolveActiveTarget(space) {
    const foc = focused();
    const allPanes = panes();
    const focPane = foc?.pane ? allPanes.find((p) => p.pane === foc.pane) : null;
    const direct = normalizeHarnessId(foc?.agent ?? focPane?.app);
    const cwd = foc?.cwd || focPane?.cwd || space?.folder || "";
    // The focused terminal (address) identifies which agent session to show
    // when a space holds two agents of the same harness in the same folder.
    let terminal = foc?.terminal || focPane?.terminal || "";
    if (terminal && space?.id) this.lastTerminalBySpace.set(space.id, terminal);
    if (direct) return { harness: direct, cwd, terminal };
    if (space?.id) {
      const lastTerminal = this.lastTerminalBySpace.get(space.id) || "";
      const spaceAgent =
        agents().find((a) => a.space === space.id && lastTerminal && a.address === lastTerminal && normalizeHarnessId(a.app)) ||
        agents().find((a) => a.space === space.id && normalizeHarnessId(a.app));
      if (spaceAgent) {
        return { harness: normalizeHarnessId(spaceAgent.app), cwd, terminal: spaceAgent.address || lastTerminal };
      }
    }
    return { harness: "", cwd, terminal };
  }

  targetKeyForSpace(space) {
    const proj = this.activeProjectForSpace(space);
    const { harness, cwd, terminal } = this.resolveActiveTarget(space);
    return `${space?.machine || ""}:${space?.id ?? ""}:${proj?.id ?? ""}:${harness}:${cwd}:${terminal}`;
  }

  refreshSnapshot(cx) {
    if (this.inFlight) return;
    const space = spaces().find((s) => s.active);
    const machine = space?.machine || "";
    const proj = this.activeProjectForSpace(space);
    const { harness, cwd, terminal } = this.resolveActiveTarget(space);
    const reqKey = this.targetKeyForSpace(space);
    if (reqKey !== this.lastSpaceKey) {
      this.snapshotRev = "";
    }
    const args = ["--agent"];
    if (machine) {
      args.push("--on", machine);
    }
    args.push("snapshot");
    if (this.snapshotRev) {
      args.push("--since", this.snapshotRev);
    }
    if (harness) {
      args.push("--harness", harness);
    }
    if (terminal) {
      args.push("--terminal", terminal);
    }
    if (proj?.id) {
      args.push("--project", proj.id);
    }
    if (cwd) {
      args.push("--cwd", cwd);
    }
    this.inFlight = true;
    this.lastSpaceKey = reqKey;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(JH_BIN(), args);
        if (res && res.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          const d = parsed?.ok ? parsed.data : null;
          if (!d || d.unchanged === true) return;
          this.snapshotRev = d.rev || "";
          const snap = d.harness
            ? {
                ...d.harness,
                spaceId: space?.id ?? "",
                spaceName: space?.name ?? "",
                folder: cwd,
                projectName: proj?.name ?? "",
                fetchedAt: Date.now(),
              }
            : null;
          this.harnessStatus = snap;
          setShared("james.harness.status", snap);
          setShared("james.snapshot.harness", snap);
          if (d.subagents) setShared("james.snapshot.subagents", d.subagents);
          if (d.artifacts) setShared("james.snapshot.artifacts", d.artifacts);
          if (Array.isArray(d.conversations)) {
            setShared("james.snapshot.conversations", d.conversations);
            setShared("james.conversations.cache", d.conversations);
          }
          if (Array.isArray(d.workers)) {
            setShared("james.snapshot.workers", d.workers);
          }
          if (Array.isArray(d.delegations)) {
            setShared("james.snapshot.delegations", d.delegations);
          }
          setShared("james.snapshot.lead", d.lead ?? null);
          setShared("james.snapshot.workerMeta", {
            progressTails: d.progressTails ?? {},
            ports: d.ports ?? {},
          });
          if (d.tokens !== undefined) {
            setShared("james.snapshot.tokens", d.tokens ?? null);
          }
          if (d.aiMemory !== undefined) {
            setShared("james.snapshot.aiMemory", d.aiMemory ?? null);
            setShared("james.aiMemoryAvailable", Boolean(d.aiMemory?.installed));
            setShared("james.aiMemoryRunning", Boolean(d.aiMemory?.running));
          }
          spawnCx.notify();
        } else if (machine) {
          this.harnessStatus = null;
          setShared("james.harness.status", null);
          setShared("james.snapshot.harness", null);
          setShared("james.snapshot.tokens", null);
          spawnCx.notify();
        }
      } catch {
        // Ignore transient CLI errors
      } finally {
        this.inFlight = false;
        const nextSpace = spaces().find((s) => s.active);
        if (nextSpace && !nextSpace.machine && this.targetKeyForSpace(nextSpace) !== this.lastSpaceKey) {
          this.refreshSnapshot(spawnCx);
        }
      }
    });
  }

  openTasksPanel() {
    run("layout.select", { stack: "panel-body", child: "tasks" });
    run("layout.show", { id: "panel" });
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
    const proj = this.activeProjectForSpace(space);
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

  render(cx) {
    const t = theme();
    const space = spaces().find((s) => s.active);
    if (!checking() && space && !space.machine && this.targetKeyForSpace(space) !== this.lastSpaceKey && !this.pendingRefresh && !this.inFlight) {
      this.pendingRefresh = true;
      cx.timer.after(10, (timerCx) => {
        this.pendingRefresh = false;
        this.refreshSnapshot(timerCx);
      });
    }
    const list = agents();
    const needs = list.filter((a) => a.status === "blocked").length;
    const st = this.harnessStatus;
    const hasHarness = Boolean(st && st.status && st.status !== "none");
    const stateMeta = hasHarness ? turnStateMeta(st, t) : null;
    const work = hasHarness ? buildWorkSummary(st) : null;
    const hasTokens = hasHarness && ((st.inputTokens ?? 0) > 0 || (st.outputTokens ?? 0) > 0);
    const workerPorts = Object.entries(shared("james.snapshot.workerMeta")?.ports ?? {}).filter(
      ([, p]) => p && Number(p.start) > 0 && Number(p.end) >= Number(p.start),
    );
    const portsLabel =
      workerPorts.length === 1
        ? `ports ${workerPorts[0][1].start}-${workerPorts[0][1].end}`
        : `${workerPorts.length} ports`;
    const portsTooltip =
      workerPorts.length > 0
        ? [
            "Active worker port blocks",
            ...workerPorts.map(([wk, p]) => `${wk}: ${p.start}-${p.end}`),
            "Click to open Subagents & Tasks",
          ].join("\n")
        : "";
    const contextUsed = hasHarness ? Number(st.contextUsedTokens) || 0 : 0;
    const contextWindow = hasHarness ? Number(st.contextWindowTokens) || 0 : 0;
    const contextPct =
      contextWindow > 0 && contextUsed > 0
        ? Math.min(100, Math.round(Number(st.contextPercent) || (contextUsed / contextWindow) * 100))
        : null;
    const hasContext = hasHarness && contextUsed > 0;
    const contextColor =
      contextPct === null
        ? t.dim
        : contextPct >= 92
          ? t.blocked
          : contextPct >= 80
            ? (t.working ?? t.accent)
            : t.dim;
    const contextLabel = hasContext ? `ctx ${formatTokens(contextUsed)}` : "";
    const contextTooltip = hasContext
      ? contextWindow > 0
        ? `Context: ${contextUsed.toLocaleString()} / ${contextWindow.toLocaleString()} (${((contextUsed / contextWindow) * 100).toFixed(1)}%)`
        : `Context: ${contextUsed.toLocaleString()} tokens`
      : "";

    const statusTooltip = hasHarness
      ? [
          `${formatHarnessName(st.harness)} · ${stateMeta.label}`,
          st.title ? `Session: ${st.title}` : "",
          st.approvalReason ? `Action: ${st.approvalReason}` : "",
          "Click to open Subagents & Tasks",
        ]
          .filter(Boolean)
          .join("\n")
      : "";

    const modelTooltip = hasHarness && st.model
      ? [
          `Model: ${st.model}`,
          st.title ? `Session: ${st.title}` : "",
          hasTokens
            ? `Tokens: ${st.inputTokens ?? 0} in · ${st.outputTokens ?? 0} out` +
              (st.cacheReadTokens ? ` · ${st.cacheReadTokens} cache` : "")
            : "",
        ]
          .filter(Boolean)
          .join("\n")
      : "";

    const tokenTooltip = hasTokens
      ? `Input: ${(st.inputTokens ?? 0).toLocaleString()} · Output: ${(st.outputTokens ?? 0).toLocaleString()}` +
        (st.cacheReadTokens ? ` · Cache read: ${st.cacheReadTokens.toLocaleString()}` : "")
      : "";

    const label = (icon, text) =>
      h_flex()
        .gap(6)
        .items_center()
        .child(svg(`mods/workspace-chrome/${icon}.svg`).size(13))
        .child(text);

    return h_flex()
      .size_full()
      .px(14)
      .gap(12)
      .items_center()
      .bg(t.chrome)
      .border_t(1)
      .border_color(t.border)
      .text_size(11.8)
      .text_color(t.muted)
      .child(label(space?.machine ? "server" : "monitor", space?.machine ?? tr("sb.this_computer")))
      .when(Boolean(space?.branch), (el) => el.child(label("branch", space.branch)))
      .child(
        h_flex()
          .gap(6)
          .items_center()
          .child(div().size(6).rounded(3).bg(needs > 0 ? t.blocked : t.dim))
          .child(tr(list.length === 1 ? "status.agent" : "status.agents", { count: list.length }))
          .when(needs > 0, (el) => el.child(div().text_color(t.blocked).child(tr("status.needs_you", { count: needs }))))
      )
      .when(hasHarness, (el) =>
        el
          .child(div().w(1).h(12).bg(t.border))
          .child(
            h_flex()
              .id("status-harness-state")
              .gap(6)
              .px(7)
              .py(2)
              .rounded(4)
              .items_center()
              .cursor_pointer()
              .when(stateMeta.active, (d) => d.bg(t.raised))
              .hover((s) => s.bg(t.hover))
              .tooltip(statusTooltip)
              .on_click(() => this.openTasksPanel())
              .child(div().size(6).rounded(3).bg(stateMeta.dot))
              .child(
                div()
                  .text_size(11.2)
                  .font_weight(stateMeta.active ? 600 : 400)
                  .text_color(stateMeta.text)
                  .child(`${formatHarnessName(st.harness)} · ${stateMeta.label}`)
              )
          )
          .when(Boolean(st.model), (inner) =>
            inner.child(
              div()
                .id("status-model-badge")
                .px(7)
                .py(2)
                .rounded(4)
                .bg(t.raised)
                .border_1()
                .border_color(t.border)
                .text_size(11)
                .text_color(t.foreground)
                .cursor_pointer()
                .hover((s) => s.bg(t.hover))
                .tooltip(modelTooltip)
                .on_click(() => this.openTasksPanel())
                .child(formatModelBadge(st.model))
            )
          )
          .when(Boolean(work), (inner) =>
            inner.child(
              h_flex()
                .id("status-work-count")
                .gap(5)
                .px(7)
                .py(2)
                .rounded(4)
                .items_center()
                .cursor_pointer()
                .when(work.active, (d) => d.bg(t.raised))
                .hover((s) => s.bg(t.hover))
                .tooltip("Open Subagents & Tasks panel")
                .on_click(() => this.openTasksPanel())
                .child(div().size(5).rounded(3).bg(work.active ? (t.working ?? t.accent) : t.dim))
                .child(
                  div()
                    .text_size(11)
                    .font_weight(work.active ? 600 : 400)
                    .text_color(work.active ? (t.working ?? t.accent) : t.muted)
                    .child(work.text)
                )
            )
          )
          .when(hasContext, (inner) =>
            inner.child(
              div()
                .id("status-context")
                .text_size(10.8)
                .text_color(contextColor)
                .tooltip(contextTooltip)
                .child(contextLabel)
            )
          )
          .when(hasTokens, (inner) =>
            inner.child(
              div()
                .id("status-tokens")
                .text_size(10.8)
                .text_color(t.dim)
                .tooltip(tokenTooltip)
                .child(`${formatTokens(st.inputTokens)}↑ ${formatTokens(st.outputTokens)}↓`)
            )
          )
      )
      .when(workerPorts.length > 0, (el) =>
        el.child(
          h_flex()
            .id("status-worker-ports")
            .gap(5)
            .px(6)
            .py(1.5)
            .rounded(4)
            .items_center()
            .cursor_pointer()
            .bg(t.raised)
            .border_1()
            .border_color(t.border)
            .hover((s) => s.bg(t.hover))
            .tooltip(portsTooltip)
            .on_click(() => this.openTasksPanel())
            .child(div().size(5).rounded(3).bg(t.accent))
            .child(div().text_size(10.8).text_color(t.muted).child(portsLabel))
        )
      )
      .child(div().flex_1().min_w(8))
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
      .child(
        div()
          .id("palette")
          .cursor_pointer()
          .text_color(t.dim)
          .hover((s) => s.text_color(t.foreground))
          .on_click(() => run("app.palette"))
          .child(this.hint())
      );
  }
}
