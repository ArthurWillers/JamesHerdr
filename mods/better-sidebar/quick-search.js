// Pure search & keyboard-navigation helpers for the unified sidebar quick search
// (sessions, projects, commands) and two-keystroke project new-session picker.

export function filterQuickSearch(query, { sessions = [], projects = [], commands = [] } = {}) {
  const q = String(query ?? "").trim().toLowerCase();
  const match = (...fields) => {
    if (!q) return true;
    const hay = fields.filter(Boolean).join(" ").toLowerCase();
    return q.split(/\s+/).every((tok) => hay.includes(tok));
  };

  const results = [];

  for (const s of sessions) {
    if (!s) continue;
    if (!match(s.title, s.projectName, s.state, s.id)) continue;
    results.push({
      kind: "session",
      id: `s:${s.id}`,
      title: s.title || s.id,
      subtitle: s.projectName || "",
      state: s.state,
      item: s,
    });
  }

  for (let i = 0; i < projects.length; i++) {
    const p = projects[i];
    if (!p) continue;
    if (!match(p.name, p.id)) continue;
    results.push({
      kind: "project",
      id: `p:${p.id}`,
      title: p.name,
      subtitle: i < 9 ? `New session (${i + 1})` : "Project",
      shortcut: i < 9 ? String(i + 1) : "",
      item: p,
    });
  }

  for (const c of commands) {
    if (!c) continue;
    if (!match(c.title, c.words, c.id)) continue;
    results.push({
      kind: "command",
      id: `c:${c.id}`,
      title: c.title,
      subtitle: c.shortcut || "Command",
      item: c,
    });
  }

  return results.slice(0, 14);
}

/**
 * Resolve a single key press in the two-keystroke quick-new project picker:
 * digits 1-9 pick by index; a letter picks the first project starting with it.
 */
export function matchProjectHotkey(key, projects = []) {
  const k = String(key ?? "").trim().toLowerCase();
  if (!k || !Array.isArray(projects) || projects.length === 0) return null;
  if (/^[1-9]$/.test(k)) {
    const idx = Number(k) - 1;
    return projects[idx] ?? null;
  }
  if (/^[a-z]$/.test(k)) {
    return projects.find((p) => String(p?.name || "").trim().toLowerCase().startsWith(k)) ?? null;
  }
  return null;
}
