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
