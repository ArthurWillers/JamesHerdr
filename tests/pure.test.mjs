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
import { parseLocalhostUrl, normalizePosixPath, resolveFileLink } from "../mods/better-files/files/link.js";
import { stripProjectCollapsed, mergeMigratedPrefs } from "../mods/better-sidebar/project-prefs.js";
import { matchWorkerProjectForSpace, resolvePendingAttaches } from "../mods/better-sidebar/worker-sweep.js";
import {
  SESSION_STATES,
  normalizeRawStatus,
  deriveSessionState,
  buildNeedsYouItems,
  stateMeta,
  formatRelativeWait,
  summarizeProjectStates,
} from "../mods/better-sidebar/session-state.js";
import { filterQuickSearch, matchProjectHotkey } from "../mods/better-sidebar/quick-search.js";
import {
  defaultSessionPrefs,
  togglePin,
  settleSession,
  unsettleSession,
  computeSnoozeTarget,
  snoozeSession,
  markUnread,
  markRead,
  reconcileSessionLifecycle,
  partitionProjectSessions,
} from "../mods/better-sidebar/session-lifecycle.js";
import { parseEventInbox, needsYouEvents } from "../mods/better-sidebar/events-inbox.js";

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

test("better-files link helpers parse localhost URLs and resolve file:line links", () => {
  assert.deepEqual(parseLocalhostUrl("http://localhost:3000/app"), { port: 3000, url: "http://localhost:3000/app" });
  assert.deepEqual(parseLocalhostUrl("https://127.0.0.1:8080"), { port: 8080, url: "https://127.0.0.1:8080" });
  assert.deepEqual(parseLocalhostUrl("http://[::1]:5173/?a=1"), { port: 5173, url: "http://[::1]:5173/?a=1" });
  assert.equal(parseLocalhostUrl("https://example.com:3000"), null);
  assert.equal(parseLocalhostUrl("http://localhost:99999"), null);

  assert.equal(normalizePosixPath("/a/b/../c/./d"), "/a/c/d");

  assert.deepEqual(
    resolveFileLink({ kind: "file", raw: "cli/main.go:42:7", path: "cli/main.go", line: 42, column: 7 }, { cwd: "/repo", machine: null }),
    { path: "/repo/cli/main.go", root: "/repo", line: 42, column: 7, on: null }
  );
  assert.deepEqual(
    resolveFileLink({ kind: "file", raw: "mods/a.js:12", path: null }, { cwd: "/repo/", machine: "devbox" }),
    { path: "/repo/mods/a.js", root: "/repo", line: 12, column: null, on: "devbox" }
  );
  assert.deepEqual(
    resolveFileLink({ kind: "file", raw: "~/notes.md:3", path: "~/notes.md", line: 3 }, { cwd: "/repo", machine: null }, "/home/u"),
    { path: "/home/u/notes.md", root: "/home/u", line: 3, column: null, on: null }
  );
  assert.equal(resolveFileLink({ kind: "file", raw: "rel.go", path: "rel.go" }, { cwd: null }), null);
});

test("project-prefs strips collapsed from projects and preserves existing prefs on migration", () => {
  const legacy = {
    version: 2,
    projects: [
      { id: "proj_a", name: "A", collapsed: true, spaceIds: ["sp1"] },
      { id: "proj_b", name: "B", collapsed: false, spaceIds: [] },
      { id: "proj_c", name: "C", spaceIds: [] },
    ],
  };
  const { doc, migrated, hadCollapsed } = stripProjectCollapsed(legacy);
  assert.equal(hadCollapsed, true);
  assert.deepEqual(migrated, { proj_a: true, proj_b: false });
  assert.equal("collapsed" in doc.projects[0], false);
  assert.equal("collapsed" in doc.projects[1], false);
  assert.deepEqual(doc.projects[0].spaceIds, ["sp1"]);

  const { prefs, prefsChanged } = mergeMigratedPrefs({ collapsed: { proj_a: false } }, migrated);
  assert.equal(prefsChanged, true);
  assert.deepEqual(prefs.collapsed, { proj_a: false, proj_b: false });

  const second = stripProjectCollapsed(doc);
  assert.equal(second.hadCollapsed, false);
  assert.deepEqual(second.migrated, {});
});

test("matchWorkerProjectForSpace matches exact worktree and subfolder while enforcing guards", () => {
  const projects = [
    { id: "proj_a", name: "A", machine: null, spaceIds: ["sp_assigned"] },
    { id: "proj_b", name: "B", machine: "devbox", spaceIds: [] },
  ];
  const workers = [
    { workerKey: "w1", projectId: "proj_a", worktreePath: "~/.local/share/james-herdr/worktrees/a/w1" },
    { workerKey: "w2", projectId: "proj_missing", worktreePath: "/wt/missing" },
    { workerKey: "w3", projectId: "proj_b", worktreePath: "/wt/remote" },
  ];
  const h = "/home/u";

  assert.equal(
    matchWorkerProjectForSpace({ id: "sp1", folder: "/home/u/.local/share/james-herdr/worktrees/a/w1", machine: null }, workers, projects, h)?.id,
    "proj_a"
  );
  assert.equal(
    matchWorkerProjectForSpace({ id: "sp2", folder: "/home/u/.local/share/james-herdr/worktrees/a/w1/sub", machine: null }, workers, projects, h)?.id,
    "proj_a"
  );
  // Already assigned space must not be stolen
  assert.equal(
    matchWorkerProjectForSpace({ id: "sp_assigned", folder: "/wt/remote", machine: "devbox" }, workers, projects, h),
    null
  );
  // Missing project returns null
  assert.equal(
    matchWorkerProjectForSpace({ id: "sp3", folder: "/wt/missing", machine: null }, workers, projects, h),
    null
  );
  // Mismatched machine returns null
  assert.equal(
    matchWorkerProjectForSpace({ id: "sp4", folder: "/wt/remote", machine: null }, workers, projects, h),
    null
  );
  // Generic parent worktrees dir must not match
  assert.equal(
    matchWorkerProjectForSpace({ id: "sp5", folder: "/home/u/.local/share/james-herdr/worktrees/a", machine: null }, workers, projects, h),
    null
  );
});

test("resolvePendingAttaches matches concurrent entries to distinct spaces", () => {
  const before = new Set(["sp0"]);
  const pending = [
    { token: 1, projId: "proj_a", folder: "/wt/a1", machine: null, beforeIds: before },
    { token: 2, projId: "proj_a", folder: "/wt/a2", machine: null, beforeIds: before },
    { token: 3, projId: "proj_b", folder: "/wt/b1", machine: null, beforeIds: before },
  ];
  const spList = [
    { id: "sp0", folder: "/wt/a1", machine: null },
    { id: "sp1", folder: "/wt/a2", machine: null },
    { id: "sp2", folder: "/wt/a1", machine: null },
  ];
  const res = resolvePendingAttaches(pending, spList, "/home/u");
  assert.equal(res.matched.length, 2);
  assert.equal(res.matched[0].entry.token, 1);
  assert.equal(res.matched[0].space.id, "sp2");
  assert.equal(res.matched[1].entry.token, 2);
  assert.equal(res.matched[1].space.id, "sp1");
  assert.equal(res.remaining.length, 1);
  assert.equal(res.remaining[0].token, 3);

  // Tolerant mode matches parent repo folder when expected folder is a nested worktree/subfolder.
  const tol = resolvePendingAttaches(
    [{ token: 4, projId: "proj_a", folder: "~/repo/sub", machine: null, beforeIds: new Set() }],
    [{ id: "sp9", folder: "/home/u/repo/", machine: null }],
    "/home/u",
    { tolerant: true }
  );
  assert.equal(tol.matched.length, 1);
  assert.equal(tol.matched[0].space.id, "sp9");
});

test("session-state derives all 6 canonical states and resolves source conflicts", () => {
  assert.equal(normalizeRawStatus("agent", "working"), SESSION_STATES.WORKING);
  assert.equal(normalizeRawStatus("agent", "blocked", { detail: "Approval needed" }), SESSION_STATES.AWAITING_APPROVAL);
  assert.equal(normalizeRawStatus("agent", "blocked", { detail: "What branch?" }), SESSION_STATES.AWAITING_INPUT);
  assert.equal(normalizeRawStatus("agent", "done", { seen: false }), SESSION_STATES.READY);
  assert.equal(normalizeRawStatus("agent", "done", { seen: true }), SESSION_STATES.IDLE);
  assert.equal(normalizeRawStatus("worker", "failed"), SESSION_STATES.ERROR);
  assert.equal(normalizeRawStatus("agent", "idle", { forceUnread: true }), SESSION_STATES.READY);

  // Agreeing sources: no conflict
  const ok = deriveSessionState([
    { source: "agent", rawStatus: "working", updatedAt: 100 },
    { source: "worker", rawStatus: "spawning", updatedAt: 150 },
  ]);
  assert.equal(ok.state, SESSION_STATES.WORKING);
  assert.equal(ok.conflict, null);

  // Conflicting sources: most recent timestamp wins and conflict is reported
  const tsConflict = deriveSessionState([
    { source: "agent", rawStatus: "idle", updatedAt: 100 },
    { source: "worker", rawStatus: "failed", updatedAt: 250 },
  ]);
  assert.equal(tsConflict.state, SESSION_STATES.ERROR);
  assert.equal(tsConflict.source, "worker");
  assert.equal(tsConflict.conflict?.reason, "timestamp");
  assert.equal(tsConflict.conflict?.winner.source, "worker");
  assert.equal(tsConflict.conflict?.others.length, 1);

  // Newer idle still overrides stale error when timestamp is strictly newer
  const newerIdle = deriveSessionState([
    { source: "worker", rawStatus: "failed", updatedAt: 100 },
    { source: "agent", rawStatus: "idle", updatedAt: 500 },
  ]);
  assert.equal(newerIdle.state, SESSION_STATES.IDLE);
  assert.equal(newerIdle.conflict?.reason, "timestamp");

  // Equal-timestamp conflict breaks tie by urgency and still reports conflict
  const tie = deriveSessionState([
    { source: "agent", rawStatus: "working", updatedAt: 300 },
    { source: "harness", rawStatus: "awaiting_approval", updatedAt: 300 },
  ]);
  assert.equal(tie.state, SESSION_STATES.AWAITING_APPROVAL);
  assert.equal(tie.conflict?.reason, "urgency_tiebreak");
});

test("buildNeedsYouItems orders approval > error > input > ready, longest wait first, and respects snooze", () => {
  const now = 1_000_000;
  const items = buildNeedsYouItems(
    [
      { id: "r1", state: SESSION_STATES.READY, since: now - 60_000 },
      { id: "i_new", state: SESSION_STATES.AWAITING_INPUT, since: now - 10_000 },
      { id: "i_old", state: SESSION_STATES.AWAITING_INPUT, since: now - 300_000 },
      { id: "w1", state: SESSION_STATES.WORKING, since: now - 500_000 },
      { id: "e1", state: SESSION_STATES.ERROR, since: now - 20_000 },
      { id: "a1", state: SESSION_STATES.AWAITING_APPROVAL, since: now - 5_000 },
      { id: "idle1", state: SESSION_STATES.IDLE, since: now - 900_000 },
    ],
    { now, snoozedUntil: { i_new: now + 60_000, e1: now + 60_000 } }
  );
  // i_new is snoozed (input), e1 breaks snooze (error), working & idle excluded
  assert.deepEqual(
    items.map((x) => x.id),
    ["a1", "e1", "i_old", "r1"]
  );
  assert.equal(stateMeta(SESSION_STATES.IDLE).glyph, null);
  assert.equal(formatRelativeWait(45_000), "<1m");
  assert.equal(formatRelativeWait(12 * 60_000), "12m");
  assert.equal(formatRelativeWait(2 * 3600_000), "2h");
});

test("session-lifecycle handles pin, settle, auto-settle, auto-unsettle, snooze break, unread, and working collapse", () => {
  const now = new Date(2026, 11, 24, 15, 0, 0).getTime(); // Thu Dec 24 2026 15:00
  let prefs = defaultSessionPrefs();

  // Pin preserves order and clears settled
  prefs = togglePin(prefs, "a1");
  prefs = togglePin(prefs, "a2");
  assert.deepEqual(prefs.pinned, ["a1", "a2"]);
  prefs = togglePin(prefs, "a1");
  assert.deepEqual(prefs.pinned, ["a2"]);

  // Manual settle removes pin and unread
  prefs = markUnread(prefs, "a2");
  prefs = settleSession(prefs, "a2", { now: now - 10_000, reason: "manual" });
  assert.equal(Boolean(prefs.settled.a2), true);
  assert.equal(prefs.pinned.includes("a2"), false);
  assert.equal(Boolean(prefs.unread.a2), false);

  // Unsettle restores
  prefs = unsettleSession(prefs, "a2");
  assert.equal(Boolean(prefs.settled.a2), false);

  // Snooze presets
  assert.equal(computeSnoozeTarget("1h", now), now + 3600_000);
  const tom = new Date(computeSnoozeTarget("tomorrow_9", now));
  assert.equal(tom.getHours(), 9);
  assert.equal(tom.getDate(), 25);
  const mon = new Date(computeSnoozeTarget("next_monday_9", now));
  assert.equal(mon.getDay(), 1);
  assert.equal(mon.getHours(), 9);

  // Reconcile:
  // - a_old (idle 4 days) auto-settles
  // - wk_done (merged worker) auto-settles
  // - a_revived (was settled, now working) auto-unsettles & becomes unread
  // - a_snoozed_err (was snoozed, now error) breaks snooze immediately
  // - a_focused (was unread, now focused) clears unread
  prefs = settleSession(prefs, "a_revived", { now: now - 60_000 });
  prefs = snoozeSession(prefs, "a_snoozed_err", now + 3600_000);
  prefs = markUnread(prefs, "a_focused");

  const { prefs: next, changed } = reconcileSessionLifecycle(
    prefs,
    [
      { id: "a_old", kind: "agent", state: SESSION_STATES.IDLE, since: now - 4 * 86400_000 },
      { id: "wk:merged1", kind: "worker", workerStatus: "merged", state: SESSION_STATES.IDLE, since: now - 1000 },
      { id: "a_revived", kind: "agent", state: SESSION_STATES.WORKING, since: now },
      { id: "a_snoozed_err", kind: "agent", state: SESSION_STATES.ERROR, since: now },
      { id: "a_focused", kind: "agent", state: SESSION_STATES.IDLE, since: now, focused: true },
    ],
    { now, autoSettleDays: 3, focusedId: "a_focused" }
  );
  assert.equal(changed, true);
  assert.equal(next.settled.a_old?.reason, "auto");
  assert.equal(next.settled["wk:merged1"]?.reason, "worker_closed");
  assert.equal(Boolean(next.settled.a_revived), false);
  assert.equal(Boolean(next.unread.a_revived), true);
  assert.equal(Boolean(next.snoozed.a_snoozed_err), false);
  assert.equal(Boolean(next.unread.a_focused), false);

  // Mark read explicitly
  const readPrefs = markRead(next, "a_revived", now + 5000);
  assert.equal(Boolean(readPrefs.unread.a_revived), false);

  // Partition project sessions: pinned, active, workingCollapsed, settled
  let partPrefs = togglePin(defaultSessionPrefs(), "p1");
  partPrefs = settleSession(partPrefs, "s1", { now });
  const part = partitionProjectSessions(
    [
      { id: "w_bg", state: SESSION_STATES.WORKING, focused: false },
      { id: "w_foc", state: SESSION_STATES.WORKING, focused: true },
      { id: "p1", state: SESSION_STATES.WORKING, focused: false },
      { id: "s1", state: SESSION_STATES.IDLE, focused: false },
      { id: "a_norm", state: SESSION_STATES.AWAITING_INPUT, focused: false },
    ],
    partPrefs,
    { collapseWorking: true, focusedId: "w_foc" }
  );
  assert.deepEqual(part.pinned.map((x) => x.id), ["p1"]);
  assert.deepEqual(part.workingCollapsed.map((x) => x.id), ["w_bg"]);
  assert.deepEqual(part.settled.map((x) => x.id), ["s1"]);
  assert.deepEqual(part.active.map((x) => x.id), ["w_foc", "a_norm"]);
});

test("summarizeProjectStates, filterQuickSearch, and matchProjectHotkey work cleanly", () => {
  assert.equal(summarizeProjectStates([{ state: SESSION_STATES.IDLE }]), "");
  assert.equal(
    summarizeProjectStates([
      { state: SESSION_STATES.WORKING },
      { state: SESSION_STATES.WORKING },
      { state: SESSION_STATES.AWAITING_INPUT },
    ]),
    "1 waiting · 2 working"
  );
  assert.equal(
    summarizeProjectStates([
      { state: SESSION_STATES.ERROR },
      { state: SESSION_STATES.WORKING },
      { state: SESSION_STATES.READY },
    ]),
    "1 error · 1 working"
  );

  const sessions = [
    { id: "t1", title: "Auth refactor", projectName: "JamesHerdr", state: SESSION_STATES.AWAITING_INPUT },
    { id: "t2", title: "Theme polish", projectName: "omarchy", state: SESSION_STATES.WORKING },
  ];
  const projects = [
    { id: "p1", name: "JamesHerdr" },
    { id: "p2", name: "omarchy" },
  ];
  const commands = [{ id: "next", title: "Jump to next Needs you", words: "inbox" }];

  const res = filterQuickSearch("omarchy", { sessions, projects, commands });
  assert.deepEqual(res.map((r) => r.id), ["s:t2", "p:p2"]);

  const cmdRes = filterQuickSearch("inbox", { sessions, projects, commands });
  assert.deepEqual(cmdRes.map((r) => r.id), ["c:next"]);

  assert.equal(matchProjectHotkey("1", projects)?.id, "p1");
  assert.equal(matchProjectHotkey("2", projects)?.id, "p2");
  assert.equal(matchProjectHotkey("o", projects)?.id, "p2");
  assert.equal(matchProjectHotkey("z", projects), null);
});

test("events-inbox parses append-only jsonl, filters resolved items, and derives Needs you", () => {
  const raw = [
    JSON.stringify({ seq: 1, id: "ev_1", type: "run_criada", runId: "run_1", summary: "Created" }),
    JSON.stringify({ seq: 2, id: "ev_2", type: "worker_pergunta", runId: "run_1", taskId: "t1", summary: "Need API key?" }),
    JSON.stringify({ seq: 3, id: "ev_3", type: "worker_escalacao", runId: "run_1", taskId: "t2", summary: "Stuck on build" }),
    JSON.stringify({ seq: 4, id: "ev_4", type: "run_concluida", runId: "run_0", summary: "Run 0 done" }),
    JSON.stringify({ seq: 5, id: "ev_5", type: "event_resolvido", data: { targetEventId: "ev_2" } }),
  ].join("\n");
  const inbox = parseEventInbox(raw);
  assert.deepEqual(inbox.map((e) => e.id), ["ev_4", "ev_3"]);
  const needs = needsYouEvents(inbox);
  assert.deepEqual(needs.map((e) => e.id), ["ev_3"]);
});

test("matchWorkerProjectForSpace groups 4 simultaneous run workers under the same project", () => {
  const projects = [{ id: "proj_orca", name: "Orca", machine: null, spaceIds: ["sp_main"] }];
  const workers = [1, 2, 3, 4].map((n) => ({
    workerKey: `run_abc-t${n}`,
    projectId: "proj_orca",
    worktreePath: `/home/u/.local/share/james-herdr/worktrees/orca/run_abc-t${n}`,
  }));
  for (let n = 1; n <= 4; n++) {
    const matched = matchWorkerProjectForSpace(
      { id: `sp_w${n}`, folder: `/home/u/.local/share/james-herdr/worktrees/orca/run_abc-t${n}`, machine: null },
      workers,
      projects,
      "/home/u"
    );
    assert.equal(matched?.id, "proj_orca");
  }
});
