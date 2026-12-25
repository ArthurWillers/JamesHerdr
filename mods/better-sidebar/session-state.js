// Single owner of session/worker state derivation, conflict detection, and
// "Needs you" inbox ordering. Pure JS (no Herdr imports) so unit tests exercise
// every rule directly.

export const SESSION_STATES = Object.freeze({
  AWAITING_APPROVAL: "awaiting_approval",
  ERROR: "error",
  AWAITING_INPUT: "awaiting_input",
  READY: "ready",
  WORKING: "working",
  IDLE: "idle",
});

// Higher number = higher priority in "Needs you".
export const NEEDS_YOU_PRIORITY = Object.freeze({
  awaiting_approval: 4,
  error: 3,
  awaiting_input: 2,
  ready: 1,
});

// Used only to break ties when two conflicting sources have the exact same timestamp.
const STATE_URGENCY = Object.freeze({
  awaiting_approval: 6,
  error: 5,
  awaiting_input: 4,
  ready: 3,
  working: 2,
  idle: 1,
});

const APPROVAL_RE = /\b(approv\w*|permiss\w*|confirm\w*|allow|consent|authorize)\b/i;

export function normalizeRawStatus(source, rawStatus, { detail = "", seen = false, forceUnread = false } = {}) {
  const s = String(rawStatus ?? "").trim().toLowerCase();
  const src = String(source ?? "agent").trim().toLowerCase();

  if (src === "worker") {
    if (s === "failed" || s === "stuck" || s === "quarantined" || s === "error" || s === "dead") {
      return SESSION_STATES.ERROR;
    }
    if (s === "awaiting_approval" || s === "approval" || s === "permission") {
      return SESSION_STATES.AWAITING_APPROVAL;
    }
    if (s === "needs_input" || s === "blocked" || s === "waiting" || s === "awaiting_input") {
      return APPROVAL_RE.test(detail) ? SESSION_STATES.AWAITING_APPROVAL : SESSION_STATES.AWAITING_INPUT;
    }
    if (s === "working" || s === "spawning" || s === "running") {
      return SESSION_STATES.WORKING;
    }
    if (s === "done" || s === "ready") {
      return seen && !forceUnread ? SESSION_STATES.IDLE : SESSION_STATES.READY;
    }
    return SESSION_STATES.IDLE;
  }

  // agent, subagent, harness
  if (s === "awaiting_approval" || s === "approval" || s === "permission") {
    return SESSION_STATES.AWAITING_APPROVAL;
  }
  if (s === "error" || s === "failed" || s === "crashed" || s === "dead" || s === "stuck" || s === "quarantined") {
    return SESSION_STATES.ERROR;
  }
  if (s === "blocked" || s === "needs_input" || s === "awaiting_input" || s === "waiting_input") {
    return APPROVAL_RE.test(detail) ? SESSION_STATES.AWAITING_APPROVAL : SESSION_STATES.AWAITING_INPUT;
  }
  if (s === "working" || s === "running" || s === "thinking" || s === "busy" || s === "spawning") {
    return SESSION_STATES.WORKING;
  }
  if (s === "done" || s === "completed") {
    return seen && !forceUnread ? SESSION_STATES.IDLE : SESSION_STATES.READY;
  }
  return forceUnread ? SESSION_STATES.READY : SESSION_STATES.IDLE;
}

/**
 * Derive one canonical state from one or more source readings.
 * When two sources disagree, the most recent `updatedAt` wins (ties break by
 * urgency) and `conflict` is populated so callers never lose disagreements silently.
 */
export function deriveSessionState(readings, opts = {}) {
  const list = (Array.isArray(readings) ? readings : [])
    .filter((r) => r && r.rawStatus !== undefined && r.rawStatus !== null)
    .map((r) => {
      const updatedAt = Number(r.updatedAt) || 0;
      const since = Number(r.since) || updatedAt;
      const state = normalizeRawStatus(r.source, r.rawStatus, {
        detail: r.detail ?? opts.detail ?? "",
        seen: Boolean(r.seen ?? opts.seen),
        forceUnread: Boolean(r.forceUnread ?? opts.forceUnread),
      });
      return {
        source: String(r.source || "agent"),
        rawStatus: String(r.rawStatus),
        state,
        updatedAt,
        since,
      };
    });

  if (list.length === 0) {
    const fallback = opts.forceUnread ? SESSION_STATES.READY : SESSION_STATES.IDLE;
    return { state: fallback, since: 0, source: "none", conflict: null };
  }

  const distinctStates = new Set(list.map((r) => r.state));
  const sorted = [...list].sort(
    (a, b) =>
      b.updatedAt - a.updatedAt ||
      (STATE_URGENCY[b.state] ?? 0) - (STATE_URGENCY[a.state] ?? 0),
  );
  const winner = sorted[0];

  if (distinctStates.size <= 1) {
    return {
      state: winner.state,
      since: winner.since,
      source: winner.source,
      conflict: null,
    };
  }

  const others = sorted.slice(1).filter((r) => r.state !== winner.state);
  const topOther = others[0];
  const reason = winner.updatedAt !== topOther.updatedAt ? "timestamp" : "urgency_tiebreak";

  return {
    state: winner.state,
    since: winner.since,
    source: winner.source,
    conflict: {
      winner: {
        source: winner.source,
        state: winner.state,
        rawStatus: winner.rawStatus,
        updatedAt: winner.updatedAt,
      },
      others: others.map((o) => ({
        source: o.source,
        state: o.state,
        rawStatus: o.rawStatus,
        updatedAt: o.updatedAt,
      })),
      reason,
    },
  };
}

export function isNeedsYouState(state) {
  return Boolean(NEEDS_YOU_PRIORITY[state]);
}

export function breaksSnooze(state) {
  return state === SESSION_STATES.AWAITING_APPROVAL || state === SESSION_STATES.ERROR;
}

/**
 * Filter & sort entries for the top "Needs you" section:
 *   awaiting_approval > error > awaiting_input > ready
 * Within each state, longest waiting first (smallest `since` timestamp).
 */
export function buildNeedsYouItems(entries, { now = Date.now(), snoozedUntil = {} } = {}) {
  if (!Array.isArray(entries) || entries.length === 0) return [];
  const snoozeMap = snoozedUntil && typeof snoozedUntil === "object" ? snoozedUntil : {};
  return entries
    .filter((e) => {
      if (!e || !isNeedsYouState(e.state)) return false;
      const until = Number(snoozeMap[e.id]) || 0;
      if (until > now && !breaksSnooze(e.state)) return false;
      return true;
    })
    .sort((a, b) => {
      const pDiff = (NEEDS_YOU_PRIORITY[b.state] ?? 0) - (NEEDS_YOU_PRIORITY[a.state] ?? 0);
      if (pDiff !== 0) return pDiff;
      const aSince = Number(a.since) > 0 ? Number(a.since) : now;
      const bSince = Number(b.since) > 0 ? Number(b.since) : now;
      if (aSince !== bSince) return aSince - bSince;
      return String(a.id || "").localeCompare(String(b.id || ""));
    });
}

export function stateMeta(state) {
  switch (state) {
    case SESSION_STATES.AWAITING_APPROVAL:
      return {
        label: "Approval needed",
        shortLabel: "Approve",
        glyph: "!",
        prominent: true,
        animated: false,
        unreadWeight: true,
      };
    case SESSION_STATES.ERROR:
      return {
        label: "Error",
        shortLabel: "Error",
        glyph: "×",
        prominent: true,
        animated: false,
        unreadWeight: true,
      };
    case SESSION_STATES.AWAITING_INPUT:
      return {
        label: "Waiting for input",
        shortLabel: "Input",
        glyph: "?",
        prominent: true,
        animated: false,
        unreadWeight: true,
      };
    case SESSION_STATES.READY:
      return {
        label: "Ready",
        shortLabel: "Ready",
        glyph: "●",
        prominent: false,
        animated: false,
        unreadWeight: true,
      };
    case SESSION_STATES.WORKING:
      return {
        label: "Working",
        shortLabel: "Working",
        glyph: "spinner",
        prominent: false,
        animated: true,
        unreadWeight: false,
      };
    default:
      return {
        label: "Idle",
        shortLabel: "",
        glyph: null,
        prominent: false,
        animated: false,
        unreadWeight: false,
      };
  }
}

export function stateColor(t, state) {
  if (!t) return "#888888";
  switch (state) {
    case SESSION_STATES.AWAITING_APPROVAL:
      return t.blocked ?? "#e5a00d";
    case SESSION_STATES.ERROR:
      return t.error ?? t.ansi1 ?? "#f14c4c";
    case SESSION_STATES.AWAITING_INPUT:
      return t.blocked ?? "#e5a00d";
    case SESSION_STATES.READY:
      return t.done ?? t.accent ?? t.foreground;
    case SESSION_STATES.WORKING:
      return t.working ?? t.accent ?? t.foreground;
    default:
      return t.dim ?? t.muted ?? t.foreground;
  }
}

export function formatRelativeWait(ms) {
  const n = Math.max(0, Number(ms) || 0);
  const mins = Math.floor(n / 60000);
  if (mins < 1) return "<1m";
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h`;
  return `${Math.floor(hrs / 24)}d`;
}

/**
 * Compact status summary for a collapsed project header, e.g.
 * "1 error · 2 working" or "1 waiting". Empty string when all idle.
 */
export function summarizeProjectStates(entries) {
  if (!Array.isArray(entries) || entries.length === 0) return "";
  let approval = 0;
  let error = 0;
  let input = 0;
  let ready = 0;
  let working = 0;
  for (const e of entries) {
    const st = e?.state;
    if (st === SESSION_STATES.AWAITING_APPROVAL) approval++;
    else if (st === SESSION_STATES.ERROR) error++;
    else if (st === SESSION_STATES.AWAITING_INPUT) input++;
    else if (st === SESSION_STATES.READY) ready++;
    else if (st === SESSION_STATES.WORKING) working++;
  }
  const parts = [];
  if (approval > 0) parts.push(`${approval} approval`);
  if (error > 0) parts.push(`${error} error`);
  if (input > 0) parts.push(`${input} waiting`);
  if (working > 0) parts.push(`${working} working`);
  if (ready > 0 && parts.length < 2) parts.push(`${ready} ready`);
  return parts.slice(0, 2).join(" · ");
}
