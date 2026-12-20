export function repoUrgencyTier(repo) {
  if ((repo.dirty ?? 0) > 0) return 0;
  if ((repo.ahead ?? 0) > 0) return 1;
  if ((repo.behind ?? 0) > 0) return 2;
  return 3;
}

export function repoChangeCount(repo) {
  return (repo.dirty ?? 0) + (repo.ahead ?? 0) + (repo.behind ?? 0);
}

export function sortReposByUrgency(repos, normRoot) {
  return [...repos].sort((a, b) => {
    const aActive = normRoot !== "" && normRoot === a.root.replace(/\/+$/, "");
    const bActive = normRoot !== "" && normRoot === b.root.replace(/\/+$/, "");
    if (aActive !== bActive) return aActive ? -1 : 1;

    const tierDiff = repoUrgencyTier(a) - repoUrgencyTier(b);
    if (tierDiff !== 0) return tierDiff;

    const countDiff = repoChangeCount(b) - repoChangeCount(a);
    if (countDiff !== 0) return countDiff;

    const labelDiff = String(a.label ?? "").localeCompare(
      String(b.label ?? ""),
      undefined,
      { sensitivity: "base" }
    );
    if (labelDiff !== 0) return labelDiff;
    return String(a.root ?? "").localeCompare(String(b.root ?? ""));
  });
}
