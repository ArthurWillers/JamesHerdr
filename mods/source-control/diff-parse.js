export const expandTabs = (text) =>
  text.replace(/[^\t]*\t/g, (s) => s.slice(0, -1).padEnd(s.length - 1 - ((s.length - 1) % 4) + 4));

export function diffRows(lines) {
  let oldLine = 0;
  let newLine = 0;
  const out = [];
  for (const text of lines) {
    if (
      text.startsWith("diff --git ") ||
      text.startsWith("index ") ||
      text.startsWith("new file mode ") ||
      text.startsWith("deleted file mode ") ||
      text.startsWith("similarity index ") ||
      text.startsWith("rename from ") ||
      text.startsWith("rename to ") ||
      text.startsWith("--- ") ||
      text.startsWith("+++ ")
    )
      continue;
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(text);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      out.push({ kind: "@", text });
      continue;
    }
    const kind = text[0];
    if (kind === "-") out.push({ kind, old: oldLine++, text: expandTabs(text.slice(1)) });
    else if (kind === "+") out.push({ kind, next: newLine++, text: expandTabs(text.slice(1)) });
    else if (kind === " ")
      out.push({ kind, old: oldLine++, next: newLine++, text: expandTabs(text.slice(1)) });
    else out.push({ kind: "", text });
  }
  return out;
}

// Side by side: each replacement block is aligned by position; context sits on both sides.
export function splitDiffRows(rows) {
  const paired = [];
  const removed = [];
  const added = [];
  const flush = () => {
    for (let i = 0; i < Math.max(removed.length, added.length); i++)
      paired.push({ kind: "pair", left: removed[i] ?? null, right: added[i] ?? null });
    removed.length = 0;
    added.length = 0;
  };
  for (const row of rows) {
    if (row.kind === "-") removed.push(row);
    else if (row.kind === "+") added.push(row);
    else {
      flush();
      paired.push(row.kind === " " ? { kind: "pair", left: row, right: row } : row);
    }
  }
  flush();
  return paired;
}
