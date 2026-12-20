// Pure helpers for local per-project UI preferences (stored in project-prefs.json).

export function stripProjectCollapsed(projectsDoc) {
  if (!projectsDoc || !Array.isArray(projectsDoc.projects)) {
    return { doc: projectsDoc, migrated: {}, hadCollapsed: false };
  }
  const migrated = {};
  let hadCollapsed = false;
  const projects = projectsDoc.projects.map((p) => {
    if (!p || typeof p !== "object") return p;
    if (!Object.prototype.hasOwnProperty.call(p, "collapsed")) return p;
    hadCollapsed = true;
    const { collapsed, ...rest } = p;
    if (p.id && typeof collapsed === "boolean") migrated[p.id] = collapsed;
    return rest;
  });
  return {
    doc: hadCollapsed ? { ...projectsDoc, projects } : projectsDoc,
    migrated,
    hadCollapsed,
  };
}

export function mergeMigratedPrefs(existingPrefs, migrated) {
  const prev =
    existingPrefs?.collapsed && typeof existingPrefs.collapsed === "object" && !Array.isArray(existingPrefs.collapsed)
      ? existingPrefs.collapsed
      : {};
  const collapsed = { ...prev };
  let prefsChanged = false;
  for (const [id, val] of Object.entries(migrated ?? {})) {
    if (!Object.prototype.hasOwnProperty.call(collapsed, id)) {
      collapsed[id] = Boolean(val);
      prefsChanged = true;
    }
  }
  return {
    prefs: { ...(existingPrefs && typeof existingPrefs === "object" ? existingPrefs : {}), collapsed },
    prefsChanged,
  };
}
