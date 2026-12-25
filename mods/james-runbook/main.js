// Project Runbook mod: auto-detected project scripts (package.json, Makefile, Cargo.toml)
// + custom saved commands per Space and General, runnable with 1 click.
import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, Input, InputState, Popup } from "gpui-base";
import { spaces, panes, focused, readTextFile, knownAgents, exec, openOverlay, run, theme, shared, setShared, checking, props, home } from "herdr";
import { tr } from "./i18n.js";
import { fetchLaunchSpec } from "./launch-spec.js";

const ICON = {
  play: "mods/activity-bar/icons/runbook.svg",
  plus: "mods/james-chrome/plus.svg",
  close: "mods/james-chrome/x.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  sparkles: "mods/source-control/icons/sparkles.svg",
  edit: "mods/james-chrome/edit.svg",
};

const STORE_KEY = "james-runbook.custom";
const IGNORED_KEY = "james-runbook.ignored";
const HISTORY_KEY = "james-runbook.history";
const GLOBAL_KEY = "__global__";
const DANGER_RE = /\b(rm\s+-[a-z]*r[a-z]*f?|rm\s+--recursive|sudo\s+|git\s+push\s+(--force|-f)\b|git\s+reset\s+--hard\b|git\s+clean\s+-[a-z]*f|drop\s+table\b|truncate\s+|chmod\s+-R\b|chown\s+-R\b|mkfs\b|dd\s+if=|docker\s+system\s+prune\b)/i;

function isDangerousCmd(item) {
  const parts = item?.kind === "split" ? item.cmds ?? [] : [item?.cmd ?? ""];
  return parts.some((c) => DANGER_RE.test(String(c)));
}

function shortTime(ts) {
  if (!ts) return "";
  const d = new Date(ts);
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  return `${hh}:${mm}`;
}

const tipState = { id: null };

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

const interactiveShellArgv = (cmd, cwd = "") =>
  cwd
    ? [
        "sh",
        "-lc",
        'cd "$1" 2>/dev/null || true; sh -lc "$2"; echo ""; exec "${SHELL:-bash}"',
        "_",
        cwd,
        cmd,
      ]
    : [
        "sh",
        "-lc",
        'sh -lc "$1"; echo ""; exec "${SHELL:-bash}"',
        "_",
        cmd,
      ];

function expandPath(p, on) {
  if (!p) return "";
  const s = String(p).trim();
  if (!on && s === "~") return home();
  if (!on && s.startsWith("~/")) return `${home()}/${s.slice(2)}`;
  return s;
}

function normPath(p, on) {
  const e = expandPath(p, on);
  return e.length > 1 ? e.replace(/\/+$/, "") : e;
}

function activeSpaceInfo() {
  const space = spaces().find((s) => s.active);
  const f = focused();
  const pane = f?.pane ? panes().find((p) => p.pane === f.pane) : null;
  const on =
    f?.pane === null
      ? f.terminal?.includes("/")
        ? f.terminal.split("/")[0]
        : null
      : (space?.machine ?? null);
  const tabIds = new Set((space?.tabs ?? []).map((t) => t.id));
  const livePaneCwd = panes().find((p) => tabIds.has(p.tab) && p.cwd)?.cwd;
  // Canonical bucket folder is the SPACE folder (same as james-todos and the
  // CLI's resolveNoteBucket, which runbook shares), not the pane cwd.
  const folder = space?.folder || pane?.cwd || f?.cwd || livePaneCwd || "";
  const projects = shared("james.projects.v2")?.projects ?? [];
  const normFolder = folder ? normPath(folder, on) : "";
  const proj =
    (space?.id ? projects.find((p) => (p.spaceIds ?? []).includes(space.id)) : null) ??
    (normFolder
      ? projects.find((p) =>
          (p.folders ?? []).some((pf) => {
            const pn = normPath(pf?.path, on);
            return pn && (normFolder === pn || normFolder.startsWith(`${pn}/`));
          }),
        )
      : null) ??
    null;
  const seen = new Set();
  const projectFolders = [];
  const pushFolder = (rawPath, label) => {
    const p = expandPath(rawPath, on);
    const n = normPath(p, on);
    if (!n || seen.has(n)) return;
    seen.add(n);
    projectFolders.push({ path: p, norm: n, label: label || n.split(/[\\/]/).pop() || n });
  };
  if (folder) pushFolder(folder, "");
  for (const pf of proj?.folders ?? []) {
    if (pf?.path) pushFolder(pf.path, pf.label);
  }
  const scopeId = proj?.id || folder || space?.id || GLOBAL_KEY;
  const label = proj?.name || space?.name || folder.split(/[\\/]/).pop() || "Space";
  return { space, folder, on, scopeId, label, proj, projectFolders };
}

export default class JamesRunbook extends View {
  init(_props, cx) {
    this.fixedGeneral = props()?.scope === "general";
    this.tab = this.fixedGeneral ? "general" : "space"; // "space" | "general"
    this.adding = false;
    this.editingId = null;
    this.editingBucket = null;
    this.newKind = "shell"; // "shell" | "agent" | "split"
    this.newCwd = "";
    this.newAgentKey = "__default__";
    this.splitDir = "right"; // "right" | "down" | "grid"
    this.splitInputs = [
      InputState.new({ placeholder: `${tr("runbook.terminal")} 1…` }),
      InputState.new({ placeholder: `${tr("runbook.terminal")} 2…` }),
    ];
    this.installedAgents = [];
    this.detected = [];
    this.detectedKey = "";
    this.loadingDetected = false;
    this.showIgnored = false;
    this.nameInput = InputState.new({ placeholder: tr("runbook.name_placeholder") });
    this.cmdInput = InputState.new({ placeholder: tr("runbook.cmd_placeholder") });
    this.cmdInput.on("submit", (_ev, cx) => this.addCommand(cx));
    this.searchQuery = "";
    this.searchInput = InputState.new({ placeholder: "Filter commands… (/)" });
    this.searchInput.on("change", (_ev, cx) => {
      this.searchQuery = this.searchInput.value() ?? "";
      cx.notify();
    });
    if (!checking()) {
      this.detectProjectScripts(cx);
      this.loadAgents(cx);
    }
  }

  loadAgents(cx) {
    const { on } = activeSpaceInfo();
    cx.spawn(async (spawnCx) => {
      try {
        const opts = on ? { on } : undefined;
        const [list, realRes] = await Promise.all([
          knownAgents(opts),
          exec("jh", ["--agent", "harness", "installed"], opts).catch(() => ({ code: 1, stdout: "" })),
        ]);
        let realBins = null;
        if (realRes.code === 0 && realRes.stdout) {
          try {
            const parsed = JSON.parse(realRes.stdout);
            if (parsed?.ok && Array.isArray(parsed.data?.bins)) {
              realBins = new Set(parsed.data.bins);
            }
          } catch {
            // ignore
          }
        }
        this.installedAgents = (list ?? []).filter((a) => {
          if (!a.installed) return false;
          if (realBins) {
            const bin = a.run?.[0] ?? "";
            return realBins.has(bin) || realBins.has(a.key);
          }
          return true;
        });
        spawnCx.notify();
      } catch {
        // ignore
      }
    });
  }

  getData() {
    const raw = shared(STORE_KEY);
    return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  }

  saveList(bucketKey, list) {
    setShared(STORE_KEY, { ...this.getData(), [bucketKey]: list });
  }

  currentBucket() {
    return this.tab === "general" ? GLOBAL_KEY : activeSpaceInfo().scopeId;
  }

  customCommands(info, data) {
    if (this.fixedGeneral) {
      // Full-page general view lists every bucket (like todos page), not just global.
      return Object.entries(data).flatMap(([bk, list]) =>
        Array.isArray(list)
          ? list.map((item) => ({
              ...item,
              _bucket: bk,
              ...(item.cwd || bk.startsWith("/") ? { cwd: item.cwd || bk } : {}),
            }))
          : []
      );
    }
    if (this.tab === "general") {
      return (data[GLOBAL_KEY] ?? []).map((item) => ({ ...item, _bucket: GLOBAL_KEY }));
    }
    const result = [];
    const seenIds = new Set();
    const seenBuckets = new Set();
    const collect = (bucketKey, fallbackCwd = undefined) => {
      if (!bucketKey || seenBuckets.has(bucketKey)) return;
      seenBuckets.add(bucketKey);
      const list = data[bucketKey];
      if (!Array.isArray(list)) return;
      for (const item of list) {
        if (!item || seenIds.has(item.id)) continue;
        seenIds.add(item.id);
        result.push({
          ...item,
          _bucket: bucketKey,
          ...(item.cwd || fallbackCwd ? { cwd: item.cwd || fallbackCwd } : {}),
        });
      }
    };
    collect(info.scopeId);
    for (const pf of info.projectFolders) {
      collect(pf.path, pf.path);
      collect(pf.norm, pf.path);
    }
    if (info.folder) collect(info.folder, info.folder);
    return result;
  }

  detectProjectScripts(cx) {
    const { on, projectFolders } = activeSpaceInfo();
    const dKey = JSON.stringify({ on: on ?? "", folders: projectFolders.map((f) => f.norm) });
    this.detectedKey = dKey;
    if (projectFolders.length === 0) {
      this.detected = [];
      return;
    }
    const multi = projectFolders.length > 1;
    this.loadingDetected = true;
    cx.spawn(async (spawnCx) => {
      const found = [];
      try {
        const perFolder = await Promise.all(
          projectFolders.map(async (pf, fIdx) => {
            const dir = pf.path;
            const prefix = multi ? `${pf.label} · ` : "";
            const items = [];
            const [pkgRaw, pnpmLock, bunLock, makefileRaw, cargoRaw, composerRaw] = await Promise.all([
              readTextFile(`${dir}/package.json`, { on }).catch(() => null),
              readTextFile(`${dir}/pnpm-lock.yaml`, { on }).catch(() => null),
              readTextFile(`${dir}/bun.lockb`, { on }).catch(() => null),
              readTextFile(`${dir}/Makefile`, { on }).catch(() => null),
              readTextFile(`${dir}/Cargo.toml`, { on }).catch(() => null),
              readTextFile(`${dir}/composer.json`, { on }).catch(() => null),
            ]);
            if (pkgRaw) {
              try {
                const pkg = JSON.parse(pkgRaw);
                const runner = bunLock ? "bun run" : pnpmLock ? "pnpm" : "npm run";
                for (const [k, v] of Object.entries(pkg.scripts ?? {})) {
                  items.push({
                    id: `pkg-${fIdx}-${k}`,
                    name: multi ? `${pf.label}: ${k}` : k,
                    cmd: `${runner} ${k}`,
                    cwd: dir,
                    source: `${prefix}package.json`,
                    detail: String(v),
                  });
                }
              } catch {}
            }
            if (composerRaw) {
              try {
                const comp = JSON.parse(composerRaw);
                for (const [k, v] of Object.entries(comp.scripts ?? {})) {
                  if (k.startsWith("post-") || k.startsWith("pre-")) continue;
                  items.push({
                    id: `comp-${fIdx}-${k}`,
                    name: multi ? `${pf.label}: ${k}` : k,
                    cmd: `composer run ${k}`,
                    cwd: dir,
                    source: `${prefix}composer.json`,
                    detail: Array.isArray(v) ? v.join(" && ") : String(v),
                  });
                }
              } catch {}
            }
            if (makefileRaw) {
              const seen = new Set();
              for (const line of makefileRaw.split("\n")) {
                const m = line.match(/^([a-zA-Z0-9][a-zA-Z0-9_.-]*)\s*:/);
                if (m && !m[1].startsWith(".") && !seen.has(m[1])) {
                  seen.add(m[1]);
                  items.push({
                    id: `make-${fIdx}-${m[1]}`,
                    name: multi ? `${pf.label}: ${m[1]}` : m[1],
                    cmd: `make ${m[1]}`,
                    cwd: dir,
                    source: `${prefix}Makefile`,
                  });
                  if (seen.size >= 16) break;
                }
              }
            }
            if (cargoRaw) {
              for (const [name, cmd] of [
                ["cargo check", "cargo check"],
                ["cargo test", "cargo test"],
                ["cargo run", "cargo run"],
                ["cargo build", "cargo build --release"],
              ]) {
                items.push({
                  id: `cargo-${fIdx}-${name}`,
                  name: multi ? `${pf.label}: ${name}` : name,
                  cmd,
                  cwd: dir,
                  source: `${prefix}Cargo.toml`,
                });
              }
            }
            return items;
          })
        );
        for (const list of perFolder) found.push(...list);
      } finally {
        if (this.detectedKey === dKey) {
          this.detected = found;
          this.loadingDetected = false;
          spawnCx.notify();
        }
      }
    });
  }

  addSplitSlot(value = "", cx) {
    const inp = InputState.new({
      placeholder: `${tr("runbook.terminal")} ${this.splitInputs.length + 1}…`,
      value,
    });
    this.splitInputs.push(inp);
    if (cx) cx.notify();
  }

  removeSplitSlot(idx, cx) {
    if (this.splitInputs.length <= 2) return;
    this.splitInputs.splice(idx, 1);
    cx.notify();
  }

  pickForSplit(cmd, cx) {
    const emptyIdx = this.splitInputs.findIndex((inp) => !(inp.value() ?? "").trim());
    if (emptyIdx >= 0) {
      this.splitInputs[emptyIdx].set_value(cmd);
    } else {
      this.addSplitSlot(cmd, null);
    }
    cx.notify();
  }

  editCommand(item, cx) {
    this.editingId = item.id;
    this.editingBucket = item._bucket || this.currentBucket();
    this.adding = true;
    this.newCwd = item.cwd || "";
    this.nameInput.set_value(item.name || "");
    this.newKind = item.kind === "split" ? "split" : item.kind === "agent" ? "agent" : "shell";
    if (this.newKind === "split") {
      this.splitDir = item.splitDir === "down" || item.splitDir === "grid" ? item.splitDir : "right";
      const cmds = Array.isArray(item.cmds) && item.cmds.length > 0 ? item.cmds : [item.cmd || ""];
      while (cmds.length < 2) cmds.push("");
      this.splitInputs = cmds.map((c, idx) =>
        InputState.new({
          placeholder: `${tr("runbook.terminal")} ${idx + 1}…`,
          value: c,
        })
      );
      this.cmdInput.set_value("");
    } else {
      this.cmdInput.set_value(item.cmd || "");
      this.newAgentKey = item.agentKey || "__default__";
    }
    cx.timer.after(20, () => this.nameInput.focus());
    cx.notify();
  }

  addCommand(cx) {
    const bucket = this.editingId ? (this.editingBucket || this.currentBucket()) : this.currentBucket();
    const list = [...(this.getData()[bucket] ?? [])];

    const upsert = (entry) => {
      if (this.editingId) {
        const idx = list.findIndex((x) => x.id === this.editingId);
        if (idx >= 0) {
          list[idx] = { ...entry, id: this.editingId };
          return;
        }
      }
      list.push(entry);
    };

    if (this.newKind === "split") {
      const cmds = this.splitInputs.map((i) => (i.value() ?? "").trim()).filter(Boolean);
      if (cmds.length < 2) return;
      const name = (this.nameInput.value() ?? "").trim() || cmds.map((c) => c.split(/\s+/)[0]).join(" + ");
      upsert({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        name,
        cmd: cmds.join("  ·  "),
        cmds,
        cwd: this.newCwd || undefined,
        splitDir: this.splitDir,
        kind: "split",
      });
      this.saveList(bucket, list);
      this.nameInput.set_value("");
      this.splitInputs = [
        InputState.new({ placeholder: `${tr("runbook.terminal")} 1…` }),
        InputState.new({ placeholder: `${tr("runbook.terminal")} 2…` }),
      ];
      this.adding = false;
      this.editingId = null;
      this.editingBucket = null;
      cx.notify();
      return;
    }

    const cmd = (this.cmdInput.value() ?? "").trim();
    if (!cmd) return;
    const name = (this.nameInput.value() ?? "").trim() || cmd.split(/\s+/)[0];
    const pickedAgent =
      this.newKind === "agent" && this.newAgentKey !== "__default__"
        ? this.installedAgents.find((a) => a.key === this.newAgentKey)
        : null;
    upsert({
      id: `${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      name,
      cmd,
      cwd: this.newCwd || undefined,
      kind: this.newKind,
      agentKey: this.newKind === "agent" ? this.newAgentKey : null,
      agentName: pickedAgent?.name ?? null,
      agentRun: pickedAgent?.run ?? null,
    });
    this.saveList(bucket, list);
    this.nameInput.set_value("");
    this.cmdInput.set_value("");
    this.adding = false;
    this.editingId = null;
    this.editingBucket = null;
    cx.notify();
  }

  deleteCommand(itemOrId, cx) {
    const bucket = (typeof itemOrId === "object" ? itemOrId?._bucket : null) || this.currentBucket();
    const id = typeof itemOrId === "object" ? itemOrId?.id : itemOrId;
    const list = (this.getData()[bucket] ?? []).filter((c) => c.id !== id);
    this.saveList(bucket, list);
    cx.notify();
  }

  runWithAgent(item) {
    const { space, folder } = activeSpaceInfo();
    const targetFolder = item.cwd || folder || "";
    const def = shared("james.defaultAgent");
    const baseArgv =
      item.agentRun ??
      (item.agentKey && item.agentKey !== "__default__"
        ? this.installedAgents.find((a) => a.key === item.agentKey)?.run
        : null) ??
      def?.run ??
      this.installedAgents[0]?.run;
    if (!baseArgv) {
      openOverlay({
        mod: "james-settings",
        kind: "dialog",
        width: 720,
        height: 580,
        props: { section: "default-agent" },
      });
      return;
    }
    if (this.fixedGeneral) {
      run("layout.select", { stack: "center-stage", child: "work" });
    }
    const bin = (baseArgv[0] ?? "").split("/").pop();
    cx.spawn(async (spawnCx) => {
      const spec = await fetchLaunchSpec({
        harness: bin,
        baseBin: baseArgv[0],
        prompt: item.cmd || undefined,
        extraArgs: baseArgv.slice(1),
      });
      const agentArgv = spec?.argv ?? baseArgv;
      const finalTask = spec ? spec.promptArg : item.cmd;
      const finalArgv = targetFolder
        ? ["sh", "-c", 'cd "$1" 2>/dev/null || true; shift; exec "$@"', "_", targetFolder, ...agentArgv]
        : agentArgv;
      run("tab.new", {
        name: item.name.slice(0, 28),
        space: space?.id,
        ...(targetFolder ? { folder: targetFolder } : {}),
        argv: finalArgv,
        ...(finalTask ? { task: finalTask } : {}),
      });
      spawnCx.notify();
    });
  }

  runSplit(item, cx) {
    const cmds = Array.isArray(item.cmds) ? item.cmds.filter(Boolean) : [];
    if (cmds.length === 0) return;
    const { space, folder } = activeSpaceInfo();
    const targetFolder = item.cwd || folder || "";
    if (this.fixedGeneral) {
      run("layout.select", { stack: "center-stage", child: "work" });
    }
    run("tab.new", {
      name: item.name,
      space: space?.id,
      ...(targetFolder ? { folder: targetFolder } : {}),
      argv: interactiveShellArgv(cmds[0], targetFolder),
    });
    const dir = item.splitDir === "down" ? "down" : item.splitDir === "grid" ? "grid" : "right";
    if (dir === "grid") {
      // pane.go does not reliably move focus between splits, so split explicit
      // pane ids instead: after each split, the one new pane in panes() is the
      // next column/row anchor. Columns are built right-to-left so the binary
      // split tree aligns into rows (4 commands -> 2x2), in reading order.
      const cols = Math.ceil(Math.sqrt(cmds.length));
      const rows = Math.ceil(cmds.length / cols);
      const at = (r, c) => r * cols + c;
      const ops = [];
      for (let c = 1; c < cols; c++) ops.push({ split: "right", col: c - 1, dest: c, idx: at(0, c) });
      for (let c = cols - 1; c >= 0; c--) {
        for (let r = 1; r < rows; r++) {
          if (at(r, c) < cmds.length) ops.push({ split: "down", col: c, dest: c, idx: at(r, c) });
        }
      }
      cx.timer.after(180, (timerCx) => {
        const tabId = focused()?.tab;
        const inTab = () => panes().filter((p) => p.tab === tabId && p.terminal);
        const known = new Set(inTab().map((p) => p.pane));
        const anchors = [inTab()[0]?.pane];
        let pending = null;
        let i = 0;
        const tick = (tickCx) => {
          if (pending) {
            const fresh = inTab().filter((p) => !known.has(p.pane));
            if (fresh.length > 0) {
              known.add(fresh[0].pane);
              anchors[pending.dest] = fresh[0].pane;
              pending = null;
            }
          }
          if (i >= ops.length) return;
          const op = ops[i++];
          pending = op;
          run("pane.split", {
            direction: op.split,
            pane: anchors[op.col],
            argv: interactiveShellArgv(cmds[op.idx], targetFolder),
          });
          tickCx.timer.after(180, (nextCx) => tick(nextCx));
        };
        tick(timerCx);
      });
      return;
    }
    const rest = cmds.slice(1);
    const step = (idx, timerCx) => {
      if (idx >= rest.length) return;
      run("pane.split", {
        direction: dir,
        argv: interactiveShellArgv(rest[idx], targetFolder),
      });
      if (idx + 1 < rest.length) {
        timerCx.timer.after(110, (nextCx) => step(idx + 1, nextCx));
      }
    };
    if (rest.length > 0) {
      cx.timer.after(130, (timerCx) => step(0, timerCx));
    }
  }

  recordHistory(item, spaceLabel) {
    const prev = Array.isArray(shared(HISTORY_KEY)) ? shared(HISTORY_KEY) : [];
    const entry = {
      id: item.id ?? `${item.name}::${item.cmd}`,
      name: item.name || "Command",
      kind: item.kind || "shell",
      space: spaceLabel || "General",
      ts: Date.now(),
    };
    setShared(HISTORY_KEY, [entry, ...prev.filter((h) => h.id !== entry.id)].slice(0, 5));
  }

  runCommand(item, cx) {
    const { space, folder, label } = activeSpaceInfo();
    this.recordHistory(item, label);
    if (item.kind === "split") {
      this.runSplit(item, cx);
      return;
    }
    if (item.kind === "agent") {
      this.runWithAgent(item);
      return;
    }
    const targetFolder = item.cwd || folder || "";
    if (this.fixedGeneral) {
      run("layout.select", { stack: "center-stage", child: "work" });
    }
    run("tab.new", {
      name: item.name,
      space: space?.id,
      ...(targetFolder ? { folder: targetFolder } : {}),
      argv: interactiveShellArgv(item.cmd, targetFolder),
    });
  }

  getIgnoredMap() {
    const raw = shared(IGNORED_KEY);
    return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  }

  ignoredSet(scopeId) {
    const list = this.getIgnoredMap()[scopeId];
    return new Set(Array.isArray(list) ? list : []);
  }

  ignoreKey(item) {
    return `${item.name}::${item.cmd}`;
  }

  toggleIgnoreDetected(scopeId, item, cx) {
    const map = this.getIgnoredMap();
    const cur = new Set(Array.isArray(map[scopeId]) ? map[scopeId] : []);
    const k = this.ignoreKey(item);
    if (cur.has(k)) cur.delete(k);
    else cur.add(k);
    setShared(IGNORED_KEY, { ...map, [scopeId]: [...cur] });
    cx.notify();
  }

  renderRow(item, isCustom, t, { ignored = false, scopeId = "", info = null } = {}) {
    const dangerous = isDangerousCmd(item);
    const history = Array.isArray(shared(HISTORY_KEY)) ? shared(HISTORY_KEY) : [];
    const lastRun = history.find((h) => h.id === (item.id ?? `${item.name}::${item.cmd}`));
    const playBtn = h_flex()
      .id(`rb-play-${item.id}`)
      .w(24)
      .h(24)
      .rounded(5)
      .flex_none()
      .items_center()
      .justify_center()
      .cursor_pointer()
      .border_1()
      .border_color(dangerous ? (t.blocked ?? t.ansi1) : t.accent + "66")
      .bg(t.selected)
      .hover((s) => s.bg(t.hover))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        tipState.id = null;
        this.runCommand(item, cx);
      })
      .child(svg(ICON.play).size(11).text_color(dangerous ? (t.blocked ?? t.ansi1) : t.accent));

    return h_flex()
      .id(`rb-row-${item.id}`)
      .w_full()
      .px(8)
      .py(6)
      .gap(8)
      .rounded(7)
      .items_center()
      .bg(t.raised)
      .border_1()
      .border_color(t.border)
      .hover((s) => s.bg(t.hover))
      .child(
        v_flex()
          .flex_1()
          .min_w(0)
          .gap(2)
          .child(
            h_flex()
              .gap(6)
              .items_center()
              .child(
                div()
                  .text_size(12.2)
                  .font_weight(500)
                  .text_color(t.foreground)
                  .truncate()
                  .child(item.name)
              )
              .when(dangerous, (el) =>
                el.child(
                  div()
                    .px(5)
                    .py(1)
                    .rounded(4)
                    .border_1()
                    .border_color(t.blocked ?? t.ansi1)
                    .text_size(9.5)
                    .font_weight(600)
                    .text_color(t.blocked ?? t.ansi1)
                    .child("DANGER")
                )
              )
              .when(Boolean(lastRun), (el) =>
                el.child(
                  div()
                    .text_size(9.5)
                    .text_color(t.dim)
                    .child(shortTime(lastRun.ts))
                )
              )
              .when(item.kind === "agent", (el) =>
                el.child(
                  div()
                    .px(5)
                    .py(1)
                    .rounded(4)
                    .bg(t.selected)
                    .text_size(9.5)
                    .text_color(t.accent)
                    .child(item.agentName || tr("routines.mode_agent"))
                )
              )
              .when(item.kind === "split", (el) =>
                el.child(
                  div()
                    .px(5)
                    .py(1)
                    .rounded(4)
                    .bg(t.selected)
                    .text_size(9.5)
                    .text_color(t.accent)
                    .child(
                      `${(item.cmds ?? []).length}× ${tr("runbook.split_label")} ${item.splitDir === "down" ? "↓" : item.splitDir === "grid" ? "▦" : "→"}`
                    )
                )
              )
              .when(Boolean(item.source), (el) =>
                el.child(
                  div()
                    .px(4)
                    .py(1)
                    .rounded(4)
                    .bg(t.canvas ?? t.background)
                    .text_size(9.5)
                    .text_color(t.dim)
                    .child(item.source)
                )
              )
              .when(isCustom && Boolean(item.cwd), (el) => {
                const on = info?.on ?? null;
                const itemNorm = normPath(item.cwd, on);
                const curNorm = normPath(info?.folder, on);
                const multi = (info?.projectFolders?.length ?? 0) > 1;
                if (!multi && itemNorm === curNorm) return el;
                const matched = info?.projectFolders?.find((pf) => pf.norm === itemNorm);
                const label = matched?.label || itemNorm.split(/[\\/]/).pop() || item.cwd;
                return el.child(
                  div()
                    .px(4)
                    .py(1)
                    .rounded(4)
                    .bg(t.canvas ?? t.background)
                    .text_size(9.5)
                    .text_color(t.dim)
                    .child(label)
                );
              })
          )
          .child(
            div()
              .text_size(11)
              .text_color(t.dim)
              .truncate()
              .child(item.cmd)
          )
      )
      .when(item.kind !== "agent" && item.kind !== "split", (row) => {
        const agBtn = h_flex()
          .id(`rb-ag-${item.id}`)
          .w(24)
          .h(24)
          .rounded(5)
          .flex_none()
          .items_center()
          .justify_center()
          .cursor_pointer()
          .border_1()
          .border_color(t.border)
          .bg(t.background)
          .hover((s) => s.bg(t.hover))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            tipState.id = null;
            this.runWithAgent(item);
          })
          .child(svg(ICON.sparkles).size(11).text_color(t.accent));
        return row.child(agBtn);
      })
      .child(playBtn)
      .when(isCustom, (row) => {
        const editBtn = h_flex()
          .id(`rb-edit-${item.id}`)
          .w(22)
          .h(22)
          .rounded(5)
          .flex_none()
          .items_center()
          .justify_center()
          .cursor_pointer()
          .hover((s) => s.bg(t.surface))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            tipState.id = null;
            this.editCommand(item, cx);
          })
          .child(svg(ICON.edit).size(11).text_color(t.muted));
        const delBtn = h_flex()
          .id(`rb-del-${item.id}`)
          .w(22)
          .h(22)
          .rounded(5)
          .flex_none()
          .items_center()
          .justify_center()
          .cursor_pointer()
          .hover((s) => s.bg(t.surface))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            tipState.id = null;
            if (this.editingId === item.id) {
              this.editingId = null;
              this.editingBucket = null;
              this.adding = false;
            }
            this.deleteCommand(item, cx);
          })
          .child(svg(ICON.close).size(11).text_color(t.dim));
        return row.child(editBtn).child(delBtn);
      })
      .when(!isCustom, (row) => {
        const ignBtn = h_flex()
          .id(`rb-ign-${item.id}`)
          .w(22)
          .h(22)
          .rounded(5)
          .flex_none()
          .items_center()
          .justify_center()
          .cursor_pointer()
          .hover((s) => s.bg(t.hover))
          .tooltip(ignored ? "Restore script" : "Ignore / hide script")
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            this.toggleIgnoreDetected(scopeId, item, cx);
          })
          .child(
            svg(ignored ? ICON.plus : ICON.close)
              .size(11)
              .text_color(ignored ? t.accent : t.dim)
          );
        return row.child(ignBtn);
      });
  }

  render(cx) {
    const info = activeSpaceInfo();
    const dKey = JSON.stringify({
      on: info.on ?? "",
      folders: info.projectFolders.map((f) => f.norm),
    });
    if (dKey !== this.detectedKey && !checking()) {
      this.detectProjectScripts(cx);
    }

    const t = theme();
    const data = this.getData();
    const q = (this.searchQuery ?? "").trim().toLowerCase();
    const matchesQ = (item) => {
      if (!q) return true;
      const hay = `${item.name ?? ""} ${item.cmd ?? ""} ${(item.cmds ?? []).join(" ")} ${item.source ?? ""}`.toLowerCase();
      return hay.includes(q);
    };
    const allCustom = this.customCommands(info, data);
    const customList = allCustom.filter(matchesQ);
    const history = Array.isArray(shared(HISTORY_KEY)) ? shared(HISTORY_KEY) : [];

    const tabBtn = (id, label) => {
      const active = this.tab === id;
      return h_flex()
        .id(`rb-tab-${id}`)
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
          cx.notify();
        })
        .child(label);
    };

    const addToggleBtn = h_flex()
      .id("rb-toggle-add")
      .h(26)
      .px(this.fixedGeneral ? 10 : 8)
      .gap(5)
      .rounded(6)
      .items_center()
      .justify_center()
      .flex_none()
      .cursor_pointer()
      .border_1()
      .border_color(this.adding ? t.accent : t.border)
      .bg(this.adding ? t.selected : t.raised)
      .text_size(11.5)
      .font_weight(500)
      .text_color(t.foreground)
      .hover((s) => s.bg(t.hover))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        tipState.id = null;
        if (this.adding && !this.editingId) {
          this.adding = false;
        } else {
          this.editingId = null;
          this.editingBucket = null;
          this.newCwd = "";
          this.adding = true;
          this.newKind = "shell";
          this.nameInput.set_value("");
          this.cmdInput.set_value("");
          this.splitInputs = [
            InputState.new({ placeholder: `${tr("runbook.terminal")} 1…` }),
            InputState.new({ placeholder: `${tr("runbook.terminal")} 2…` }),
          ];
          cx.timer.after(20, () => this.nameInput.focus());
        }
        cx.notify();
      })
      .child(svg(ICON.plus).size(12).text_color(t.accent))
      .child(div().child(tr("runbook.add_command")));

    const refreshBtn = h_flex()
      .id("rb-refresh")
      .w(26)
      .h(26)
      .rounded(6)
      .items_center()
      .justify_center()
      .flex_none()
      .cursor_pointer()
      .border_1()
      .border_color(t.border)
      .bg(t.raised)
      .hover((s) => s.bg(t.hover))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        tipState.id = null;
        this.detectProjectScripts(cx);
      })
      .child(svg(ICON.refresh).size(11).text_color(t.muted));

    return v_flex()
      .id("james-runbook")
      .size_full()
      .min_h(0)
      .when(!this.fixedGeneral, (el) =>
        el.rounded(10).overflow_hidden().border_1().border_color(t.border)
      )
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .on_key_down((e, cx) => {
        if (e.key === "/") {
          this.searchInput.focus();
          cx.stop_propagation();
          return;
        }
        if (e.key === "escape" && this.searchQuery) {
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
          .child(div().font_semibold().text_size(this.fixedGeneral ? 14 : 13).child(tr("runbook.title")))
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
              .child(`${allCustom.length} saved`)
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
                  ? "/ search · " + tr("todos.general")
                  : this.tab === "general"
                    ? tr("todos.general")
                    : info.label
              )
          )
          .when(this.tab === "space", (el) => el.child(refreshBtn))
          .child(addToggleBtn)
      )
      // Instant Search Strip
      .child(
        h_flex()
          .flex_none()
          .px(10)
          .py(6)
          .gap(8)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .child(
            h_flex()
              .flex_1()
              .h(30)
              .px(8)
              .gap(6)
              .rounded(7)
              .items_center()
              .bg(t.raised)
              .border_1()
              .border_color(t.border)
              .child(
                Input.new(this.searchInput)
                  .flex_1()
                  .text_size(12)
                  .text_color(t.foreground)
              )
              .when(Boolean(q), (c) =>
                c.child(
                  div()
                    .id("rb-search-clear")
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
            .child(tabBtn("space", tr("todos.space")))
            .child(tabBtn("general", tr("todos.general")))
        )
      )
      // Add Custom Command Form
      .when(this.adding, (el) =>
        el.child(
          v_flex()
            .p(10)
            .gap(6)
            .border_b(1)
            .border_color(t.border)
            .bg(t.chrome ?? t.raised)
            .child(
              Input.new(this.nameInput)
                .w_full()
                .h(28)
                .px(8)
                .rounded(6)
                .border_1()
                .border_color(t.border)
                .bg(t.canvas ?? t.background)
                .text_size(12)
                .text_color(t.foreground)
            )
            .when(this.tab === "space" && info.projectFolders.length > 1, (form) =>
              form.child(
                h_flex()
                  .gap(4)
                  .flex_wrap()
                  .items_center()
                  .child(div().text_size(10.5).text_color(t.dim).child("Folder:"))
                  .children(
                    info.projectFolders.map((pf, idx) => {
                      const active = (this.newCwd || info.projectFolders[0]?.path) === pf.path;
                      return h_flex()
                        .id(`rb-cwd-${idx}`)
                        .h(20)
                        .px(7)
                        .rounded(5)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(active ? t.accent : t.border)
                        .when(active, (p) => p.bg(t.accent + "22"))
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.newCwd = pf.path;
                          cx.notify();
                        })
                        .child(
                          div()
                            .text_size(10.5)
                            .text_color(active ? t.accent : t.muted)
                            .child(pf.label)
                        );
                    })
                  )
              )
            )
            .when(this.newKind !== "split", (form) =>
              form.child(
                Input.new(this.cmdInput)
                  .w_full()
                  .h(28)
                  .px(8)
                  .rounded(6)
                  .border_1()
                  .border_color(t.border)
                  .bg(t.canvas ?? t.background)
                  .text_size(12)
                  .text_color(t.foreground)
              )
            )
            // Type selector (Shell vs Agent vs Split Multi-Terminal) + Agent picker
            .child(
              h_flex()
                .gap(6)
                .items_center()
                .flex_wrap()
                .child(
                  h_flex()
                    .id("rb-kind-shell")
                    .h(24)
                    .px(9)
                    .rounded(5)
                    .items_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(this.newKind === "shell" ? t.accent : t.border)
                    .bg(this.newKind === "shell" ? t.selected : t.raised)
                    .text_size(11)
                    .text_color(this.newKind === "shell" ? t.foreground : t.muted)
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.newKind = "shell";
                      cx.notify();
                    })
                    .child("Shell")
                )
                .child(
                  h_flex()
                    .id("rb-kind-agent")
                    .h(24)
                    .px(9)
                    .rounded(5)
                    .items_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(this.newKind === "agent" ? t.accent : t.border)
                    .bg(this.newKind === "agent" ? t.selected : t.raised)
                    .text_size(11)
                    .text_color(this.newKind === "agent" ? t.foreground : t.muted)
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.newKind = "agent";
                      cx.notify();
                    })
                    .child(tr("dash.agent_label"))
                )
                .child(
                  h_flex()
                    .id("rb-kind-split")
                    .h(24)
                    .px(9)
                    .rounded(5)
                    .items_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(this.newKind === "split" ? t.accent : t.border)
                    .bg(this.newKind === "split" ? t.selected : t.raised)
                    .text_size(11)
                    .text_color(this.newKind === "split" ? t.foreground : t.muted)
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.newKind = "split";
                      cx.notify();
                    })
                    .child(tr("runbook.split_label"))
                )
                .when(this.newKind === "agent", (row) =>
                  row
                    .child(
                      h_flex()
                        .id("rb-ag-pick-default")
                        .h(24)
                        .px(8)
                        .rounded(5)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(this.newAgentKey === "__default__" ? t.accent : t.border)
                        .bg(this.newAgentKey === "__default__" ? t.selected : t.background)
                        .text_size(10.5)
                        .text_color(this.newAgentKey === "__default__" ? t.foreground : t.dim)
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.newAgentKey = "__default__";
                          cx.notify();
                        })
                        .child(tr("dash.default_tag"))
                    )
                    .children(
                      this.installedAgents.map((ag) =>
                        h_flex()
                          .id(`rb-ag-pick-${ag.key}`)
                          .h(24)
                          .px(8)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(this.newAgentKey === ag.key ? t.accent : t.border)
                          .bg(this.newAgentKey === ag.key ? t.selected : t.background)
                          .text_size(10.5)
                          .text_color(this.newAgentKey === ag.key ? t.foreground : t.dim)
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.newAgentKey = ag.key;
                            cx.notify();
                          })
                          .child(ag.name)
                      )
                    )
                )
            )
            // Split Multi-Terminal Builder
            .when(this.newKind === "split", (form) => {
              const pickables = [
                ...customList.filter((c) => c.kind !== "split" && c.kind !== "agent"),
                ...(this.tab === "space" ? this.detected : []),
              ];
              return form.child(
                v_flex()
                  .gap(6)
                  .pt(2)
                  .children(
                    this.splitInputs.map((inp, idx) =>
                      h_flex()
                        .gap(6)
                        .items_center()
                        .child(
                          Input.new(inp)
                            .flex_1()
                            .h(26)
                            .px(8)
                            .rounded(6)
                            .border_1()
                            .border_color(t.border)
                            .bg(t.canvas ?? t.background)
                            .text_size(11.5)
                            .text_color(t.foreground)
                        )
                        .when(this.splitInputs.length > 2, (row) =>
                          row.child(
                            h_flex()
                              .id(`rb-split-rm-${idx}`)
                              .w(24)
                              .h(24)
                              .rounded(5)
                              .items_center()
                              .justify_center()
                              .cursor_pointer()
                              .hover((s) => s.bg(t.surface))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                this.removeSplitSlot(idx, cx);
                              })
                              .child(svg(ICON.close).size(11).text_color(t.dim))
                          )
                        )
                    )
                  )
                  .child(
                    h_flex()
                      .gap(6)
                      .items_center()
                      .flex_wrap()
                      .child(
                        h_flex()
                          .id("rb-split-add-slot")
                          .h(22)
                          .px(8)
                          .gap(4)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(t.border)
                          .bg(t.raised)
                          .text_size(10.5)
                          .text_color(t.foreground)
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.addSplitSlot("", cx);
                          })
                          .child(svg(ICON.plus).size(10).text_color(t.accent))
                          .child(div().child(tr("runbook.add_terminal")))
                      )
                      .child(div().flex_1())
                      .child(
                        h_flex()
                          .id("rb-split-dir-right")
                          .h(22)
                          .px(7)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(this.splitDir === "right" ? t.accent : t.border)
                          .bg(this.splitDir === "right" ? t.selected : t.raised)
                          .text_size(10.5)
                          .text_color(this.splitDir === "right" ? t.foreground : t.muted)
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.splitDir = "right";
                            cx.notify();
                          })
                          .child("→")
                      )
                      .child(
                        h_flex()
                          .id("rb-split-dir-down")
                          .h(22)
                          .px(7)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(this.splitDir === "down" ? t.accent : t.border)
                          .bg(this.splitDir === "down" ? t.selected : t.raised)
                          .text_size(10.5)
                          .text_color(this.splitDir === "down" ? t.foreground : t.muted)
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.splitDir = "down";
                            cx.notify();
                          })
                          .child("↓")
                      )
                      .child(
                        h_flex()
                          .id("rb-split-dir-grid")
                          .h(22)
                          .px(7)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(this.splitDir === "grid" ? t.accent : t.border)
                          .bg(this.splitDir === "grid" ? t.selected : t.raised)
                          .tooltip("Grid (2×2)")
                          .text_size(10.5)
                          .text_color(this.splitDir === "grid" ? t.foreground : t.muted)
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.splitDir = "grid";
                            cx.notify();
                          })
                          .child("▦")
                      )
                  )
                  .when(pickables.length > 0, (box) =>
                    box.child(
                      h_flex()
                        .gap(4)
                        .flex_wrap()
                        .pt(2)
                        .child(
                          div()
                            .w_full()
                            .text_size(10)
                            .text_color(t.dim)
                            .child(tr("runbook.pick_hint"))
                        )
                        .children(
                          pickables.slice(0, 12).map((p) =>
                            h_flex()
                              .id(`rb-pick-${p.id}`)
                              .h(20)
                              .px(6)
                              .rounded(4)
                              .items_center()
                              .cursor_pointer()
                              .border_1()
                              .border_color(t.border)
                              .bg(t.background)
                              .text_size(10)
                              .text_color(t.muted)
                              .hover((s) => s.bg(t.hover).text_color(t.foreground))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                this.pickForSplit(p.cmd, cx);
                              })
                              .child(`+ ${p.name}`)
                          )
                        )
                    )
                  )
              );
            })
            .child(
              h_flex()
                .justify_end()
                .gap(6)
                .child(
                  div()
                    .id("rb-cancel-add")
                    .px(10)
                    .py(4)
                    .rounded(6)
                    .cursor_pointer()
                    .text_size(11.5)
                    .text_color(t.muted)
                    .hover((s) => s.bg(t.hover))
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.adding = false;
                      this.editingId = null;
                      cx.notify();
                    })
                    .child(tr("runbook.cancel"))
                )
                .child(
                  div()
                    .id("rb-save-add")
                    .px(12)
                    .py(4)
                    .rounded(6)
                    .cursor_pointer()
                    .border_1()
                    .border_color(t.accent)
                    .bg(t.selected)
                    .text_size(11.5)
                    .font_weight(600)
                    .text_color(t.foreground)
                    .hover((s) => s.bg(t.hover))
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.addCommand(cx);
                    })
                    .child(tr("runbook.save"))
                )
            )
        )
      )
      // Command Lists
      .child(
        v_flex()
          .id("runbook-list")
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .p(8)
          .gap(10)
          // Custom Commands
          .child(
            v_flex()
              .gap(5)
              .child(
                div()
                  .px(4)
                  .text_size(10.5)
                  .font_weight(600)
                  .text_color(t.dim)
                  .child(tr("runbook.saved_section"))
              )
              .when(customList.length === 0, (c) =>
                c.child(
                  v_flex()
                    .p(16)
                    .gap(6)
                    .rounded(8)
                    .bg(t.raised)
                    .border_1()
                    .border_color(t.border)
                    .child(
                      div()
                        .text_size(13)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .child(q ? "No matching commands" : "No saved commands yet")
                    )
                    .child(
                      div()
                        .text_size(12)
                        .text_color(t.muted)
                        .child(
                          q
                            ? `Nothing matches "${this.searchQuery.trim()}". Press Esc to clear.`
                            : `Click "${tr("runbook.add_command")}" to save a reusable shell, agent, or split command.`
                        )
                    )
                )
              )
              .children(customList.map((item) => this.renderRow(item, true, t, { info })))
          )
          // Recent Run History (in-session)
          .when(history.length > 0 && !q, (col) =>
            col.child(
              v_flex()
                .gap(4)
                .child(
                  div()
                    .px(4)
                    .text_size(10.5)
                    .font_weight(600)
                    .text_color(t.dim)
                    .child("RECENT")
                )
                .children(
                  history.map((h) =>
                    h_flex()
                      .id(`rb-hist-${h.id}-${h.ts}`)
                      .px(8)
                      .py(4)
                      .gap(8)
                      .rounded(6)
                      .bg(t.raised)
                      .border_1()
                      .border_color(t.border)
                      .items_center()
                      .child(div().flex_1().min_w(0).truncate().text_size(11.5).text_color(t.foreground).child(h.name))
                      .child(div().flex_none().text_size(10.5).text_color(t.muted).child(h.space))
                      .child(div().flex_none().text_size(10.5).text_color(t.dim).child(shortTime(h.ts)))
                  )
                )
            )
          )
          // Auto-detected Project Scripts (Space tab only)
          .when(this.tab === "space", (col) => {
            const ign = this.ignoredSet(info.scopeId);
            const visibleDetected = this.detected.filter((item) => !ign.has(this.ignoreKey(item)) && matchesQ(item));
            const ignoredDetected = this.detected.filter((item) => ign.has(this.ignoreKey(item)) && matchesQ(item));
            return col.child(
              v_flex()
                .gap(5)
                .child(
                  h_flex()
                    .px(4)
                    .items_center()
                    .justify_between()
                    .child(
                      div()
                        .text_size(10.5)
                        .font_weight(600)
                        .text_color(t.dim)
                        .child(tr("runbook.detected_section"))
                    )
                    .when(ignoredDetected.length > 0, (hdr) =>
                      hdr.child(
                        div()
                          .id("rb-toggle-ignored")
                          .px(6)
                          .py(1)
                          .rounded(4)
                          .cursor_pointer()
                          .text_size(10)
                          .text_color(this.showIgnored ? t.accent : t.dim)
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.showIgnored = !this.showIgnored;
                            cx.notify();
                          })
                          .child(
                            this.showIgnored
                              ? `Hide ignored (${ignoredDetected.length})`
                              : `Ignored (${ignoredDetected.length})`
                          )
                      )
                    )
                )
                .when(visibleDetected.length === 0, (c) =>
                  c.child(
                    div()
                      .px(6)
                      .py(4)
                      .text_size(11.5)
                      .text_color(t.dim)
                      .child(
                        this.loadingDetected
                          ? tr("files.loading_files")
                          : ignoredDetected.length > 0
                            ? "All detected scripts are hidden."
                            : tr("runbook.empty_detected")
                      )
                  )
                )
                .children(
                  visibleDetected.map((item) =>
                    this.renderRow(item, false, t, { ignored: false, scopeId: info.scopeId })
                  )
                )
                .when(this.showIgnored && ignoredDetected.length > 0, (c) =>
                  c
                    .child(
                      div()
                        .px(4)
                        .pt(6)
                        .text_size(10)
                        .font_weight(600)
                        .text_color(t.dim)
                        .child("IGNORED")
                    )
                    .children(
                      ignoredDetected.map((item) =>
                        this.renderRow(item, false, t, { ignored: true, scopeId: info.scopeId })
                      )
                    )
                )
            );
          })
      );
  }
}
