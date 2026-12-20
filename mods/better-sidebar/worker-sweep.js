// Pure helpers for deterministic worker worktree -> project matching
// and concurrent pendingAttach queue resolution.

export function normalizePath(raw, homeDir = "") {
  if (!raw) return "";
  let s = String(raw).trim();
  if (homeDir) {
    if (s === "~") s = homeDir;
    else if (s.startsWith("~/")) s = `${homeDir}/${s.slice(2)}`;
  }
  return s.length > 1 ? s.replace(/\/+$/, "") : s;
}

export function matchWorkerProjectForSpace(space, workers, projects, homeDir = "") {
  if (!space?.id || !space?.folder) return null;
  if (!Array.isArray(workers) || !workers.length) return null;
  if (!Array.isArray(projects) || !projects.length) return null;

  const assigned = new Set(projects.flatMap((p) => p.spaceIds ?? []));
  if (assigned.has(space.id)) return null;

  const sf = normalizePath(space.folder, homeDir);
  if (!sf) return null;
  const sMachine = space.machine ?? null;

  for (const w of workers) {
    if (!w?.projectId || !w?.worktreePath) continue;
    const wt = normalizePath(w.worktreePath, homeDir);
    if (!wt) continue;
    if (sf !== wt && !sf.startsWith(`${wt}/`)) continue;
    const proj = projects.find((p) => p.id === w.projectId);
    if (!proj) continue;
    if ((proj.machine ?? null) !== sMachine) continue;
    return proj;
  }
  return null;
}

export function resolvePendingAttaches(pendingList, spList, homeDir = "", { tolerant = false } = {}) {
  if (!Array.isArray(pendingList) || !pendingList.length) {
    return { matched: [], remaining: [] };
  }
  const claimed = new Set();
  const matched = [];
  const remaining = [];

  for (const pa of pendingList) {
    const beforeIds = pa.beforeIds instanceof Set ? pa.beforeIds : new Set(pa.beforeIds ?? []);
    const candidates = (spList ?? []).filter((s) => s?.id && !beforeIds.has(s.id) && !claimed.has(s.id));
    const targetFolder = normalizePath(pa.folder, homeDir);
    const matchFolder = (s) => {
      if (!targetFolder || !s.folder) return false;
      const sf = normalizePath(s.folder, homeDir);
      if (!sf) return false;
      if (sf === targetFolder || sf.startsWith(`${targetFolder}/`)) return true;
      if (tolerant && targetFolder.startsWith(`${sf}/`)) return true;
      return false;
    };
    const added =
      candidates.find((s) => (s.machine ?? null) === (pa.machine ?? null) && matchFolder(s)) ??
      (targetFolder ? null : candidates.find((s) => (s.machine ?? null) === (pa.machine ?? null)));
    if (added) {
      claimed.add(added.id);
      matched.push({ entry: pa, space: added });
    } else {
      remaining.push(pa);
    }
  }
  return { matched, remaining };
}
