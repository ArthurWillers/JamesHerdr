import test from "node:test";
import assert from "node:assert/strict";

import { diffRows, splitDiffRows, expandTabs } from "../mods/source-control/diff-parse.js";
import { repoUrgencyTier, repoChangeCount, sortReposByUrgency } from "../mods/source-control/repo-urgency.js";
import { parseQuickInput } from "../mods/james-todos/quick-parse.js";
import { parseMarkdownBlocks, cleanInline } from "../mods/james-artifacts/markdown-parse.js";
import {
  updateSpaceMru,
  nextMruSpace,
  pushClosedSpace,
  popClosedSpace,
  pushUndoEntry,
  takeUndoEntry,
  nextRegion,
} from "../mods/better-sidebar/keyboard-undo.js";

test("diff-parse parses hunks, skips headers, expands tabs, and pairs replacements", () => {
  const rows = diffRows([
    "diff --git a/a.js b/a.js",
    "index 111..222 100644",
    "--- a/a.js",
    "+++ b/a.js",
    "@@ -10,2 +20,3 @@",
    " keep",
    "-old\tval",
    "+new1",
    "+new2",
  ]);
  assert.equal(rows[0].kind, "@");
  assert.equal(rows[1].old, 10);
  assert.equal(rows[1].next, 20);
  assert.equal(rows[2].text, "old val");

  const paired = splitDiffRows(rows);
  assert.equal(paired[0].kind, "@");
  assert.equal(paired[1].kind, "pair");
  assert.equal(paired[1].left.text, "keep");
  assert.equal(paired[1].right.text, "keep");
  assert.equal(paired[2].left.text, "old val");
  assert.equal(paired[2].right.text, "new1");
  assert.equal(paired[3].left, null);
  assert.equal(paired[3].right.text, "new2");
  assert.equal(expandTabs("a\tb"), "a   b");
});

test("repo-urgency orders active first, then dirty > ahead > behind > clean", () => {
  assert.equal(repoUrgencyTier({ dirty: 1 }), 0);
  assert.equal(repoUrgencyTier({ ahead: 2 }), 1);
  assert.equal(repoUrgencyTier({ behind: 3 }), 2);
  assert.equal(repoUrgencyTier({}), 3);
  assert.equal(repoChangeCount({ dirty: 1, ahead: 2, behind: 3 }), 6);

  const sorted = sortReposByUrgency(
    [
      { root: "/r/clean", label: "clean", dirty: 0, ahead: 0, behind: 0 },
      { root: "/r/behind", label: "behind", dirty: 0, ahead: 0, behind: 2 },
      { root: "/r/dirty1", label: "dirty1", dirty: 1, ahead: 0, behind: 0 },
      { root: "/r/dirty5", label: "dirty5", dirty: 5, ahead: 0, behind: 0 },
      { root: "/r/active", label: "active", dirty: 0, ahead: 0, behind: 0 },
    ],
    "/r/active"
  );
  assert.deepEqual(
    sorted.map((r) => r.label),
    ["active", "dirty5", "dirty1", "behind", "clean"]
  );
});

test("quick-parse handles !high/!med/!low and @YYYY-MM-DD HH:MM", () => {
  const high = parseQuickInput("Ship fix !high @2026-12-25 09:30", "medium");
  assert.equal(high.text, "Ship fix");
  assert.equal(high.priority, "high");
  assert.ok(high.due !== null);
  const d = new Date(high.due);
  assert.equal(d.getFullYear(), 2026);
  assert.equal(d.getMonth(), 11);
  assert.equal(d.getDate(), 25);
  assert.equal(d.getHours(), 9);
  assert.equal(d.getMinutes(), 30);

  const med = parseQuickInput("Review !med", "low");
  assert.equal(med.priority, "medium");
  assert.equal(med.due, null);

  const plain = parseQuickInput("Plain task", "low");
  assert.equal(plain.text, "Plain task");
  assert.equal(plain.priority, "low");
});

test("markdown-parse emits headings, alerts, code, checklists, lists, and paragraphs", () => {
  const blocks = parseMarkdownBlocks(
    [
      "# Title",
      "",
      "> [!WARNING] Watch out",
      "> line two",
      "",
      "```mermaid",
      "graph TD; A-->B;",
      "```",
      "",
      "- [x] done",
      "- [ ] todo",
      "- bullet",
      "---",
      "Hello **world** `code` [link](https://example.com)",
    ].join("\n")
  );
  assert.deepEqual(
    blocks.map((b) => b.type),
    ["heading", "alert", "mermaid", "check", "check", "list", "hr", "paragraph"]
  );
  assert.equal(blocks[1].kind, "WARNING");
  assert.equal(blocks[3].checked, true);
  assert.equal(blocks[4].checked, false);
  assert.equal(cleanInline(blocks[7].text), "Hello world code link");
});

test("keyboard-undo tracks MRU spaces, closed spaces, 5s undo expiry, and region cycle", () => {
  assert.deepEqual(updateSpaceMru(["a", "b", "c"], "c", ["a", "b", "c"]), ["c", "a", "b"]);
  assert.deepEqual(updateSpaceMru(["a", "gone", "b"], "b", ["a", "b"]), ["b", "a"]);
  assert.equal(nextMruSpace(["b", "a", "c"], "b", ["a", "b", "c"], 1), "a");
  assert.equal(nextMruSpace(["b", "a", "c"], "b", ["a", "b", "c"], -1), "c");
  assert.equal(nextMruSpace(["a"], "a", ["a"], 1), null);

  let closed = [];
  closed = pushClosedSpace(closed, { folder: "/p1", label: "p1" }, 2);
  closed = pushClosedSpace(closed, { folder: "/p2", label: "p2" }, 2);
  closed = pushClosedSpace(closed, { folder: "/p3", label: "p3" }, 2);
  assert.equal(closed.length, 2);
  const popped = popClosedSpace(closed);
  assert.equal(popped.entry.label, "p3");
  assert.equal(popped.rest[0].label, "p2");

  const pushed = pushUndoEntry([], { id: "u1", kind: "note.delete", payload: {} }, 5000, 1000);
  assert.equal(takeUndoEntry(pushed.list, null, 5999).entry.id, "u1");
  assert.equal(takeUndoEntry(pushed.list, null, 6000).entry, null);

  assert.equal(nextRegion({ focusInTerminal: true, lastRegion: "sidebar" }), "panel");
  assert.equal(nextRegion({ focusInTerminal: false, lastRegion: "panel" }), "sidebar");
  assert.equal(nextRegion({ focusInTerminal: false, lastRegion: "sidebar" }), "terminal");
});
