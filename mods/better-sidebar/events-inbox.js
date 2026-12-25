// Pure parser for ~/.local/share/james-herdr/events.jsonl.
// Single source of truth for both the Tasks Event Inbox and the Sidebar "Needs you" view.

export const INBOX_EVENT_TYPES = new Set([
  "worker_pergunta",
  "worker_escalacao",
  "task_falhou",
  "run_concluida",
]);

export const NEEDS_YOU_EVENT_TYPES = new Set([
  "worker_pergunta",
  "worker_escalacao",
  "task_falhou",
]);

export function parseEventInbox(rawJsonl) {
  if (!rawJsonl || typeof rawJsonl !== "string") return [];
  const all = [];
  const resolved = new Set();
  for (const line of rawJsonl.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    try {
      const ev = JSON.parse(trimmed);
      if (!ev || typeof ev !== "object" || !ev.id) continue;
      if (ev.type === "event_resolvido") {
        const target = ev.data?.targetEventId;
        if (target) resolved.add(String(target));
        continue;
      }
      all.push(ev);
    } catch {
      // Skip malformed partial lines safely.
    }
  }
  return all
    .filter((ev) => INBOX_EVENT_TYPES.has(ev.type) && !resolved.has(ev.id))
    .sort((a, b) => (b.seq ?? 0) - (a.seq ?? 0));
}

export function needsYouEvents(inboxItems) {
  if (!Array.isArray(inboxItems)) return [];
  return inboxItems.filter((ev) => ev && NEEDS_YOU_EVENT_TYPES.has(ev.type));
}

export function formatEventAgo(tsMs, nowMs = Date.now()) {
  if (!tsMs || !Number.isFinite(tsMs)) return "";
  const secs = Math.max(0, Math.floor((nowMs - tsMs) / 1000));
  if (secs < 60) return "now";
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h`;
  return `${Math.floor(hrs / 24)}d`;
}
