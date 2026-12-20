// Pure helpers for keyboard region cycling, MRU space switching, closed-space
// history, and the 5-second undo stack shared across JamesHerdr mods.

export const UNDO_TTL_MS = 5000;
export const MAX_CLOSED_SPACES = 20;

export function updateSpaceMru(mru, activeId, openIds) {
  const open = new Set(openIds);
  const kept = (Array.isArray(mru) ? mru : []).filter((id) => open.has(id) && id !== activeId);
  return activeId && open.has(activeId) ? [activeId, ...kept] : kept;
}

export function nextMruSpace(mru, activeId, openIds, dir = 1) {
  const list = updateSpaceMru(mru, activeId, openIds);
  if (list.length < 2) return null;
  if (dir >= 0) return list[1];
  return list[list.length - 1];
}

export function pushClosedSpace(closed, entry, max = MAX_CLOSED_SPACES) {
  if (!entry) return Array.isArray(closed) ? closed.slice(0, max) : [];
  const prev = Array.isArray(closed) ? closed : [];
  return [entry, ...prev].slice(0, max);
}

export function popClosedSpace(closed) {
  const prev = Array.isArray(closed) ? closed : [];
  if (prev.length === 0) return { entry: null, rest: [] };
  return { entry: prev[0], rest: prev.slice(1) };
}

export function pushUndoEntry(list, entry, ttlMs = UNDO_TTL_MS, now = Date.now()) {
  const active = (Array.isArray(list) ? list : []).filter(
    (item) => item && typeof item.expiresAt === "number" && item.expiresAt > now
  );
  const next = {
    ...entry,
    id: entry.id || `undo-${now}-${Math.random().toString(36).slice(2, 7)}`,
    expiresAt: now + ttlMs,
  };
  return { entry: next, list: [next, ...active].slice(0, 10) };
}

export function takeUndoEntry(list, id = null, now = Date.now()) {
  const active = (Array.isArray(list) ? list : []).filter(
    (item) => item && typeof item.expiresAt === "number" && item.expiresAt > now
  );
  const idx = id ? active.findIndex((item) => item.id === id) : 0;
  if (idx < 0 || idx >= active.length) return { entry: null, rest: active };
  const entry = active[idx];
  const rest = active.filter((_, i) => i !== idx);
  return { entry, rest };
}

// Cycles Sidebar -> Terminal -> Right panel -> Sidebar.
export function nextRegion({ focusInTerminal = false, lastRegion = "sidebar" } = {}) {
  if (focusInTerminal || lastRegion === "terminal") return "panel";
  if (lastRegion === "panel") return "sidebar";
  return "terminal";
}
