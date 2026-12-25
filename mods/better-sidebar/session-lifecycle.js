// Pure lifecycle rules for sidebar sessions: pin (within project), settle
// (archive with auto-unsettle on new activity), snooze (with urgent break),
// unread tracking, and collapsible "Working (N)" grouping.

import { SESSION_STATES, breaksSnooze, isNeedsYouState } from "./session-state.js";

export const DEFAULT_AUTO_SETTLE_DAYS = 3;
const DAY_MS = 86400000;

export function defaultSessionPrefs() {
  return {
    pinned: [],
    settled: {},
    snoozed: {},
    unread: {},
    seenAt: {},
  };
}

export function normalizeSessionPrefs(raw) {
  const src = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  return {
    pinned: Array.isArray(src.pinned) ? [...new Set(src.pinned.filter((x) => typeof x === "string" && x))] : [],
    settled: src.settled && typeof src.settled === "object" && !Array.isArray(src.settled) ? { ...src.settled } : {},
    snoozed: src.snoozed && typeof src.snoozed === "object" && !Array.isArray(src.snoozed) ? { ...src.snoozed } : {},
    unread: src.unread && typeof src.unread === "object" && !Array.isArray(src.unread) ? { ...src.unread } : {},
    seenAt: src.seenAt && typeof src.seenAt === "object" && !Array.isArray(src.seenAt) ? { ...src.seenAt } : {},
  };
}

export function togglePin(prefs, id) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  const idx = p.pinned.indexOf(id);
  if (idx >= 0) {
    p.pinned.splice(idx, 1);
  } else {
    p.pinned.push(id);
    // Pinning an archived session brings it back to active view.
    delete p.settled[id];
  }
  return p;
}

export function settleSession(prefs, id, { now = Date.now(), reason = "manual" } = {}) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  p.settled[id] = { at: now, reason };
  delete p.unread[id];
  delete p.snoozed[id];
  const pinIdx = p.pinned.indexOf(id);
  if (pinIdx >= 0) p.pinned.splice(pinIdx, 1);
  return p;
}

export function unsettleSession(prefs, id) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  delete p.settled[id];
  return p;
}

export function computeSnoozeTarget(preset, now = Date.now()) {
  const d = new Date(now);
  if (preset === "1h") {
    return now + 3600000;
  }
  if (preset === "tomorrow_9") {
    const next = new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1, 9, 0, 0, 0);
    return next.getTime();
  }
  if (preset === "next_monday_9") {
    const day = d.getDay(); // 0=Sun..6=Sat
    const daysUntilMonday = day === 0 ? 1 : 8 - day;
    const next = new Date(d.getFullYear(), d.getMonth(), d.getDate() + daysUntilMonday, 9, 0, 0, 0);
    return next.getTime();
  }
  return now + 3600000;
}

export function snoozeSession(prefs, id, untilMs) {
  const p = normalizeSessionPrefs(prefs);
  if (!id || !untilMs) return p;
  p.snoozed[id] = Number(untilMs);
  return p;
}

export function clearSnooze(prefs, id) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  delete p.snoozed[id];
  return p;
}

export function markUnread(prefs, id) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  p.unread[id] = true;
  delete p.settled[id];
  return p;
}

export function markRead(prefs, id, now = Date.now()) {
  const p = normalizeSessionPrefs(prefs);
  if (!id) return p;
  delete p.unread[id];
  p.seenAt[id] = now;
  return p;
}

/**
 * Single pure pass reconciling automatic lifecycle rules:
 * 1. Opening/focusing a session clears unread and stamps seenAt.
 * 2. New activity on a settled session auto-unsettles it and marks unread.
 * 3. Merged/closed/discarded workers auto-settle.
 * 4. Idle unpinned unfocused sessions older than autoSettleDays auto-settle.
 * 5. Expired snoozes or urgent states (approval/error) clear snooze immediately.
 * 6. Unfocused sessions with fresh needs-you activity become unread.
 */
export function reconcileSessionLifecycle(
  rawPrefs,
  sessions,
  { now = Date.now(), autoSettleDays = DEFAULT_AUTO_SETTLE_DAYS, focusedId = null } = {},
) {
  const p = normalizeSessionPrefs(rawPrefs);
  let changed = false;

  // 1. Focused session is seen -> clear unread.
  if (focusedId) {
    if (p.unread[focusedId]) {
      delete p.unread[focusedId];
      changed = true;
    }
    if ((p.seenAt[focusedId] || 0) < now - 1000) {
      p.seenAt[focusedId] = now;
      // Don't force disk write just for seenAt heartbeat unless something else changed.
    }
  }

  const pinSet = new Set(p.pinned);
  const autoCutoff = autoSettleDays > 0 ? autoSettleDays * DAY_MS : 0;

  for (const s of Array.isArray(sessions) ? sessions : []) {
    if (!s?.id) continue;
    const id = s.id;
    const st = s.state;
    const isFocused = Boolean(s.focused || (focusedId && focusedId === id));
    const activityAt = Number(s.since) || 0;
    const settledRec = p.settled[id];
    const workerRaw = String(s.workerStatus || "").toLowerCase();

    // 2. New activity auto-unsettles and marks unread (unless focused).
    if (settledRec) {
      const hasLiveWork =
        st === SESSION_STATES.WORKING ||
        st === SESSION_STATES.AWAITING_APPROVAL ||
        st === SESSION_STATES.AWAITING_INPUT ||
        st === SESSION_STATES.ERROR ||
        (st === SESSION_STATES.READY && activityAt > (settledRec.at || 0));
      if (hasLiveWork) {
        delete p.settled[id];
        if (!isFocused) p.unread[id] = true;
        changed = true;
      }
    }

    // 3. Merged/closed/discarded workers auto-settle.
    if (
      !p.settled[id] &&
      s.kind === "worker" &&
      (workerRaw === "merged" || workerRaw === "cleaned" || workerRaw === "discarded")
    ) {
      p.settled[id] = { at: now, reason: "worker_closed" };
      delete p.unread[id];
      delete p.snoozed[id];
      changed = true;
    }

    // 4. Auto-settle idle unfocused unpinned sessions after inactivity window.
    if (
      autoCutoff > 0 &&
      !p.settled[id] &&
      !isFocused &&
      !pinSet.has(id) &&
      st === SESSION_STATES.IDLE &&
      activityAt > 0 &&
      now - activityAt >= autoCutoff
    ) {
      p.settled[id] = { at: now, reason: "auto" };
      delete p.unread[id];
      changed = true;
    }

    // 5. Snooze expiry or urgent break (approval / error).
    const snoozeUntil = Number(p.snoozed[id]) || 0;
    if (snoozeUntil > 0 && (snoozeUntil <= now || breaksSnooze(st))) {
      delete p.snoozed[id];
      changed = true;
    }

    // 6. Unfocused session with fresh needs-you state -> mark unread.
    if (
      !isFocused &&
      !p.settled[id] &&
      isNeedsYouState(st) &&
      activityAt > (p.seenAt[id] || 0) &&
      !p.unread[id]
    ) {
      p.unread[id] = true;
      changed = true;
    }
  }

  return { prefs: p, changed };
}

/**
 * Partition a project's sessions into pinned, active, workingCollapsed, and settled.
 */
export function partitionProjectSessions(
  sessions,
  rawPrefs,
  { collapseWorking = true, focusedId = null } = {},
) {
  const p = normalizeSessionPrefs(rawPrefs);
  const pinOrder = new Map(p.pinned.map((id, i) => [id, i]));

  const pinned = [];
  const active = [];
  const workingCollapsed = [];
  const settled = [];

  for (const s of Array.isArray(sessions) ? sessions : []) {
    if (!s?.id) continue;
    const isFocused = Boolean(s.focused || (focusedId && focusedId === s.id));
    if (p.settled[s.id]) {
      settled.push(s);
    } else if (pinOrder.has(s.id)) {
      pinned.push(s);
    } else if (collapseWorking && s.state === SESSION_STATES.WORKING && !isFocused) {
      workingCollapsed.push(s);
    } else {
      active.push(s);
    }
  }

  pinned.sort((a, b) => (pinOrder.get(a.id) ?? 0) - (pinOrder.get(b.id) ?? 0));
  return { pinned, active, workingCollapsed, settled };
}
