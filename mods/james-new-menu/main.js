import { View, div, svg, image } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { theme, spaces, panes, knownAgents, exec, run, openOverlay, closeOverlay, props, window, keys, shared, setShared, home, checking } from "herdr";
import { tr } from "./i18n.js";
import { fetchLaunchSpec } from "./launch-spec.js";

// The last agents each machine reported, shown at once while knownAgents() checks again.
const KNOWN = "new-menu.agents";
const MODEL_BINS = new Set(["agy", "claude", "codex", "opencode"]);
const JH_BIN = () => `${home()}/.local/bin/james-herdr`;
const BIN_TO_HARNESS = { agy: "antigravity", claude: "claude", codex: "codex", opencode: "opencode" };
const PRESETS = [
  { id: "default", label: "Default", tip: "Use harness default policy" },
  { id: "auto", label: "Auto", tip: "Auto-proceed / autonomous mode" },
  { id: "plan", label: "Plan", tip: "Plan-first / read-only analysis mode" },
  { id: "sandbox", label: "Sandbox", tip: "Force sandboxed execution" },
];

const EFFORT_ORDER = ["minimal", "low", "medium", "high", "xhigh", "max"];
const EFFORT_SHORT = {
  minimal: "Min",
  low: "Low",
  medium: "Med",
  high: "High",
  xhigh: "XHigh",
  max: "Max",
};

function parseModelEffort(item) {
  const id = String(item?.id ?? item ?? "").trim();
  const label = String(item?.label ?? id).trim();
  const isDefault = Boolean(item?.default);
  const labelMatch = label.match(/^(.*?)\s*\((minimal|low|medium|high|xhigh|max)\)\s*$/i);
  if (labelMatch) {
    return {
      id,
      label,
      baseLabel: labelMatch[1].trim(),
      effort: labelMatch[2].toLowerCase(),
      isDefault,
    };
  }
  const idMatch = id.match(/^(.*?)-(minimal|low|medium|high|xhigh|max)$/i);
  if (idMatch) {
    const base = idMatch[1];
    return {
      id,
      label,
      baseLabel: label === id ? base : label,
      effort: idMatch[2].toLowerCase(),
      isDefault,
    };
  }
  return { id, label, baseLabel: label, effort: null, isDefault };
}

function groupModelsByEffort(rawList) {
  const groups = [];
  const byBase = new Map();
  for (const raw of rawList ?? []) {
    const parsed = parseModelEffort(raw);
    if (!parsed.id) continue;
    if (!parsed.effort) {
      groups.push({
        key: `single:${parsed.id}`,
        baseLabel: parsed.baseLabel,
        variants: [{ id: parsed.id, label: parsed.label, effort: null, isDefault: parsed.isDefault }],
      });
      continue;
    }
    const gKey = `group:${parsed.baseLabel.toLowerCase()}`;
    let group = byBase.get(gKey);
    if (!group) {
      group = { key: gKey, baseLabel: parsed.baseLabel, variants: [] };
      byBase.set(gKey, group);
      groups.push(group);
    }
    if (!group.variants.some((v) => v.id === parsed.id)) {
      group.variants.push({
        id: parsed.id,
        label: parsed.label,
        effort: parsed.effort,
        isDefault: parsed.isDefault,
      });
    }
  }
  for (const g of groups) {
    if (g.variants.length > 1) {
      g.variants.sort((a, b) => EFFORT_ORDER.indexOf(a.effort) - EFFORT_ORDER.indexOf(b.effort));
    }
  }
  return groups;
}

function pickDefaultVariant(group) {
  return (
    group.variants.find((v) => v.isDefault) ||
    group.variants.find((v) => v.effort === "medium") ||
    group.variants[0]
  );
}

function modelCacheKey(machine, bin) {
  return `james-new-menu.models.v2.${machine ?? "local"}.${bin}`;
}

function formatPickedModel(modelId, machine, bin) {
  if (!modelId) return "";
  const list = shared(modelCacheKey(machine, bin)) ?? [];
  const hit = list.find((m) => (m?.id ?? m) === modelId);
  if (hit && typeof hit === "object" && hit.label) {
    const parsed = parseModelEffort(hit);
    if (parsed.effort) {
      const name = parsed.baseLabel.replace(/^Gemini\s+/i, "");
      return `${name} · ${EFFORT_SHORT[parsed.effort] ?? parsed.effort}`;
    }
    return parsed.label;
  }
  return modelId;
}

function agentBin(agent) {
  return (agent?.run?.[0] ?? "").split("/").pop();
}

function supportsModelFlag(agent) {
  return MODEL_BINS.has(agentBin(agent)) && agentBin(agent) !== "opencode";
}

function withPresetArgs(argv, preset) {
  if (!preset || preset === "default" || !argv?.length) return argv;
  const bin = (argv[0] ?? "").split("/").pop();
  if (bin === "agy") {
    if (preset === "auto") return [...argv, "--mode", "auto"];
    if (preset === "plan") return [...argv, "--mode", "plan"];
    if (preset === "sandbox") return [...argv, "--sandbox"];
  } else if (bin === "claude") {
    if (preset === "plan") return [...argv, "--permission-mode", "plan"];
    if (preset === "auto") return [...argv, "--permission-mode", "acceptEdits"];
  } else if (bin === "codex") {
    if (preset === "auto") return [...argv, "--full-auto"];
    if (preset === "plan" || preset === "sandbox") return [...argv, "--sandbox", "read-only"];
  }
  return argv;
}

function shortcut(name) {
  const k = keys().find(b => (b.section === "global" || b.section === "layout:JamesHerdr") && b.action === name);
  if (!k?.keys.trim()) return "";
  const mac = window()?.platform === "macos";
  const names = mac ? { ctrl: "⌃", alt: "⌥", shift: "⇧", cmd: "⌘", fn: "fn" } : { ctrl: "Ctrl", alt: "Alt", shift: "Shift", cmd: "Super", fn: "Fn" };
  const alias = { secondary: mac ? "cmd" : "ctrl", super: "cmd", win: "cmd" };
  return k.keys.trim().split(/\s+/).map(stroke => {
    const parts = stroke.split("-");
    let key = parts.pop();
    if (key === "") { key = "-"; parts.pop(); }
    const held = new Set(parts.map(m => alias[m.toLowerCase()] ?? m.toLowerCase()));
    if (/^[A-Z]$/.test(key)) held.add("shift");
    const label = key.length === 1 ? key.toUpperCase() : key[0].toUpperCase() + key.slice(1).toLowerCase();
    return [...Object.keys(names).filter(m => held.has(m)).map(m => names[m]), label].join(mac ? "" : "+");
  }).join(" ");
}

// tab.new shows the new tab by default, but closing this overlay right
// after the launch can restore the previous focus (old tab/pane). Once the
// launch settles, re-select the tab created after `beforeTabIds` and focus
// its pane. Retries briefly while Herdr registers the new tab.
function focusNewTabAfterLaunch(cx, spaceId, beforeTabIds, name) {
  if (!cx?.timer?.after || !spaceId) return;
  const attempt = (timerCx, triesLeft) => {
    const sp = spaces().find((s) => s.id === spaceId);
    const fresh = (sp?.tabs ?? []).filter((t) => !beforeTabIds.has(t.id));
    const tab = fresh.filter((t) => !name || t.name === name).pop() ?? fresh.pop();
    if (!tab) {
      if (triesLeft > 0) timerCx.timer.after(120, (tCx) => attempt(tCx, triesLeft - 1));
      return;
    }
    run("layout.select", { stack: "center-stage", child: "work" });
    run("space.select", { id: spaceId });
    run("tab.select", { id: tab.id });
    const pane = panes().find((p) => p.tab === tab.id && p.terminal);
    if (pane) run("pane.focus", { pane: pane.pane });
  };
  cx.timer.after(150, (timerCx) => attempt(timerCx, 10));
}

function tabIdsOf(spaceId) {
  const sp = spaces().find((s) => s.id === spaceId);
  return new Set((sp?.tabs ?? []).map((t) => t.id));
}

export default class NewMenu extends View {
  init(_props, cx) {
    const p = props() ?? _props ?? {};
    this.projectId = p.projectId || null;
    this.targetSpaceId = p.spaceId || null;
    // Central mode (opened from the cockpit dock sparkles button only): pick
    // a harness + model, then launch in the local Central space. The normal
    // space "+" menu no longer carries a Central entry.
    this.central = !!p.central;
    // Home mode (opened from the sidebar "+" menu): launch without a project,
    // reusing or creating a standalone "~" space on the target machine.
    this.homeMode = !!p.home;
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = !this.homeMode && this.projectId ? projects.find((x) => x.id === this.projectId) : null;
    const targetSpace = this.homeMode
      ? null
      : this.targetSpaceId
        ? spaces().find((s) => s.id === this.targetSpaceId)
        : spaces().find((s) => s.active);
    this.selectedFolder = proj?.folders?.[0]?.path || "";
    // Central is always local, regardless of the focused/active space.
    const machine = this.central
      ? undefined
      : this.homeMode
        ? (p.machine || undefined)
        : proj
          ? (proj.machine ?? undefined)
          : targetSpace?.machine;
    const where = machine ?? "";
    this.agents = shared(KNOWN)?.[where] ?? [];
    this.useAutoPrompt = shared("james.autoPrompt") !== false;
    this.aiMemoryAvailable = !machine && shared("james.aiMemoryAvailable") === true;
    this.useAiMemory = this.aiMemoryAvailable && shared("james.useAiMemory") !== false;
    const savedEngine = this.projectId
      ? shared("james.projectPrefs")?.delegateEngine?.[this.projectId]
      : null;
    this.delegateEngine =
      savedEngine === "harness" || savedEngine === "jh" || savedEngine === "solo"
        ? savedEngine
        : "solo";
    this.selectedModels = {};
    this.launchPreset = "default";
    this.launchingKey = null; // row id/agent key currently launching (shows "…")
    this.lastConv = null;
    this.lastResumeSpec = null;
    this.modelPickerAgent = null;
    this.loadingModels = false;
    this.machine = machine;
    this.handle = cx.focus_handle();
    this.handle.focus();
    if (!checking() && !machine && !this.central && !this.homeMode) {
      const targetProj = proj || (targetSpace?.id ? projects.find((x) => (x.spaceIds ?? []).includes(targetSpace.id)) : null);
      const listArgs = ["--agent", "harness", "conversations", "list", "--limit", "1"];
      if (targetProj?.id) listArgs.push("--project", targetProj.id);
      else if (targetSpace?.folder) listArgs.push("--folder", targetSpace.folder);
      cx.spawn(async (spawnCx) => {
        try {
          const res = await exec(JH_BIN(), listArgs);
          if (res?.code === 0 && res.stdout) {
            const parsed = JSON.parse(res.stdout);
            const conv = parsed?.data?.conversations?.[0];
            if (conv?.id) {
              this.lastConv = conv;
              const rArgs = ["--agent", "harness", "conversations", "resume-cmd", conv.id];
              if (conv.harness) rArgs.push("--harness", conv.harness);
              const rRes = await exec(JH_BIN(), rArgs).catch(() => null);
              if (rRes?.code === 0 && rRes.stdout) {
                const rParsed = JSON.parse(rRes.stdout);
                if (rParsed?.ok && rParsed.data?.argv?.length) {
                  this.lastResumeSpec = rParsed.data;
                }
              }
              spawnCx.notify();
            }
          }
        } catch {
          // ignore
        }
      });
    }
    cx.spawn(async cx => {
      try {
        const [all, realRes] = await Promise.all([
          knownAgents({ on: machine }),
          machine
            ? Promise.resolve({ code: 1, stdout: "" })
            : exec(JH_BIN(), ["--agent", "harness", "installed"]).catch(() => ({ code: 1, stdout: "" })),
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
        this.agents = (all ?? []).filter(a => {
          if (!a.installed) return false;
          if (realBins) {
            const bin = a.run?.[0] ?? "";
            return realBins.has(bin) || realBins.has(a.key);
          }
          return true;
        });
        setShared(KNOWN, { ...shared(KNOWN), [where]: this.agents });
      }
      catch { this.failed = true; }
      cx.notify();
    });
  }
  setDelegateEngine(engine, cx) {
    this.delegateEngine = engine;
    if (this.projectId) {
      const curPrefs = shared("james.projectPrefs") ?? { collapsed: {} };
      const nextPrefs = {
        ...curPrefs,
        delegateEngine: { ...(curPrefs.delegateEngine ?? {}), [this.projectId]: engine },
      };
      setShared("james.projectPrefs", nextPrefs);
      const prefsPath = `${home()}/.local/share/james-herdr/project-prefs.json`;
      const json = JSON.stringify(nextPrefs, null, 2) + "\n";
      cx.spawn(async () => {
        try {
          await exec("sh", [
            "-c",
            'p="$1"; tmp="$p.$$.tmp"; mkdir -p "$(dirname "$p")" && printf "%s" "$2" > "$tmp" && mv -f "$tmp" "$p"',
            "save-prefs",
            prefsPath,
            json,
          ]);
        } catch {}
      });
    }
    cx.notify();
  }

  harnessSupportsSubagents() {
    const def = shared("james.defaultAgent");
    const bin = (def?.run?.[0] ?? "").split("/").pop().toLowerCase();
    if (!bin) return true;
    return bin !== "claude" && bin !== "codex";
  }

  buildAgentTask(space, central = false, forceInclude = false) {
    const dir = `${home()}/.local/share/james-herdr`;
    const guide = `${dir}/HERDR_AGENT.md`;
    if (central) {
      return `You are the Central Workspace Agent for JamesHerdr (outside any project). Run \`jh --agent context\` for live workspace state and read ${guide} for full CLI access via \`jh\`.`;
    }
    if (!this.useAutoPrompt && !forceInclude) return null;
    const parts = [
      `Live workspace context (git, to-dos, notes, agents): run \`jh --agent context\``,
      `Workspace CLI guide (\`jh\`): ${guide}`,
    ];
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = this.projectId
      ? projects.find((p) => p.id === this.projectId)
      : space?.id
        ? projects.find((p) => (p.spaceIds ?? []).includes(space.id))
        : null;
    if (proj) {
      const md = `${dir}/projects/${proj.id}.md`;
      const folders = (proj.folders ?? []).map((f) => `- ${f.path}${f.role ? ` (${f.role})` : ""}`).join("\n");
      const extra = proj.instructions?.trim();
      parts.push(
        `You are working on project "${proj.name}".\n` +
          `Project context & instructions: ${md}` +
          (folders ? `\nProject folders:\n${folders}` : "") +
          (extra ? `\n\nInstructions:\n${extra}` : "")
      );
    }
    return parts.join("\n");
  }

  async launchInProject(proj, mode, agent = null) {
    const model = agent ? this.selectedModels[agent.key] || "" : "";
    if (mode === "lead") {
      setShared("james.projectLaunchReq", {
        projectId: proj.id,
        folder: this.selectedFolder || proj.folders?.[0]?.path || "",
        mode: "lead",
        cli: agent ? agentBin(agent) : "",
        model: model || "",
        at: Date.now(),
      });
      return;
    }
    let argv = null;
    if (agent) {
      const presetArgs = withPresetArgs(agent.run, this.launchPreset).slice(agent.run.length);
      const extraArgs = [...agent.run.slice(1), ...presetArgs];
      const spec = await fetchLaunchSpec({
        harness: agentBin(agent),
        baseBin: agent.run?.[0],
        model: model || undefined,
        extraArgs,
        aiMemory: Boolean(this.useAiMemory && this.aiMemoryAvailable),
      });
      argv = spec?.argv ?? withPresetArgs(agent.run, this.launchPreset);
    }
    setShared("james.projectLaunchReq", {
      projectId: proj.id,
      folder: this.selectedFolder || proj.folders?.[0]?.path || "",
      spaceName: this.selectedFolder
        ? (this.selectedFolder.replace(/\/+$/, "").split("/").pop() || proj.name)
        : proj.name,
      mode,
      argv,
      agentName: agent?.name ?? null,
      useAutoPrompt: this.useAutoPrompt,
      at: Date.now(),
    });
  }

  async resumeLastConversation(space, proj = null, cx = null) {
    if (this.launchingKey) return;
    this.launchingKey = proj ? "proj-resume-last" : "resume-last";
    cx?.notify?.();
    try {
      await this.resumeLastConversationInner(space, proj, cx);
    } finally {
      this.launchingKey = null;
      cx?.notify?.();
    }
  }

  async resumeLastConversationInner(space, proj = null, cx = null) {
    if (!this.lastConv || !this.lastResumeSpec?.argv?.length) return;
    const baseArgv = withPresetArgs(this.lastResumeSpec.argv, this.launchPreset);
    const spec = await fetchLaunchSpec({
      harness: this.lastConv.harness || (baseArgv[0] ?? "").split("/").pop(),
      baseBin: baseArgv[0],
      extraArgs: baseArgv.slice(1),
      wrapOnly: true,
      aiMemory: Boolean(this.useAiMemory && this.aiMemoryAvailable),
    });
    const argv = spec?.argv?.length ? spec.argv : baseArgv;
    const label = this.lastConv.title ? `Resume: ${this.lastConv.title.slice(0, 24)}` : "Resume session";
    if (proj) {
      setShared("james.projectLaunchReq", {
        projectId: proj.id,
        folder: this.selectedFolder || this.lastResumeSpec.cwd || proj.folders?.[0]?.path || "",
        spaceName: this.selectedFolder
          ? (this.selectedFolder.replace(/\/+$/, "").split("/").pop() || proj.name)
          : proj.name,
        mode: "agent",
        argv,
        agentName: label,
        useAutoPrompt: false,
        at: Date.now(),
      });
      return;
    }
    run("layout.select", { stack: "center-stage", child: "work" });
    if (space?.id) {
      run("space.select", { id: space.id });
    }
    const sid = space?.id || spaces().find((s) => s.active)?.id;
    const beforeTabs = sid ? tabIdsOf(sid) : new Set();
    run("tab.new", {
      name: label,
      space: space?.id,
      focus: true,
      argv,
    });
    if (sid) focusNewTabAfterLaunch(cx, sid, beforeTabs, label);
  }

  async launchAgent(agent, space, central = false, cx = null) {
    if (this.launchingKey) return;
    this.launchingKey = agent.key;
    cx?.notify?.();
    try {
      await this.launchAgentInner(agent, space, central, cx);
    } finally {
      this.launchingKey = null;
      cx?.notify?.();
    }
  }

  findHomeSpace(targetMachine) {
    const projects = shared("james.projects.v2")?.projects ?? [];
    const belongsToProject = (s) => projects.some((pr) => (pr.spaceIds ?? []).includes(s.id));
    const localHome = !targetMachine ? home().replace(/\/+$/, "") : "";
    return (
      spaces().find((s) => {
        if ((s.machine ?? null) !== targetMachine) return false;
        if (belongsToProject(s)) return false;
        if (s.name === "~") return true;
        if (localHome && (s.folder ?? "").replace(/\/+$/, "") === localHome) return true;
        return false;
      }) ?? null
    );
  }

  openHomeTerminal(cx = null) {
    const targetMachine = this.machine ?? null;
    const existing = this.findHomeSpace(targetMachine);
    run("layout.select", { stack: "center-stage", child: "work" });
    if (existing) {
      run("space.select", { id: existing.id });
      const beforeTabs = tabIdsOf(existing.id);
      run("tab.new", { space: existing.id, focus: true });
      focusNewTabAfterLaunch(cx, existing.id, beforeTabs);
      return;
    }
    run("space.new", {
      ...(targetMachine ? {} : { folder: home() }),
      name: "~",
      machine: targetMachine ?? "",
      focus: true,
    });
  }

  async launchAgentInner(agent, space, central = false, cx = null) {
    const task = this.buildAgentTask(this.homeMode ? null : space, central);
    const bin = agentBin(agent);
    const presetArgs = withPresetArgs(agent.run, this.launchPreset).slice(agent.run.length);
    const extraArgs = [...agent.run.slice(1), ...presetArgs];
    const spec = await fetchLaunchSpec({
      harness: bin,
      baseBin: agent.run?.[0],
      model: this.selectedModels[agent.key] || undefined,
      prompt: task || undefined,
      extraArgs,
      aiMemory: Boolean(!central && this.useAiMemory && this.aiMemoryAvailable),
    });
    const finalArgv = spec?.argv ?? withPresetArgs(agent.run, this.launchPreset);
    const finalTask = spec ? spec.promptArg : task;
    if (this.homeMode) {
      const targetMachine = this.machine ?? null;
      const existing = this.findHomeSpace(targetMachine);
      run("layout.select", { stack: "center-stage", child: "work" });
      if (existing) {
        run("space.select", { id: existing.id });
        const beforeTabs = tabIdsOf(existing.id);
        run("tab.new", {
          name: agent.name,
          space: existing.id,
          focus: true,
          argv: finalArgv,
          ...(finalTask ? { task: finalTask } : {}),
        });
        focusNewTabAfterLaunch(cx, existing.id, beforeTabs, agent.name);
        return;
      }
      run("space.new", {
        ...(targetMachine ? {} : { folder: home() }),
        name: "~",
        machine: targetMachine ?? "",
        focus: true,
        tab: agent.name,
        argv: finalArgv,
        ...(finalTask ? { task: finalTask } : {}),
      });
      return;
    }
    if (central) {
      const centralDir = `${home()}/.local/share/james-herdr`;
      const existing = spaces().find(
        (s) => s.name === "Central" || (s.folder ?? "").replace(/\/+$/, "") === centralDir,
      );
      // Explicit pick from the central chooser: always open a NEW tab with
      // the chosen harness/model (focusing a running central is offered as
      // its own row in central mode and via `jh launch --central`).
      const wrappedArgv = [
        "sh",
        "-c",
        'mkdir -p "$1" && cd "$1" && shift && exec "$@"',
        "_",
        centralDir,
        ...finalArgv,
      ];
      run("layout.select", { stack: "center-stage", child: "work" });
      if (existing) {
        run("space.select", { id: existing.id });
        const beforeTabs = tabIdsOf(existing.id);
        run("tab.new", {
          name: "Central Agent",
          space: existing.id,
          focus: true,
          argv: wrappedArgv,
          ...(finalTask ? { task: finalTask } : {}),
        });
        focusNewTabAfterLaunch(cx, existing.id, beforeTabs, "Central Agent");
        return;
      }
      // No Central space yet: create it explicitly on THIS machine with the
      // Central Agent as its first tab — no extra default terminal tab.
      run("space.new", {
        folder: centralDir,
        name: "Central",
        machine: "",
        tab: "Central Agent",
        argv: wrappedArgv,
        ...(finalTask ? { task: finalTask } : {}),
      });
      return;
    }
    run("layout.select", { stack: "center-stage", child: "work" });
    if (space?.id) {
      run("space.select", { id: space.id });
    }
    const sid = space?.id || spaces().find((s) => s.active)?.id;
    const beforeTabs = sid ? tabIdsOf(sid) : new Set();
    run("tab.new", {
      name: agent.name,
      space: space?.id,
      focus: true,
      argv: finalArgv,
      ...(finalTask ? { task: finalTask } : {}),
    });
    if (sid) focusNewTabAfterLaunch(cx, sid, beforeTabs, agent.name);
  }

  openModelPicker(agent, cx, forceRefresh = false) {
    this.modelPickerAgent = agent;
    const bin = agentBin(agent);
    const cacheKey = modelCacheKey(this.machine, bin);
    if (forceRefresh || !shared(cacheKey)) {
      this.loadingModels = true;
      cx.spawn(async (spawnCx) => {
        try {
          const harnessId = !this.machine ? BIN_TO_HARNESS[bin] : null;
          if (harnessId) {
            const args = ["--agent", "harness", "models", "--harness", harnessId];
            if (forceRefresh) args.push("--refresh");
            const jhRes = await exec(JH_BIN(), args).catch(() => null);
            if (jhRes?.code === 0 && jhRes.stdout) {
              const parsed = JSON.parse(jhRes.stdout);
              const items = parsed?.data?.models;
              if (Array.isArray(items) && items.length > 0) {
                const list = items
                  .map((m) => ({
                    id: m.id || m.label,
                    label: m.label || m.id,
                    default: Boolean(m.default),
                  }))
                  .filter((m) => Boolean(m.id));
                setShared(cacheKey, list);
                this.loadingModels = false;
                spawnCx.notify();
                return;
              }
            }
          }
          const pathPrefix = 'PATH="$HOME/.local/share/mise/shims:$HOME/.local/bin:/usr/local/bin:/usr/bin:/usr/sbin:/sbin:$PATH"; ';
          let cmd = "";
          if (bin === "agy") {
            cmd = pathPrefix + '{ agy models 2>/dev/null | awk -F"\\t" "NF>=2 {print \\$1 \\"\\t\\" \\$2}"; }';
          } else if (bin === "claude") {
            cmd = pathPrefix + '{ jq -r ".model // empty" "$HOME/.claude/settings.json" 2>/dev/null; printf "sonnet\\nhaiku\\nopus\\n"; } | awk "NF && !seen[\\$0]++"';
          } else if (bin === "codex") {
            cmd = pathPrefix + '{ sed -n \'s/^model *= *"\\([^"]*\\)".*/\\1/p\' "$HOME/.codex/config.toml" 2>/dev/null; jq -r ".models[]?.slug // empty" "$HOME/.codex/models_cache.json" 2>/dev/null; } | awk "NF && !seen[\\$0]++"';
          } else if (bin === "opencode") {
            // opencode/* (incl. *-free) first — see james-settings discoverModels.
            cmd = pathPrefix + 'opencode models 2>/dev/null | awk "/^opencode\\//{a[++n]=\\$0; next} {b[++m]=\\$0} END{for(i=1;i<=n;i++)print a[i]; for(i=1;i<=m;i++)print b[i]}" | head -n 200';
          }
          if (cmd) {
            const opts = this.machine ? { on: this.machine } : undefined;
            const res = await exec("sh", ["-c", cmd], opts).catch(() => ({ code: 1, stdout: "" }));
            const seen = new Set();
            const list = [];
            for (const rawLine of (res.code === 0 ? res.stdout : "").split("\n")) {
              const line = rawLine.trim();
              if (!line) continue;
              const parts = line.split("\t");
              const id = (parts[0] ?? "").trim();
              const label = (parts[1] ?? id).trim();
              if (!id || seen.has(id)) continue;
              seen.add(id);
              list.push({ id, label, default: false });
            }
            setShared(cacheKey, list);
          } else {
            setShared(cacheKey, []);
          }
        } catch {
          setShared(cacheKey, []);
        }
        this.loadingModels = false;
        spawnCx.notify();
      });
    }
    cx.notify();
  }

  modelBadge(agent, idSuffix = "") {
    if (!agent?.installed || !supportsModelFlag(agent)) return null;
    const t = theme();
    const picked = this.selectedModels[agent.key] || "";
    const nice = formatPickedModel(picked, this.machine, agentBin(agent));
    const label = nice ? (nice.length > 20 ? nice.slice(0, 19) + "…" : nice) : "Choose model →";
    return h_flex()
      .id(`pick-model-${agent.key}${idSuffix ? `-${idSuffix}` : ""}`)
      .px(6)
      .py(1)
      .rounded(4)
      .cursor_pointer()
      .when(Boolean(picked), (el) => el.border_1().border_color(t.accent).bg(t.accent + "22"))
      .hover((s) => s.bg(t.hover))
      .tooltip(picked ? `Model: ${nice} (${picked})` : "Choose model")
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        this.openModelPicker(agent, cx);
      })
      .child(
        div()
          .text_size(10.5)
          .text_color(picked ? t.accent : t.dim)
          .child(label),
      );
  }

  presetBar(idPrefix) {
    const t = theme();
    return h_flex()
      .flex_none()
      .px(9)
      .pb(5)
      .gap(4)
      .items_center()
      .child(div().text_size(10).text_color(t.dim).mr(2).child("Preset"))
      .children(
        PRESETS.map((p) => {
          const active = this.launchPreset === p.id;
          return h_flex()
            .id(`${idPrefix}-preset-${p.id}`)
            .px(6)
            .py(1)
            .rounded(4)
            .cursor_pointer()
            .border_1()
            .border_color(active ? t.accent : t.border)
            .when(active, (el) => el.bg(t.accent + "22"))
            .hover((s) => s.bg(t.hover))
            .tooltip(p.tip)
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.launchPreset = p.id;
              cx.notify();
            })
            .child(
              div()
                .text_size(10)
                .font_weight(active ? 600 : 400)
                .text_color(active ? t.accent : t.muted)
                .child(p.label),
            );
        }),
      );
  }

  resumeLastRow(space, proj = null) {
    if (!this.lastConv || !this.lastResumeSpec?.argv?.length) return null;
    const t = theme();
    const title = this.lastConv.title || this.lastConv.id.slice(0, 8);
    const shortTitle = title.length > 30 ? `${title.slice(0, 29)}…` : title;
    const badge = h_flex()
      .px(6)
      .py(1)
      .rounded(4)
      .bg(t.raised)
      .border_1()
      .border_color(t.border)
      .child(div().text_size(9.8).text_color(t.muted).child(this.lastConv.harness || "resume"));
    return this.row(
      proj ? "proj-resume-last" : "resume-last",
      svg("mods/source-control/icons/refresh.svg").size(13).flex_none().text_color(t.accent),
      `Resume: ${shortTitle}`,
      (cx) => this.resumeLastConversation(space, proj, cx),
      "",
      true,
      badge,
    );
  }

  chooseModel(agent, modelId, cx) {
    if (!modelId) {
      delete this.selectedModels[agent.key];
    } else {
      this.selectedModels[agent.key] = modelId;
    }
    this.modelPickerAgent = null;
    cx.notify();
  }

  renderModelPicker() {
    const t = theme();
    const agent = this.modelPickerAgent;
    const bin = agentBin(agent);
    const cacheKey = modelCacheKey(this.machine, bin);
    const models = shared(cacheKey) ?? [];
    const groups = groupModelsByEffort(models);
    const current = this.selectedModels[agent.key] || "";
    return v_flex()
      .h_full()
      .min_h(0)
      .w_full()
      .overflow_hidden()
      .bg(t.popover)
      .p(5)
      .text_size(12.8)
      .id("new-menu-model-picker")
      .track_focus(this.handle)
      .child(
        h_flex()
          .flex_none()
          .px(6)
          .py(6)
          .gap(8)
          .items_center()
          .child(
            h_flex()
              .id("model-picker-back")
              .px(7)
              .py(2)
              .rounded(4)
              .cursor_pointer()
              .border_1()
              .border_color(t.border)
              .hover((s) => s.bg(t.hover))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                this.modelPickerAgent = null;
                cx.notify();
              })
              .child(div().text_size(11).text_color(t.muted).child("← Back")),
          )
          .child(
            div()
              .flex_1()
              .min_w(0)
              .truncate()
              .font_semibold()
              .text_size(12)
              .child(`Model for ${agent.name}`),
          )
          .child(
            h_flex()
              .id("model-picker-refresh")
              .size(22)
              .flex_none()
              .rounded(4)
              .items_center()
              .justify_center()
              .cursor_pointer()
              .border_1()
              .border_color(t.border)
              .hover((s) => s.bg(t.hover))
              .tooltip("Refresh model list")
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                if (!this.loadingModels) this.openModelPicker(agent, cx, true);
              })
              .child(svg("mods/source-control/icons/refresh.svg").size(11).text_color(this.loadingModels ? t.accent : t.muted)),
          ),
      )
      .child(div().flex_none().h(1).mx(4).mb(4).bg(t.border))
      .child(
        v_flex()
          .id("model-picker-scroll")
          .flex_1()
          .min_h(0)
          .w_full()
          .overflow_y_scrollbar()
          .pr(2)
          .child(
            h_flex()
              .id("model-opt-default")
              .flex_none()
              .h(31)
              .px(9)
              .gap(8)
              .rounded(7)
              .items_center()
              .cursor_pointer()
              .hover((s) => s.bg(t.selected))
              .on_mouse_down("left", (_ev, cx) => {
                cx.stop_propagation();
                this.chooseModel(agent, "", cx);
              })
              .child(div().flex_1().min_w(0).truncate().text_color(!current ? t.accent : t.foreground).child("Default (agent config)"))
              .when(!current, (el) => el.child(div().text_size(11).text_color(t.accent).child("✓"))),
          )
          .when(this.loadingModels && groups.length === 0, (el) =>
            el.child(div().flex_none().px(9).py(8).text_size(11.5).text_color(t.dim).child("Loading models…")),
          )
          .when(!this.loadingModels && groups.length === 0, (el) =>
            el.child(div().flex_none().px(9).py(8).text_size(11.5).text_color(t.dim).child("No models discovered")),
          )
          .children(
            groups.map((g, gi) => {
              const hasEfforts = g.variants.length > 1 || g.variants[0]?.effort !== null;
              const activeVariant = g.variants.find((v) => v.id === current) ?? null;
              const isGroupSelected = Boolean(activeVariant);
              if (!hasEfforts) {
                const v = g.variants[0];
                return h_flex()
                  .id(`model-opt-${gi}`)
                  .flex_none()
                  .h(31)
                  .px(9)
                  .gap(8)
                  .rounded(7)
                  .items_center()
                  .cursor_pointer()
                  .hover((s) => s.bg(t.selected))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.chooseModel(agent, v.id, cx);
                  })
                  .child(
                    div()
                      .flex_1()
                      .min_w(0)
                      .truncate()
                      .text_color(isGroupSelected ? t.accent : t.foreground)
                      .child(g.baseLabel),
                  )
                  .when(isGroupSelected, (el) => el.child(div().text_size(11).text_color(t.accent).child("✓")));
              }
              const defaultVar = pickDefaultVariant(g);
              return v_flex()
                .id(`model-grp-${gi}`)
                .flex_none()
                .px(9)
                .py(6)
                .gap(5)
                .rounded(7)
                .when(isGroupSelected, (el) => el.bg(t.accent + "12"))
                .hover((s) => s.bg(t.selected))
                .cursor_pointer()
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  this.chooseModel(agent, (activeVariant || defaultVar).id, cx);
                })
                .child(
                  h_flex()
                    .w_full()
                    .items_center()
                    .gap(6)
                    .child(
                      div()
                        .flex_1()
                        .min_w(0)
                        .truncate()
                        .font_weight(isGroupSelected ? 600 : 500)
                        .text_size(12.2)
                        .text_color(isGroupSelected ? t.accent : t.foreground)
                        .child(g.baseLabel),
                    )
                    .when(isGroupSelected, (el) =>
                      el.child(div().text_size(10.5).text_color(t.accent).child("✓")),
                    ),
                )
                .child(
                  h_flex()
                    .flex_wrap()
                    .gap(4)
                    .items_center()
                    .children(
                      g.variants.map((v, vi) => {
                        const picked = current === v.id;
                        const label = EFFORT_SHORT[v.effort] ?? v.effort;
                        return h_flex()
                          .id(`model-grp-${gi}-eff-${vi}`)
                          .h(21)
                          .px(7)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(picked ? t.accent : v.isDefault ? t.accent + "55" : t.border)
                          .when(picked, (el) => el.bg(t.accent + "2a"))
                          .when(!picked, (el) => el.bg(t.raised))
                          .hover((s) => s.bg(t.accent + "22").border_color(t.accent))
                          .tooltip(v.isDefault ? `${v.label} (default)` : v.label)
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.chooseModel(agent, v.id, cx);
                          })
                          .child(
                            div()
                              .text_size(10.5)
                              .font_weight(picked ? 600 : 500)
                              .text_color(picked ? t.accent : t.muted)
                              .child(label),
                          );
                      }),
                    ),
                );
            }),
          ),
      );
  }

  row(id, icon, name, action, hint = "", enabled = true, extra = null) {
    const t = theme();
    return h_flex().id(id).h(31).px(9).gap(10).rounded(7).items_center().flex_none()
      .text_color(enabled ? t.foreground : t.dim).when(enabled, el => el.hover(s => s.bg(t.selected)))
      .on_click((_e, cx) => {
        if (!enabled) return;
        const overlay = props().overlay;
        const res = action(cx);
        if (res && typeof res.then === "function") {
          res.catch(() => {}).finally(() => closeOverlay(overlay));
        } else {
          closeOverlay(overlay);
        }
      })
      .child(icon)
      .child(
        div()
          .flex_1()
          .min_w(0)
          .truncate()
          .child(
            this.launchingKey && (id === this.launchingKey || id === `default-${this.launchingKey}`)
              ? `${name} …`
              : name
          )
      )
      .when(Boolean(extra), (el) => el.child(extra))
      .when(Boolean(hint), (el) => el.child(div().text_size(11).text_color(t.dim).child(hint)));
  }
  render() {
    if (this.modelPickerAgent) return this.renderModelPicker();
    const t = theme();
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = this.projectId ? projects.find((x) => x.id === this.projectId) : null;
    const space = this.targetSpaceId
      ? spaces().find((s) => s.id === this.targetSpaceId)
      : spaces().find((s) => s.active);
    const defKey = shared("james.defaultAgent")?.key ?? null;
    const installedAll = this.agents.filter(a => a.installed);
    const defaultAgent = defKey ? installedAll.find(a => a.key === defKey) : null;
    const installed = defaultAgent ? installedAll.filter(a => a.key !== defaultAgent.key) : installedAll;
    const choices = installed;

    if (proj) {
      const folders = proj.folders ?? [];
      return v_flex()
        .min_h(0)
        .w_full()
        .max_h(560)
        .overflow_y_scrollbar()
        .bg(t.popover)
        .p(5)
        .text_size(12.8)
        .id("new-menu-project")
        .track_focus(this.handle)
        .child(
          h_flex()
            .flex_none()
            .px(9)
            .py(6)
            .items_center()
            .justify_between()
            .gap(6)
            .child(div().flex_1().min_w(0).truncate().font_semibold().text_size(12).child(`New in ${proj.name}`))
            .child(
              h_flex()
                .gap(4)
                .items_center()
                .child(
                  h_flex()
                    .id("new-menu-proj-copy-prompt")
                    .px(6)
                    .py(2)
                    .rounded(4)
                    .cursor_pointer()
                    .border_1()
                    .border_color(t.border)
                    .hover((s) => s.bg(t.hover))
                    .tooltip("Copy initial project prompt for an existing session")
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      const text = this.buildAgentTask(space, false, true);
                      if (text) cx.write_to_clipboard(text);
                      closeOverlay(props().overlay);
                    })
                    .child(div().text_size(10).text_color(t.muted).child("Copy"))
                )
                .child(
                  h_flex()
                    .id("new-menu-proj-autoprompt")
                    .px(6)
                    .py(2)
                    .rounded(4)
                    .cursor_pointer()
                    .border_1()
                    .border_color(this.useAutoPrompt ? t.accent : t.border)
                    .when(this.useAutoPrompt, (p) => p.bg(t.accent + "22"))
                    .hover((s) => s.bg(t.hover))
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.useAutoPrompt = !this.useAutoPrompt;
                      cx.notify();
                    })
                    .child(
                      div()
                        .text_size(10)
                        .font_weight(600)
                        .text_color(this.useAutoPrompt ? t.accent : t.dim)
                        .child(this.useAutoPrompt ? "Prompt: ON" : "Prompt: OFF"),
                    ),
                )
                .when(this.aiMemoryAvailable, (el) =>
                  el.child(
                    h_flex()
                      .id("new-menu-proj-aimemory")
                      .px(6)
                      .py(2)
                      .rounded(4)
                      .cursor_pointer()
                      .border_1()
                      .border_color(this.useAiMemory ? t.accent : t.border)
                      .when(this.useAiMemory, (p) => p.bg(t.accent + "22"))
                      .hover((s) => s.bg(t.hover))
                      .tooltip("Wrap launch with `ai-memory run`")
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.useAiMemory = !this.useAiMemory;
                        cx.notify();
                      })
                      .child(
                        div()
                          .text_size(10)
                          .font_weight(600)
                          .text_color(this.useAiMemory ? t.accent : t.dim)
                          .child(this.useAiMemory ? "Mem: ON" : "Mem: OFF"),
                      ),
                  ),
                ),
            ),
        )
        .child(
          h_flex()
            .flex_none()
            .px(9)
            .pb(6)
            .gap(4)
            .items_center()
            .child(div().text_size(9.5).font_weight(600).text_color(t.dim).child("ENGINE"))
            .children(
              [
                { id: "harness", label: "Subagent", tip: "Native harness subagent (in-session, no branch)" },
                { id: "jh", label: "jh Worker", tip: "Isolated worktree/branch worker with merge checklist" },
                { id: "solo", label: "Solo", tip: "Open session directly without delegation" },
              ].map((opt) => {
                const subOk = opt.id !== "harness" || this.harnessSupportsSubagents();
                const active = this.delegateEngine === opt.id;
                return h_flex()
                  .id(`new-menu-engine-${opt.id}`)
                  .px(6)
                  .py(2)
                  .rounded(4)
                  .border_1()
                  .border_color(active ? t.accent : t.border)
                  .when(active, (p) => p.bg(t.accent + "22"))
                  .when(subOk, (p) =>
                    p
                      .cursor_pointer()
                      .hover((s) => s.bg(t.hover))
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.setDelegateEngine(opt.id, cx);
                      }),
                  )
                  .tooltip(subOk ? opt.tip : "Selected harness does not expose native subagents")
                  .child(
                    div()
                      .text_size(10)
                      .font_weight(active ? 600 : 500)
                      .text_color(!subOk ? t.dim : active ? t.accent : t.muted)
                      .child(opt.label),
                  );
              }),
            ),
        )
        .when(folders.length > 0, (el) =>
          el.child(
            h_flex()
              .flex_none()
              .px(9)
              .pb(6)
              .gap(4)
              .flex_wrap()
              .children(
                folders.map((f, i) => {
                  const picked = (this.selectedFolder || folders[0]?.path) === f.path;
                  return h_flex()
                    .id(`proj-pick-folder-${i}`)
                    .h(22)
                    .px(7)
                    .rounded(5)
                    .items_center()
                    .cursor_pointer()
                    .border_1()
                    .border_color(picked ? t.accent : t.border)
                    .when(picked, (b) => b.bg(t.accent + "22"))
                    .hover((s) => s.bg(t.hover))
                    .tooltip(f.path)
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.selectedFolder = f.path;
                      cx.notify();
                    })
                    .child(
                      div()
                        .text_size(10.5)
                        .text_color(picked ? t.accent : t.muted)
                        .child(f.label || f.path),
                    );
                }),
              ),
          ),
        )
        .child(this.presetBar("proj"))
        .child(div().flex_none().h(1).mx(4).mb(4).bg(t.border))
        .when(Boolean(this.lastConv && this.lastResumeSpec?.argv?.length), (el) =>
          el.child(this.resumeLastRow(space, proj)),
        )
        .child(
          this.row(
            "proj-term",
            svg("icons/shell.svg").size(14),
            "New Terminal",
            () => this.launchInProject(proj, "terminal"),
          ),
        )
        .when(Boolean(defaultAgent), (el) =>
          el.child(
            this.row(
              `proj-default-${defaultAgent.key}`,
              defaultAgent.tint
                ? svg(defaultAgent.icon).size(14).flex_none().text_color(t.accent)
                : image(defaultAgent.icon).w(14).h(14).flex_none(),
              `${defaultAgent.name} (Default)`,
              () => this.launchInProject(proj, "agent", defaultAgent),
              "",
              true,
              this.modelBadge(defaultAgent),
            ),
          ),
        )
        .child(
          this.row(
            "proj-lead",
            svg("mods/activity-bar/icons/tasks.svg").size(14).flex_none().text_color(t.accent),
            "Project Lead (Orchestrator)",
            () => this.launchInProject(proj, "lead", defaultAgent),
            "",
            true,
            defaultAgent ? this.modelBadge(defaultAgent) : null,
          ),
        )
        .child(div().flex_none().px(9).pt(6).pb(3).text_size(11).text_color(t.dim).child("Or start with another agent"))
        .child(
          v_flex()
            .flex_none()
            .children(
              choices.map((a) =>
                this.row(
                  `proj-ag-${a.key}`,
                  a.tint
                    ? svg(a.icon).size(14).flex_none().text_color(t.foreground)
                    : image(a.icon).w(14).h(14).flex_none(),
                  a.name,
                  () => this.launchInProject(proj, "agent", a),
                  "",
                  a.installed,
                  this.modelBadge(a),
                ),
              ),
            ),
        );
    }

    // Central mode (dock sparkles button): every pick launches the Central
    // Agent in the local Central space with the chosen harness + model.
    const central = !!this.central;
    const homeMode = !!this.homeMode;
    const centralDir = `${home()}/.local/share/james-herdr`;
    const centralSpace = central
      ? spaces().find((s) => s.name === "Central" || (s.folder ?? "").replace(/\/+$/, "") === centralDir)
      : null;
    const centralOpenTab =
      centralSpace?.tabs?.find((tb) => tb.name === "Central Agent" && !tb.settled) ?? null;
    const launchTarget = (agent, cx) =>
      this.launchAgent(agent, central || homeMode ? null : space, central, cx ?? null);
    return v_flex().min_h(0).w_full().max_h(560).overflow_y_scrollbar().bg(t.popover).p(5).text_size(12.8)
      .id("new-menu").track_focus(this.handle)
      .on_key_down((e, cx) => {
        if (e.modifiers.control || e.modifiers.platform || e.modifiers.alt) return;
        const ordered = defaultAgent ? [defaultAgent, ...installed] : installed;
        const agent = /^[1-9]$/.test(e.key) ? ordered[Number(e.key) - 1] : null;
        if (!agent) return;
        const overlay = props().overlay;
        Promise.resolve(launchTarget(agent, cx)).catch(() => {}).finally(() => closeOverlay(overlay));
      })
      .when(Boolean(central), (el) =>
        el.child(
          h_flex()
            .px(9)
            .pt(4)
            .pb(6)
            .items_center()
            .gap(8)
            .child(svg("mods/source-control/icons/sparkles.svg").size(14).flex_none().text_color(t.accent))
            .child(div().font_semibold().text_size(12.8).child("Central Agent (Workspace)"))
            .child(div().text_size(11).text_color(t.dim).child("pick a harness & model"))
        )
      )
      .when(Boolean(homeMode), (el) =>
        el.child(
          h_flex()
            .px(9)
            .pt(4)
            .pb(6)
            .items_center()
            .gap(8)
            .child(svg("mods/source-control/icons/sparkles.svg").size(14).flex_none().text_color(t.accent))
            .child(
              div()
                .flex_1()
                .min_w(0)
                .truncate()
                .font_semibold()
                .text_size(12.4)
                .child(this.machine ? `No project (~ · ${this.machine})` : "No project (~)"),
            ),
        ),
      )
      .when(Boolean(central && centralOpenTab), (el) =>
        el.child(this.row(
          "central-open",
          svg("mods/source-control/icons/sparkles.svg").size(14).flex_none().text_color(t.accent),
          "Open running Central Agent",
          () => {
            run("layout.select", { stack: "center-stage", child: "work" });
            run("space.select", { id: centralSpace.id });
            run("tab.select", { id: centralOpenTab.id });
          },
          "",
          true,
        ))
      )
      .when(Boolean(!central && this.lastConv && this.lastResumeSpec?.argv?.length), (el) =>
        el.child(this.resumeLastRow(space, null)),
      )
      .when(Boolean(defaultAgent), el => el
        .child(this.row(
          `default-${defaultAgent.key}`,
          defaultAgent.tint ? svg(defaultAgent.icon).size(14).flex_none().text_color(t.accent) : image(defaultAgent.icon).w(14).h(14).flex_none(),
          tr("menu.default_suffix", { name: defaultAgent.name }),
          () => launchTarget(defaultAgent),
          shortcut("james-tabs.default_agent") || "1",
          true,
          this.modelBadge(defaultAgent)
        ))
        .child(div().h(1).mx(4).my(4).bg(t.border))
      )
      .when(Boolean(!central), (el) =>
        el.child(
          this.row(
            "terminal",
            svg("icons/shell.svg").size(14),
            tr("menu.terminal"),
            (cx) => {
              if (homeMode) {
                this.openHomeTerminal(cx);
                return;
              }
              run("layout.select", { stack: "center-stage", child: "work" });
              if (space?.id) {
                run("space.select", { id: space.id });
              }
              run("tab.new", { space: space?.id });
            },
            homeMode ? "" : shortcut("tab.new"),
          ),
        ),
      )
      .when(choices.length > 0 || this.failed || this.agents.length === 0, el => el
        .child(
          h_flex()
            .flex_none()
            .px(9)
            .pt(8)
            .pb(4)
            .items_center()
            .justify_between()
            .child(div().text_size(11).text_color(t.dim).child(tr("menu.start_agent")))
            .child(
              h_flex()
                .gap(4)
                .items_center()
                .child(
                  h_flex()
                    .id("new-menu-copy-prompt")
                    .px(6)
                    .py(2)
                    .rounded(4)
                    .cursor_pointer()
                    .border_1()
                    .border_color(t.border)
                    .hover((s) => s.bg(t.hover))
                    .tooltip("Copy initial prompt for an existing session")
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      const text = this.buildAgentTask(central || homeMode ? null : space, central, true);
                      if (text) cx.write_to_clipboard(text);
                      closeOverlay(props().overlay);
                    })
                    .child(div().text_size(10).text_color(t.muted).child("Copy"))
                )
                .child(
                  h_flex()
                    .id("new-menu-autoprompt")
                    .px(6)
                    .py(2)
                    .rounded(4)
                    .cursor_pointer()
                    .border_1()
                    .border_color(this.useAutoPrompt ? t.accent : t.border)
                    .when(this.useAutoPrompt, (p) => p.bg(t.accent + "22"))
                    .hover((s) => s.bg(t.hover))
                    .tooltip("Toggle automatic HERDR_AGENT.md & Project prompt on launch")
                    .on_mouse_down("left", (_ev, cx) => {
                      cx.stop_propagation();
                      this.useAutoPrompt = !this.useAutoPrompt;
                      cx.notify();
                    })
                    .child(
                      div()
                        .text_size(10)
                        .font_weight(600)
                        .text_color(this.useAutoPrompt ? t.accent : t.dim)
                        .child(this.useAutoPrompt ? "Prompt: ON" : "Prompt: OFF")
                    )
                )
                .when(this.aiMemoryAvailable, (el) =>
                  el.child(
                    h_flex()
                      .id("new-menu-aimemory")
                      .px(6)
                      .py(2)
                      .rounded(4)
                      .cursor_pointer()
                      .border_1()
                      .border_color(this.useAiMemory ? t.accent : t.border)
                      .when(this.useAiMemory, (p) => p.bg(t.accent + "22"))
                      .hover((s) => s.bg(t.hover))
                      .tooltip("Wrap launch with `ai-memory run`")
                      .on_mouse_down("left", (_ev, cx) => {
                        cx.stop_propagation();
                        this.useAiMemory = !this.useAiMemory;
                        cx.notify();
                      })
                      .child(
                        div()
                          .text_size(10)
                          .font_weight(600)
                          .text_color(this.useAiMemory ? t.accent : t.dim)
                          .child(this.useAiMemory ? "Mem: ON" : "Mem: OFF"),
                      ),
                  ),
                )
            )
        )
        .child(this.presetBar("space"))
        .child(v_flex()
          .flex_none()
          .children(choices.map((a, i) => {
            const num = defaultAgent ? i + 2 : i + 1;
            return this.row(a.key, a.tint ? svg(a.icon).size(14).flex_none().text_color(t.foreground) : image(a.icon).w(14).h(14).flex_none(), a.name,
              () => launchTarget(a), a.installed ? (num <= 9 ? String(num) : "") : tr("menu.not_installed"), a.installed, this.modelBadge(a));
          }))
          .when(this.failed || this.agents.length === 0, el => el.child(div().px(9).py(6).text_color(t.dim).child(this.failed ? tr("menu.check_failed") : tr("menu.checking_agents"))))))
      .when(Boolean(!central && !homeMode && space), (el) => el
        .child(div().h(1).mx(4).my(5).bg(t.border))
        .child(this.row("worktree", svg("mods/workspace-chrome/branch.svg").size(14), tr("menu.new_worktree"), () => openOverlay({ mod: "worktree", kind: "dialog", width: 460, height: 280, props: { space: space?.id, folder: panes().find(p => p.focused)?.cwd, action: "new" } }), "", Boolean(space)))
        .child(this.row("worktree-open", svg("mods/workspace-chrome/branch.svg").size(14), tr("menu.open_worktree"), () => openOverlay({ mod: "worktree", kind: "dialog", width: 560, height: 480, props: { space: space?.id, folder: panes().find(p => p.focused)?.cwd, action: "open" } }), "", Boolean(space))));
  }
}
