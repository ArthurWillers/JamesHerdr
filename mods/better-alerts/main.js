// Better Alerts: a system notification when an agent needs you, or finishes while you aren't
// looking at it, saying what it asked or how its reply began. Clicking one opens that agent and
// brings Herdr forward. On Linux it hands the notification to notify-send; on macOS to its own
// HerdrAlerts.app, or osascript until that's built. It draws nothing, so a layout runs it as an
// empty floating block, and it never runs a program from render.
import { View, div } from "gpui-kit";
import { agents, appHome, checking, exec, focused, hc, notify as appNotify, setBadge, setShared, shared, terminals, window } from "herdr";
import { loadSettings } from "./settings.js";
import { alert, escapeMarkup } from "./words.js";

// Preferences a person may change in the installed mod.json under `settings`.
const DEFAULT_SETTINGS = { alerts: { blocked: true, done: true, harness: true } };

const BUSY = new Set(["working", "blocked"]);
const CHECK_MS = 500;
const LONG_TURN_MS = 15000;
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

function formatHarnessLabel(id) {
  if (!id) return "Agent";
  const k = String(id).toLowerCase();
  return HARNESS_NAMES[k] ?? (k.charAt(0).toUpperCase() + k.slice(1));
}

function formatDuration(ms) {
  const s = Math.max(1, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem ? `${m}m ${rem}s` : `${m}m`;
}
// How much of an agent's screen and history is read for its question or reply.
const SCREEN_LINES = 80;

// Linux. Detached, with its output closed, so exec answers at once and a click still works
// after exec's 30-second limit.
const DETACH = `setsid -f sh -c "$1" sh "$2" "$3" "$4" "$5" "$6" >/dev/null 2>&1 </dev/null`;

// $1 the title, $2 the body, $3 the agent.focus arguments, $4 optional urgency, $5 optional raw text to copy on click.
// Hyprland 0.56's Lua config takes only the first focus form, older Hyprland only the second.
const SCRIPT = `
u="$4"
[ -n "$u" ] || u=normal
if [ -n "$5" ]; then
  action=$(notify-send -a Herdr -i herdr-app -u "$u" -A default="Copy error" -- "$1" "$2")
  [ "$action" = default ] || exit 0
  if command -v wl-copy >/dev/null 2>&1; then
    printf '%s' "$5" | wl-copy
  elif command -v xclip >/dev/null 2>&1; then
    printf '%s' "$5" | xclip -selection clipboard
  elif command -v xsel >/dev/null 2>&1; then
    printf '%s' "$5" | xsel --clipboard --input
  fi
  exit 0
fi
action=$(notify-send -a Herdr -i herdr-app -u "$u" -A default=Open -- "$1" "$2")
[ "$action" = default ] || exit 0
if [ -n "$3" ]; then
  herdr-app do agent.focus "$3"
fi
command -v hyprctl >/dev/null || exit 0
hyprctl dispatch 'hl.dsp.focus({ window = "class:^(herdr-app)$" })' >/dev/null 2>&1 ||
  hyprctl dispatch focuswindow 'class:^(herdr-app)$' >/dev/null 2>&1
`;

// macOS. $1 HerdrAlerts.app, $2 the title, $3 the tab, $4 the message, $5 the agent.focus
// arguments. open returns once the app is launched, and macOS lets only an app it launched ask
// to post. Without the app, osascript posts the same words, with no icon and no click.
const MAC_SCRIPT = `
herdr=$(command -v herdr-app || true)
[ -d "$1" ] && exec open -g -n "$1" --args post "$2" "$3" "$4" "$5" "$herdr"
exec osascript -e 'on run argv' -e 'display notification (item 3 of argv) with title (item 1 of argv) subtitle (item 2 of argv)' -e 'end run' "$2" "$3" "$4"
`;

// You're looking at an agent when Herdr is the active window and its tab is the shown one.
function looking(agent) {
  if (!window()?.active) return false;
  return focused()?.tab === agent.tab;
}

class BetterAlerts extends View {
  init(_props, cx) {
    if (checking()) return;
    this.settings = DEFAULT_SETTINGS;
    this.warned = false;
    this.platform = window()?.platform;
    if (this.platform !== "linux" && this.platform !== "macos") return;
    const current = agents();
    this.seen = new Map(current.map((a) => [a.address, a.status]));
    this.harnessByConv = new Map();
    this.updateBadge(current, new Set(terminals().filter((t) => t?.parent).map((t) => t.address)));
    this.helper = `${appHome()}/mods/better-alerts/bin/HerdrAlerts.app`;
    cx.spawn(async (cx) => {
      const { settings, problems } = await loadSettings("better-alerts", DEFAULT_SETTINGS);
      this.settings = settings;
      for (const problem of problems) console.warn(`better-alerts mod.json settings: ${problem}`);
      cx.notify();
    });
    // Consumed reactively in render(cx): Herdr re-renders mods on shared(), agents(), and terminals() changes.
  }

  // Posts for each agent whose status changed since the last look, including a new agent's
  // first one. Agents already there when it starts count as seen, and a sub-agent posts
  // nothing, since its parent speaks for it.
  check() {
    const current = agents();
    const subAgents = new Set(terminals().filter((t) => t?.parent).map((t) => t.address));
    this.updateBadge(current, subAgents);
    const live = new Set();
    for (const a of current) {
      live.add(a.address);
      const before = this.seen.get(a.address);
      this.seen.set(a.address, a.status);
      if (before === a.status || subAgents.has(a.address)) continue;
      // Treat working/blocked -> idle as "done" too, since focused tabs in Herdr
      // can flip straight to idle even when the user switched to another OS window.
      const effectiveStatus = a.status === "idle" && BUSY.has(before) ? "done" : a.status;
      if (!this.settings.alerts[effectiveStatus]) continue;
      if (effectiveStatus === "done" && !BUSY.has(before)) continue;
      this.post({ ...a, status: effectiveStatus }, effectiveStatus === "done");
    }
    for (const address of this.seen.keys()) if (!live.has(address)) this.seen.delete(address);
    this.checkHarnessStatus();
    this.checkQueue();
  }

  checkHarnessStatus() {
    if (!this.settings?.alerts?.harness) return;
    const st = shared("james.harness.status");
    if (!st || !st.conversationId || st.status === "none") return;

    const cid = String(st.conversationId);
    const now = Date.now();
    const cur = {
      status: st.status ?? "idle",
      needsApproval: Boolean(st.needsApproval),
      activeSubagents: Number(st.activeSubagents) || 0,
      activeWorkflows: Number(st.activeWorkflows) || 0,
      activeTasks: Number(st.activeTasks) || 0,
      runningSince: st.status === "running" ? now : 0,
    };

    const prev = this.harnessByConv.get(cid);
    if (!prev) {
      this.harnessByConv.set(cid, cur);
      return;
    }

    if (cur.status === "running") {
      cur.runningSince = prev.runningSince > 0 ? prev.runningSince : now;
    } else {
      cur.runningSince = 0;
    }
    this.harnessByConv.set(cid, cur);

    const hLabel = formatHarnessLabel(st.harness);
    const sessionTitle = st.title || st.projectName || st.spaceName || "";

    // 1. Approval / feedback needed
    if (!prev.needsApproval && cur.needsApproval) {
      this.postHarnessAlert({
        title: `${hLabel} · Approval needed`,
        body: st.approvalReason || sessionTitle || "Session is waiting for your input.",
        level: "warning",
        openTasks: true,
      });
      return;
    }

    // 2. Session error
    if (prev.status !== "error" && cur.status === "error") {
      this.postHarnessAlert({
        title: `${hLabel} · Session error`,
        body: sessionTitle || "An error occurred in the active session.",
        level: "error",
        openTasks: true,
      });
      return;
    }

    // 3. Subagents / workflows / background tasks finished
    const finishedKinds = [];
    if (prev.activeSubagents > 0 && cur.activeSubagents === 0) {
      finishedKinds.push(prev.activeSubagents === 1 ? "Subagent" : "Subagents");
    }
    if (prev.activeWorkflows > 0 && cur.activeWorkflows === 0) {
      finishedKinds.push(prev.activeWorkflows === 1 ? "Workflow" : "Workflows");
    }
    if (prev.activeTasks > 0 && cur.activeTasks === 0) {
      finishedKinds.push(prev.activeTasks === 1 ? "Background task" : "Background tasks");
    }
    if (finishedKinds.length > 0) {
      this.postHarnessAlert({
        title: `${hLabel} · ${finishedKinds.join(" & ")} finished`,
        body: sessionTitle || "Open Subagents & Tasks to review output.",
        level: "success",
        openTasks: true,
      });
    }

    // 4. Long turn completed
    if (prev.status === "running" && (cur.status === "idle" || cur.status === "done") && prev.runningSince > 0) {
      const elapsed = now - prev.runningSince;
      if (elapsed >= LONG_TURN_MS) {
        const dur = formatDuration(elapsed);
        this.postHarnessAlert({
          title: `${hLabel} · Turn finished (${dur})`,
          body: sessionTitle || "Agent is ready for your next instruction.",
          level: "success",
          openTasks: true,
        });
      }
    }
  }

  async postHarnessAlert({ title, body, level = "info", openTasks = false }) {
    const activeHere = this.platform === "linux" ? await this.isHerdrFocusedOnLinux() : Boolean(window()?.active);
    if (activeHere) {
      appNotify({
        title,
        body,
        level,
        action: openTasks ? { name: "layout.select", args: { stack: "panel-body", child: "tasks" } } : undefined,
      });
      return;
    }
    await this.postCustom({ title, body, level });
  }

  checkQueue() {
    const queue = shared("better-alerts.queue");
    if (!Array.isArray(queue) || queue.length === 0) return;
    setShared("better-alerts.queue", []);
    for (const item of queue) {
      if (item?.title || item?.body) this.postCustom(item);
    }
  }

  updateBadge(current, subAgents) {
    if (this.platform !== "macos") return;
    const blocked = current.filter((a) => a.status === "blocked" && !subAgents.has(a.address)).length;
    const badge = blocked ? String(blocked) : null;
    if (badge === this.badge) return;
    this.badge = badge;
    setBadge(badge);
  }

  // The agent's screen and recent history, or nothing when it can't be read.
  async screen(address) {
    try {
      const read = await hc(["read", address, "--lines", String(SCREEN_LINES)]);
      return read?.code === 0 ? read.stdout : "";
    } catch {
      return "";
    }
  }

  async isHerdrFocusedOnLinux() {
    try {
      const res = await exec("sh", [
        "-c",
        'command -v hyprctl >/dev/null 2>&1 || exit 2; hyprctl activewindow -j 2>/dev/null',
      ]);
      if (res.code === 0 && res.stdout?.trim()) {
        const win = JSON.parse(res.stdout);
        const cls = String(win?.class ?? win?.initialClass ?? "").toLowerCase();
        return cls === "herdr-app" || cls.includes("herdr");
      }
    } catch {}
    return Boolean(window()?.active);
  }

  async post(agent, checkLooking = false) {
    if (checkLooking) {
      const activeHere = this.platform === "linux" ? await this.isHerdrFocusedOnLinux() : Boolean(window()?.active);
      if (activeHere) return;
    }
    const said = alert(agent, await this.screen(agent.address));
    const body = said.body || (agent.status === "blocked" ? "Waiting for your input." : "Finished.");
    const target = JSON.stringify({ terminal: agent.address });
    const args = this.platform === "macos"
      ? ["-c", MAC_SCRIPT, "sh", this.helper, said.title, said.tab, said.message || body, target]
      : ["-c", DETACH, "sh", SCRIPT, said.title, escapeMarkup(body), target, "normal", ""];
    try {
      await exec("sh", args);
    } catch (error) {
      if (this.warned) return;
      this.warned = true;
      console.warn(`better-alerts: couldn't post a notification: ${error}`);
    }
  }

  async postCustom({ title = "Herdr", body = "", level = "info" }) {
    const urgency = level === "error" ? "critical" : "normal";
    const copyText = level === "error" ? (body ? `${title}: ${body}` : String(title)) : "";
    const args = this.platform === "macos"
      ? ["-c", MAC_SCRIPT, "sh", this.helper, String(title), "", String(body), ""]
      : ["-c", DETACH, "sh", SCRIPT, String(title), escapeMarkup(String(body)), "", urgency, copyText];
    try {
      await exec("sh", args);
    } catch (error) {
      if (this.warned) return;
      this.warned = true;
      console.warn(`better-alerts: couldn't post a notification: ${error}`);
    }
  }

  render(cx) {
    if (!checking() && (this.platform === "linux" || this.platform === "macos")) {
      cx.timer.after(0, () => this.check());
    }
    return div();
  }
}

export default BetterAlerts;
