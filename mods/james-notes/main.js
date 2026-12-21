// Persistent Markdown Scratchpad / Notes mod with per-Project/Space and General scopes.
// Obsidian-style Live Preview: always renders Markdown; clicking any line edits it raw in-place
// with full cursor preservation (Up/Down/Left/Right, Enter split, Backspace merge, Ctrl+A full-doc select).
import { View, div } from "gpui-kit";
import {
  v_flex,
  h_flex,
  Editor,
  EditorState,
  Input,
  InputState,
  Textarea,
  TextareaState,
  Popup,
  TextView,
} from "gpui-base";
import { spaces, panes, focused, theme, settings, shared, setShared, props, notify as appNotify, exec, home } from "herdr";
import { tr } from "./i18n.js";

const UNDO_TTL_MS = 5000;
function pushUndo(entry) {
  const now = Date.now();
  const active = (Array.isArray(shared("james.undo")) ? shared("james.undo") : []).filter(
    (item) => item && typeof item.expiresAt === "number" && item.expiresAt > now
  );
  const next = { ...entry, id: `undo-${now}-${Math.random().toString(36).slice(2, 7)}`, expiresAt: now + UNDO_TTL_MS };
  setShared("james.undo", [next, ...active].slice(0, 10));
}

const STORE_KEY = "james-notes.data";
const GLOBAL_KEY = "__global__";
const tipState = { id: null };

// Note buckets hold one or more titled pages:
//   { notes: [{ id, title, content }], active: <id> }
// Legacy buckets were a plain string (the single "Main" note); they are
// normalized on read and rewritten in the new shape on the next write —
// the same migration the Go CLI (loadNotes) performs.
function normalizeBucket(value) {
  if (typeof value === "string") {
    return { notes: [{ id: "main", title: "Main", content: value }], active: "main" };
  }
  if (value && typeof value === "object" && Array.isArray(value.notes) && value.notes.length > 0) {
    const notes = value.notes.map((n, i) => ({
      id: n?.id ? String(n.id) : `n${i}`,
      title: n?.title ? String(n.title) : n?.id === "main" ? "Main" : "Untitled",
      content: n?.content ?? "",
    }));
    const active = notes.some((n) => n.id === value.active) ? value.active : notes[0].id;
    return { notes, active };
  }
  return { notes: [{ id: "main", title: "Main", content: "" }], active: "main" };
}

function findNote(bucketObj, id) {
  return bucketObj.notes.find((n) => n.id === id) ?? null;
}

function bucketLabel(bucketKey) {
  if (bucketKey === GLOBAL_KEY) return "General";
  const proj = (shared("james.projects.v2")?.projects ?? []).find((p) => p.id === bucketKey);
  if (proj) return proj.name;
  const match = spaces().find((s) => s.folder === bucketKey || s.id === bucketKey);
  return match?.name || String(bucketKey).split(/[\\/]/).pop() || "Space";
}

function newNoteId(bucketObj) {
  let id = "";
  do {
    id = `n${Date.now().toString(36)}${Math.random().toString(36).slice(2, 7)}`;
  } while (findNote(bucketObj, id));
  return id;
}

function uniqueTitle(bucketObj, base) {
  const taken = new Set(bucketObj.notes.map((n) => n.title.toLowerCase()));
  if (!taken.has(base.toLowerCase())) return base;
  let i = 2;
  while (taken.has(`${base} ${i}`.toLowerCase())) i++;
  return `${base} ${i}`;
}

function tipAbove(id, label, triggerEl, t, anchor = "bottom_center") {
  const trigger = triggerEl.on_hover((hovered, cx) => {
    const next = hovered ? id : tipState.id === id ? null : tipState.id;
    if (next !== tipState.id) {
      tipState.id = next;
      cx.notify();
    }
  });
  return Popup.new(`tip-${id}`, trigger)
    .anchor(anchor)
    .when(tipState.id === id, (el) =>
      el.content(
        div()
          .px(8)
          .py(4)
          .mb(4)
          .rounded(6)
          .border_1()
          .border_color(t.border)
          .bg(t.popover ?? t.surface)
          .text_size(11.5)
          .text_color(t.foreground)
          .child(label)
      )
    );
}

function findProject(space, folder) {
  const projects = shared("james.projects.v2")?.projects ?? [];
  if (space?.id) {
    const bySpace = projects.find((p) => (p.spaceIds ?? []).includes(space.id));
    if (bySpace) return bySpace;
  }
  if (folder) {
    const norm = folder.replace(/\/+$/, "");
    const byFolder = projects.find((p) =>
      (p.folders ?? []).some((f) => {
        const fp = (f.path ?? "").replace(/\/+$/, "");
        return fp && (norm === fp || norm.startsWith(fp + "/"));
      })
    );
    if (byFolder) return byFolder;
  }
  return null;
}

function activeSpaceInfo() {
  const space = spaces().find((s) => s.active);
  const f = focused();
  const pane = f?.pane ? panes().find((p) => p.pane === f.pane) : null;
  // Canonical bucket folder is the SPACE folder (same as james-todos and the
  // CLI's resolveNoteBucket), not the focused pane's cwd: a pane cd'ed into a
  // subdirectory (or ~) must not move the note bucket away from space.folder,
  // or `jh note set --space <id>` notes land in a bucket the UI never reads.
  const folder = space?.folder || pane?.cwd || f?.cwd || "";
  const proj = findProject(space, folder);
  const scopeId = proj?.id || folder || space?.id || GLOBAL_KEY;
  const label = proj?.name || space?.name || folder.split(/[\\/]/).pop() || "Space";
  return { scopeId, label, proj, space, folder };
}

function parseBlocks(text) {
  const lines = (text ?? "").split("\n");
  if (lines.length === 0) {
    return [{ startLine: 0, endLine: 0, text: "", isCodeBlock: false }];
  }
  const blocks = [];
  let i = 0;
  while (i < lines.length) {
    if (/^\s*```/.test(lines[i])) {
      const start = i;
      i++;
      while (i < lines.length && !/^\s*```/.test(lines[i])) {
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({
        startLine: start,
        endLine: i - 1,
        text: lines.slice(start, i).join("\n"),
        isCodeBlock: true,
      });
    } else {
      blocks.push({
        startLine: i,
        endLine: i,
        text: lines[i],
        isCodeBlock: false,
      });
      i++;
    }
  }
  return blocks;
}

export default class JamesNotes extends View {
  init(_props, cx) {
    this.fixedGeneral = props()?.scope === "general";
    this.tab = this.fixedGeneral ? "general" : "space"; // "space" | "general"
    this.mode = localStorage.getItem("notes.viewMode") === "raw" ? "raw" : "live"; // "live" | "raw"
    this.activeBlockIdx = null;
    this.suppressBlockChange = false;
    this.loadedBucket = null;
    this.loadedNoteId = null;
    this.noteId = null; // explicit user selection; null = follow bucket active
    this.suppressTitleChange = false;
    this.titleDirty = false;
    this.confirmDeleteAt = 0;
    this.suppressChange = false;
    this.saveSeq = 0;
    this.saveStatus = "";
    this.memSearchOpen = false;
    this.memSearchBusy = false;
    this.memSearchResult = "";
    this.memSearchInput = InputState.new({ placeholder: "Search ai-memory..." });
    this.memSearchInput.on("submit", (_ev, cx) => this.runMemorySearch(cx));

    this.lineInput = InputState.new({ placeholder: "" });
    this.blockInput = TextareaState.new({ placeholder: "", rows: 4 });
    this.titleInput = InputState.new({ placeholder: "Note title" });
    this.titleInput.on("change", (_ev, _cx) => {
      if (this.suppressTitleChange) return;
      this.titleDirty = true;
      this.applyTitle(this.titleInput.value() ?? "");
    });
    this.titleInput.on("submit", (_ev, cx) => {
      this.titleDirty = false;
      const bucketObj = this.getBucket(this.loadedBucket ?? this.currentBucket());
      const note = findNote(bucketObj, this.loadedNoteId);
      const title = (this.titleInput.value() ?? "").trim();
      if (!note || !title) {
        this.setTitleInput(note?.title ?? "");
      } else {
        this.applyTitle(title);
        const fresh = findNote(this.getBucket(this.loadedBucket ?? this.currentBucket()), this.loadedNoteId);
        this.setTitleInput(fresh?.title ?? title);
      }
      cx.notify();
    });

    this.lineInput.on("change", (_ev, cx) => {
      if (this.suppressBlockChange || this.activeBlockIdx === null) return;
      this.commitActiveBlockValue(this.lineInput.value() ?? "", cx);
    });
    this.lineInput.on("submit", (_ev, cx) => {
      if (this.activeBlockIdx === null) return;
      this.handleLineEnter(cx);
    });
    this.blockInput.on("change", (_ev, cx) => {
      if (this.suppressBlockChange || this.activeBlockIdx === null) return;
      this.commitActiveBlockValue(this.blockInput.value() ?? "", cx);
    });

    const t = theme();
    const initialBucket = this.currentBucket();
    const initialBucketObj = this.getBucket(initialBucket);
    const initialNote = findNote(initialBucketObj, initialBucketObj.active);
    const initialText = initialNote?.content ?? "";
    this.loadedBucket = initialBucket;
    this.loadedNoteId = initialNote?.id ?? initialBucketObj.active;
    this.syncedBucketText = initialText;
    this.setTitleInput(initialNote?.title ?? "Main");
    this.searchQuery = "";
    this.searchInput = InputState.new({ placeholder: "Filter notes…" });
    this.searchInput.on("change", (_ev, cx) => {
      this.searchQuery = this.searchInput.value() ?? "";
      cx.notify();
    });

    this.editor = EditorState.new({
      language: "md",
      readonly: false,
      line_numbers: false,
      folding: false,
      soft_wrap: true,
      value: initialText,
      font_family: settings().font_family,
      font_size: 12.5,
      syntax: {
        keyword: t.ansi5,
        string: t.ansi2,
        comment: t.dim,
        function: t.ansi4,
        type: t.ansi3,
        number: t.ansi1,
        constant: t.ansi6,
        heading: t.accent,
        strong: t.foreground,
        emphasis: t.foreground,
        code: t.ansi2,
        quote: t.dim,
        list: t.accent,
        link: t.ansi4,
      },
    });

    this.editor.on("change", (_ev, cx) => {
      if (this.suppressChange) return;
      const bucket = this.loadedBucket ?? this.currentBucket();
      const noteId = this.loadedNoteId;
      const val = this.editor.value();
      const seq = ++this.saveSeq;
      this.saveStatus = "saving";
      cx.notify();
      cx.timer.after(350, (timerCx) => {
        if (this.saveSeq !== seq) return;
        this.writeNoteContent(bucket, noteId, val);
        if (this.loadedBucket === bucket && this.loadedNoteId === noteId) this.syncedBucketText = val;
        this.saveStatus = "saved";
        timerCx.notify();
        timerCx.timer.after(1800, (tCx) => {
          if (this.saveSeq === seq && this.saveStatus === "saved") {
            this.saveStatus = "";
            tCx.notify();
          }
        });
      });
    });
  }

  getData() {
    const raw = shared(STORE_KEY);
    return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  }

  getBucket(bucketKey) {
    return normalizeBucket(this.getData()[bucketKey]);
  }

  writeBucket(bucketKey, bucketObj) {
    setShared(STORE_KEY, { ...this.getData(), [bucketKey]: normalizeBucket(bucketObj) });
  }

  writeNoteContent(bucketKey, noteId, content) {
    const bucketObj = this.getBucket(bucketKey);
    const note = findNote(bucketObj, noteId) ?? bucketObj.notes[0];
    if (!note) return;
    note.content = content ?? "";
    this.writeBucket(bucketKey, bucketObj);
  }

  setTitleInput(title) {
    this.suppressTitleChange = true;
    this.titleInput.set_value(title ?? "");
    this.suppressTitleChange = false;
    this.titleDirty = false;
  }

  applyTitle(rawTitle) {
    const title = (rawTitle ?? "").trim();
    if (!title || !this.loadedBucket || !this.loadedNoteId) return;
    const bucketObj = this.getBucket(this.loadedBucket);
    const note = findNote(bucketObj, this.loadedNoteId);
    if (!note || note.title === title) return;
    note.title = title;
    this.writeBucket(this.loadedBucket, bucketObj);
  }

  // Persist unsaved editor edits for the currently loaded (bucket, note),
  // unless shared already holds a newer external value and the editor is
  // clean-but-stale (CLI wrote since our last sync).
  flushEditor() {
    if (!this.loadedBucket || !this.loadedNoteId) return;
    const curVal = this.editor.value() ?? "";
    const bucketObj = this.getBucket(this.loadedBucket);
    const note = findNote(bucketObj, this.loadedNoteId);
    const sharedVal = note?.content ?? "";
    const synced = this.syncedBucketText ?? null;
    if (synced === null || curVal !== synced || sharedVal === synced) {
      if (note) {
        note.content = curVal;
        this.writeBucket(this.loadedBucket, bucketObj);
      }
    }
  }

  loadNoteIntoEditor(bucketKey, noteId) {
    const bucketObj = this.getBucket(bucketKey);
    const note = findNote(bucketObj, noteId) ?? findNote(bucketObj, bucketObj.active) ?? bucketObj.notes[0];
    this.loadedBucket = bucketKey;
    this.loadedNoteId = note?.id ?? bucketObj.active;
    const text = note?.content ?? "";
    this.syncedBucketText = text;
    this.suppressChange = true;
    this.editor.set_value(text);
    this.suppressChange = false;
    this.activeBlockIdx = null;
    this.confirmDeleteAt = 0;
    this.setTitleInput(note?.title ?? "Main");
    this.saveStatus = "";
  }

  switchNote(nextId, cx) {
    if (!this.loadedBucket || nextId === this.loadedNoteId) return;
    this.flushEditor();
    this.noteId = nextId;
    this.loadNoteIntoEditor(this.loadedBucket, nextId);
    cx.notify();
  }

  createNote(cx) {
    if (!this.loadedBucket) return;
    this.flushEditor();
    const bucketObj = this.getBucket(this.loadedBucket);
    const entry = {
      id: newNoteId(bucketObj),
      title: uniqueTitle(bucketObj, "Untitled"),
      content: "",
    };
    bucketObj.notes.push(entry);
    bucketObj.active = entry.id;
    this.noteId = entry.id;
    this.writeBucket(this.loadedBucket, bucketObj);
    this.loadNoteIntoEditor(this.loadedBucket, entry.id);
    cx.timer.after(30, () => {
      this.titleInput.focus();
      const len = entry.title.length;
      this.titleInput.set_selected_range({ start: 0, end: len });
    });
    cx.notify();
  }

  runMemorySearch(cx) {
    const q = (this.memSearchInput?.value() ?? "").trim();
    if (!q || this.memSearchBusy) return;
    this.memSearchBusy = true;
    this.memSearchResult = "";
    cx.notify();
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(`${home()}/.local/bin/james-herdr`, ["--agent", "memory", "search", q]);
        this.memSearchResult =
          res && res.code === 0 && res.stdout?.trim()
            ? res.stdout.trim().slice(0, 1500)
            : (res?.stderr?.trim() || "No memory results found.");
      } catch {
        this.memSearchResult = "Memory search failed.";
      } finally {
        this.memSearchBusy = false;
        spawnCx.notify();
      }
    });
  }

  deleteCurrentNote(cx) {
    if (!this.loadedBucket || !this.loadedNoteId) return;
    const bucketObj = this.getBucket(this.loadedBucket);
    if (bucketObj.notes.length <= 1) return;
    const idx = bucketObj.notes.findIndex((n) => n.id === this.loadedNoteId);
    const removed = idx >= 0 ? { ...bucketObj.notes[idx] } : null;
    this.confirmDeleteAt = 0;
    const kept = bucketObj.notes.filter((n) => n.id !== this.loadedNoteId);
    bucketObj.notes = kept;
    const next = findNote({ notes: kept }, "main") ?? kept[0];
    bucketObj.active = next.id;
    this.noteId = null;
    this.writeBucket(this.loadedBucket, bucketObj);
    this.loadNoteIntoEditor(this.loadedBucket, next.id);
    if (removed) {
      pushUndo({
        kind: "note.delete",
        label: removed.title,
        payload: { bucket: this.loadedBucket, note: removed, index: idx },
      });
      appNotify({
        title: "Deleted note page",
        body: `"${String(removed.title ?? "Untitled").slice(0, 60)}" — Ctrl+Z or Undo within 5s`,
        level: "info",
        timeout: UNDO_TTL_MS,
        action: { name: "better-sidebar.undo" },
      });
    }
    cx.notify();
  }

  migrateLegacyIfNeeded(info) {
    if (!info) return;
    // Canonical target: project id, else the space folder bucket (the same
    // bucket the CLI writes to for a non-project --space).
    const target =
      info.proj?.id ||
      (info.space?.folder ? info.space.folder.replace(/\/+$/, "") : null);
    if (!target) return;
    const data = this.getData();
    const legacyKeys = new Set(
      [
        ...(info.proj?.spaceIds ?? []),
        ...(info.proj?.folders ?? []).map((f) => f.path).filter(Boolean),
        info.space?.id,
        info.folder,
      ].filter((k) => k && k !== target && k !== GLOBAL_KEY)
    );
    // Older builds bucketed by focused-pane cwd, leaving notes under
    // subdirectory paths of the project/space folder. Fold any such
    // path-keyed bucket into the canonical target.
    const roots = [
      ...(info.proj?.folders ?? []).map((f) => f.path),
      info.space?.folder,
      info.folder,
    ]
      .filter(Boolean)
      .map((p) => String(p).replace(/\/+$/, ""));
    for (const k of Object.keys(data)) {
      if (k === target || k === GLOBAL_KEY) continue;
      const nk = String(k).replace(/\/+$/, "");
      if (roots.some((r) => nk === r || nk.startsWith(`${r}/`))) legacyKeys.add(k);
    }
    let next = null;
    for (const k of legacyKeys) {
      if (!(k in data)) continue;
      const legacyBucket = normalizeBucket(data[k]);
      const val = legacyBucket.notes.map((n) => n.content).join("\n\n").trim();
      if (!next) next = { ...data };
      if (val) {
        const targetBucket = normalizeBucket(next[target]);
        const mainNote = findNote(targetBucket, "main") ?? targetBucket.notes[0];
        const cur = (mainNote?.content ?? "").trim();
        if (mainNote) mainNote.content = cur ? `${cur}\n\n${val}` : val;
        // Preserve extra titled pages from the legacy bucket, if any.
        for (const n of legacyBucket.notes) {
          if (n.id !== "main" && !findNote(targetBucket, n.id)) {
            targetBucket.notes.push({ ...n, title: uniqueTitle(targetBucket, n.title) });
          }
        }
        next[target] = targetBucket;
      }
      delete next[k];
    }
    if (next) setShared(STORE_KEY, next);
  }

  currentBucket() {
    return this.tab === "general" ? GLOBAL_KEY : activeSpaceInfo().scopeId;
  }

  switchBucket(nextBucket) {
    if (this.loadedBucket === nextBucket) {
      // Same bucket (e.g. tab re-click): still follow an explicit/active
      // target when the loaded note no longer matches it.
      return;
    }
    this.flushEditor();
    this.noteId = null;
    const bucketObj = this.getBucket(nextBucket);
    this.loadNoteIntoEditor(nextBucket, bucketObj.active);
  }

  saveTextNow(nextText, cx) {
    const bucket = this.loadedBucket ?? this.currentBucket();
    const noteId = this.loadedNoteId ?? this.getBucket(bucket).active;
    this.suppressChange = true;
    this.editor.set_value(nextText);
    this.suppressChange = false;
    const seq = ++this.saveSeq;
    this.writeNoteContent(bucket, noteId, nextText);
    this.syncedBucketText = nextText;
    this.saveStatus = "saved";
    cx.notify();
    cx.timer.after(1800, (tCx) => {
      if (this.saveSeq === seq && this.saveStatus === "saved") {
        this.saveStatus = "";
        tCx.notify();
      }
    });
  }

  commitActiveBlockValue(newBlockText, cx) {
    const cur = this.editor.value() ?? "";
    const blocks = parseBlocks(cur);
    const blk = blocks[this.activeBlockIdx];
    if (!blk) return;
    const lines = cur.split("\n");
    const replacement = newBlockText.split("\n");
    lines.splice(blk.startLine, blk.endLine - blk.startLine + 1, ...replacement);
    this.saveTextNow(lines.join("\n"), cx);
  }

  activateBlock(idx, blocks, cx, cursorCol = null) {
    const blk = blocks[idx];
    if (!blk) return;
    this.activeBlockIdx = idx;
    this.suppressBlockChange = true;
    if (blk.isCodeBlock) {
      this.blockInput.set_value(blk.text);
      const pos = cursorCol === null ? blk.text.length : Math.max(0, Math.min(cursorCol, blk.text.length));
      cx.timer.after(15, () => {
        this.blockInput.focus();
        this.blockInput.set_selected_range({ start: pos, end: pos });
      });
    } else {
      this.lineInput.set_value(blk.text);
      const pos = cursorCol === null ? blk.text.length : Math.max(0, Math.min(cursorCol, blk.text.length));
      cx.timer.after(15, () => {
        this.lineInput.focus();
        this.lineInput.set_selected_range({ start: pos, end: pos });
      });
    }
    this.suppressBlockChange = false;
    cx.notify();
  }

  selectWholeDocument(cx) {
    const val = this.editor.value() ?? "";
    this.activeBlockIdx = null;
    this.mode = "raw";
    this.tempRawFromSelectAll = true;
    cx.timer.after(15, () => {
      this.editor.focus();
      this.editor.set_selected_range({ start: 0, end: val.length });
    });
    cx.notify();
  }

  // Ctrl+A always works in two steps: 1st press selects the current line/block,
  // 2nd press (within 2s) selects the whole note.
  handleCtrlA(isCodeBlock, cx) {
    const now = Date.now();
    if (this.lastCtrlAAt && now - this.lastCtrlAAt < 2000) {
      this.lastCtrlAAt = 0;
      this.selectWholeDocument(cx);
      return;
    }
    this.lastCtrlAAt = now;
    const state = isCodeBlock ? this.blockInput : this.lineInput;
    const len = (state.value() ?? "").length;
    cx.timer.after(5, () => state.set_selected_range({ start: 0, end: len }));
  }

  // Counts each physical Ctrl+A press exactly once, whether the native input
  // swallows key_down (select-all action) or not.
  ctrlAKeyDown(ev, isCodeBlock, cx) {
    const k = (ev?.key ?? ev?.keystroke ?? "").toLowerCase();
    const mod = Boolean(ev?.modifiers?.control || ev?.modifiers?.platform);
    if (!(mod && k === "a")) return false;
    if (!this.ctrlAPressHandled) {
      this.ctrlAPressHandled = true;
      this.handleCtrlA(isCodeBlock, cx);
    }
    return true;
  }

  ctrlAKeyUp(ev, isCodeBlock, cx) {
    const k = (ev?.key ?? ev?.keystroke ?? "").toLowerCase();
    if (k !== "a") return;
    if (!this.ctrlAPressHandled && (ev?.modifiers?.control || ev?.modifiers?.platform)) {
      this.handleCtrlA(isCodeBlock, cx);
    }
    this.ctrlAPressHandled = false;
  }

  handleLineEnter(cx) {
    const cur = this.editor.value() ?? "";
    const blocks = parseBlocks(cur);
    const blk = blocks[this.activeBlockIdx];
    if (!blk) return;
    const val = this.lineInput.value() ?? "";
    const range = this.lineInput.selected_range?.() ?? { start: val.length, end: val.length };
    const before = val.slice(0, range.start);
    const after = val.slice(range.end);
    const lines = cur.split("\n");

    let nextPrefix = "";
    const taskMatch = /^(\s*- \[[ xX]\] )(.*)$/.exec(before);
    const listMatch = /^(\s*[-*] )(.*)$/.exec(before);
    const quoteMatch = /^(\s*> )(.*)$/.exec(before);
    if (taskMatch && taskMatch[2].trim() === "" && after.trim() === "") {
      lines[blk.startLine] = "";
    } else if (listMatch && listMatch[2].trim() === "" && after.trim() === "") {
      lines[blk.startLine] = "";
    } else if (quoteMatch && quoteMatch[2].trim() === "" && after.trim() === "") {
      lines[blk.startLine] = "";
    } else {
      if (taskMatch) nextPrefix = taskMatch[1].replace(/\[[xX]\]/, "[ ]");
      else if (listMatch) nextPrefix = listMatch[1];
      else if (quoteMatch) nextPrefix = quoteMatch[1];
      lines[blk.startLine] = before;
    }

    lines.splice(blk.endLine + 1, 0, `${nextPrefix}${after}`);
    const nextText = lines.join("\n");
    this.saveTextNow(nextText, cx);
    const nextBlocks = parseBlocks(nextText);
    const targetIdx = Math.min(this.activeBlockIdx + 1, nextBlocks.length - 1);
    this.activateBlock(targetIdx, nextBlocks, cx, nextPrefix.length);
  }

  mergeWithPreviousLine(cx) {
    const cur = this.editor.value() ?? "";
    const blocks = parseBlocks(cur);
    if (blocks.length <= 1 || this.activeBlockIdx <= 0) return;
    const blk = blocks[this.activeBlockIdx];
    const prev = blocks[this.activeBlockIdx - 1];
    if (!blk || !prev || blk.isCodeBlock || prev.isCodeBlock) return;
    const lines = cur.split("\n");
    const joinCol = prev.text.length;
    lines[prev.startLine] = `${prev.text}${this.lineInput.value() ?? ""}`;
    lines.splice(blk.startLine, 1);
    const nextText = lines.join("\n");
    this.saveTextNow(nextText, cx);
    const nextBlocks = parseBlocks(nextText);
    this.activateBlock(this.activeBlockIdx - 1, nextBlocks, cx, joinCol);
  }

  insertSnippet(snippet, newLine = false, cx) {
    if (this.mode === "live") {
      if (this.activeBlockIdx !== null) {
        const curLine = this.lineInput.value() ?? "";
        const range = this.lineInput.selected_range?.() ?? { start: curLine.length, end: curLine.length };
        const nextLine = newLine && !curLine.trim()
          ? snippet
          : `${curLine.slice(0, range.start)}${snippet}${curLine.slice(range.end)}`;
        const nextCol = newLine && !curLine.trim() ? snippet.length : range.start + snippet.length;
        this.suppressBlockChange = true;
        this.lineInput.set_value(nextLine);
        this.suppressBlockChange = false;
        this.commitActiveBlockValue(nextLine, cx);
        cx.timer.after(15, () => {
          this.lineInput.focus();
          this.lineInput.set_selected_range({ start: nextCol, end: nextCol });
        });
        return;
      }
      const cur = this.editor.value() ?? "";
      const nextText = cur ? (cur.endsWith("\n") ? `${cur}${snippet}` : `${cur}\n${snippet}`) : snippet;
      this.saveTextNow(nextText, cx);
      const nextBlocks = parseBlocks(nextText);
      this.activateBlock(nextBlocks.length - 1, nextBlocks, cx, snippet.length);
      return;
    }
    this.editor.replace(snippet);
    this.editor.focus();
    cx.notify();
  }

  render() {
    const t = theme();
    const info = activeSpaceInfo();
    this.migrateLegacyIfNeeded(info);
    const wantBucket = this.currentBucket();
    if (wantBucket !== this.loadedBucket) {
      this.switchBucket(wantBucket);
    }

    // External changes (e.g. `jh note set/add/rename/activate` via CLI,
    // synced into shared by better-sidebar) must reach the editor. Reload
    // only when the editor is clean (no unsaved local edits), so typing is
    // never clobbered. Unless the user explicitly picked a page, follow the
    // bucket's active page (CLI `activate` moves the UI too).
    const extBucket = this.getBucket(this.loadedBucket);
    const extNote = findNote(extBucket, this.loadedNoteId);
    const editorNow = this.editor.value() ?? "";
    const editorClean = editorNow === (this.syncedBucketText ?? "");
    if (!extNote) {
      const fallback = findNote(extBucket, extBucket.active) ?? extBucket.notes[0];
      if (fallback && editorClean) {
        this.loadNoteIntoEditor(this.loadedBucket, fallback.id);
      }
    } else {
      if (!this.noteId && this.loadedNoteId !== extBucket.active && editorClean) {
        this.loadNoteIntoEditor(this.loadedBucket, extBucket.active);
      } else {
        const externalText = extNote.content ?? "";
        const syncedText = this.syncedBucketText ?? "";
        if (externalText !== syncedText && externalText !== editorNow && editorClean) {
          this.suppressChange = true;
          this.editor.set_value(externalText);
          this.suppressChange = false;
          this.syncedBucketText = externalText;
          this.activeBlockIdx = null;
        }
        if (!this.titleDirty && (this.titleInput.value() ?? "") !== extNote.title) {
          this.setTitleInput(extNote.title);
        }
      }
    }
    const bucketObj = this.getBucket(this.loadedBucket);

    const val = this.editor.value() ?? "";
    const lineCount = val ? val.split("\n").length : 0;
    const charCount = val.length;

    const tabBtn = (id, label) => {
      const active = this.tab === id;
      return h_flex()
        .id(`notes-tab-${id}`)
        .flex_1()
        .h(28)
        .px(8)
        .rounded(6)
        .items_center()
        .justify_center()
        .cursor_pointer()
        .border_1()
        .border_color(active ? t.accent : t.border)
        .bg(active ? t.selected : t.raised)
        .text_size(12)
        .font_weight(active ? 600 : 400)
        .text_color(active ? t.foreground : t.muted)
        .hover((s) => s.bg(t.hover))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.tab = id;
          this.switchBucket(this.currentBucket());
          cx.notify();
        })
        .child(label);
    };

    const clearBtn = h_flex()
      .id("notes-clear-btn")
      .px(6)
      .h(20)
      .rounded(5)
      .items_center()
      .cursor_pointer()
      .text_size(11)
      .text_color(t.dim)
      .hover((s) => s.bg(t.hover).text_color(t.foreground))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        tipState.id = null;
        this.activeBlockIdx = null;
        this.saveTextNow("", cx);
      })
      .child(tr("notes.clear"));

    const fmtBtn = (id, label, snippet, newLine = false) =>
      h_flex()
        .id(`notes-fmt-${id}`)
        .h(20)
        .px(6)
        .rounded(4)
        .items_center()
        .justify_center()
        .cursor_pointer()
        .text_size(10.5)
        .font_weight(500)
        .text_color(t.muted)
        .hover((s) => s.bg(t.hover).text_color(t.foreground))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.insertSnippet(snippet, newLine, cx);
        })
        .child(label);

    const q = (this.searchQuery ?? "").trim().toLowerCase();
    // Full-page general view lists notes from every bucket (like todos page).
    const allNotes = this.fixedGeneral
      ? Object.entries(this.getData()).flatMap(([bk, b]) => {
          const list = typeof b === "string" ? normalizeBucket(b).notes : Array.isArray(b?.notes) ? b.notes : [];
          return list.map((n) => ({ ...n, _bucket: bk }));
        })
      : bucketObj.notes;
    const visibleNotes = q
      ? allNotes.filter((n) =>
          `${n.title ?? ""} ${n.content ?? ""}`.toLowerCase().includes(q)
        )
      : allNotes;

    return v_flex()
      .id("james-notes")
      .size_full()
      .min_h(0)
      .when(!this.fixedGeneral, (el) =>
        el.rounded(10).overflow_hidden().border_1().border_color(t.border)
      )
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .on_key_down((ev, cx) => {
        if (ev.key === "escape" && this.searchQuery) {
          this.searchQuery = "";
          this.searchInput.set_value("");
          cx.stop_propagation();
          cx.notify();
        }
      })
      // Consistent Panel Header
      .child(
        h_flex()
          .h(this.fixedGeneral ? 44 : 36)
          .flex_none()
          .px(this.fixedGeneral ? 16 : 12)
          .gap(8)
          .items_center()
          .when(!this.fixedGeneral, (el) => el.rounded_t(9))
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(div().font_semibold().text_size(this.fixedGeneral ? 14 : 13).child(tr("notes.title")))
          .child(
            div()
              .px(6)
              .py(1)
              .rounded(999)
              .border_1()
              .border_color(t.border)
              .bg(t.background)
              .text_size(10.5)
              .text_color(t.muted)
              .child(`${allNotes.length} ${allNotes.length === 1 ? "note" : "notes"}`)
          )
          .child(
            div()
              .flex_1()
              .min_w(0)
              .truncate()
              .text_right()
              .text_size(11)
              .text_color(t.dim)
              .child(
                this.fixedGeneral
                  ? "Esc clear · " + tr("todos.general")
                  : this.tab === "general"
                    ? tr("todos.general")
                    : info.label
              )
          )
          .child(
            h_flex()
              .id("notes-mode-toggle")
              .h(22)
              .px(8)
              .rounded(5)
              .items_center()
              .cursor_pointer()
              .border_1()
              .border_color(this.mode === "raw" ? t.accent : t.border)
              .bg(this.mode === "raw" ? t.selected : t.raised)
              .text_size(11)
              .font_weight(500)
              .text_color(this.mode === "raw" ? t.foreground : t.muted)
              .hover((s) => s.bg(t.hover).text_color(t.foreground))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                this.activeBlockIdx = null;
                this.tempRawFromSelectAll = false;
                this.mode = this.mode === "raw" ? "live" : "raw";
                localStorage.setItem("notes.viewMode", this.mode);
                if (this.mode === "raw") cx.timer.after(15, () => this.editor.focus());
                cx.notify();
              })
              .child(this.mode === "raw" ? "Live" : "Raw")
          )
      )
      // Scope Tabs
      .when(!this.fixedGeneral, (el) =>
        el.child(
          h_flex()
            .px(10)
            .pt(10)
            .pb(8)
            .gap(6)
            .border_b(1)
            .border_color(t.border)
            .child(tabBtn("space", info.proj ? "Project" : tr("todos.space")))
            .child(tabBtn("general", tr("todos.general")))
        )
      )
      // Pages list (left) + editor column (title bar, toolbar, editor)
      .child(
        h_flex()
          .flex_1()
          .min_h(0)
          .items_stretch()
          .child(
            v_flex()
              .w(136)
              .flex_none()
              .h_full()
              .min_h(0)
              .border_r(1)
              .border_color(t.border)
              .bg(t.chrome ?? t.background)
              .child(
                h_flex()
                  .id("notes-new-btn")
                  .h(32)
                  .flex_none()
                  .px(10)
                  .gap(6)
                  .items_center()
                  .cursor_pointer()
                  .border_b(1)
                  .border_color(t.border)
                  .text_size(12)
                  .font_weight(600)
                  .text_color(t.accent)
                  .hover((s) => s.bg(t.hover))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.createNote(cx);
                  })
                  .child(div().child("+"))
                  .child(div().flex_1().min_w(0).truncate().child(tr("notes.new")))
              )
              .child(
                h_flex()
                  .h(28)
                  .flex_none()
                  .px(6)
                  .gap(4)
                  .items_center()
                  .border_b(1)
                  .border_color(t.border)
                  .bg(t.background)
                  .child(
                    Input.new(this.searchInput)
                      .flex_1()
                      .text_size(11.5)
                      .text_color(t.foreground)
                  )
                  .when(Boolean(q), (c) =>
                    c.child(
                      div()
                        .id("notes-search-clear")
                        .text_size(11)
                        .text_color(t.dim)
                        .cursor_pointer()
                        .hover((s) => s.text_color(t.foreground))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.searchQuery = "";
                          this.searchInput.set_value("");
                          cx.notify();
                        })
                        .child("×")
                    )
                  )
              )
              .child(
                v_flex()
                  .flex_1()
                  .min_h(0)
                  .overflow_y_scrollbar()
                  .p(6)
                  .gap(2)
                  .when(visibleNotes.length === 0, (col) =>
                    col.child(
                      div()
                        .px(6)
                        .py(8)
                        .text_size(11)
                        .text_color(t.dim)
                        .child(q ? "No matching notes." : "No notes yet.")
                    )
                  )
                  .children(
                    visibleNotes.map((note) => {
                      const noteBucket = note._bucket ?? this.loadedBucket;
                      const active = note.id === this.loadedNoteId && noteBucket === this.loadedBucket;
                      return h_flex()
                        .id(`notes-page-${note.id}`)
                        .px(8)
                        .py(5)
                        .rounded(6)
                        .items_center()
                        .gap(6)
                        .cursor_pointer()
                        .bg(active ? t.selected : t.background)
                        .border_1()
                        .border_color(active ? t.accent : t.border)
                        .text_size(12)
                        .font_weight(active ? 600 : 400)
                        .text_color(active ? t.foreground : t.muted)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          if (noteBucket !== this.loadedBucket) this.switchBucket(noteBucket);
                          this.switchNote(note.id, cx);
                          cx.notify();
                        })
                        .child(div().flex_1().min_w(0).truncate().child(note.title))
                        .when(this.fixedGeneral, (el) =>
                          el.child(
                            div()
                              .flex_none()
                              .max_w(80)
                              .truncate()
                              .text_size(10.5)
                              .text_color(noteBucket === GLOBAL_KEY ? t.muted : t.accent)
                              .child(bucketLabel(noteBucket))
                          )
                        );
                    })
                  )
              )
          )
          .child(
            v_flex()
              .flex_1()
              .min_w(0)
              .h_full()
              .min_h(0)
              // Title Bar (rename current page / delete it)
              .child(
                h_flex()
                  .h(32)
                  .flex_none()
                  .px(10)
                  .gap(8)
                  .items_center()
                  .border_b(1)
                  .border_color(t.border)
                  .bg(t.chrome ?? t.background)
                  .child(
                    Input.new(this.titleInput)
                      .flex_1()
                      .min_w(0)
                      .font_family(settings().font_family)
                      .text_size(13)
                      .font_weight(600)
                      .text_color(t.foreground)
                  )
                  .when(shared("james.aiMemoryAvailable") === true, (el) =>
                    el.child(
                      h_flex()
                        .id("notes-mem-search-btn")
                        .h(22)
                        .px(8)
                        .rounded(5)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(this.memSearchOpen ? t.accent : t.border)
                        .bg(this.memSearchOpen ? t.selected : t.raised)
                        .text_size(11)
                        .font_weight(500)
                        .text_color(this.memSearchOpen ? t.accent : t.muted)
                        .hover((s) => s.bg(t.hover).text_color(t.foreground))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.memSearchOpen = !this.memSearchOpen;
                          cx.notify();
                        })
                        .child("Memory")
                    )
                  )
                  .child(
                    h_flex()
                      .id("notes-delete-btn")
                      .h(22)
                      .px(8)
                      .rounded(5)
                      .items_center()
                      .cursor_pointer()
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .text_size(11)
                      .font_weight(500)
                      .text_color(bucketObj.notes.length <= 1 ? t.dim : t.muted)
                      .hover((s) => s.bg(t.hover).text_color(t.foreground))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.deleteCurrentNote(cx);
                      })
                      .child(tr("notes.delete"))
                  )
              )
              // Formatting Toolbar
              .child(
        h_flex()
          .h(28)
          .flex_none()
          .px(10)
          .gap(2)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.background)
          .child(fmtBtn("h1", "H1", "# ", true))
          .child(fmtBtn("h2", "H2", "## ", true))
          .child(fmtBtn("bold", "B", "**text**", false))
          .child(fmtBtn("italic", "I", "*text*", false))
          .child(fmtBtn("code", "`code`", "`code`", false))
          .child(fmtBtn("fence", "```", "```\n\n```", true))
          .child(fmtBtn("list", "• List", "- ", true))
          .child(fmtBtn("task", "☐ Task", "- [ ] ", true))
          .child(fmtBtn("quote", ">", "> ", true))
      )
      .when(this.memSearchOpen && shared("james.aiMemoryAvailable") === true, (el) =>
        el.child(
          v_flex()
            .flex_none()
            .px(10)
            .py(6)
            .gap(4)
            .border_b(1)
            .border_color(t.border)
            .bg(t.raised)
            .child(
              h_flex()
                .gap(6)
                .items_center()
                .child(
                  Input.new(this.memSearchInput)
                    .flex_1()
                    .min_w(0)
                    .font_family(settings().font_family)
                    .text_size(11.5)
                    .text_color(t.foreground)
                )
                .child(
                  h_flex()
                    .id("notes-mem-search-go")
                    .h(22)
                    .px(8)
                    .rounded(5)
                    .items_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(t.border)
                    .text_size(10.5)
                    .text_color(t.foreground)
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.runMemorySearch(cx);
                    })
                    .child(this.memSearchBusy ? "…" : "Search")
                )
            )
            .when(Boolean(this.memSearchResult), (resEl) =>
              resEl.child(
                div()
                  .text_size(11)
                  .text_color(t.muted)
                  .max_h(120)
                  .overflow_y_scrollbar()
                  .child(this.memSearchResult)
              )
            )
        )
      )
      // Raw Editor Mode (also entered automatically on Ctrl+A with full text selected!)
      .when(this.mode === "raw", (el) =>
        el.child(
          div()
            .flex_1()
            .min_h(0)
            .p(8)
            .on_key_down((ev, cx) => {
              const k = (ev?.key ?? ev?.keystroke ?? "").toLowerCase();
              if (k === "escape" && this.tempRawFromSelectAll) {
                this.tempRawFromSelectAll = false;
                this.mode = "live";
                cx.notify();
              }
            })
            .child(Editor.new(this.editor).size_full())
        )
      )
      // Obsidian-style Live Preview Mode
      .when(this.mode === "live", (el) => {
        const blocks = parseBlocks(val);
        return el.child(
          v_flex()
            .id("notes-live-scroll")
            .flex_1()
            .min_h(0)
            .overflow_y_scrollbar()
            .p(14)
            .gap(1)
            .cursor_text()
            .on_mouse_down("left", (_ev, cx) => {
              if (this.activeBlockIdx !== null) {
                this.activeBlockIdx = null;
                cx.notify();
                return;
              }
              const lastIdx = blocks.length - 1;
              if (blocks[lastIdx]?.text.trim() === "") {
                this.activateBlock(lastIdx, blocks, cx, 0);
              } else {
                const nextText = val ? `${val}\n` : "";
                this.saveTextNow(nextText, cx);
                const nextBlocks = parseBlocks(nextText);
                this.activateBlock(nextBlocks.length - 1, nextBlocks, cx, 0);
              }
            })
            .children(
              blocks.map((blk, idx) => {
                const isActive = this.activeBlockIdx === idx;
                if (isActive) {
                  if (blk.isCodeBlock) {
                    return v_flex()
                      .id(`notes-blk-edit-${idx}`)
                      .w_full()
                      .p(6)
                      .gap(4)
                      .rounded(6)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .on_mouse_down("left", (_ev, cx) => cx.stop_propagation())
                      .on_key_down((ev, cx) => {
                        if (this.ctrlAKeyDown(ev, true, cx)) return;
                        const k = (ev?.key ?? ev?.keystroke ?? "").toLowerCase();
                        if (k === "escape") {
                          this.activeBlockIdx = null;
                          cx.notify();
                        }
                      })
                      .on_key_up((ev, cx) => this.ctrlAKeyUp(ev, true, cx))
                      .child(
                        Textarea.new(this.blockInput)
                          .w_full()
                          .font_family(settings().font_family)
                          .text_size(12.5)
                          .text_color(t.foreground)
                      );
                  }
                  return h_flex()
                    .id(`notes-blk-edit-${idx}`)
                    .w_full()
                    .px(4)
                    .py(1)
                    .on_mouse_down("left", (_ev, cx) => cx.stop_propagation())
                    .on_key_down((ev, cx) => {
                      if (this.ctrlAKeyDown(ev, false, cx)) return;
                      const k = (ev?.key ?? ev?.keystroke ?? "").toLowerCase();
                      const range = this.lineInput.selected_range?.() ?? { start: 0, end: 0 };
                      const lineLen = (this.lineInput.value() ?? "").length;
                      if (k === "escape") {
                        this.activeBlockIdx = null;
                        cx.notify();
                      } else if ((k === "up" || k === "arrowup") && idx > 0) {
                        this.activateBlock(idx - 1, blocks, cx, range.start);
                      } else if ((k === "down" || k === "arrowdown") && idx < blocks.length - 1) {
                        this.activateBlock(idx + 1, blocks, cx, range.start);
                      } else if ((k === "left" || k === "arrowleft") && range.start === 0 && range.end === 0 && idx > 0) {
                        this.activateBlock(idx - 1, blocks, cx, null);
                      } else if ((k === "right" || k === "arrowright") && range.start === lineLen && range.end === lineLen && idx < blocks.length - 1) {
                        this.activateBlock(idx + 1, blocks, cx, 0);
                      } else if (k === "backspace" && range.start === 0 && range.end === 0 && idx > 0) {
                        this.mergeWithPreviousLine(cx);
                      }
                    })
                    .on_key_up((ev, cx) => this.ctrlAKeyUp(ev, false, cx))
                    .child(
                      Input.new(this.lineInput)
                        .flex_1()
                        .w_full()
                        .font_family(settings().font_family)
                        .text_size(12.5)
                        .text_color(t.foreground)
                    );
                }

                if (blk.text.trim() === "") {
                  return div()
                    .id(`notes-blk-${idx}`)
                    .w_full()
                    .h(18)
                    .cursor_text()
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.activateBlock(idx, blocks, cx, 0);
                    });
                }

                return div()
                  .id(`notes-blk-${idx}`)
                  .w_full()
                  .px(4)
                  .py(1)
                  .cursor_text()
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.activateBlock(idx, blocks, cx, null);
                  })
                  .child(
                    TextView.markdown(
                      `notes-blk-md-${this.loadedBucket ?? "global"}-${this.loadedNoteId ?? "main"}-${idx}`,
                      blk.text
                    )
                      .text_size(12.5)
                      .w_full()
                      .min_w(0)
                      .scrollable(false)
                      .selectable(false)
                  );
              })
            )
        );
      })
          )
      )
      // Footer
      .child(
        h_flex()
          .h(26)
          .flex_none()
          .px(12)
          .gap(8)
          .items_center()
          .rounded_b(9)
          .border_t(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.raised)
          .text_size(10.5)
          .text_color(t.dim)
          .child(
            div().child(
              `${(findNote(bucketObj, this.loadedNoteId)?.title ?? "")} · ${lineCount} ln · ${charCount} ch`
            )
          )
          .child(div().flex_1())
          .when(this.saveStatus === "saving", (el) =>
            el.child(div().child(tr("files.saving")))
          )
          .when(this.saveStatus === "saved", (el) =>
            el.child(div().text_color(t.ansi2).child(tr("files.saved")))
          )
          .when(charCount > 0, (el) =>
            el.child(
              tipAbove("notes-clear-tip", tr("notes.clear_tip"), clearBtn, t, "bottom_right")
            )
          )
      );
  }
}
