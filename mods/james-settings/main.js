import { View, div, svg, image } from "gpui-kit";
import {
  v_flex,
  h_flex,
  TextareaState,
  Textarea,
  InputState,
  Input,
  Popup,
  ScrollHandle,
  Scrollbar,
} from "gpui-base";
import {
  theme,
  shared,
  setShared,
  closeOverlay,
  props,
  knownAgents,
  exec,
  checking,
  run,
  spaces,
  panes,
  machines,
  readTextFile,
  writeTextFile,
  appHome,
  home,
  notify as appNotify,
} from "herdr";
import { tr, supportedLangs, currentLang } from "./i18n.js";
import { writeJsonAtomic } from "./state-io.js";

function notify(opts) {
  appNotify(opts);
  const q = shared("better-alerts.queue");
  setShared("better-alerts.queue", [...(Array.isArray(q) ? q : []), opts]);
}

function expandHomePath(p, on) {
  if (!p) return "";
  const trimmed = String(p).trim();
  if (!on && trimmed === "~") return home();
  if (!on && trimmed.startsWith("~/")) return `${home()}/${trimmed.slice(2)}`;
  return trimmed;
}

function normalizePath(p, on) {
  const expanded = expandHomePath(p, on);
  return expanded.length > 1 ? expanded.replace(/\/+$/, "") : expanded;
}

function liveSpaceFolder(space) {
  if (!space) return "";
  const tabIds = new Set((space.tabs ?? []).map((t) => t.id));
  const pane = panes().find((p) => tabIds.has(p.tab) && p.cwd);
  return pane?.cwd || space.folder || "";
}

const SETTINGS_SECTIONS = [
  "default-agent",
  "ai-commit",
  "policies",
  "projects",
  "tokens",
  "customizations",
  "sidebar",
  "files",
  "alerts",
  "omarchy",
];

const PROJECTS_KEY = "james.projects.v2";
const PROJECTS_DIR = () => `${home()}/.local/share/james-herdr`;
const PROJECTS_FILE = () => `${PROJECTS_DIR()}/projects.json`;
const PROJECT_MD_FILE = (projId) => `${PROJECTS_DIR()}/projects/${projId}.md`;
const CONFIG_FILE = () => `${PROJECTS_DIR()}/config.json`;
const HERDR_GUIDE_FILE = () => `${PROJECTS_DIR()}/HERDR_AGENT.md`;

const ICON = {
  sliders: "mods/source-control/icons/sliders.svg",
  sparkles: "mods/source-control/icons/sparkles.svg",
  undo: "mods/source-control/icons/undo.svg",
  refresh: "mods/source-control/icons/refresh.svg",
  close: "mods/workspace-chrome/x.svg",
  check: "mods/workspace-chrome/check.svg",
  chevronDown: "mods/workspace-chrome/chevron-down.svg",
  spinner: "mods/workspace-chrome/spinner.svg",
  folder: "mods/activity-bar/icons/folder.svg",
  plus: "mods/workspace-chrome/plus.svg",
  copy: "mods/better-files/icons/copy.svg",
  layers: "mods/james-chrome/layers.svg",
};

export const DEFAULT_PROMPT =
  "Analyze the git diff below and write a git commit message following the Conventional Commits specification:\n" +
  "1. First line: <type>(<optional scope>): <concise summary in imperative mood, max 72 chars>\n" +
  "2. Body: ONLY include a blank line followed by concise bullet points (- ...) if the diff is large, complex, or needs extra context/why. For small or straightforward changes, output ONLY the single first line (no blank line, no body).";

const PATH_EXPORT =
  'export PATH="$HOME/.local/share/mise/installs/antigravity-cli/latest:$HOME/.local/share/mise/command-wrappers/bin:$HOME/.local/share/mise/shims:$HOME/.local/bin:/usr/local/bin:/usr/bin:/usr/sbin:/sbin:$PATH"; ';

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

function agentIcon(a, size, color) {
  if (!a?.icon)
    return svg(ICON.sparkles).size(size).flex_none().text_color(color);
  return a.tint
    ? svg(a.icon).size(size).flex_none().text_color(color)
    : image(a.icon).w(size).h(size).flex_none();
}

function normKey(key) {
  const k = (key ?? "").toLowerCase();
  if (k.includes("antigravity") || k === "agy") return "agy";
  if (k.includes("claude")) return "claude";
  if (k.includes("codex")) return "codex";
  if (k.includes("opencode")) return "opencode";
  if (k.includes("ollama")) return "ollama";
  return k || "agy";
}

const DEFAULT_IGNORE =
  "package-lock.json, pnpm-lock.yaml, yarn.lock, Cargo.lock, bun.lockb, *.min.js, *.map";

const FALLBACK_AGENTS = [
  { key: "antigravity", name: "Antigravity", icon: "icons/antigravity.svg", tint: false },
  { key: "codex", name: "Codex", icon: "icons/codex.svg", tint: false },
  { key: "claude", name: "Claude Code", icon: "icons/claude.svg", tint: false },
  { key: "opencode", name: "OpenCode", icon: "icons/opencode.svg", tint: true },
];

export default class JamesSettings extends View {
  init(_props, cx) {
    const savedSection = shared("james-settings.lastSection");
    this.section =
      props()?.section ??
      (SETTINGS_SECTIONS.includes(savedSection) ? savedSection : "default-agent");
    this.handle = cx.focus_handle();
    this.handle.focus();

    const saved = shared("james-changes.ai") ?? {};
    this.provider = saved.provider ? normKey(saved.provider) : "";
    this.model = saved.model ?? "";
    this.ollamaUrl = saved.ollamaUrl ?? "";
    this.ollamaUrlInput = InputState.new({
      placeholder: "http://127.0.0.1:11434",
    });
    if (this.ollamaUrl) this.ollamaUrlInput.set_value(this.ollamaUrl);
    this.ollamaUrlInput.on("change", (_ev, cx) => {
      this.ollamaUrl = this.ollamaUrlInput.value();
      this.save();
      cx.notify();
    });
    this.ollamaUrlInput.on("submit", (_ev, cx) => {
      this.save();
      if (this.provider === "ollama") this.discoverModels("ollama", cx);
    });
    const rawSavedPrompt = saved.prompt ?? DEFAULT_PROMPT;
    this.prompt = rawSavedPrompt.includes("Rules:\n- Output ONLY the raw commit message text")
      ? DEFAULT_PROMPT
      : rawSavedPrompt;
    this.globalIgnore = saved.ignore !== undefined ? saved.ignore : DEFAULT_IGNORE;
    this.spaceConfigs =
      saved.spaces && typeof saved.spaces === "object" && !Array.isArray(saved.spaces)
        ? { ...saved.spaces }
        : {};
    this.promptScope = props()?.spaceKey || "__global__";
    this.defaultAgent = shared("james.defaultAgent") ?? null;
    this.allInstalledAgents = shared("james-settings.allAgents") ?? [];

    this.installedAgents = shared("james-settings.agents") ?? [];
    this.discoveredModels = this.provider
      ? shared(`james-settings.models.${this.provider}`) ?? []
      : [];
    this.loadingAgents = false;
    this.loadingModels = false;
    this.modelMenuOpen = false;
    this.modelScroll = ScrollHandle.new();
    this.modelPopupFocus = cx.focus_handle();
    this.modelSearch = "";
    this.modelHighlightIdx = 0;
    this.modelSearchInput = InputState.new({
      placeholder: tr("set.ai_model_search"),
    });
    this.modelSearchInput.on("change", (_ev, cx) => {
      this.modelSearch = this.modelSearchInput.value();
      this.modelHighlightIdx = 0;
      cx.notify();
    });
    this.modelSearchInput.on("submit", (_ev, cx) => {
      const list = this.filteredModelOptions();
      const pick = list[this.modelHighlightIdx] ?? list[0];
      if (pick) {
        this.model = pick.value;
        this.modelMenuOpen = false;
        this.save();
        this.handle.focus();
        cx.notify();
      }
    });

    this.langMenuOpen = false;
    this.langScroll = ScrollHandle.new();
    this.langPopupFocus = cx.focus_handle();
    this.langSearch = "";
    this.langHighlightIdx = 0;
    this.langSearchInput = InputState.new({
      placeholder: tr("set.lang_search"),
    });
    this.langSearchInput.on("change", (_ev, cx) => {
      this.langSearch = this.langSearchInput.value();
      this.langHighlightIdx = 0;
      cx.notify();
    });
    this.langSearchInput.on("submit", (_ev, cx) => {
      const list = this.filteredLangOptions();
      const pick = list[this.langHighlightIdx] ?? list[0];
      if (pick) {
        setShared("james.langMode", pick.value);
        this.langMenuOpen = false;
        this.handle.focus();
        cx.notify();
      }
    });
    this.omarchyInfo = {
      checked: false,
      supported: Boolean(shared("james-settings.omarchySupported")),
      hookInstalled: false,
      currentTheme: "",
      busy: false,
      statusMsg: "",
    };

    const activePromptVal =
      this.promptScope === "__global__"
        ? this.prompt
        : this.spaceConfigs[this.promptScope]?.prompt ?? "";
    const activeIgnoreVal =
      this.promptScope === "__global__"
        ? this.globalIgnore
        : this.spaceConfigs[this.promptScope]?.ignore ?? "";

    this.promptInput = TextareaState.new({
      placeholder:
        this.promptScope === "__global__"
          ? tr("set.ai_prompt_placeholder")
          : tr("set.ai_space_prompt_placeholder"),
      value: activePromptVal,
      rows: 6,
    });
    this.promptInput.on("change", () => {
      const val = this.promptInput.value();
      if (this.promptScope === "__global__") {
        this.prompt = val;
      } else {
        const cur = this.spaceConfigs[this.promptScope] ?? {};
        this.spaceConfigs[this.promptScope] = { ...cur, prompt: val };
      }
      this.save();
    });

    this.ignoreInput = InputState.new({
      placeholder:
        this.promptScope === "__global__"
          ? "package-lock.json, pnpm-lock.yaml, *.lock"
          : "*.lock, dist/**, generated/**",
      value: activeIgnoreVal,
    });
    this.ignoreInput.on("change", () => {
      const val = this.ignoreInput.value();
      if (this.promptScope === "__global__") {
        this.globalIgnore = val;
      } else {
        const cur = this.spaceConfigs[this.promptScope] ?? {};
        this.spaceConfigs[this.promptScope] = { ...cur, ignore: val };
      }
      this.save();
    });

    this.sidebarCfg = { combined: true, pull_request_status: true, agent_name: "tab" };
    this.filesCfg = { gutter: true, markdown: "preview", refresh: { tree: "10s", file: "2s" } };
    this.alertsCfg = { blocked: true, done: true, harness: true };

    this.policyHarnesses = [];
    this.policyHarnessId = "";
    this.policyData = null;
    this.policyLoading = false;
    this.policyError = "";
    this.policyAllowInput = InputState.new({
      placeholder: "Add allow rule (e.g. read_url(docs.example.com))...",
    });
    this.policyAllowInput.on("submit", (_ev, cx) => {
      const val = this.policyAllowInput.value().trim();
      if (val) {
        this.policyAllowInput.set_value("");
        this.updateHarnessPolicy("allowAdd", val, cx);
      }
    });
    this.policyDenyInput = InputState.new({
      placeholder: "Add deny rule (e.g. run_command(rm -rf *))...",
    });
    this.policyDenyInput.on("submit", (_ev, cx) => {
      const val = this.policyDenyInput.value().trim();
      if (val) {
        this.policyDenyInput.set_value("");
        this.updateHarnessPolicy("denyAdd", val, cx);
      }
    });

    this.customTab = "plugins";
    this.customHarnessId = "";
    this.customData = null;
    this.customLoading = false;
    this.customError = "";
    this.customInspectPath = "";
    this.customInspectText = "";
    this.customSearch = "";
    this.customSearchInput = InputState.new({
      placeholder: "Filter by name, scope, or path...",
    });
    this.customSearchInput.on("change", (_ev, cx) => {
      this.customSearch = this.customSearchInput.value().trim().toLowerCase();
      cx.notify();
    });

    this.autoPrompt = shared("james.autoPrompt") !== false;
    this.useAiMemory = shared("james.useAiMemory") === true;
    this.aiMemoryAvailable = shared("james.aiMemoryAvailable") === true;
    this.useRtk = shared("james.useRtk") !== false;
    this.tokenTools = null;
    this.tokenGain = null;
    this.tokenGainLoading = false;
    const savedV2 = shared(PROJECTS_KEY);
    this.projectsList = Array.isArray(savedV2?.projects) ? [...savedV2.projects] : [];
    const reqProjId = props()?.projectId;
    const reqSpaceId = props()?.spaceId || spaces().find((s) => s.active)?.id || "";
    const matchBySpace = reqSpaceId
      ? this.projectsList.find((p) => (p.spaceIds ?? []).includes(reqSpaceId))
      : null;
    this.projectId = reqProjId || matchBySpace?.id || this.projectsList[0]?.id || "";
    this.newProjMachine = props()?.machine ?? "";
    this.projSubfolders = [];
    this.projScanning = false;
    this.projSyncStatus = "";

    const curProj = this.getProject(this.projectId);
    this.newProjNameInput = InputState.new({
      placeholder: "New project name (e.g. SGE Suite)...",
    });
    this.newProjNameInput.on("submit", (_ev, cx) => {
      const val = this.newProjNameInput.value().trim();
      if (val) this.createProject(val, cx);
    });
    this.projFolderInput = InputState.new({
      placeholder: "/path/to/folder or ~/Code/...",
    });
    this.projFolderInput.on("submit", (_ev, cx) => {
      const val = this.projFolderInput.value().trim();
      if (val) this.addProjectFolder(val, this.projRoleInput.value().trim(), cx);
    });
    this.projRoleInput = InputState.new({
      placeholder: "Optional role (e.g. backend, web app, infra)",
    });
    this.projRoleInput.on("submit", (_ev, cx) => {
      const val = this.projFolderInput.value().trim();
      if (val) this.addProjectFolder(val, this.projRoleInput.value().trim(), cx);
    });
    this.projInstrInput = TextareaState.new({
      placeholder:
        "Project instructions shared across all folders, spaces, and agents (architecture, conventions, how repos relate)...",
      value: curProj?.instructions ?? "",
      rows: 5,
    });
    this.projInstrInput.on("change", (_ev, cx) => {
      if (!this.projectId || this.syncingProjInputs) return;
      this.mutateProject(this.projectId, (p) => ({ ...p, instructions: this.projInstrInput.value() }), cx);
    });

    this.syncingProjInputs = false;
    const mkProjOrchInput = (placeholder, initVal, patchFn) => {
      const st = InputState.new({ placeholder, value: initVal ?? "" });
      st.on("change", (_ev, cx) => {
        if (!this.projectId || this.syncingProjInputs) return;
        this.mutateProject(this.projectId, (p) => patchFn(p, st.value()), cx);
      });
      return st;
    };
    const parsePosInt = (raw) => {
      const n = parseInt(String(raw ?? "").trim(), 10);
      return Number.isFinite(n) && n > 0 ? n : undefined;
    };
    const parseCsv = (raw) =>
      String(raw ?? "")
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
    const setOptStr = (p, key, val) => {
      const clean = String(val ?? "").trim();
      const next = { ...p };
      if (clean) next[key] = clean;
      else delete next[key];
      return next;
    };
    const setOptInt = (p, key, raw) => {
      const n = parsePosInt(raw);
      const next = { ...p };
      if (n) next[key] = n;
      else delete next[key];
      return next;
    };

    this.projLeadModelInput = mkProjOrchInput(
      "e.g. opus, gpt-5, sonnet (optional)",
      curProj?.defaultLeadModel ?? "",
      (p, v) => setOptStr(p, "defaultLeadModel", v),
    );
    this.projWorkerModelInput = mkProjOrchInput(
      "e.g. sonnet, gpt-5-mini (optional)",
      curProj?.defaultWorkerModel ?? "",
      (p, v) => setOptStr(p, "defaultWorkerModel", v),
    );
    this.projWorktreeBaseInput = mkProjOrchInput(
      "~/.local/share/james-herdr/worktrees (outside repo)",
      curProj?.worktreeBase ?? "",
      (p, v) => setOptStr(p, "worktreeBase", v),
    );
    this.projEnvPatternsInput = mkProjOrchInput(
      ".env.example, .env.local, .env.test",
      Array.isArray(curProj?.envPatterns) ? curProj.envPatterns.join(", ") : "",
      (p, v) => {
        const list = parseCsv(v);
        const next = { ...p };
        if (list.length > 0) next.envPatterns = list;
        else delete next.envPatterns;
        return next;
      },
    );
    this.projQualityGateInput = mkProjOrchInput(
      "e.g. go test ./... or npm test",
      curProj?.defaultQualityGate ?? "",
      (p, v) => setOptStr(p, "defaultQualityGate", v),
    );
    this.projIntegrationBranchInput = mkProjOrchInput(
      "e.g. jh/integration (default: auto)",
      curProj?.integrationBranch ?? "",
      (p, v) => setOptStr(p, "integrationBranch", v),
    );
    this.projMaxConcurrentInput = mkProjOrchInput(
      "4",
      curProj?.maxConcurrentWorkers ? String(curProj.maxConcurrentWorkers) : "",
      (p, v) => setOptInt(p, "maxConcurrentWorkers", v),
    );
    this.projStuckTimeoutInput = mkProjOrchInput(
      "15",
      curProj?.stuckTimeoutMinutes ? String(curProj.stuckTimeoutMinutes) : "",
      (p, v) => setOptInt(p, "stuckTimeoutMinutes", v),
    );
    this.projWorkerTimeoutInput = mkProjOrchInput(
      "60",
      curProj?.workerTimeoutMinutes ? String(curProj.workerTimeoutMinutes) : "",
      (p, v) => setOptInt(p, "workerTimeoutMinutes", v),
    );

    if (checking()) return;
    const agentsAt = Number(shared("james-settings.agentsAt") ?? 0);
    if (!this.installedAgents.length || Date.now() - agentsAt > 120_000) {
      this.discoverAgents(cx);
    }
    if (this.provider && this.discoveredModels.length === 0) {
      this.discoverModels(this.provider, cx);
    }
    this.checkOmarchyStatus(cx);
    this.ensureSectionData(this.section, cx);
  }

  // Load the data a section needs only when it is opened, instead of shelling
  // out on every modal open. Sections cache their data for the session.
  ensureSectionData(id, cx) {
    if (id === "policies" && !this.policyData && !this.policyLoading) {
      this.loadHarnessPolicies(cx, this.policyHarnessId);
    } else if (id === "customizations" && !this.customData && !this.customLoading) {
      this.loadCustomizations(cx, this.customHarnessId);
    } else if (id === "tokens") {
      if (!this.tokenTools) this.loadTokenToolsStatus(cx);
      if (!this.tokenGain && !this.tokenGainLoading) this.loadTokenGain(cx);
    } else if ((id === "default-agent" || id === "ai-commit" || id === "projects") && this.allInstalledAgents.length === 0) {
      this.discoverAgents(cx);
    }
    if (id === "projects" && !this.projectsHydrated) {
      this.projectsHydrated = true;
      this.hydrateProjectsFromDisk(cx);
    }
    if (
      (id === "sidebar" || id === "files" || id === "alerts") &&
      !this.externalModsLoaded
    ) {
      this.externalModsLoaded = true;
      this.loadExternalModConfigs(cx);
    }
  }

  loadTokenToolsStatus(cx, force = false) {
    const cachedAt = Number(shared("james-settings.tokenToolsAt") ?? 0);
    if (!force && this.tokenTools && Date.now() - cachedAt < 120_000) return;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(`${home()}/.local/bin/james-herdr`, ["--agent", "tokens", "status"]).catch(() => null);
        if (res?.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          if (parsed?.ok && parsed.data) {
            this.tokenTools = parsed.data;
            setShared("james-settings.tokenToolsAt", Date.now());
            if (typeof parsed.data.useRtk === "boolean") {
              this.useRtk = parsed.data.useRtk;
              setShared("james.useRtk", this.useRtk);
            }
            spawnCx.notify();
          }
        }
      } catch {}
    });
  }

  loadTokenGain(cx) {
    if (this.tokenGainLoading) return;
    this.tokenGainLoading = true;
    cx.notify();
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(`${home()}/.local/bin/james-herdr`, ["--agent", "tokens", "gain"]).catch(() => null);
        if (res?.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          if (parsed?.ok && parsed.data) {
            this.tokenGain = parsed.data;
          }
        }
      } catch {}
      this.tokenGainLoading = false;
      spawnCx.notify();
    });
  }

  saveWorkspaceConfig(cx) {
    const cfg = { autoPrompt: this.autoPrompt, useAiMemory: this.useAiMemory, useRtk: this.useRtk };
    cx.spawn(async () => {
      try {
        await writeJsonAtomic(`${PROJECTS_DIR()}/config.json`, cfg);
      } catch {}
    });
  }

  toggleAutoPrompt(cx) {
    this.autoPrompt = !this.autoPrompt;
    setShared("james.autoPrompt", this.autoPrompt);
    this.saveWorkspaceConfig(cx);
    cx.notify();
  }

  toggleAiMemory(cx) {
    this.useAiMemory = !this.useAiMemory;
    setShared("james.useAiMemory", this.useAiMemory);
    this.saveWorkspaceConfig(cx);
    cx.notify();
  }

  toggleUseRtk(cx) {
    this.useRtk = !this.useRtk;
    setShared("james.useRtk", this.useRtk);
    cx.spawn(async () => {
      try {
        await exec(`${home()}/.local/bin/james-herdr`, [
          "config",
          "set",
          "useRtk",
          this.useRtk ? "true" : "false",
        ]);
      } catch {}
    });
    cx.notify();
  }

  getProject(projId) {
    return this.projectsList.find((p) => p.id === projId) ?? null;
  }

  mutateProject(projId, fn, cx) {
    this.projectsList = this.projectsList.map((p) => (p.id === projId ? fn(p) : p));
    this.saveProjects(cx);
  }

  syncProjectOrchInputs(proj) {
    this.syncingProjInputs = true;
    try {
      this.projInstrInput.set_value(proj?.instructions ?? "");
      this.projLeadModelInput.set_value(proj?.defaultLeadModel ?? "");
      this.projWorkerModelInput.set_value(proj?.defaultWorkerModel ?? "");
      this.projWorktreeBaseInput.set_value(proj?.worktreeBase ?? "");
      this.projEnvPatternsInput.set_value(
        Array.isArray(proj?.envPatterns) ? proj.envPatterns.join(", ") : "",
      );
      this.projQualityGateInput.set_value(proj?.defaultQualityGate ?? "");
      this.projIntegrationBranchInput.set_value(proj?.integrationBranch ?? "");
      this.projMaxConcurrentInput.set_value(
        proj?.maxConcurrentWorkers ? String(proj.maxConcurrentWorkers) : "",
      );
      this.projStuckTimeoutInput.set_value(
        proj?.stuckTimeoutMinutes ? String(proj.stuckTimeoutMinutes) : "",
      );
      this.projWorkerTimeoutInput.set_value(
        proj?.workerTimeoutMinutes ? String(proj.workerTimeoutMinutes) : "",
      );
    } finally {
      this.syncingProjInputs = false;
    }
  }

  hydrateProjectsFromDisk(cx) {
    cx.spawn(async (spawnCx) => {
      try {
        const raw = await readTextFile(PROJECTS_FILE()).catch(() => null);
        if (!raw) return;
        const parsed = JSON.parse(raw);
        if (parsed?.version >= 2 && Array.isArray(parsed.projects)) {
          this.projectsList = parsed.projects;
          setShared(PROJECTS_KEY, { version: parsed.version, projects: this.projectsList });
          if (!this.projectId && this.projectsList[0]) {
            this.projectId = this.projectsList[0].id;
          }
          const cur = this.getProject(this.projectId) ?? this.projectsList[0] ?? null;
          if (cur) {
            this.projectId = cur.id;
            this.syncProjectOrchInputs(cur);
          }
          spawnCx.notify();
        }
      } catch {}
    });
  }

  selectProject(projId, cx) {
    this.projectId = projId;
    this.projSubfolders = [];
    this.projSyncStatus = "";
    const cur = this.getProject(projId);
    this.syncProjectOrchInputs(cur);
    cx.notify();
  }

  createProject(name, cx) {
    const clean = name.trim();
    if (!clean) return;
    const id = `proj_${Math.random().toString(16).slice(2, 10)}`;
    const next = {
      id,
      name: clean,
      machine: this.newProjMachine || null,
      instructions: "",
      folders: [],
      spaceIds: [],
      autoScanSubrepos: true,
      collapsed: false,
    };
    this.projectsList = [...this.projectsList, next];
    this.newProjNameInput.set_value("");
    this.projectId = id;
    this.syncProjectOrchInputs(next);
    this.projSubfolders = [];
    this.projSyncStatus = `Created project "${clean}".`;
    this.saveProjects(cx);
    cx.notify();
  }

  deleteProject(projId, cx) {
    this.projectsList = this.projectsList.filter((p) => p.id !== projId);
    this.projectId = this.projectsList[0]?.id ?? "";
    const cur = this.getProject(this.projectId);
    this.syncProjectOrchInputs(cur);
    this.projSubfolders = [];
    this.projSyncStatus = "";
    this.saveProjects(cx);
    cx.notify();
  }

  toggleSpaceInProject(projId, spaceId, cx) {
    const proj = this.getProject(projId);
    if (!proj) return;
    const has = (proj.spaceIds ?? []).includes(spaceId);
    this.projectsList = this.projectsList.map((p) => {
      const cleaned = (p.spaceIds ?? []).filter((id) => id !== spaceId);
      if (p.id === projId && !has) {
        return { ...p, spaceIds: [...cleaned, spaceId] };
      }
      return { ...p, spaceIds: cleaned };
    });
    this.saveProjects(cx);
    cx.notify();
  }

  buildProjectMarkdown(proj) {
    const lines = [`# Project: ${proj?.name || "Untitled"}`, ""];
    lines.push("## Linked Folders");
    const folders = proj?.folders ?? [];
    if (folders.length === 0) {
      lines.push("- (none)");
    } else {
      for (const f of folders) {
        const role = f.role?.trim() ? ` — ${f.role.trim()}` : f.label ? ` — ${f.label}` : "";
        lines.push(`- \`${f.path}\`${role}`);
      }
    }
    if (proj?.instructions?.trim()) {
      lines.push("", "## Project Instructions", "", proj.instructions.trim());
    }
    lines.push("");
    return lines.join("\n");
  }

  saveProjects(cx) {
    const doc = { version: 2, projects: this.projectsList };
    setShared(PROJECTS_KEY, doc);
    const proj = this.getProject(this.projectId);
    const mdPayload = proj ? this.buildProjectMarkdown(proj) : "";
    const projId = proj?.id ?? "";
    cx.spawn(async () => {
      try {
        await writeJsonAtomic(`${PROJECTS_DIR()}/projects.json`, doc);
        if (projId) {
          await writeTextFile(PROJECT_MD_FILE(projId), mdPayload);
        }
      } catch {}
    });
  }

  addProjectFolder(rawPath, role, cx) {
    const proj = this.getProject(this.projectId);
    if (!proj) return;
    const norm = normalizePath(rawPath, null);
    if (!norm) return;
    if ((proj.folders ?? []).some((f) => normalizePath(f.path, null) === norm)) {
      this.projFolderInput.set_value("");
      this.projRoleInput.set_value("");
      cx.notify();
      return;
    }
    const label = norm.split("/").filter(Boolean).pop() || norm;
    const nextFolders = [...(proj.folders ?? []), { path: rawPath.trim(), label, role: (role ?? "").trim() }];
    this.mutateProject(proj.id, (p) => ({ ...p, folders: nextFolders }), cx);
    this.projFolderInput.set_value("");
    this.projRoleInput.set_value("");
    cx.notify();
  }

  removeProjectFolder(idx, cx) {
    const proj = this.getProject(this.projectId);
    if (!proj) return;
    const nextFolders = (proj.folders ?? []).filter((_, i) => i !== idx);
    this.mutateProject(proj.id, (p) => ({ ...p, folders: nextFolders }), cx);
    cx.notify();
  }

  toggleProjectAutoScan(cx) {
    const proj = this.getProject(this.projectId);
    if (!proj) return;
    this.mutateProject(proj.id, (p) => ({ ...p, autoScanSubrepos: p.autoScanSubrepos === false }), cx);
    cx.notify();
  }

  scanSubfolders(cx) {
    const proj = this.getProject(this.projectId);
    if (!proj || this.projScanning) return;
    const on = proj.machine || null;
    const firstFolder = proj.folders?.[0]?.path;
    const firstSpace = spaces().find((s) => (proj.spaceIds ?? []).includes(s.id));
    const baseFolder = firstFolder || liveSpaceFolder(firstSpace) || (on ? "~" : `${home()}/Code`);
    this.projScanning = true;
    cx.notify();
    const root = expandHomePath(baseFolder, on);
    const script =
      'cd "$1" 2>/dev/null || exit 0; for d in */; do [ -d "$d" ] || continue; d="${d%/}"; g=0; [ -e "$d/.git" ] && g=1; printf "%s\\t%s\\t%s\\n" "$d" "$PWD/$d" "$g"; done';
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec("sh", ["-c", script, "scan", root], on ? { on } : undefined);
        const rows = [];
        if (res.code === 0 && res.stdout) {
          for (const line of res.stdout.split("\n")) {
            if (!line.trim()) continue;
            const [name, fullPath, isGit] = line.split("\t");
            if (name && fullPath) rows.push({ name, path: fullPath, isGit: isGit === "1" });
          }
        }
        this.projSubfolders = rows;
      } catch {
        this.projSubfolders = [];
      } finally {
        this.projScanning = false;
        spawnCx.notify();
      }
    });
  }

  browseProjectFolder(cx) {
    const script =
      'if command -v zenity >/dev/null 2>&1; then zenity --file-selection --directory --title="Add folder to project" 2>/dev/null; elif command -v kdialog >/dev/null 2>&1; then kdialog --getexistingdirectory "$HOME" 2>/dev/null; fi';
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec("sh", ["-c", script]);
        const picked = (res.stdout ?? "").trim();
        if (res.code === 0 && picked) {
          this.projFolderInput.set_value(picked);
          spawnCx.notify();
        }
      } catch {}
    });
  }

  copyProjectContext(cx) {
    const proj = this.getProject(this.projectId);
    if (!proj) return;
    this.saveProjects(cx);
    const dir = PROJECTS_DIR();
    const mdPath = PROJECT_MD_FILE(proj.id);
    const folderList = (proj.folders ?? [])
      .map((f) => `- ${f.path}${f.role ? ` (${f.role})` : ""}`)
      .join("\n");
    const prompt =
      `You are working on project "${proj.name}".\n` +
      `Live workspace context (git, to-dos, notes, agents): run \`jh --agent context\`\n` +
      `Workspace CLI guide (\`jh\`): ${dir}/HERDR_AGENT.md\n` +
      `Project context & instructions: ${mdPath}\n` +
      (folderList ? `Project folders:\n${folderList}` : "") +
      (proj.instructions?.trim() ? `\n\nInstructions:\n${proj.instructions.trim()}` : "");
    cx.write_to_clipboard(prompt);
    this.projSyncStatus = "Copied initial project prompt to clipboard.";
    notify({ title: "Initial prompt copied", body: `${proj.name} (${(proj.folders ?? []).length} folders)` });
    cx.notify();
  }

  loadExternalModConfigs(cx) {
    cx.spawn(async (spawnCx) => {
      try {
        const modNames = ["better-sidebar", "better-files", "better-alerts"];
        const overridesPath = `${PROJECTS_DIR()}/mod-settings.json`;
        const [ovRaw, sbRaw, bfRaw, baRaw] = await Promise.all([
          readTextFile(overridesPath).catch(() => null),
          readTextFile(`${appHome()}/mods/better-sidebar/mod.json`).catch(() => null),
          readTextFile(`${appHome()}/mods/better-files/mod.json`).catch(() => null),
          readTextFile(`${appHome()}/mods/better-alerts/mod.json`).catch(() => null),
        ]);
        const raws = { "better-sidebar": sbRaw, "better-files": bfRaw, "better-alerts": baRaw };
        let overrides = {};
        if (ovRaw && ovRaw.trim()) {
          try {
            const parsed = JSON.parse(ovRaw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) overrides = parsed;
          } catch {}
        }
        // Migrate legacy overrides out of repo-tracked mod.json once on first read.
        let migrated = false;
        const effective = {};
        for (const name of modNames) {
          let base = {};
          if (raws[name]) {
            try {
              base = JSON.parse(raws[name]).settings ?? {};
            } catch {}
          }
          if (!(name in overrides) && Object.keys(base).length > 0) {
            overrides[name] = base;
            migrated = true;
          }
          effective[name] = { ...base, ...(overrides[name] ?? {}) };
          if (base.refresh && overrides[name]?.refresh) {
            effective[name].refresh = { ...base.refresh, ...overrides[name].refresh };
          }
          if (base.alerts && overrides[name]?.alerts) {
            effective[name].alerts = { ...base.alerts, ...overrides[name].alerts };
          }
        }
        if (migrated) {
          await writeJsonAtomic(overridesPath, overrides);
        }
        const s = effective["better-sidebar"] ?? {};
        this.sidebarCfg = {
          combined: s.combined !== false,
          pull_request_status: s.pull_request_status !== false,
          agent_name: s.agent_name === "title" ? "title" : "tab",
        };
        const f = effective["better-files"] ?? {};
        this.filesCfg = {
          gutter: f.gutter !== false,
          markdown: f.markdown === "code" ? "code" : "preview",
          refresh: {
            tree: f.refresh?.tree ?? "10s",
            file: f.refresh?.file ?? "2s",
          },
        };
        const a = effective["better-alerts"]?.alerts ?? {};
        this.alertsCfg = {
          blocked: a.blocked !== false,
          done: a.done !== false,
          harness: a.harness !== false,
        };
        spawnCx.notify();
      } catch {
        // ignore
      }
    });
  }

  saveExternalModConfig(modName, patch, cx) {
    cx.spawn(async (spawnCx) => {
      try {
        const overridesPath = `${PROJECTS_DIR()}/mod-settings.json`;
        const [ovRaw, modRaw] = await Promise.all([
          readTextFile(overridesPath).catch(() => null),
          readTextFile(`${appHome()}/mods/${modName}/mod.json`).catch(() => null),
        ]);
        let overrides = {};
        if (ovRaw && ovRaw.trim()) {
          try {
            const parsed = JSON.parse(ovRaw);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) overrides = parsed;
          } catch {}
        }
        let base = {};
        if (modRaw) {
          try {
            base = JSON.parse(modRaw).settings ?? {};
          } catch {}
        }
        const prev = overrides[modName] && typeof overrides[modName] === "object" ? overrides[modName] : base;
        const nextSettings = { ...prev, ...patch };
        if (patch.refresh && prev.refresh) {
          nextSettings.refresh = { ...prev.refresh, ...patch.refresh };
        }
        if (patch.alerts && prev.alerts) {
          nextSettings.alerts = { ...prev.alerts, ...patch.alerts };
        }
        overrides[modName] = nextSettings;
        await writeJsonAtomic(overridesPath, overrides);
        spawnCx.notify();
      } catch {
        // ignore
      }
    });
    this.loadHarnessPolicies(cx);
    this.loadCustomizations(cx);
  }

  loadCustomizations(cx, targetHarness = "") {
    if (checking()) return;
    this.customLoading = true;
    this.customError = "";
    cx.notify();
    const jhBin = `${home()}/.local/bin/james-herdr`;
    const activeSpace = spaces().find((s) => s.active);
    const cwd = liveSpaceFolder(activeSpace) || "";
    cx.spawn(async (spawnCx) => {
      try {
        if (!targetHarness && this.policyHarnesses.length === 0) {
          const listRes = await exec(jhBin, ["--agent", "harness", "list"]).catch(() => null);
          if (listRes?.code === 0 && listRes.stdout) {
            const parsed = JSON.parse(listRes.stdout);
            const items = Array.isArray(parsed?.data?.harnesses) ? parsed.data.harnesses : [];
            this.policyHarnesses = items.filter((h) => h.installed);
          }
        }
        const hid = targetHarness || this.customHarnessId || this.policyHarnessId || this.policyHarnesses[0]?.id || "";
        if (hid) this.customHarnessId = hid;
        const args = ["--agent", "harness", "customizations"];
        if (hid) args.push("--harness", hid);
        if (cwd) args.push("--cwd", cwd);
        const res = await exec(jhBin, args).catch(() => null);
        if (res?.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          if (parsed?.ok && parsed.data) {
            this.customData = parsed.data;
            if (!this.customHarnessId && parsed.data.harness) {
              this.customHarnessId = parsed.data.harness;
            }
            this.customError = "";
          } else {
            this.customData = null;
            this.customError = parsed?.error?.message || "Customizations not supported by this harness.";
          }
        } else {
          let errMsg = "Customizations not supported by this harness.";
          try {
            const p = JSON.parse(res?.stdout || "{}");
            if (p?.error?.message) errMsg = p.error.message;
          } catch {}
          this.customData = null;
          this.customError = errMsg;
        }
      } catch (e) {
        this.customData = null;
        this.customError = String(e);
      }
      this.customLoading = false;
      spawnCx.notify();
    });
  }

  toggleCustomizationItem(kind, name, enable, cx) {
    const hid = this.customHarnessId || this.customData?.harness || "";
    const jhBin = `${home()}/.local/bin/james-herdr`;
    const sub = kind === "plugin" ? "plugins" : "mcp";
    const action = enable ? "enable" : "disable";
    const args = ["--agent", "harness", sub, action, name];
    if (hid) args.push("--harness", hid);
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(jhBin, args);
        if (res?.code === 0) {
          notify({
            title: `${kind === "plugin" ? "Plugin" : "MCP Server"} ${action}d`,
            body: name,
            level: "success",
          });
          this.loadCustomizations(spawnCx, hid);
          return;
        }
        let msg = res?.stderr || `Failed to ${action} ${name}`;
        try {
          const p = JSON.parse(res?.stdout || "{}");
          if (p?.error?.message) msg = p.error.message;
        } catch {}
        notify({ title: "Update failed", body: msg, level: "error" });
      } catch (e) {
        notify({ title: "Update failed", body: String(e), level: "error" });
      }
      spawnCx.notify();
    });
  }

  inspectCustomFile(filePath, cx) {
    if (!filePath) return;
    if (this.customInspectPath === filePath) {
      this.customInspectPath = "";
      this.customInspectText = "";
      cx.notify();
      return;
    }
    this.customInspectPath = filePath;
    this.customInspectText = "Loading...";
    cx.notify();
    cx.spawn(async (spawnCx) => {
      try {
        let raw = await readTextFile(filePath).catch(() => null);
        if (raw == null) {
          raw = await readTextFile(`${filePath}/plugin.json`).catch(() => null);
        }
        if (raw == null) {
          raw = await readTextFile(`${filePath}/README.md`).catch(() => null);
        }
        if (raw == null) {
          this.customInspectText = "(Unable to read file preview)";
        } else {
          this.customInspectText = raw.length > 5000 ? `${raw.slice(0, 5000)}\n\n… (truncated)` : raw;
        }
      } catch (e) {
        this.customInspectText = `Error: ${e}`;
      }
      spawnCx.notify();
    });
  }

  loadHarnessPolicies(cx, targetHarness = "") {
    if (checking()) return;
    this.policyLoading = true;
    this.policyError = "";
    cx.notify();
    const jhBin = `${home()}/.local/bin/james-herdr`;
    cx.spawn(async (spawnCx) => {
      try {
        if (!targetHarness && this.policyHarnesses.length === 0) {
          const listRes = await exec(jhBin, ["--agent", "harness", "list"]).catch(() => null);
          if (listRes?.code === 0 && listRes.stdout) {
            const parsed = JSON.parse(listRes.stdout);
            const items = Array.isArray(parsed?.data?.harnesses) ? parsed.data.harnesses : [];
            this.policyHarnesses = items.filter((h) => h.installed);
            const defId = parsed?.data?.default || "";
            const firstWithPol = this.policyHarnesses.find((h) => h.capabilities?.policies);
            this.policyHarnessId =
              targetHarness ||
              this.policyHarnessId ||
              (this.policyHarnesses.find((h) => h.id === defId && h.capabilities?.policies)?.id) ||
              firstWithPol?.id ||
              this.policyHarnesses[0]?.id ||
              "";
          }
        } else if (targetHarness) {
          this.policyHarnessId = targetHarness;
        }
        const hid = this.policyHarnessId;
        if (!hid) {
          this.policyData = null;
          this.policyLoading = false;
          spawnCx.notify();
          return;
        }
        const polRes = await exec(jhBin, ["--agent", "harness", "policy", "get", "--harness", hid]).catch(() => null);
        if (polRes?.code === 0 && polRes.stdout) {
          const parsed = JSON.parse(polRes.stdout);
          if (parsed?.ok && parsed.data) {
            this.policyData = parsed.data;
            this.policyError = "";
          } else {
            this.policyData = null;
            this.policyError = parsed?.error?.message || "Policies not supported by this harness.";
          }
        } else {
          let errMsg = "Policies not supported by this harness.";
          try {
            const p = JSON.parse(polRes?.stdout || "{}");
            if (p?.error?.message) errMsg = p.error.message;
          } catch {}
          this.policyData = null;
          this.policyError = errMsg;
        }
      } catch (e) {
        this.policyData = null;
        this.policyError = String(e);
      }
      this.policyLoading = false;
      spawnCx.notify();
    });
  }

  updateHarnessPolicy(key, value, cx) {
    const hid = this.policyHarnessId;
    if (!hid) return;
    const jhBin = `${home()}/.local/bin/james-herdr`;
    cx.spawn(async (spawnCx) => {
      try {
        const res = await exec(jhBin, ["--agent", "harness", "policy", "set", key, String(value), "--harness", hid]);
        if (res?.code === 0 && res.stdout) {
          const parsed = JSON.parse(res.stdout);
          if (parsed?.ok && parsed.data) {
            this.policyData = parsed.data;
            this.policyError = "";
            notify({ title: "Policy updated", body: `${hid}: ${key}`, level: "success" });
            spawnCx.notify();
            return;
          }
        }
        let msg = res?.stderr || "Failed to update policy";
        try {
          const p = JSON.parse(res?.stdout || "{}");
          if (p?.error?.message) msg = p.error.message;
        } catch {}
        this.policyError = msg;
        notify({ title: "Policy update failed", body: msg, level: "error" });
      } catch (e) {
        this.policyError = String(e);
      }
      spawnCx.notify();
    });
  }

  checkOmarchyStatus(cx) {
    cx.spawn(async (cx) => {
      try {
        const script =
          'SUPPORTED=0; ' +
          'if [ -d "$HOME/.config/omarchy/hooks/theme-set.d" ] && { command -v omarchy >/dev/null 2>&1 || [ -d "$HOME/.config/omarchy/themes" ] || [ -d "/usr/share/omarchy/themes" ]; }; then SUPPORTED=1; fi; ' +
          'HOOK=0; ' +
          'if [ -x "$HOME/.config/omarchy/hooks/theme-set.d/herdr-theme-sync" ]; then HOOK=1; fi; ' +
          'SLUG=""; ' +
          'if command -v omarchy >/dev/null 2>&1; then SLUG="$(omarchy theme current 2>/dev/null | tr "[:upper:]" "[:lower:]" | tr " " "-")"; fi; ' +
          'if [ -z "$SLUG" ]; then LINK="$HOME/.config/omarchy/current/theme"; if [ -L "$LINK" ] || [ -d "$LINK" ]; then SLUG="$(basename "$(readlink -f "$LINK")")"; fi; fi; ' +
          'printf "%s|%s|%s" "$SUPPORTED" "$HOOK" "$SLUG"';
        const r = await exec("sh", ["-c", script]);
        const [sup, hook, slug] = (r.stdout ?? "").trim().split("|");
        const supported = sup === "1";
        setShared("james-settings.omarchySupported", supported);
        if (!supported && this.section === "omarchy") {
          this.section = "default-agent";
        }
        this.omarchyInfo = {
          ...this.omarchyInfo,
          checked: true,
          supported,
          hookInstalled: hook === "1",
          currentTheme: slug ?? "",
          busy: false,
        };
      } catch {
        this.omarchyInfo = { ...this.omarchyInfo, checked: true, busy: false };
      }
      cx.notify();
    });
  }

  toggleOmarchyHook(cx) {
    if (this.omarchyInfo.busy) return;
    const install = !this.omarchyInfo.hookInstalled;
    this.omarchyInfo = { ...this.omarchyInfo, busy: true, statusMsg: "" };
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        const cmd = install
          ? 'SCRIPT=""; ' +
            'for s in "$HOME/Projects/JamesHerdr/scripts/omarchy-theme-sync.sh" "$HOME/.config/herdr-app/scripts/omarchy-theme-sync.sh"; do ' +
            '  if [ -f "$s" ]; then SCRIPT="$s"; break; fi; ' +
            'done; ' +
            'if [ -z "$SCRIPT" ]; then echo "omarchy-theme-sync.sh not found" >&2; exit 1; fi; ' +
            'mkdir -p "$HOME/.config/omarchy/hooks/theme-set.d" && ' +
            'chmod +x "$SCRIPT" && ' +
            'ln -sfn "$SCRIPT" "$HOME/.config/omarchy/hooks/theme-set.d/herdr-theme-sync" && ' +
            '"$SCRIPT"'
          : 'rm -f "$HOME/.config/omarchy/hooks/theme-set.d/herdr-theme-sync"';
        const r = await exec("sh", ["-c", cmd]);
        if (r.code === 0) {
          if (install && this.omarchyInfo.currentTheme) {
            run("app.theme", { name: this.omarchyInfo.currentTheme });
          }
          this.omarchyInfo = {
            ...this.omarchyInfo,
            hookInstalled: install,
            busy: false,
            statusMsg: install
              ? tr("set.om_hook_installed_msg")
              : tr("set.om_hook_removed_msg"),
          };
        } else {
          this.omarchyInfo = {
            ...this.omarchyInfo,
            busy: false,
            statusMsg: (r.stderr || "Failed to update hook.").trim(),
          };
        }
      } catch (e) {
        this.omarchyInfo = {
          ...this.omarchyInfo,
          busy: false,
          statusMsg: String(e),
        };
      }
      cx.notify();
    });
  }

  syncOmarchyThemeNow(cx) {
    if (this.omarchyInfo.busy) return;
    this.omarchyInfo = { ...this.omarchyInfo, busy: true, statusMsg: "" };
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        const cmd =
          'SCRIPT=""; ' +
          'for s in "$HOME/Projects/JamesHerdr/scripts/omarchy-theme-sync.sh" "$HOME/.config/herdr-app/scripts/omarchy-theme-sync.sh"; do ' +
          '  if [ -f "$s" ]; then SCRIPT="$s"; break; fi; ' +
          'done; ' +
          'if [ -z "$SCRIPT" ]; then echo "omarchy-theme-sync.sh not found" >&2; exit 1; fi; ' +
          'chmod +x "$SCRIPT" && "$SCRIPT" && ' +
          'if command -v omarchy >/dev/null 2>&1; then omarchy theme current 2>/dev/null | tr "[:upper:]" "[:lower:]" | tr " " "-"; ' +
          'else LINK="$HOME/.config/omarchy/current/theme"; if [ -L "$LINK" ] || [ -d "$LINK" ]; then basename "$(readlink -f "$LINK")"; fi; fi';
        const r = await exec("sh", ["-c", cmd]);
        const slug = (r.stdout ?? "").trim().split("\n").pop()?.trim() ?? "";
        if (r.code === 0) {
          if (slug) run("app.theme", { name: slug });
          this.omarchyInfo = {
            ...this.omarchyInfo,
            currentTheme: slug || this.omarchyInfo.currentTheme,
            busy: false,
            statusMsg: slug
              ? tr("set.om_synced_theme", { theme: slug })
              : tr("set.om_synced"),
          };
        } else {
          this.omarchyInfo = {
            ...this.omarchyInfo,
            busy: false,
            statusMsg: (r.stderr || "Sync failed.").trim(),
          };
        }
      } catch (e) {
        this.omarchyInfo = {
          ...this.omarchyInfo,
          busy: false,
          statusMsg: String(e),
        };
      }
      cx.notify();
    });
  }

  selectPromptScope(scope, cx) {
    this.promptScope = scope;
    const pVal =
      scope === "__global__"
        ? this.prompt
        : this.spaceConfigs[scope]?.prompt ?? "";
    const iVal =
      scope === "__global__"
        ? this.globalIgnore
        : this.spaceConfigs[scope]?.ignore ?? "";
    this.promptInput.set_value(pVal);
    this.ignoreInput.set_value(iVal);
    cx.notify();
  }

  save() {
    setShared("james-changes.ai", {
      provider: this.provider,
      model: this.model,
      ollamaUrl: this.ollamaUrl.trim(),
      prompt: this.prompt,
      ignore: this.globalIgnore,
      spaces: this.spaceConfigs,
    });
  }

  discoverAgents(cx) {
    this.loadingAgents = true;
    cx.spawn(async (cx) => {
      try {
        // Check actual installed binaries, ignoring uninstalled lazy mise shims/wrappers.
        const checkScript =
          'CLEAN_PATH=$(printf "%s" "$PATH" | tr ":" "\\n" | grep -vE "mise/(shims|command-wrappers)" | tr "\\n" ":"); ' +
          "check_one() { " +
          '  key="$1"; bin="$2"; mdir="$3"; ' +
          '  if [ -e "$HOME/.local/share/mise/installs/$mdir/latest" ]; then printf "%s\\n" "$key"; return; fi; ' +
          '  p=$(PATH="$CLEAN_PATH:$HOME/.local/bin:/usr/local/bin:/usr/bin:/usr/sbin:/sbin" command -v "$bin" 2>/dev/null || true); ' +
          '  if [ -n "$p" ] && ! { head -c 2 "$p" 2>/dev/null | grep -q "^#!" && grep -q "mise" "$p" 2>/dev/null; }; then ' +
          '    printf "%s\\n" "$key"; ' +
          "  fi; " +
          "}; " +
          "check_one agy agy antigravity-cli; " +
          "check_one claude claude claude; " +
          "check_one codex codex codex; " +
          "check_one opencode opencode opencode; " +
          "check_one ollama ollama ollama; " +
          "check_one pi pi pi; " +
          "check_one cursor-agent cursor-agent cursor-agent; " +
          "check_one kimi kimi-code kimi-code; " +
          "check_one qwen qwen qwen-code;";

        const [list, realRes] = await Promise.all([
          knownAgents({}).catch(() => []),
          exec("sh", ["-c", checkScript]).catch(() => ({ code: 1, stdout: "" })),
        ]);

        const realKeys = new Set(
          (realRes.code === 0 ? realRes.stdout : "")
            .split("\n")
            .map((s) => s.trim())
            .filter(Boolean)
        );

        const allInstalled = (list ?? []).filter((a) => {
          const bin = a.run?.[0] ?? normKey(a.key);
          const k = normKey(a.key);
          if (realRes.code === 0) return realKeys.has(k) || realKeys.has(bin);
          return Boolean(a.installed);
        });
        this.allInstalledAgents = allInstalled;
        setShared("james-settings.allAgents", allInstalled);

        const supported = new Set(["agy", "claude", "codex", "opencode"]);
        const catalog = (list && list.length > 0 ? list : FALLBACK_AGENTS).filter(
          (a) => supported.has(normKey(a.key))
        );

        const installed = catalog.filter((a) => {
          const k = normKey(a.key);
          return realRes.code === 0 ? realKeys.has(k) : Boolean(a.installed);
        });
        if (realKeys.has("ollama") || this.ollamaUrl.trim()) {
          installed.push({
            key: "ollama",
            name: "Ollama",
            icon: null,
            tint: true,
          });
        }

        this.installedAgents = installed;
        setShared("james-settings.agents", installed);

        if (
          this.provider &&
          installed.length > 0 &&
          !installed.some((a) => normKey(a.key) === this.provider)
        ) {
          this.provider = "";
          this.model = "";
          this.discoveredModels = [];
          this.save();
        }
      } catch {
        // keep cached list on error
      } finally {
        setShared("james-settings.agentsAt", Date.now());
        this.loadingAgents = false;
        cx.notify();
      }
    });
  }

  discoverModels(providerId, cx) {
    const prov = normKey(providerId);
    this.loadingModels = true;
    cx.notify();

    cx.spawn(async (cx) => {
      try {
        let cmd = PATH_EXPORT;
        if (prov === "agy") {
          cmd +=
            '{ jq -r ".model // empty" "$HOME/.gemini/antigravity-cli/settings.json" 2>/dev/null; ' +
            'BIN="$(command -v agy 2>/dev/null || echo "$HOME/.local/share/mise/installs/antigravity-cli/latest/agy")"; ' +
            'if [ -f "$BIN" ]; then rg -a -o "Gemini [34] (Argon|Carbon|Hydrogen|Neon|Pro|Flash)( \\((Low|Medium|High|XHigh)\\))?" "$BIN" 2>/dev/null; fi; } | awk "NF && !seen[\\$0]++"';
        } else if (prov === "codex") {
          cmd +=
            '{ sed -n \'s/^model *= *"\\([^"]*\\)".*/\\1/p\' "$HOME/.codex/config.toml" 2>/dev/null; ' +
            'jq -r ".models[]?.slug // empty" "$HOME/.codex/models_cache.json" 2>/dev/null; } | awk "NF && !seen[\\$0]++"';
        } else if (prov === "opencode") {
          // opencode/* (incl. *-free) first: `opencode models` sorts by provider,
          // so google/openai fill a flat head -40 and every free model is cut off.
          cmd +=
            'if command -v opencode >/dev/null 2>&1; then opencode models 2>/dev/null | awk "/^opencode\\//{a[++n]=\\$0; next} {b[++m]=\\$0} END{for(i=1;i<=n;i++)print a[i]; for(i=1;i<=m;i++)print b[i]}" | head -n 200; fi';
        } else if (prov === "claude") {
          cmd +=
            '{ jq -r ".model // empty" "$HOME/.claude/settings.json" 2>/dev/null; printf "sonnet\\nhaiku\\nopus\\n"; } | awk "NF && !seen[\\$0]++"';
        } else if (prov === "ollama") {
          const url = (this.ollamaUrl.trim() || "http://127.0.0.1:11434").replace(/\/+$/, "");
          cmd +=
            `{ curl -sf --max-time 3 "${url.replace(/"/g, "")}/api/tags" 2>/dev/null | jq -r ".models[]?.name // empty" 2>/dev/null; ` +
            'ollama list 2>/dev/null | awk "NR>1 && \\$1 {print \\$1}"; } | awk "NF && !seen[\\$0]++"';
        }

        const r = await exec("sh", ["-c", cmd]);
        if (r.code === 0) {
          const models = (r.stdout ?? "")
            .split("\n")
            .map((s) => s.trim())
            .filter(Boolean);
          this.discoveredModels = models;
          setShared(`james-settings.models.${prov}`, models);
        }
      } catch {
        this.discoveredModels = [];
      } finally {
        this.loadingModels = false;
        cx.notify();
      }
    });
  }

  selectProvider(provId, cx) {
    const next = normKey(provId);
    if (this.provider === next) {
      this.provider = "";
      this.model = "";
      this.modelMenuOpen = false;
      this.discoveredModels = [];
      this.save();
      cx.notify();
      return;
    }
    this.provider = next;
    this.model = "";
    this.modelMenuOpen = false;
    this.save();
    this.discoveredModels = shared(`james-settings.models.${next}`) ?? [];
    this.discoverModels(next, cx);
    cx.notify();
  }

  filteredModelOptions() {
    const raw = ["", ...this.discoveredModels];
    if (this.model && !raw.includes(this.model)) {
      raw.splice(1, 0, this.model);
    }
    const q = this.modelSearch.trim().toLowerCase();
    const mapped = raw.map((m) => ({
      value: m,
      label: m || tr("set.ai_auto"),
      meta: "",
    }));
    return q
      ? mapped.filter(
          (o) =>
            o.label.toLowerCase().includes(q) ||
            o.value.toLowerCase().includes(q)
        )
      : mapped;
  }

  filteredLangOptions() {
    const q = this.langSearch.trim().toLowerCase();
    const mapped = supportedLangs().map((l) => ({
      value: l.code,
      label: l.name,
      meta: l.code === "auto" ? l.englishName : `${l.englishName} · ${l.code}`,
      searchText: `${l.code} ${l.name} ${l.englishName}`.toLowerCase(),
    }));
    return q ? mapped.filter((o) => o.searchText.includes(q)) : mapped;
  }

  handleActiveSelectKey(e, cx) {
    const isModel = this.modelMenuOpen;
    const isLang = this.langMenuOpen;
    if (!isModel && !isLang) return false;

    const options = isModel
      ? this.filteredModelOptions()
      : this.filteredLangOptions();
    const curIdx = isModel ? this.modelHighlightIdx : this.langHighlightIdx;
    const clampedIdx =
      options.length === 0 ? 0 : Math.max(0, Math.min(curIdx, options.length - 1));
    const scrollHandle = isModel ? this.modelScroll : this.langScroll;
    const setIdx = (next) => {
      if (isModel) this.modelHighlightIdx = next;
      else this.langHighlightIdx = next;
    };
    const closeMenu = () => {
      if (isModel) this.modelMenuOpen = false;
      else this.langMenuOpen = false;
      this.handle.focus();
      cx.notify();
    };

    const k = (e.key ?? "").toLowerCase();
    if (k === "escape") {
      cx.stop_propagation();
      closeMenu();
      return true;
    }
    if (k === "down" || k === "arrowdown") {
      cx.stop_propagation();
      if (options.length > 0) {
        const next = (clampedIdx + 1) % options.length;
        setIdx(next);
        scrollHandle.scroll_to_item(next);
        cx.notify();
      }
      return true;
    }
    if (k === "up" || k === "arrowup") {
      cx.stop_propagation();
      if (options.length > 0) {
        const next = (clampedIdx - 1 + options.length) % options.length;
        setIdx(next);
        scrollHandle.scroll_to_item(next);
        cx.notify();
      }
      return true;
    }
    if (k === "enter" || k === "return") {
      cx.stop_propagation();
      const pick = options[clampedIdx];
      if (pick) {
        if (isModel) {
          this.model = pick.value;
          this.save();
        } else {
          setShared("james.langMode", pick.value);
        }
        closeMenu();
      }
      return true;
    }
    return false;
  }

  renderSearchableSelect(t, cfg) {
    const {
      idPrefix,
      open,
      setOpen,
      popupFocus,
      triggerLabel,
      triggerIcon,
      options,
      selectedValue,
      onSelect,
      searchInput,
      scrollHandle,
      highlightIdx,
      emptyText,
    } = cfg;

    const clampedIdx =
      options.length === 0 ? 0 : Math.max(0, Math.min(highlightIdx, options.length - 1));

    const trigger = h_flex()
      .id(`${idPrefix}-trigger`)
      .w_full()
      .h(32)
      .px(10)
      .gap(8)
      .rounded(7)
      .items_center()
      .justify_between()
      .cursor_pointer()
      .border_1()
      .border_color(open ? t.accent : t.border)
      .bg(t.canvas ?? t.raised)
      .hover((s) => s.bg(t.hover))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        const nextOpen = !open;
        setOpen(nextOpen, cx);
      })
      .child(
        h_flex()
          .flex_1()
          .min_w(0)
          .gap(7)
          .items_center()
          .when(Boolean(triggerIcon), (el) => el.child(triggerIcon))
          .child(
            div()
              .flex_1()
              .min_w(0)
              .truncate()
              .text_size(12)
              .text_color(t.foreground)
              .child(triggerLabel)
          )
      )
      .child(svg(ICON.chevronDown).size(12).flex_none().text_color(t.muted));

    return Popup.new(`${idPrefix}-popup`, trigger)
      .anchor("bottom_left")
      .when(open, (el) =>
        el.content(
          v_flex()
            .id(`${idPrefix}-surface`)
            .track_focus(popupFocus)
            .w(396)
            .h(Math.min(268, Math.max(110, options.length * 30 + 50)))
            .rounded(8)
            .border_1()
            .border_color(t.border)
            .bg(t.popover ?? t.background)
            .on_mouse_down_out((_e, cx) => {
              setOpen(false, cx);
            })
            .on_key_down((e, cx) => {
              this.handleActiveSelectKey(e, cx);
            })
            .child(
              div()
                .px(6)
                .py(6)
                .border_b(1)
                .border_color(t.border)
                .on_mouse_down("left", (_e, cx) => {
                  cx.stop_propagation();
                  searchInput.focus();
                })
                .child(
                  Input.new(searchInput)
                    .w_full()
                    .h(28)
                    .px(8)
                    .rounded(6)
                    .border_1()
                    .border_color(t.accent)
                    .bg(t.canvas ?? t.background)
                    .text_size(12)
                    .text_color(t.foreground)
                )
            )
            .child(
              div()
                .flex_1()
                .min_h(0)
                .relative()
                .child(
                  v_flex()
                    .id(`${idPrefix}-menu`)
                    .absolute()
                    .inset_0()
                    .p(4)
                    .gap(2)
                    .overflow_y_scroll()
                    .track_scroll(scrollHandle)
                    .when(options.length === 0, (list) =>
                      list.child(
                        div()
                          .px(10)
                          .py(12)
                          .text_size(11.5)
                          .text_color(t.dim)
                          .child(emptyText)
                      )
                    )
                    .children(
                      options.map((opt, idx) => {
                        const active = selectedValue === opt.value;
                        const highlighted = idx === clampedIdx;
                        return h_flex()
                          .id(`${idPrefix}-opt-${idx}`)
                          .h(28)
                          .flex_none()
                          .px(8)
                          .gap(8)
                          .rounded(6)
                          .items_center()
                          .cursor_pointer()
                          .when(active, (s) => s.bg(t.selected))
                          .when(!active && highlighted, (s) => s.bg(t.hover))
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            onSelect(opt.value, cx);
                            setOpen(false, cx);
                          })
                          .child(
                            active
                              ? svg(ICON.check)
                                  .size(12)
                                  .flex_none()
                                  .text_color(t.accent)
                              : div().w(12).flex_none()
                          )
                          .child(
                            div()
                              .flex_1()
                              .min_w(0)
                              .truncate()
                              .text_size(12)
                              .font_weight(active ? 500 : 400)
                              .text_color(active ? t.foreground : t.muted)
                              .child(opt.label)
                          )
                          .when(Boolean(opt.meta), (row) =>
                            row.child(
                              div()
                                .flex_none()
                                .text_size(10.5)
                                .text_color(t.dim)
                                .child(opt.meta)
                            )
                          );
                      })
                    )
                )
                .child(
                  Scrollbar.vertical(`${idPrefix}-menu`)
                    .absolute()
                    .inset_0()
                )
            )
        )
      );
  }

  renderModelSelect(t) {
    const options = this.filteredModelOptions();
    const currentLabel = this.model || tr("set.ai_auto");
    return this.renderSearchableSelect(t, {
      idPrefix: "settings-model-select",
      open: this.modelMenuOpen,
      popupFocus: this.modelPopupFocus,
      setOpen: (next, cx) => {
        this.modelMenuOpen = next;
        if (next) {
          this.langMenuOpen = false;
          this.modelSearch = "";
          this.modelSearchInput.set_value("");
          const curIdx = this.filteredModelOptions().findIndex(
            (o) => o.value === this.model
          );
          this.modelHighlightIdx = curIdx >= 0 ? curIdx : 0;
          this.modelSearchInput.focus();
          cx.timer.after(20, () => {
            if (this.modelMenuOpen) {
              this.modelSearchInput.focus();
              this.modelScroll.scroll_to_item(this.modelHighlightIdx);
            }
          });
          cx.timer.after(90, () => {
            if (this.modelMenuOpen) this.modelSearchInput.focus();
          });
        } else {
          this.handle.focus();
        }
        cx.notify();
      },
      triggerLabel: currentLabel,
      triggerIcon: svg(ICON.sparkles).size(12).flex_none().text_color(t.accent),
      options,
      selectedValue: this.model,
      onSelect: (val) => {
        this.model = val;
        this.save();
      },
      searchInput: this.modelSearchInput,
      scrollHandle: this.modelScroll,
      highlightIdx: this.modelHighlightIdx,
      emptyText: tr("set.ai_model_empty"),
    });
  }

  renderLanguageSelect(t) {
    const mode = shared("james.langMode") ?? "auto";
    const active = currentLang();
    const langs = supportedLangs();
    const activeObj = langs.find((l) => l.code === active);
    const selectedObj = langs.find((l) => l.code === mode);
    const triggerLabel =
      mode === "auto"
        ? `${selectedObj?.name ?? "Auto (System)"} — ${activeObj?.name ?? active}`
        : selectedObj
          ? `${selectedObj.name} (${selectedObj.code})`
          : mode;
    const options = this.filteredLangOptions();

    return this.renderSearchableSelect(t, {
      idPrefix: "settings-lang-select",
      open: this.langMenuOpen,
      popupFocus: this.langPopupFocus,
      setOpen: (next, cx) => {
        this.langMenuOpen = next;
        if (next) {
          this.modelMenuOpen = false;
          this.langSearch = "";
          this.langSearchInput.set_value("");
          const curIdx = this.filteredLangOptions().findIndex(
            (o) => o.value === mode
          );
          this.langHighlightIdx = curIdx >= 0 ? curIdx : 0;
          this.langSearchInput.focus();
          cx.timer.after(20, () => {
            if (this.langMenuOpen) {
              this.langSearchInput.focus();
              this.langScroll.scroll_to_item(this.langHighlightIdx);
            }
          });
          cx.timer.after(90, () => {
            if (this.langMenuOpen) this.langSearchInput.focus();
          });
        } else {
          this.handle.focus();
        }
        cx.notify();
      },
      triggerLabel,
      triggerIcon: null,
      options,
      selectedValue: mode,
      onSelect: (val) => {
        setShared("james.langMode", val);
      },
      searchInput: this.langSearchInput,
      scrollHandle: this.langScroll,
      highlightIdx: this.langHighlightIdx,
      emptyText: tr("set.lang_empty"),
    });
  }

  render() {
    const t = theme();
    const agentsList = this.installedAgents;

    const navItem = (id, iconPath, label) => {
      const active = this.section === id;
      return h_flex()
        .id(`nav-${id}`)
        .h(34)
        .px(10)
        .gap(9)
        .rounded(8)
        .items_center()
        .cursor_pointer()
        .when(active, (e) => e.bg(t.selected))
        .when(!active, (e) => e.hover((s) => s.bg(t.hover)))
        .on_mouse_down("left", (_ev, cx) => {
          cx.stop_propagation();
          this.section = id;
          setShared("james-settings.lastSection", id);
          this.ensureSectionData(id, cx);
          cx.notify();
        })
        .child(svg(iconPath).size(14).flex_none().text_color(active ? t.accent : t.muted))
        .child(
          div()
            .flex_1()
            .min_w(0)
            .text_size(12.5)
            .font_weight(active ? 500 : 400)
            .text_color(active ? t.foreground : t.muted)
            .child(label)
        )
        .when(active, (el) =>
          el.child(div().w(2).h(14).flex_none().rounded(2).bg(t.accent))
        );
    };

    const navGroup = (label, first = false) =>
      div()
        .px(10)
        .pt(first ? 2 : 12)
        .pb(4)
        .text_size(10)
        .font_weight(600)
        .text_color(t.dim)
        .child(label);

    const closeBtn = h_flex()
      .id("close-james-settings")
      .w(26)
      .h(26)
      .rounded(6)
      .items_center()
      .justify_center()
      .cursor_pointer()
      .hover((s) => s.bg(t.hover))
      .on_mouse_down("left", (_ev, cx) => {
        cx.stop_propagation();
        closeOverlay(props()?.overlay);
      })
      .child(svg(ICON.close).size(14).text_color(t.muted));

    return v_flex()
      .id("james-settings")
      .size_full()
      .min_h(0)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .track_focus(this.handle)
      .on_key_down((e, cx) => {
        if (this.handleActiveSelectKey(e, cx)) return;
        if ((e.modifiers?.control || e.modifiers?.platform) && e.key?.toLowerCase() === "tab") {
          const order = SETTINGS_SECTIONS.filter(
            (id) => id !== "omarchy" || this.omarchyInfo.supported
          );
          if (order.length === 0) return;
          const idx = order.indexOf(this.section);
          const dir = e.modifiers.shift ? -1 : 1;
          const base = idx >= 0 ? idx : dir > 0 ? -1 : 0;
          const next = order[(base + dir + order.length) % order.length];
          this.section = next;
          setShared("james-settings.lastSection", next);
          this.ensureSectionData(next, cx);
          cx.notify();
          return;
        }
        if (e.key === "escape") {
          closeOverlay(props()?.overlay);
        }
      })
      .child(
        // Modal Header
        h_flex()
          .h(56)
          .flex_none()
          .px(20)
          .items_center()
          .justify_between()
          .border_b(1)
          .border_color(t.border)
          .child(
            h_flex()
              .gap(10)
              .items_center()
              .child(
                h_flex()
                  .w(28)
                  .h(28)
                  .flex_none()
                  .rounded(7)
                  .items_center()
                  .justify_center()
                  .bg(t.accent + "22")
                  .child(svg(ICON.sliders).size(15).text_color(t.accent))
              )
              .child(
                v_flex()
                  .gap(1)
                  .min_w(0)
                  .child(
                    div()
                      .text_size(13.5)
                      .font_weight(600)
                      .text_color(t.foreground)
                      .child(tr("set.title"))
                  )
                  .child(
                    div()
                      .text_size(10.5)
                      .text_color(t.dim)
                      .child("Agents, modules and workspace defaults")
                  )
              )
          )
          .child(closeBtn.tooltip("Esc"))
      )
      .child(
        // Modal Body: Left Sidebar + Right Content
        h_flex()
          .flex_1()
          .min_h(0)
          .items_stretch()
          .child(
            v_flex()
              .w(214)
              .h_full()
              .flex_none()
              .justify_start()
              .p(12)
              .gap(2)
              .border_r(1)
              .border_color(t.border)
              .bg(t.chrome ?? t.raised)
              .child(navGroup("AGENT", true))
              .child(navItem("default-agent", ICON.sparkles, "Default Agent"))
              .child(navItem("ai-commit", ICON.sliders, "AI Commit"))
              .child(navItem("policies", ICON.sliders, "Harness Policies"))
              .child(navGroup("WORKSPACE"))
              .child(navItem("projects", ICON.folder, "Projects"))
              .child(navItem("tokens", ICON.sliders, "Token Savings"))
              .child(navItem("customizations", ICON.layers, "Customizations"))
              .child(navGroup("MODULES"))
              .child(navItem("sidebar", ICON.sliders, "Sidebar"))
              .child(navItem("files", ICON.sliders, "Files"))
              .child(navItem("alerts", ICON.sparkles, "Alerts"))
              .when(this.omarchyInfo.supported, (sb) =>
                sb.child(navGroup("SYSTEM")).child(navItem("omarchy", ICON.refresh, "Omarchy"))
              )
          )
          .when(this.section === "customizations", (panel) => {
            const data = this.customData;
            const q = this.customSearch;
            const matchQ = (...fields) => !q || fields.some((f) => String(f ?? "").toLowerCase().includes(q));
            const plugins = (data?.plugins ?? []).filter((p) => matchQ(p.name, p.source, p.path, (p.skills ?? []).join(" ")));
            const skills = (data?.skills ?? []).filter((s) => matchQ(s.name, s.scope, s.source, s.description, s.path));
            const rules = (data?.rules ?? []).filter((r) => matchQ(r.name, r.scope, r.trigger, r.path));
            const mcp = (data?.mcp ?? []).filter((m) => matchQ(m.name, m.type, m.command, m.url, m.source));

            const chip = (id, label, active, onClick) =>
              h_flex()
                .id(id)
                .px(10)
                .py(5)
                .rounded(6)
                .cursor_pointer()
                .border_1()
                .border_color(active ? t.accent : t.border)
                .when(active, (el) => el.bg(t.accent + "22"))
                .when(!active, (el) => el.bg(t.raised))
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  onClick(cx);
                })
                .child(
                  div()
                    .text_size(12)
                    .font_weight(active ? 600 : 400)
                    .text_color(active ? t.accent : t.foreground)
                    .child(label)
                );

            const badge = (text, accent = false) =>
              div()
                .px(6)
                .py(1)
                .rounded(4)
                .bg(accent ? t.accent + "22" : t.background)
                .border_1()
                .border_color(accent ? t.accent : t.border)
                .text_size(10)
                .text_color(accent ? t.accent : t.muted)
                .child(text);

            const scopeColor = (scope) => {
              if (scope === "workspace") return t.accent;
              if (scope === "global") return t.done ?? t.foreground;
              return t.muted;
            };

            return panel.child(
              v_flex()
                .id("settings-customizations-panel")
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .overflow_y_scroll()
                .p(20)
                .gap(16)
                .child(
                  h_flex()
                    .items_center()
                    .justify_between()
                    .gap(12)
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(4)
                        .child(div().flex_1().min_w(0).text_size(12.5).font_weight(600).text_color(t.foreground).child("Harness Customizations"))
                        .child(div().flex_1().min_w(0).text_size(11.5).text_color(t.muted).child("Manage installed plugins, skills, workspace/global rules, and MCP servers."))
                    )
                    .child(
                      h_flex()
                        .flex_none()
                        .id("custom-refresh")
                        .px(8)
                        .py(4)
                        .rounded(5)
                        .cursor_pointer()
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.loadCustomizations(cx, this.customHarnessId);
                        })
                        .child(div().text_size(11).text_color(t.muted).child("Refresh"))
                    )
                )
                .when(this.policyHarnesses.length > 0, (el) =>
                  el.child(
                    h_flex()
                      .gap(6)
                      .flex_wrap()
                      .children(
                        this.policyHarnesses.map((h) =>
                          chip(`custom-harness-${h.id}`, h.name || h.id, this.customHarnessId === h.id, (cx) => {
                            this.customInspectPath = "";
                            this.loadCustomizations(cx, h.id);
                          })
                        )
                      )
                  )
                )
                .child(
                  h_flex()
                    .gap(6)
                    .flex_wrap()
                    .child(chip("custom-tab-plugins", `Plugins (${(data?.plugins ?? []).length})`, this.customTab === "plugins", (cx) => { this.customTab = "plugins"; cx.notify(); }))
                    .child(chip("custom-tab-skills", `Skills (${(data?.skills ?? []).length})`, this.customTab === "skills", (cx) => { this.customTab = "skills"; cx.notify(); }))
                    .child(chip("custom-tab-rules", `Rules (${(data?.rules ?? []).length})`, this.customTab === "rules", (cx) => { this.customTab = "rules"; cx.notify(); }))
                    .child(chip("custom-tab-mcp", `MCP Servers (${(data?.mcp ?? []).length})`, this.customTab === "mcp", (cx) => { this.customTab = "mcp"; cx.notify(); }))
                )
                .child(
                  Input.new(this.customSearchInput)
                    .w_full()
                    .h(30)
                    .px(9)
                    .rounded(6)
                    .bg(t.raised)
                    .border_1()
                    .border_color(t.border)
                    .text_size(12)
                    .text_color(t.foreground)
                )
                .when(this.customLoading, (el) =>
                  el.child(div().text_size(12).text_color(t.dim).child("Loading customizations..."))
                )
                .when(!this.customLoading && Boolean(this.customError), (el) =>
                  el.child(
                    div()
                      .p(10)
                      .rounded(6)
                      .bg(t.raised)
                      .border_1()
                      .border_color(t.border)
                      .text_size(12)
                      .text_color(t.muted)
                      .child(this.customError)
                  )
                )
                .when(!this.customLoading && Boolean(this.customInspectPath), (el) =>
                  el.child(
                    v_flex()
                      .p(10)
                      .gap(8)
                      .rounded(7)
                      .bg(t.raised)
                      .border_1()
                      .border_color(t.accent)
                      .child(
                        h_flex()
                          .items_center()
                          .justify_between()
                          .gap(8)
                          .child(
                            div()
                              .flex_1()
                              .min_w(0)
                              .truncate()
                              .text_size(11)
                              .font_weight(600)
                              .text_color(t.accent)
                              .child(this.customInspectPath)
                          )
                          .child(
                            h_flex()
                              .gap(6)
                              .child(
                                div()
                                  .id("custom-inspect-copy")
                                  .px(6)
                                  .py(2)
                                  .rounded(4)
                                  .cursor_pointer()
                                  .bg(t.background)
                                  .border_1()
                                  .border_color(t.border)
                                  .text_size(10.5)
                                  .text_color(t.muted)
                                  .hover((s) => s.text_color(t.foreground))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    cx.write_to_clipboard(this.customInspectPath);
                                    notify({ title: "Path copied", body: this.customInspectPath, level: "info" });
                                  })
                                  .child("Copy path")
                              )
                              .child(
                                div()
                                  .id("custom-inspect-close")
                                  .px(6)
                                  .py(2)
                                  .rounded(4)
                                  .cursor_pointer()
                                  .bg(t.background)
                                  .border_1()
                                  .border_color(t.border)
                                  .text_size(10.5)
                                  .text_color(t.muted)
                                  .hover((s) => s.text_color(t.foreground))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.customInspectPath = "";
                                    this.customInspectText = "";
                                    cx.notify();
                                  })
                                  .child("Close")
                              )
                          )
                      )
                      .child(
                        div()
                          .id("custom-inspect-body")
                          .max_h(190)
                          .overflow_y_scroll()
                          .p(8)
                          .rounded(5)
                          .bg(t.background)
                          .text_size(11)
                          .text_color(t.muted)
                          .child(this.customInspectText)
                      )
                  )
                )
                .when(!this.customLoading && Boolean(data) && this.customTab === "plugins", (el) =>
                  el.child(
                    plugins.length === 0
                      ? div().text_size(12).text_color(t.dim).child("No plugins found.")
                      : v_flex()
                          .gap(8)
                          .children(
                            plugins.map((p, idx) =>
                              v_flex()
                                .id(`custom-plugin-${idx}`)
                                .p(10)
                                .gap(6)
                                .rounded(7)
                                .bg(t.raised)
                                .border_1()
                                .border_color(p.enabled ? t.border : t.border)
                                .child(
                                  h_flex()
                                    .items_center()
                                    .justify_between()
                                    .gap(8)
                                    .child(
                                      h_flex()
                                        .flex_1()
                                        .min_w(0)
                                        .gap(6)
                                        .items_center()
                                        .child(div().min_w(0).text_size(12.5).font_weight(600).text_color(t.foreground).child(p.name))
                                        .when(Boolean(p.version), (r) => r.child(badge(`v${p.version}`)))
                                        .when(Boolean(p.source), (r) => r.child(badge(p.source)))
                                    )
                                    .child(
                                      h_flex()
                                        .gap(6)
                                        .when(Boolean(p.path), (r) =>
                                          r.child(
                                            div()
                                              .id(`custom-plugin-inspect-${idx}`)
                                              .px(8)
                                              .py(3)
                                              .rounded(5)
                                              .cursor_pointer()
                                              .bg(t.background)
                                              .border_1()
                                              .border_color(t.border)
                                              .text_size(11)
                                              .text_color(t.muted)
                                              .hover((s) => s.text_color(t.foreground))
                                              .on_mouse_down("left", (_ev, cx) => {
                                                cx.stop_propagation();
                                                this.inspectCustomFile(p.path, cx);
                                              })
                                              .child(this.customInspectPath === p.path ? "Hide" : "Inspect")
                                          )
                                        )
                                        .child(
                                          div()
                                            .id(`custom-plugin-toggle-${idx}`)
                                            .px(8)
                                            .py(3)
                                            .rounded(5)
                                            .cursor_pointer()
                                            .border_1()
                                            .border_color(p.enabled ? t.accent : t.border)
                                            .when(p.enabled, (b) => b.bg(t.accent + "22"))
                                            .when(!p.enabled, (b) => b.bg(t.background))
                                            .text_size(11)
                                            .font_weight(600)
                                            .text_color(p.enabled ? t.accent : t.muted)
                                            .on_mouse_down("left", (_ev, cx) => {
                                              cx.stop_propagation();
                                              this.toggleCustomizationItem("plugin", p.name, !p.enabled, cx);
                                            })
                                            .child(p.enabled ? "Enabled" : "Disabled")
                                        )
                                    )
                                )
                                .when(Boolean(p.path), (r) =>
                                  r.child(div().truncate().text_size(10.8).text_color(t.dim).child(p.path))
                                )
                                .when(Array.isArray(p.skills) && p.skills.length > 0, (r) =>
                                  r.child(
                                    h_flex()
                                      .gap(4)
                                      .flex_wrap()
                                      .children(p.skills.map((sk) => badge(sk)))
                                  )
                                )
                            )
                          )
                  )
                )
                .when(!this.customLoading && Boolean(data) && this.customTab === "skills", (el) =>
                  el.child(
                    skills.length === 0
                      ? div().text_size(12).text_color(t.dim).child("No skills match the filter.")
                      : v_flex()
                          .gap(6)
                          .children(
                            skills.map((sk, idx) =>
                              v_flex()
                                .id(`custom-skill-${idx}`)
                                .p(9)
                                .gap(4)
                                .rounded(6)
                                .bg(t.raised)
                                .border_1()
                                .border_color(t.border)
                                .child(
                                  h_flex()
                                    .items_center()
                                    .justify_between()
                                    .gap(8)
                                    .child(
                                      h_flex()
                                        .flex_1()
                                        .min_w(0)
                                        .gap(6)
                                        .items_center()
                                        .flex_wrap()
                                        .child(div().min_w(0).text_size(12).font_weight(600).text_color(t.foreground).child(sk.name))
                                        .child(
                                          div()
                                            .px(6)
                                            .py(1)
                                            .rounded(4)
                                            .bg(t.background)
                                            .border_1()
                                            .border_color(t.border)
                                            .text_size(10)
                                            .text_color(scopeColor(sk.scope))
                                            .child(sk.scope || "global")
                                        )
                                        .when(Boolean(sk.priority), (r) => r.child(badge(`P${sk.priority}`)))
                                        .when(Boolean(sk.overridden), (r) => r.child(badge("Overridden")))
                                    )
                                    .when(Boolean(sk.path), (r) =>
                                      r.child(
                                        div()
                                          .id(`custom-skill-inspect-${idx}`)
                                          .px(8)
                                          .py(3)
                                          .rounded(5)
                                          .cursor_pointer()
                                          .bg(t.background)
                                          .border_1()
                                          .border_color(t.border)
                                          .text_size(10.8)
                                          .text_color(t.muted)
                                          .hover((s) => s.text_color(t.foreground))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.inspectCustomFile(sk.path, cx);
                                          })
                                          .child(this.customInspectPath === sk.path ? "Hide" : "Inspect")
                                      )
                                    )
                                )
                                .when(Boolean(sk.description), (r) =>
                                  r.child(
                                    div()
                                      .truncate()
                                      .text_size(11.2)
                                      .text_color(t.muted)
                                      .child(sk.description)
                                  )
                                )
                                .when(Boolean(sk.path), (r) =>
                                  r.child(div().truncate().text_size(10.5).text_color(t.dim).child(sk.path))
                                )
                            )
                          )
                  )
                )
                .when(!this.customLoading && Boolean(data) && this.customTab === "rules", (el) =>
                  el.child(
                    rules.length === 0
                      ? div().text_size(12).text_color(t.dim).child("No rules found for this workspace.")
                      : v_flex()
                          .gap(6)
                          .children(
                            rules.map((rl, idx) =>
                              v_flex()
                                .id(`custom-rule-${idx}`)
                                .p(9)
                                .gap(4)
                                .rounded(6)
                                .bg(t.raised)
                                .border_1()
                                .border_color(t.border)
                                .child(
                                  h_flex()
                                    .items_center()
                                    .justify_between()
                                    .gap(8)
                                    .child(
                                      h_flex()
                                        .flex_1()
                                        .min_w(0)
                                        .gap(6)
                                        .items_center()
                                        .child(div().min_w(0).text_size(12).font_weight(600).text_color(t.foreground).child(rl.name))
                                        .child(
                                          div()
                                            .px(6)
                                            .py(1)
                                            .rounded(4)
                                            .bg(t.background)
                                            .border_1()
                                            .border_color(t.border)
                                            .text_size(10)
                                            .text_color(scopeColor(rl.scope))
                                            .child(rl.scope || "workspace")
                                        )
                                        .when(Boolean(rl.priority), (r) => r.child(badge(`P${rl.priority}`)))
                                        .when(Boolean(rl.trigger), (r) => r.child(badge(rl.trigger)))
                                    )
                                    .when(Boolean(rl.path), (r) =>
                                      r.child(
                                        div()
                                          .id(`custom-rule-inspect-${idx}`)
                                          .px(8)
                                          .py(3)
                                          .rounded(5)
                                          .cursor_pointer()
                                          .bg(t.background)
                                          .border_1()
                                          .border_color(t.border)
                                          .text_size(10.8)
                                          .text_color(t.muted)
                                          .hover((s) => s.text_color(t.foreground))
                                          .on_mouse_down("left", (_ev, cx) => {
                                            cx.stop_propagation();
                                            this.inspectCustomFile(rl.path, cx);
                                          })
                                          .child(this.customInspectPath === rl.path ? "Hide" : "Inspect")
                                      )
                                    )
                                )
                                .when(Boolean(rl.path), (r) =>
                                  r.child(div().truncate().text_size(10.5).text_color(t.dim).child(rl.path))
                                )
                            )
                          )
                  )
                )
                .when(!this.customLoading && Boolean(data) && this.customTab === "mcp", (el) =>
                  el.child(
                    mcp.length === 0
                      ? div().text_size(12).text_color(t.dim).child("No MCP servers configured.")
                      : v_flex()
                          .gap(6)
                          .children(
                            mcp.map((m, idx) =>
                              v_flex()
                                .id(`custom-mcp-${idx}`)
                                .p(9)
                                .gap(4)
                                .rounded(6)
                                .bg(t.raised)
                                .border_1()
                                .border_color(t.border)
                                .child(
                                  h_flex()
                                    .items_center()
                                    .justify_between()
                                    .gap(8)
                                    .child(
                                      h_flex()
                                        .flex_1()
                                        .min_w(0)
                                        .gap(6)
                                        .items_center()
                                        .child(div().min_w(0).text_size(12).font_weight(600).text_color(t.foreground).child(m.name))
                                        .when(Boolean(m.type), (r) => r.child(badge(m.type)))
                                        .when(Boolean(m.source), (r) => r.child(badge(m.source)))
                                    )
                                    .child(
                                      div()
                                        .id(`custom-mcp-toggle-${idx}`)
                                        .px(8)
                                        .py(3)
                                        .rounded(5)
                                        .cursor_pointer()
                                        .border_1()
                                        .border_color(m.enabled ? t.accent : t.border)
                                        .when(m.enabled, (b) => b.bg(t.accent + "22"))
                                        .when(!m.enabled, (b) => b.bg(t.background))
                                        .text_size(11)
                                        .font_weight(600)
                                        .text_color(m.enabled ? t.accent : t.muted)
                                        .on_mouse_down("left", (_ev, cx) => {
                                          cx.stop_propagation();
                                          this.toggleCustomizationItem("mcp", m.name, !m.enabled, cx);
                                        })
                                        .child(m.enabled ? "Enabled" : "Disabled")
                                    )
                                )
                                .when(Boolean(m.command || m.url), (r) =>
                                  r.child(
                                    div()
                                      .truncate()
                                      .text_size(10.8)
                                      .text_color(t.dim)
                                      .child(m.url || [m.command, ...(m.args ?? [])].join(" "))
                                  )
                                )
                            )
                          )
                  )
                )
            );
          })
          .when(this.section === "policies", (panel) => {
            const pol = this.policyData;
            const chip = (id, label, active, onClick) =>
              h_flex()
                .id(id)
                .px(10)
                .py(5)
                .rounded(6)
                .cursor_pointer()
                .border_1()
                .border_color(active ? t.accent : t.border)
                .when(active, (el) => el.bg(t.accent + "22"))
                .when(!active, (el) => el.bg(t.raised))
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  onClick(cx);
                })
                .child(
                  div()
                    .text_size(12)
                    .font_weight(active ? 600 : 400)
                    .text_color(active ? t.accent : t.foreground)
                    .child(label)
                );

            const ruleList = (kind, title, items, inputState, addKey, rmKey) =>
              v_flex()
                .gap(8)
                .child(div().text_size(12).font_weight(600).text_color(t.foreground).child(title))
                .child(
                  h_flex()
                    .gap(6)
                    .items_center()
                    .child(
                      div()
                        .flex_1()
                        .min_w(0)
                        .child(
                          Input.new(inputState)
                            .w_full()
                            .h(28)
                            .px(8)
                            .rounded(6)
                            .bg(t.raised)
                            .border_1()
                            .border_color(t.border)
                            .text_size(12)
                            .text_color(t.foreground)
                        )
                    )
                    .child(
                      h_flex()
                        .id(`pol-${kind}-add`)
                        .px(10)
                        .py(6)
                        .rounded(6)
                        .cursor_pointer()
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          const val = inputState.value().trim();
                          if (val) {
                            inputState.set_value("");
                            this.updateHarnessPolicy(addKey, val, cx);
                          }
                        })
                        .child(div().text_size(11.5).text_color(t.foreground).child("Add"))
                    )
                )
                .when(!items || items.length === 0, (el) =>
                  el.child(div().text_size(11.5).text_color(t.dim).child("No rules configured."))
                )
                .when(Array.isArray(items) && items.length > 0, (el) =>
                  el.child(
                    v_flex()
                      .gap(4)
                      .children(
                        items.map((rule, idx) =>
                          h_flex()
                            .id(`pol-${kind}-rule-${idx}`)
                            .px(9)
                            .py(5)
                            .rounded(5)
                            .bg(t.raised)
                            .border_1()
                            .border_color(t.border)
                            .items_center()
                            .justify_between()
                            .gap(8)
                            .child(
                              div()
                                .flex_1()
                                .min_w(0)
                                .truncate()
                                .text_size(11.5)
                                .text_color(t.foreground)
                                .child(rule)
                            )
                            .child(
                              div()
                                .id(`pol-${kind}-rm-${idx}`)
                                .px(6)
                                .py(2)
                                .rounded(4)
                                .cursor_pointer()
                                .text_size(11)
                                .text_color(t.muted)
                                .hover((s) => s.bg(t.hover).text_color(t.blocked))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.updateHarnessPolicy(rmKey, rule, cx);
                                })
                                .child("Remove")
                            )
                        )
                      )
                  )
                );

            return panel.child(
              v_flex()
                .id("settings-policies-panel")
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .overflow_y_scroll()
                .p(20)
                .gap(16)
                .child(
                  h_flex()
                    .items_center()
                    .justify_between()
                    .gap(12)
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(4)
                        .child(div().flex_1().min_w(0).text_size(12.5).font_weight(600).text_color(t.foreground).child("Harness Security & Execution Policies"))
                        .child(div().flex_1().min_w(0).text_size(11.5).text_color(t.muted).child("Configure tool permissions, sandboxing, non-workspace access, and allowlist/denylist rules for your installed agent harness."))
                    )
                    .child(
                      h_flex()
                        .flex_none()
                        .id("pol-refresh")
                        .px(8)
                        .py(4)
                        .rounded(5)
                        .cursor_pointer()
                        .bg(t.raised)
                        .border_1()
                        .border_color(t.border)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.loadHarnessPolicies(cx, this.policyHarnessId);
                        })
                        .child(div().text_size(11).text_color(t.muted).child("Refresh"))
                    )
                )
                .when(this.policyHarnesses.length > 0, (el) =>
                  el.child(
                    h_flex()
                      .gap(6)
                      .flex_wrap()
                      .children(
                        this.policyHarnesses.map((h) =>
                          chip(`pol-harness-${h.id}`, h.name || h.id, this.policyHarnessId === h.id, (cx) => {
                            this.loadHarnessPolicies(cx, h.id);
                          })
                        )
                      )
                  )
                )
                .when(this.policyLoading, (el) =>
                  el.child(div().text_size(12).text_color(t.dim).child("Loading harness policies..."))
                )
                .when(!this.policyLoading && Boolean(this.policyError), (el) =>
                  el.child(
                    div()
                      .p(10)
                      .rounded(6)
                      .bg(t.raised)
                      .border_1()
                      .border_color(t.border)
                      .text_size(12)
                      .text_color(t.muted)
                      .child(this.policyError)
                  )
                )
                .when(!this.policyLoading && Boolean(pol), (el) =>
                  el
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Permission Preset"))
                        .child(
                          h_flex()
                            .gap(8)
                            .flex_wrap()
                            .child(chip("pol-preset-auto", "Auto", pol.permissionPreset === "AGENT_PERMISSION_PRESET_AUTO", (cx) => this.updateHarnessPolicy("permissionPreset", "AGENT_PERMISSION_PRESET_AUTO", cx)))
                            .child(chip("pol-preset-ask", "Ask", pol.permissionPreset === "AGENT_PERMISSION_PRESET_ASK", (cx) => this.updateHarnessPolicy("permissionPreset", "AGENT_PERMISSION_PRESET_ASK", cx)))
                            .child(chip("pol-preset-plan", "Plan", pol.permissionPreset === "AGENT_PERMISSION_PRESET_PLAN", (cx) => this.updateHarnessPolicy("permissionPreset", "AGENT_PERMISSION_PRESET_PLAN", cx)))
                        )
                    )
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Tool Execution Permission"))
                        .child(
                          h_flex()
                            .gap(8)
                            .flex_wrap()
                            .child(chip("pol-tool-always", "Always Proceed", pol.toolPermission === "always-proceed", (cx) => this.updateHarnessPolicy("toolPermission", "always-proceed", cx)))
                            .child(chip("pol-tool-ask", "Ask", pol.toolPermission === "ask", (cx) => this.updateHarnessPolicy("toolPermission", "ask", cx)))
                            .child(chip("pol-tool-plan", "Plan Only", pol.toolPermission === "plan", (cx) => this.updateHarnessPolicy("toolPermission", "plan", cx)))
                        )
                    )
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Command Auto-Execution"))
                        .child(
                          h_flex()
                            .gap(8)
                            .flex_wrap()
                            .child(chip("pol-exec-auto", "Auto", pol.autoExecutionPolicy === "CASCADE_COMMANDS_AUTO_EXECUTION_AUTO", (cx) => this.updateHarnessPolicy("autoExecutionPolicy", "CASCADE_COMMANDS_AUTO_EXECUTION_AUTO", cx)))
                            .child(chip("pol-exec-eager", "Eager", pol.autoExecutionPolicy === "CASCADE_COMMANDS_AUTO_EXECUTION_EAGER", (cx) => this.updateHarnessPolicy("autoExecutionPolicy", "CASCADE_COMMANDS_AUTO_EXECUTION_EAGER", cx)))
                            .child(chip("pol-exec-off", "Off (Always Ask)", pol.autoExecutionPolicy === "CASCADE_COMMANDS_AUTO_EXECUTION_OFF", (cx) => this.updateHarnessPolicy("autoExecutionPolicy", "CASCADE_COMMANDS_AUTO_EXECUTION_OFF", cx)))
                        )
                    )
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Terminal Sandbox"))
                        .child(
                          h_flex()
                            .gap(8)
                            .child(chip("pol-sandbox-on", "Enabled", Boolean(pol.sandboxEnabled), (cx) => this.updateHarnessPolicy("sandboxEnabled", "true", cx)))
                            .child(chip("pol-sandbox-off", "Disabled", !pol.sandboxEnabled, (cx) => this.updateHarnessPolicy("sandboxEnabled", "false", cx)))
                        )
                    )
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Non-Workspace File Access"))
                        .child(
                          h_flex()
                            .gap(8)
                            .flex_wrap()
                            .child(chip("pol-nonws-ask", "Ask", pol.nonWorkspaceFileAccess === "AGENT_SETTING_POLICY_ASK", (cx) => this.updateHarnessPolicy("nonWorkspaceFileAccess", "AGENT_SETTING_POLICY_ASK", cx)))
                            .child(chip("pol-nonws-allow", "Allow", pol.nonWorkspaceFileAccess === "AGENT_SETTING_POLICY_ALLOW", (cx) => this.updateHarnessPolicy("nonWorkspaceFileAccess", "AGENT_SETTING_POLICY_ALLOW", cx)))
                            .child(chip("pol-nonws-deny", "Deny", pol.nonWorkspaceFileAccess === "AGENT_SETTING_POLICY_DENY", (cx) => this.updateHarnessPolicy("nonWorkspaceFileAccess", "AGENT_SETTING_POLICY_DENY", cx)))
                        )
                    )
                    .child(
                      v_flex()
                        .gap(8)
                        .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Browser JS & Network Policy"))
                        .child(
                          h_flex()
                            .gap(8)
                            .flex_wrap()
                            .child(chip("pol-browser-disabled", "Disabled", pol.browserJsPolicy === "BROWSER_JS_EXECUTION_POLICY_DISABLED", (cx) => this.updateHarnessPolicy("browserJsPolicy", "BROWSER_JS_EXECUTION_POLICY_DISABLED", cx)))
                            .child(chip("pol-browser-ask", "Ask", pol.browserJsPolicy === "BROWSER_JS_EXECUTION_POLICY_ASK", (cx) => this.updateHarnessPolicy("browserJsPolicy", "BROWSER_JS_EXECUTION_POLICY_ASK", cx)))
                            .child(chip("pol-browser-auto", "Auto", pol.browserJsPolicy === "BROWSER_JS_EXECUTION_POLICY_AUTO", (cx) => this.updateHarnessPolicy("browserJsPolicy", "BROWSER_JS_EXECUTION_POLICY_AUTO", cx)))
                        )
                    )
                    .child(div().h(1).bg(t.border))
                    .child(ruleList("allow", "Allowlist Rules", pol.allowList, this.policyAllowInput, "allowAdd", "allowRemove"))
                    .child(ruleList("deny", "Denylist Rules", pol.denyList, this.policyDenyInput, "denyAdd", "denyRemove"))
                )
            );
          })
          .when(this.section === "default-agent", (panel) =>
            panel.child(
              v_flex()
                .id("settings-default-agent-panel")
                .flex_1()
                .h_full()
                .min_w(0)
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  h_flex()
                    .items_center()
                    .justify_between()
                    .gap(12)
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(4)
                        .child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .text_size(12.5)
                            .font_weight(600)
                            .text_color(t.foreground)
                            .child(tr("set.da_title"))
                        )
                        .child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .text_size(11.5)
                            .text_color(t.muted)
                            .child(tr("set.da_desc"))
                        )
                    )
                    .child(
                      h_flex()
                        .id("def-refresh-agents")
                        .flex_none()
                        .px(8)
                        .py(4)
                        .gap(5)
                        .rounded(5)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(t.border)
                        .bg(t.raised)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.discoverAgents(cx);
                        })
                        .child(
                          this.loadingAgents
                            ? svg(ICON.spinner).size(11).text_color(t.accent).spin(900)
                            : svg(ICON.refresh).size(11).text_color(t.muted)
                        )
                        .child(div().text_size(10.5).text_color(t.muted).child("Refresh"))
                    )
                )
                .child(
                  h_flex()
                    .gap(8)
                    .flex_wrap()
                    .children(
                      (this.allInstalledAgents.length > 0
                        ? this.allInstalledAgents
                        : this.installedAgents
                      ).map((a) => {
                        const active = this.defaultAgent?.key === a.key;
                        return h_flex()
                          .id(`def-agent-${a.key}`)
                          .h(34)
                          .px(12)
                          .gap(8)
                          .rounded(7)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(active ? t.accent : t.border)
                          .bg(active ? t.selected : t.raised)
                          .text_color(active ? t.foreground : t.muted)
                          .hover((s) => s.bg(t.hover))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            if (active) {
                              this.defaultAgent = null;
                            } else {
                              this.defaultAgent = {
                                key: a.key,
                                name: a.name,
                                icon: a.icon,
                                tint: a.tint,
                                run: a.run,
                              };
                            }
                            setShared("james.defaultAgent", this.defaultAgent);
                            cx.notify();
                          })
                          .child(
                            agentIcon(a, 15, active ? t.foreground : t.muted)
                          )
                          .child(
                            div()
                              .text_size(12.5)
                              .font_weight(active ? 500 : 400)
                              .child(a.name)
                          )
                          .when(active, (el) =>
                            el.child(
                              svg(ICON.check).size(12).text_color(t.accent)
                            )
                          );
                      })
                    )
                )
                .when(
                  (this.allInstalledAgents.length > 0
                    ? this.allInstalledAgents
                    : this.installedAgents
                  ).length === 0 && !this.loadingAgents,
                  (el) =>
                    el.child(
                      div()
                        .text_size(11.5)
                        .text_color(t.dim)
                        .child("No agent CLIs detected yet. Install one, then press Refresh.")
                    )
                )
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .p(12)
                    .gap(8)
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .items_center()
                        .justify_between()
                        .gap(8)
                        .child(
                          v_flex()
                            .flex_1()
                            .min_w(0)
                            .gap(2)
                            .child(
                              div()
                                .text_size(12)
                                .font_weight(600)
                                .child("Auto-inject workspace prompt on New Agent")
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(t.muted)
                                .child("Automatically passes HERDR_AGENT.md (and current Project context) when launching an agent. You can also toggle it per-launch in the New menu.")
                            )
                        )
                        .child(
                          h_flex()
                            .id("def-autoprompt-toggle")
                            .flex_none()
                            .px(10)
                            .py(5)
                            .rounded(6)
                            .cursor_pointer()
                            .border_1()
                            .border_color(this.autoPrompt ? t.accent : t.border)
                            .when(this.autoPrompt, (e) => e.bg(t.accent + "22"))
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.toggleAutoPrompt(cx);
                            })
                            .child(
                              div()
                                .text_size(11)
                                .font_weight(600)
                                .text_color(this.autoPrompt ? t.accent : t.muted)
                                .child(this.autoPrompt ? "On" : "Off")
                            )
                        )
                    )
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .items_center()
                        .justify_between()
                        .gap(8)
                        .child(
                          div()
                            .flex_1()
                            .min_w(0)
                            .truncate()
                            .text_size(10.5)
                            .text_color(t.dim)
                            .child(HERDR_GUIDE_FILE())
                        )
                        .child(
                          h_flex()
                            .id("def-copy-guide")
                            .flex_none()
                            .px(8)
                            .py(3)
                            .gap(4)
                            .rounded(5)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(t.border)
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              cx.write_to_clipboard(`Read ${HERDR_GUIDE_FILE()} for JamesHerdr CLI instructions (jh).`);
                              notify({ title: "Guide prompt copied", body: "HERDR_AGENT.md reference copied." });
                            })
                            .child(svg(ICON.copy).size(11).text_color(t.muted))
                            .child(div().text_size(10.5).text_color(t.muted).child("Copy prompt"))
                        )
                    )
                )
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .p(12)
                    .gap(8)
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .items_center()
                        .justify_between()
                        .gap(10)
                        .child(
                          v_flex()
                            .flex_1()
                            .min_w(0)
                            .gap(2)
                            .child(
                              div()
                                .text_size(12)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .child("Long-Term Memory (ai-memory · Optional)")
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(t.muted)
                                .child(
                                  this.aiMemoryAvailable
                                    ? "Wraps new agent launches with `ai-memory run` for cross-agent handoffs and shared wiki memory. Toggleable per-launch in the New menu."
                                    : "Optional integration with akitaonrails/ai-memory. Install it to enable `ai-memory run` wrapping and `jh memory` commands."
                                )
                            )
                        )
                        .when(this.aiMemoryAvailable, (el) =>
                          el.child(
                            h_flex()
                              .id("def-aimemory-toggle")
                              .flex_none()
                              .px(10)
                              .py(4)
                              .rounded(6)
                              .items_center()
                              .cursor_pointer()
                              .border_1()
                              .border_color(this.useAiMemory ? t.accent : t.border)
                              .when(this.useAiMemory, (e) => e.bg(t.accent + "22"))
                              .hover((s) => s.bg(t.hover))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                this.toggleAiMemory(cx);
                              })
                              .child(
                                div()
                                  .text_size(11)
                                  .font_weight(600)
                                  .text_color(this.useAiMemory ? t.accent : t.muted)
                                  .child(this.useAiMemory ? "On" : "Off")
                              )
                          )
                        )
                        .when(!this.aiMemoryAvailable, (el) =>
                          el.child(
                            h_flex()
                              .id("def-aimemory-open-install")
                              .flex_none()
                              .px(8)
                              .py(4)
                              .gap(4)
                              .rounded(5)
                              .items_center()
                              .cursor_pointer()
                              .border_1()
                              .border_color(t.border)
                              .hover((s) => s.bg(t.hover))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                cx.spawn(async () => {
                                  await exec("sh", [
                                    "-c",
                                    'xdg-open "$1" >/dev/null 2>&1 || open "$1" >/dev/null 2>&1 || true',
                                    "open-url",
                                    "https://aimemory.sh/install/",
                                  ]).catch(() => null);
                                });
                              })
                              .child(div().text_size(10.5).text_color(t.accent).child("Install guide ↗"))
                          )
                        )
                    )
                )
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .p(12)
                    .gap(8)
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .items_center()
                        .justify_between()
                        .gap(10)
                        .child(
                          v_flex()
                            .flex_1()
                            .min_w(0)
                            .gap(2)
                            .child(
                              div()
                                .text_size(12)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .child("Token Optimization (RTK · MarkItDown · jh CLI)")
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(t.muted)
                                .child(
                                  "Compresses shell/test outputs via `jh run` (with RTK when enabled), maps codebases via `jh map`, searches via `jh search`, and converts PDF/Office/HTML/JSON via `jh to-md`."
                                )
                            )
                        )
                        .child(
                          h_flex()
                            .id("def-rtk-toggle")
                            .flex_none()
                            .px(10)
                            .py(4)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(this.useRtk ? t.accent : t.border)
                            .when(this.useRtk, (e) => e.bg(t.accent + "22"))
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.toggleUseRtk(cx);
                            })
                            .child(
                              div()
                                .text_size(11)
                                .font_weight(600)
                                .text_color(this.useRtk ? t.accent : t.muted)
                                .child(this.useRtk ? "RTK: On" : "RTK: Off")
                            )
                        )
                    )
                    .when(Boolean(this.tokenTools), (el) => {
                      const inst = Object.keys(this.tokenTools?.installed ?? {}).sort();
                      return el.child(
                        h_flex()
                          .w_full()
                          .flex_wrap()
                          .gap(6)
                          .children(
                            inst.map((name) =>
                              div()
                                .px(6)
                                .py(2)
                                .rounded(4)
                                .bg(t.background)
                                .border_1()
                                .border_color(t.border)
                                .text_size(10)
                                .text_color(t.accent)
                                .child(`✓ ${name}`)
                            )
                          )
                      );
                    })
                )
            )
          )
          .when(this.section === "tokens", (panel) => {
            const gain = this.tokenGain;
            const inst = this.tokenTools?.installed ?? {};
            const expectedTools = ["rtk", "rg", "fd", "jq", "markitdown", "tree-sitter"];
            const extraTools = Object.keys(inst).filter((k) => !expectedTools.includes(k)).sort();
            const allTools = [...expectedTools, ...extraTools];

            const fmtTok = (n) => {
              const v = Number(n ?? 0);
              if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(1)}M`;
              if (v >= 1_000) return `${(v / 1_000).toFixed(1)}K`;
              return `${Math.round(v)}`;
            };

            const pct = Math.max(0, Math.min(100, Number(gain?.savedPct ?? 0)));
            const pctRounded = Math.round(pct);
            const topCmds = (gain?.topCommands ?? []).slice(0, 10);

            const statCard = (label, value, subValue, accentValue = false) =>
              v_flex()
                .flex_1()
                .min_w(0)
                .p(8)
                .gap(2)
                .rounded(8)
                .border_1()
                .border_color(t.border)
                .bg(t.raised)
                .child(div().text_size(10).text_color(t.muted).truncate().child(label))
                .child(
                  div()
                    .text_size(15)
                    .font_weight(600)
                    .text_color(accentValue ? t.accent : t.foreground)
                    .truncate()
                    .child(value)
                )
                .when(Boolean(subValue), (c) =>
                  c.child(div().text_size(9.5).text_color(t.dim).truncate().child(subValue))
                );

            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(16)
                .gap(14)
                .overflow_y_scroll()
                // Header + Refresh
                .child(
                  h_flex()
                    .w_full()
                    .min_w(0)
                    .gap(10)
                    .items_center()
                    .justify_between()
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(2)
                        .child(
                          div()
                            .text_size(13)
                            .font_weight(600)
                            .text_color(t.foreground)
                            .child("Token Compression & Savings")
                        )
                        .child(
                          div()
                            .text_size(11)
                            .text_color(t.muted)
                            .child("Monitor RTK shell compression, token-saving CLI tools, and cumulative savings across agents.")
                        )
                    )
                    .child(
                      h_flex()
                        .id("tokens-refresh-btn")
                        .flex_none()
                        .px(10)
                        .py(5)
                        .gap(6)
                        .rounded(6)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(t.border)
                        .bg(t.raised)
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.loadTokenToolsStatus(cx, true);
                          this.loadTokenGain(cx);
                        })
                        .child(
                          this.tokenGainLoading
                            ? svg(ICON.spinner).size(12).text_color(t.accent).spin(900)
                            : svg(ICON.refresh).size(12).text_color(t.muted)
                        )
                        .child(
                          div()
                            .text_size(11)
                            .font_weight(500)
                            .text_color(t.foreground)
                            .child("Refresh")
                        )
                    )
                )
                // 1. RTK Toggle Card
                .child(
                  h_flex()
                    .w_full()
                    .min_w(0)
                    .p(12)
                    .gap(10)
                    .items_center()
                    .justify_between()
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      v_flex()
                        .flex_1()
                        .min_w(0)
                        .gap(2)
                        .child(
                          div()
                            .text_size(12)
                            .font_weight(600)
                            .text_color(t.foreground)
                            .child("RTK Command Compression (useRtk)")
                        )
                        .child(
                          div()
                            .text_size(11)
                            .text_color(t.muted)
                            .child("Automatically wrap supported CLI commands in `jh run` with RTK to reduce context token usage.")
                        )
                    )
                    .child(
                      h_flex()
                        .id("tokens-rtk-toggle")
                        .flex_none()
                        .px(12)
                        .py(5)
                        .rounded(6)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(this.useRtk ? t.accent : t.border)
                        .when(this.useRtk, (e) => e.bg(t.accent + "22"))
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.toggleUseRtk(cx);
                        })
                        .child(
                          div()
                            .text_size(11)
                            .font_weight(600)
                            .text_color(this.useRtk ? t.accent : t.muted)
                            .child(this.useRtk ? "Enabled" : "Disabled")
                        )
                    )
                )
                // 2. Installed Token-Saving Tools
                .child(
                  v_flex()
                    .w_full()
                    .p(12)
                    .gap(8)
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      div()
                        .text_size(12)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .child("Token-Saving Tools")
                    )
                    .child(
                      h_flex()
                        .w_full()
                        .flex_wrap()
                        .gap(6)
                        .children(
                          allTools.map((name) => {
                            const ok = Boolean(inst[name]);
                            return h_flex()
                              .px(8)
                              .py(4)
                              .gap(5)
                              .items_center()
                              .rounded(5)
                              .bg(t.background)
                              .border_1()
                              .border_color(ok ? t.accent + "55" : t.border)
                              .child(
                                div()
                                  .text_size(10.5)
                                  .font_weight(600)
                                  .text_color(ok ? t.accent : t.dim)
                                  .child(ok ? "✓" : "—")
                              )
                              .child(
                                div()
                                  .text_size(11)
                                  .text_color(ok ? t.foreground : t.muted)
                                  .child(name)
                              );
                          })
                        )
                    )
                )
                // 3. RTK Savings Visualizer
                .when(this.tokenGainLoading && !gain, (el) =>
                  el.child(
                    h_flex()
                      .w_full()
                      .p(16)
                      .gap(8)
                      .items_center()
                      .rounded(8)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .child(svg(ICON.spinner).size(14).text_color(t.accent).spin(900))
                      .child(div().text_size(11.5).text_color(t.muted).child("Loading RTK savings..."))
                  )
                )
                .when(Boolean(gain) && !gain.available, (el) =>
                  el.child(
                    div()
                      .w_full()
                      .p(14)
                      .rounded(8)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .text_size(11.5)
                      .text_color(t.muted)
                      .child("RTK is not installed on PATH. Install `rtk` to track command compression savings.")
                  )
                )
                .when(Boolean(gain) && gain.available, (el) =>
                  el
                    .child(
                      h_flex()
                        .w_full()
                        .gap(8)
                        .child(statCard("Total Commands", String(gain.totalCommands ?? 0), gain.avgTimeMs ? `avg ${gain.avgTimeMs}ms` : null))
                        .child(statCard("Input Tokens", fmtTok(gain.inputTokens), "raw output"))
                        .child(statCard("Output Tokens", fmtTok(gain.outputTokens), "sent to agent"))
                        .child(statCard("Tokens Saved", fmtTok(gain.savedTokens), `${pct.toFixed(1)}% reduction`, true))
                    )
                    // Percentage Bar
                    .child(
                      v_flex()
                        .w_full()
                        .p(12)
                        .gap(8)
                        .rounded(8)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.raised)
                        .child(
                          h_flex()
                            .w_full()
                            .items_center()
                            .justify_between()
                            .child(
                              div()
                                .text_size(11.5)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .child("Compression Efficiency")
                            )
                            .child(
                              div()
                                .text_size(11.5)
                                .font_weight(600)
                                .text_color(t.accent)
                                .child(`${pct.toFixed(1)}% saved`)
                            )
                        )
                        .child(
                          h_flex()
                            .w_full()
                            .h(8)
                            .rounded(4)
                            .bg(t.background)
                            .border_1()
                            .border_color(t.border)
                            .overflow_hidden()
                            .when(pctRounded > 0, (b) => b.child(div().h_full().flex_grow(pctRounded).bg(t.accent)))
                            .when(pctRounded < 100, (b) => b.child(div().h_full().flex_grow(100 - pctRounded)))
                        )
                    )
                    // Top Commands Breakdown
                    .child(
                      v_flex()
                        .w_full()
                        .p(12)
                        .gap(6)
                        .rounded(8)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.raised)
                        .child(
                          h_flex()
                            .w_full()
                            .items_center()
                            .justify_between()
                            .pb(4)
                            .border_b(1)
                            .border_color(t.border)
                            .child(
                              div()
                                .text_size(11.5)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .child("Top Compressed Commands")
                            )
                            .child(
                              div()
                                .text_size(10.5)
                                .text_color(t.dim)
                                .child("Runs · Saved · Efficiency")
                            )
                        )
                        .when(topCmds.length === 0, (c) =>
                          c.child(
                            div()
                              .py(8)
                              .text_size(11)
                              .text_color(t.muted)
                              .child("No compressed command history recorded yet.")
                          )
                        )
                        .children(
                          topCmds.map((cmd, idx) =>
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .py(4)
                              .gap(8)
                              .items_center()
                              .justify_between()
                              .when(idx > 0, (r) => r.border_t(1).border_color(t.border))
                              .child(
                                h_flex()
                                  .flex_1()
                                  .min_w(0)
                                  .gap(6)
                                  .items_center()
                                  .child(
                                    div()
                                      .w(18)
                                      .flex_none()
                                      .text_size(10.5)
                                      .text_color(t.dim)
                                      .child(`${idx + 1}.`)
                                  )
                                  .child(
                                    div()
                                      .flex_1()
                                      .min_w(0)
                                      .truncate()
                                      .text_size(11.5)
                                      .text_color(t.foreground)
                                      .child(cmd.command)
                                  )
                              )
                              .child(
                                h_flex()
                                  .flex_none()
                                  .gap(8)
                                  .items_center()
                                  .child(
                                    div()
                                      .w(32)
                                      .text_size(10.5)
                                      .text_color(t.muted)
                                      .child(`${cmd.count}x`)
                                  )
                                  .child(
                                    div()
                                      .w(44)
                                      .text_size(10.5)
                                      .font_weight(600)
                                      .text_color(t.accent)
                                      .child(cmd.savedDisplay || fmtTok(cmd.savedTokens))
                                  )
                                  .child(
                                    div()
                                      .w(40)
                                      .text_size(10.5)
                                      .text_color(t.foreground)
                                      .child(`${Number(cmd.savedPct ?? 0).toFixed(1)}%`)
                                  )
                                  .when(Boolean(cmd.avgTime), (r) =>
                                    r.child(
                                      div()
                                        .w(38)
                                        .text_size(10)
                                        .text_color(t.dim)
                                        .child(cmd.avgTime)
                                    )
                                  )
                              )
                          )
                        )
                    )
                )
            );
          })
          .when(this.section === "ai-commit", (panel) =>
            panel.child(
              v_flex()
                .flex_1()
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
              .child(
                // 1. Installed Agents
                v_flex()
                  .gap(6)
                  .child(
                    h_flex()
                      .items_center()
                      .justify_between()
                      .child(
                        div()
                          .text_size(12)
                          .font_weight(600)
                          .text_color(t.foreground)
                          .child(tr("set.ai_provider"))
                      )
                      .when(this.loadingAgents, (e) =>
                        e.child(
                          svg(ICON.spinner)
                            .size(12)
                            .text_color(t.muted)
                            .spin(900)
                        )
                      )
                  )
                  .when(agentsList.length > 0, (e) =>
                    e.child(
                      h_flex()
                        .gap(6)
                        .flex_wrap()
                        .children(
                          agentsList.map((a) => {
                            const pKey = normKey(a.key);
                            const active = this.provider === pKey;
                            return h_flex()
                              .id(`agent-choice-${pKey}`)
                              .h(30)
                              .px(10)
                              .gap(7)
                              .rounded(7)
                              .items_center()
                              .cursor_pointer()
                              .border_1()
                              .border_color(active ? t.accent : t.border)
                              .bg(active ? t.selected : t.raised)
                              .text_color(active ? t.foreground : t.muted)
                              .hover((s) => s.bg(t.hover))
                              .on_mouse_down("left", (_ev, cx) => {
                                cx.stop_propagation();
                                this.selectProvider(pKey, cx);
                              })
                              .child(
                                agentIcon(
                                  a,
                                  14,
                                  active ? t.foreground : t.muted
                                )
                              )
                              .child(
                                div()
                                  .text_size(12)
                                  .font_weight(active ? 500 : 400)
                                  .child(a.name)
                              )
                              .when(active, (el) =>
                                el.child(
                                  svg(ICON.check).size(12).text_color(t.accent)
                                )
                              );
                          })
                        )
                    )
                  )
                  .when(agentsList.length === 0 && !this.loadingAgents, (e) =>
                    e.child(
                      div()
                        .text_size(12)
                        .text_color(t.dim)
                        .child(tr("set.ai_no_agents"))
                    )
                  )
              )
              .when(this.provider === "ollama", (el) =>
                el.child(
                  v_flex()
                    .gap(5)
                    .child(
                      div()
                        .text_size(12)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .child("Ollama Host URL")
                    )
                    .child(
                      div()
                        .h(30)
                        .px(8)
                        .flex()
                        .items_center()
                        .rounded(7)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.canvas ?? t.background)
                        .child(
                          Input.new(this.ollamaUrlInput)
                            .w_full()
                            .text_size(12)
                            .text_color(t.foreground)
                        )
                    )
                    .child(
                      div()
                        .text_size(10.5)
                        .text_color(t.dim)
                        .child("Leave empty for http://127.0.0.1:11434 · Press Enter or Refresh to load models")
                    )
                )
              )
              .child(
                // 2. Model Selector (Select dropdown)
                v_flex()
                  .gap(6)
                  .child(
                    h_flex()
                      .items_center()
                      .justify_between()
                      .child(
                        h_flex()
                          .gap(6)
                          .items_center()
                          .child(
                            div()
                              .text_size(12)
                              .font_weight(600)
                              .text_color(t.foreground)
                              .child(tr("set.ai_model"))
                          )
                          .child(
                            div()
                              .px(5)
                              .py(1)
                              .rounded(6)
                              .bg(t.raised)
                              .text_size(10.5)
                              .text_color(t.dim)
                              .child(String(this.discoveredModels.length))
                          )
                      )
                      .child(
                        h_flex()
                          .id("refresh-models-btn")
                          .h(22)
                          .px(7)
                          .gap(4)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(t.border)
                          .bg(t.raised)
                          .text_size(11)
                          .text_color(t.muted)
                          .hover((s) => s.bg(t.hover).text_color(t.foreground))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            this.discoverAgents(cx);
                            if (this.provider) this.discoverModels(this.provider, cx);
                          })
                          .child(
                            this.loadingModels
                              ? svg(ICON.spinner)
                                  .size(11)
                                  .text_color(t.accent)
                                  .spin(900)
                              : svg(ICON.refresh).size(11).text_color(t.muted)
                          )
                          .child(div().child(tr("set.ai_refresh")))
                      )
                  )
                  .child(this.renderModelSelect(t))
              )
              .child(
                // 3. Commit Prompt Template + Diff Ignore Patterns (Global or Per-Space)
                v_flex()
                  .flex_1()
                  .min_h(190)
                  .gap(8)
                  .child(
                    h_flex()
                      .items_center()
                      .justify_between()
                      .child(
                        div()
                          .text_size(12)
                          .font_weight(600)
                          .text_color(t.foreground)
                          .child(tr("set.ai_prompt"))
                      )
                      .child(
                        h_flex()
                          .id("reset-prompt-btn")
                          .px(8)
                          .py(3)
                          .gap(5)
                          .rounded(5)
                          .items_center()
                          .cursor_pointer()
                          .border_1()
                          .border_color(t.border)
                          .bg(t.raised)
                          .text_size(11)
                          .text_color(t.muted)
                          .hover((s) => s.bg(t.hover).text_color(t.foreground))
                          .on_mouse_down("left", (_ev, cx) => {
                            cx.stop_propagation();
                            if (this.promptScope === "__global__") {
                              this.prompt = DEFAULT_PROMPT;
                              this.globalIgnore = DEFAULT_IGNORE;
                              this.promptInput.set_value(DEFAULT_PROMPT);
                              this.ignoreInput.set_value(DEFAULT_IGNORE);
                            } else {
                              delete this.spaceConfigs[this.promptScope];
                              this.promptInput.set_value("");
                              this.ignoreInput.set_value("");
                            }
                            this.save();
                            cx.notify();
                          })
                          .child(svg(ICON.undo).size(11).text_color(t.muted))
                          .child(
                            div().child(
                              this.promptScope === "__global__"
                                ? tr("set.ai_reset")
                                : tr("set.ai_clear_override")
                            )
                          )
                      )
                  )
                  // Scope selector pills (Global + Spaces)
                  .child(
                    h_flex()
                      .gap(6)
                      .items_center()
                      .flex_wrap()
                      .child(
                        (() => {
                          const active = this.promptScope === "__global__";
                          return h_flex()
                            .id("ai-scope-global")
                            .h(24)
                            .px(9)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(active ? t.accent : t.border)
                            .bg(active ? t.selected : t.raised)
                            .text_size(11)
                            .font_weight(active ? 600 : 400)
                            .text_color(active ? t.foreground : t.muted)
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.selectPromptScope("__global__", cx);
                            })
                            .child(tr("todos.general"));
                        })()
                      )
                      .children(
                        spaces().map((sp) => {
                          const key = sp.folder || sp.id;
                          const active = this.promptScope === key;
                          const hasCustom = Boolean(
                            this.spaceConfigs[key]?.prompt?.trim() ||
                              this.spaceConfigs[key]?.ignore?.trim()
                          );
                          return h_flex()
                            .id(`ai-scope-${sp.id}`)
                            .h(24)
                            .px(9)
                            .gap(5)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(active ? t.accent : t.border)
                            .bg(active ? t.selected : t.raised)
                            .text_size(11)
                            .font_weight(active ? 600 : 400)
                            .text_color(active ? t.foreground : t.muted)
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.selectPromptScope(key, cx);
                            })
                            .when(hasCustom, (el) =>
                              el.child(div().size(6).rounded(3).bg(t.accent))
                            )
                            .child(sp.name);
                        })
                      )
                  )
                  .child(
                    div()
                      .id("settings-prompt-textarea")
                      .flex_1()
                      .min_h(100)
                      .p(8)
                      .rounded(7)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.canvas ?? t.raised)
                      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
                      .child(
                        Textarea.new(this.promptInput)
                          .size_full()
                          .text_size(11.5)
                          .text_color(t.foreground)
                      )
                  )
                  // Diff Ignore Patterns input
                  .child(
                    v_flex()
                      .gap(4)
                      .child(
                        div()
                          .text_size(11.5)
                          .font_weight(600)
                          .text_color(t.muted)
                          .child(
                            this.promptScope === "__global__"
                              ? tr("set.ai_ignore_global")
                              : tr("set.ai_ignore_space")
                          )
                      )
                      .child(
                        Input.new(this.ignoreInput)
                          .w_full()
                          .h(28)
                          .px(8)
                          .rounded(6)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.canvas ?? t.raised)
                          .text_size(11.5)
                          .text_color(t.foreground)
                      )
                  )
              )
            )
          )
          .when(this.section === "sidebar", (panel) => {
            const sb = this.sidebarCfg;
            const chip = (id, label, active, onClick) =>
              h_flex()
                .id(id)
                .h(30)
                .px(12)
                .gap(6)
                .rounded(7)
                .items_center()
                .cursor_pointer()
                .border_1()
                .border_color(active ? t.accent : t.border)
                .bg(active ? t.selected : t.raised)
                .text_size(12)
                .font_weight(active ? 500 : 400)
                .text_color(active ? t.foreground : t.muted)
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  onClick(cx);
                })
                .child(div().child(label))
                .when(active, (el) => el.child(svg(ICON.check).size(12).text_color(t.accent)));
            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .gap(4)
                    .child(div().text_size(12.5).font_weight(600).text_color(t.foreground).child("Sidebar (Better Sidebar)"))
                    .child(div().text_size(11.5).text_color(t.muted).child("Controls Spaces, Agents, PR status badges, and worktree grouping."))
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Spaces & Agents layout"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("sb-comb-on", "Tabs (Spaces | Agents)", sb.combined, (cx) => {
                            this.sidebarCfg = { ...sb, combined: true };
                            this.saveExternalModConfig("better-sidebar", { combined: true }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("sb-comb-off", "Stacked lists", !sb.combined, (cx) => {
                            this.sidebarCfg = { ...sb, combined: false };
                            this.saveExternalModConfig("better-sidebar", { combined: false }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Pull request status colors (via gh)"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("sb-pr-on", "On", sb.pull_request_status, (cx) => {
                            this.sidebarCfg = { ...sb, pull_request_status: true };
                            this.saveExternalModConfig("better-sidebar", { pull_request_status: true }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("sb-pr-off", "Off", !sb.pull_request_status, (cx) => {
                            this.sidebarCfg = { ...sb, pull_request_status: false };
                            this.saveExternalModConfig("better-sidebar", { pull_request_status: false }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Agent row labels"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("sb-ag-tab", "Tab name", sb.agent_name === "tab", (cx) => {
                            this.sidebarCfg = { ...sb, agent_name: "tab" };
                            this.saveExternalModConfig("better-sidebar", { agent_name: "tab" }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("sb-ag-title", "Terminal live title", sb.agent_name === "title", (cx) => {
                            this.sidebarCfg = { ...sb, agent_name: "title" };
                            this.saveExternalModConfig("better-sidebar", { agent_name: "title" }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
            );
          })
          .when(this.section === "files", (panel) => {
            const fc = this.filesCfg;
            const chip = (id, label, active, onClick) =>
              h_flex()
                .id(id)
                .h(30)
                .px(12)
                .gap(6)
                .rounded(7)
                .items_center()
                .cursor_pointer()
                .border_1()
                .border_color(active ? t.accent : t.border)
                .bg(active ? t.selected : t.raised)
                .text_size(12)
                .font_weight(active ? 500 : 400)
                .text_color(active ? t.foreground : t.muted)
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  onClick(cx);
                })
                .child(div().child(label))
                .when(active, (el) => el.child(svg(ICON.check).size(12).text_color(t.accent)));
            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .gap(4)
                    .child(div().text_size(12.5).font_weight(600).text_color(t.foreground).child("Files (Better Files)"))
                    .child(div().text_size(11.5).text_color(t.muted).child("File browser, center-tab file viewer, Markdown preview, and external editor launch."))
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Changed lines gutter"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("bf-gutter-on", "On", fc.gutter, (cx) => {
                            this.filesCfg = { ...fc, gutter: true };
                            this.saveExternalModConfig("better-files", { gutter: true }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("bf-gutter-off", "Off (Herdr editor)", !fc.gutter, (cx) => {
                            this.filesCfg = { ...fc, gutter: false };
                            this.saveExternalModConfig("better-files", { gutter: false }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Markdown opens as"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("bf-md-preview", "Preview", fc.markdown === "preview", (cx) => {
                            this.filesCfg = { ...fc, markdown: "preview" };
                            this.saveExternalModConfig("better-files", { markdown: "preview" }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("bf-md-code", "Code", fc.markdown === "code", (cx) => {
                            this.filesCfg = { ...fc, markdown: "code" };
                            this.saveExternalModConfig("better-files", { markdown: "code" }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Tree refresh interval"))
                    .child(
                      h_flex()
                        .gap(8)
                        .children(
                          ["5s", "10s", "30s"].map((val) =>
                            chip(`bf-tree-${val}`, val, fc.refresh?.tree === val, (cx) => {
                              this.filesCfg = { ...fc, refresh: { ...fc.refresh, tree: val } };
                              this.saveExternalModConfig("better-files", { refresh: { tree: val } }, cx);
                              cx.notify();
                            })
                          )
                        )
                    )
                )
            );
          })
          .when(this.section === "alerts", (panel) => {
            const al = this.alertsCfg;
            const chip = (id, label, active, onClick) =>
              h_flex()
                .id(id)
                .h(30)
                .px(12)
                .gap(6)
                .rounded(7)
                .items_center()
                .cursor_pointer()
                .border_1()
                .border_color(active ? t.accent : t.border)
                .bg(active ? t.selected : t.raised)
                .text_size(12)
                .font_weight(active ? 500 : 400)
                .text_color(active ? t.foreground : t.muted)
                .hover((s) => s.bg(t.hover))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  onClick(cx);
                })
                .child(div().child(label))
                .when(active, (el) => el.child(svg(ICON.check).size(12).text_color(t.accent)));
            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .gap(4)
                    .child(div().text_size(12.5).font_weight(600).text_color(t.foreground).child("Desktop Alerts (Better Alerts)"))
                    .child(div().text_size(11.5).text_color(t.muted).child("Native Linux/Hyprland desktop notifications when an agent needs input or finishes in the background."))
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("When an agent needs you (blocked)"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("al-blocked-on", "On", al.blocked, (cx) => {
                            this.alertsCfg = { ...al, blocked: true };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, blocked: true } }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("al-blocked-off", "Off", !al.blocked, (cx) => {
                            this.alertsCfg = { ...al, blocked: false };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, blocked: false } }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("When an agent finishes (done)"))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("al-done-on", "On", al.done, (cx) => {
                            this.alertsCfg = { ...al, done: true };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, done: true } }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("al-done-off", "Off", !al.done, (cx) => {
                            this.alertsCfg = { ...al, done: false };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, done: false } }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
                .child(
                  v_flex()
                    .gap(8)
                    .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Harness turns, subagents & approvals"))
                    .child(div().text_size(11).text_color(t.muted).child("Smart toasts (in-app) and desktop alerts (when unfocused) for long turns, completed subagents/workflows/tasks, and approval prompts."))
                    .child(
                      h_flex()
                        .gap(8)
                        .child(
                          chip("al-harness-on", "On", al.harness !== false, (cx) => {
                            this.alertsCfg = { ...al, harness: true };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, harness: true } }, cx);
                            cx.notify();
                          })
                        )
                        .child(
                          chip("al-harness-off", "Off", al.harness === false, (cx) => {
                            this.alertsCfg = { ...al, harness: false };
                            this.saveExternalModConfig("better-alerts", { alerts: { ...al, harness: false } }, cx);
                            cx.notify();
                          })
                        )
                    )
                )
            );
          })
          .when(this.section === "language", (panel) => {
            const active = currentLang();
            const activeObj = supportedLangs().find((l) => l.code === active);
            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .gap(4)
                    .child(
                      div()
                        .w_full()
                        .text_size(12.5)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .child(tr("set.lang_title"))
                    )
                    .child(
                      div()
                        .w_full()
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child(tr("set.lang_desc"))
                    )
                    .child(
                      div()
                        .w_full()
                        .text_size(11)
                        .text_color(t.dim)
                        .child(
                          tr("set.lang_active", {
                            lang: activeObj
                              ? `${activeObj.name} (${active})`
                              : active,
                          })
                        )
                    )
                )
                .child(this.renderLanguageSelect(t))
            );
          })
          .when(this.section === "omarchy", (panel) => {
            const info = this.omarchyInfo;
            return panel.child(
              v_flex()
                .flex_1()
                .min_w(0)
                .h_full()
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(16)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .gap(4)
                    .child(
                      div()
                        .w_full()
                        .text_size(12.5)
                        .font_weight(600)
                        .text_color(t.foreground)
                        .child(tr("set.om_title"))
                    )
                    .child(
                      div()
                        .w_full()
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child(tr("set.om_desc"))
                    )
                )
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .p(12)
                    .gap(10)
                    .rounded(8)
                    .border_1()
                    .border_color(t.border)
                    .bg(t.raised)
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .gap(8)
                        .justify_between()
                        .items_center()
                        .child(
                          v_flex()
                            .flex_1()
                            .min_w(0)
                            .gap(2)
                            .child(
                              div()
                                .text_size(12)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .child(tr("set.om_hook_title"))
                            )
                            .child(
                              div()
                                .text_size(11)
                                .text_color(t.muted)
                                .child(
                                  info.supported
                                    ? info.currentTheme
                                      ? tr("set.om_detected_theme", { theme: info.currentTheme })
                                      : tr("set.om_detected")
                                    : info.checked
                                      ? tr("set.om_not_detected")
                                      : tr("set.om_checking")
                                )
                            )
                        )
                        .child(
                          div()
                            .px(8)
                            .py(3)
                            .rounded(5)
                            .border_1()
                            .border_color(info.hookInstalled ? t.accent : t.border)
                            .bg(info.hookInstalled ? t.selected : t.canvas ?? t.raised)
                            .text_size(11)
                            .font_weight(600)
                            .text_color(info.hookInstalled ? t.foreground : t.muted)
                            .child(info.hookInstalled ? tr("set.om_installed") : tr("set.om_not_installed"))
                        )
                    )
                    .child(
                      h_flex()
                        .gap(8)
                        .items_center()
                        .when(info.supported, (row) =>
                          row
                            .child(
                              h_flex()
                                .id("omarchy-hook-toggle")
                                .px(12)
                                .py(6)
                                .gap(6)
                                .rounded(6)
                                .items_center()
                                .cursor_pointer()
                                .border_1()
                                .border_color(info.hookInstalled ? t.border : t.accent)
                                .bg(info.hookInstalled ? t.canvas ?? t.raised : t.selected)
                                .text_size(11.5)
                                .font_weight(600)
                                .text_color(t.foreground)
                                .hover((s) => s.bg(t.hover))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.toggleOmarchyHook(cx);
                                })
                                .child(
                                  div().child(
                                    info.busy
                                      ? tr("set.om_working")
                                      : info.hookInstalled
                                        ? tr("set.om_uninstall")
                                        : tr("set.om_install")
                                  )
                                )
                            )
                            .child(
                              h_flex()
                                .id("omarchy-sync-now")
                                .px(12)
                                .py(6)
                                .gap(6)
                                .rounded(6)
                                .items_center()
                                .cursor_pointer()
                                .border_1()
                                .border_color(t.border)
                                .bg(t.canvas ?? t.raised)
                                .text_size(11.5)
                                .text_color(t.muted)
                                .hover((s) => s.bg(t.hover).text_color(t.foreground))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.syncOmarchyThemeNow(cx);
                                })
                                .child(svg(ICON.refresh).size(12).text_color(t.muted))
                                .child(div().child(tr("set.om_sync_now")))
                            )
                        )
                    )
                    .when(Boolean(info.statusMsg), (box) =>
                      box.child(
                        div()
                          .text_size(11)
                          .text_color(t.muted)
                          .child(info.statusMsg)
                      )
                    )
                )
            );
          })
          .when(this.section === "projects", (panel) => {
            const allSpaces = spaces();
            const allMachines = ["", ...machines().map((m) => m.name)];
            const proj = this.getProject(this.projectId) ?? this.projectsList[0] ?? null;
            const projOn = proj?.machine ?? null;
            const machineSpaces = allSpaces.filter((sp) => (sp.machine ?? null) === projOn);
            const addedSet = new Set((proj?.folders ?? []).map((f) => normalizePath(f.path, projOn)));
            const candidates = this.projSubfolders.filter((s) => !addedSet.has(normalizePath(s.path, projOn)));

            return panel.child(
              v_flex()
                .flex_1()
                .h_full()
                .min_w(0)
                .min_h(0)
                .justify_start()
                .p(20)
                .gap(14)
                .overflow_y_scroll()
                .child(
                  v_flex()
                    .w_full()
                    .min_w(0)
                    .gap(4)
                    .child(div().text_size(12.5).font_weight(600).child("Projects (Groups Above Spaces)"))
                    .child(
                      div()
                        .w_full()
                        .min_w(0)
                        .text_size(11.5)
                        .text_color(t.muted)
                        .child("Group related folders and Spaces under a Project with shared instructions. Unattached Spaces stay standalone.")
                    )
                )
                .child(
                  h_flex()
                    .w_full()
                    .min_w(0)
                    .gap(6)
                    .items_center()
                    .child(
                      div()
                        .flex_1()
                        .min_w(0)
                        .rounded(6)
                        .border_1()
                        .border_color(t.border)
                        .bg(t.raised)
                        .px(8)
                        .py(4)
                        .child(
                          Input.new(this.newProjNameInput)
                            .w_full()
                            .text_size(11.5)
                            .text_color(t.foreground)
                        )
                    )
                    .child(
                      h_flex()
                        .id("proj-create-btn")
                        .flex_none()
                        .h(28)
                        .px(12)
                        .gap(4)
                        .rounded(6)
                        .items_center()
                        .cursor_pointer()
                        .border_1()
                        .border_color(t.accent)
                        .bg(t.accent + "22")
                        .hover((s) => s.bg(t.hover))
                        .on_mouse_down("left", (_ev, cx) => {
                          cx.stop_propagation();
                          this.createProject(this.newProjNameInput.value(), cx);
                        })
                        .child(svg(ICON.plus).size(11).text_color(t.accent))
                        .child(div().text_size(11.5).font_weight(600).text_color(t.accent).child("New Project"))
                    )
                )
                .when(allMachines.length > 1, (e) =>
                  e.child(
                    h_flex()
                      .w_full()
                      .min_w(0)
                      .gap(5)
                      .items_center()
                      .flex_wrap()
                      .child(div().text_size(10.5).text_color(t.dim).child("Machine:"))
                      .children(
                        allMachines.map((m) => {
                          const active = (this.newProjMachine || "") === m;
                          return h_flex()
                            .id(`proj-new-mach-${m || "local"}`)
                            .h(22)
                            .px(8)
                            .rounded(5)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(active ? t.accent : t.border)
                            .when(active, (el) => el.bg(t.accent + "22"))
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.newProjMachine = m;
                              cx.notify();
                            })
                            .child(
                              div()
                                .text_size(10.5)
                                .text_color(active ? t.accent : t.muted)
                                .child(m || "This computer")
                            );
                        })
                      )
                  )
                )
                .when(this.projectsList.length > 0, (e) =>
                  e.child(
                    h_flex()
                      .w_full()
                      .min_w(0)
                      .gap(6)
                      .flex_wrap()
                      .children(
                        this.projectsList.map((p) => {
                          const active = p.id === proj?.id;
                          return h_flex()
                            .id(`proj-pick-${p.id}`)
                            .h(26)
                            .px(10)
                            .gap(5)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(active ? t.accent : t.border)
                            .when(active, (el) => el.bg(t.accent + "22"))
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.selectProject(p.id, cx);
                            })
                            .child(svg(ICON.folder).size(12).text_color(active ? t.accent : t.muted))
                            .child(
                              div()
                                .text_size(11.5)
                                .font_weight(active ? 600 : 400)
                                .text_color(active ? t.accent : t.foreground)
                                .child(p.machine ? `${p.name} (${p.machine})` : p.name)
                            )
                            .child(
                              div()
                                .text_size(10)
                                .text_color(t.dim)
                                .child(`${(p.folders ?? []).length}f·${(p.spaceIds ?? []).length}s`)
                            );
                        })
                      )
                  )
                )
                .when(!proj, (e) =>
                  e.child(
                    div()
                      .p(12)
                      .rounded(8)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .text_size(11.5)
                      .text_color(t.muted)
                      .child("No projects yet. Type a name above and click New Project (or run `james-herdr project create \"Name\"` from any terminal).")
                  )
                )
                .when(Boolean(proj), (body) =>
                  body
                    .child(
                      h_flex()
                        .w_full()
                        .min_w(0)
                        .items_center()
                        .justify_between()
                        .gap(8)
                        .child(
                          div()
                            .text_size(13)
                            .font_weight(600)
                            .text_color(t.foreground)
                            .child(proj.name)
                        )
                        .child(
                          h_flex()
                            .gap(6)
                            .items_center()
                            .child(
                              h_flex()
                                .id("proj-autoscan-toggle")
                                .flex_none()
                                .px(8)
                                .py(3)
                                .rounded(5)
                                .cursor_pointer()
                                .border_1()
                                .border_color(proj.autoScanSubrepos !== false ? t.accent : t.border)
                                .when(proj.autoScanSubrepos !== false, (el) => el.bg(t.accent + "22"))
                                .hover((s) => s.bg(t.hover))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.toggleProjectAutoScan(cx);
                                })
                                .child(
                                  div()
                                    .text_size(10.5)
                                    .text_color(proj.autoScanSubrepos !== false ? t.accent : t.muted)
                                    .child(proj.autoScanSubrepos !== false ? "Auto-scan sub-repos: On" : "Auto-scan sub-repos: Off")
                                )
                            )
                            .child(
                              h_flex()
                                .id("proj-delete-btn")
                                .flex_none()
                                .px(8)
                                .py(3)
                                .rounded(5)
                                .cursor_pointer()
                                .border_1()
                                .border_color(t.border)
                                .hover((s) => s.bg(t.hover))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.deleteProject(proj.id, cx);
                                })
                                .child(div().text_size(10.5).text_color(t.ansi1).child("Delete"))
                            )
                        )
                    )
                    .child(
                      v_flex()
                        .w_full()
                        .min_w(0)
                        .gap(6)
                        .child(div().text_size(12).font_weight(600).child("Attached Spaces"))
                        .child(
                          h_flex()
                            .w_full()
                            .min_w(0)
                            .gap(6)
                            .flex_wrap()
                            .children(
                              machineSpaces.map((sp) => {
                                const attached = (proj.spaceIds ?? []).includes(sp.id);
                                return h_flex()
                                  .id(`proj-sp-toggle-${sp.id}`)
                                  .h(24)
                                  .px(8)
                                  .gap(5)
                                  .rounded(5)
                                  .items_center()
                                  .cursor_pointer()
                                  .border_1()
                                  .border_color(attached ? t.accent : t.border)
                                  .when(attached, (el) => el.bg(t.accent + "22"))
                                  .hover((s) => s.bg(t.hover))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.toggleSpaceInProject(proj.id, sp.id, cx);
                                  })
                                  .when(attached, (el) => el.child(svg(ICON.check).size(10).text_color(t.accent)))
                                  .child(
                                    div()
                                      .text_size(11)
                                      .text_color(attached ? t.accent : t.muted)
                                      .child(sp.name)
                                  );
                              })
                            )
                        )
                    )
                    .child(
                      v_flex()
                        .w_full()
                        .min_w(0)
                        .gap(6)
                        .child(
                          h_flex()
                            .w_full()
                            .min_w(0)
                            .items_center()
                            .justify_between()
                            .child(div().text_size(12).font_weight(600).child("Project Folders"))
                            .child(
                              h_flex()
                                .id("proj-scan-subfolders")
                                .px(8)
                                .py(3)
                                .gap(4)
                                .rounded(5)
                                .items_center()
                                .cursor_pointer()
                                .border_1()
                                .border_color(t.border)
                                .hover((s) => s.bg(t.hover))
                                .on_mouse_down("left", (_ev, cx) => {
                                  cx.stop_propagation();
                                  this.scanSubfolders(cx);
                                })
                                .child(
                                  svg(ICON.refresh)
                                    .size(11)
                                    .text_color(t.muted)
                                    .when(this.projScanning, (s) => s.spin(900))
                                )
                                .child(div().text_size(10.5).text_color(t.muted).child("Scan subfolders"))
                            )
                        )
                        .when((proj.folders ?? []).length === 0, (e) =>
                          e.child(
                            div()
                              .text_size(11)
                              .text_color(t.dim)
                              .child("No folders linked yet.")
                          )
                        )
                        .children(
                          (proj.folders ?? []).map((f, idx) =>
                            h_flex()
                              .id(`proj-folder-${idx}`)
                              .w_full()
                              .min_w(0)
                              .px(10)
                              .py(6)
                              .gap(8)
                              .rounded(6)
                              .items_center()
                              .border_1()
                              .border_color(t.border)
                              .bg(t.surface ?? t.raised)
                              .child(svg(ICON.folder).size(13).flex_none().text_color(t.accent))
                              .child(
                                v_flex()
                                  .flex_1()
                                  .min_w(0)
                                  .gap(1)
                                  .child(
                                    h_flex()
                                      .gap(6)
                                      .items_center()
                                      .child(div().text_size(12).font_weight(500).child(f.label || f.path))
                                      .when(Boolean(f.role), (r) =>
                                        r.child(
                                          div()
                                            .px(5)
                                            .py(1)
                                            .rounded(4)
                                            .bg(t.accent + "22")
                                            .text_size(10)
                                            .text_color(t.accent)
                                            .child(f.role)
                                        )
                                      )
                                  )
                                  .child(div().truncate().text_size(10.5).text_color(t.dim).child(f.path))
                              )
                              .child(
                                h_flex()
                                  .id(`proj-folder-rm-${idx}`)
                                  .w(22)
                                  .h(22)
                                  .flex_none()
                                  .rounded(5)
                                  .items_center()
                                  .justify_center()
                                  .cursor_pointer()
                                  .hover((s) => s.bg(t.hover))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.removeProjectFolder(idx, cx);
                                  })
                                  .child(svg(ICON.close).size(12).text_color(t.muted))
                              )
                          )
                        )
                        .when(candidates.length > 0, (e) =>
                          e.child(
                            h_flex()
                              .gap(5)
                              .flex_wrap()
                              .pt(2)
                              .children(
                                candidates.map((sub, i) =>
                                  h_flex()
                                    .id(`proj-sub-${i}`)
                                    .px(8)
                                    .py(3)
                                    .gap(4)
                                    .rounded(5)
                                    .items_center()
                                    .cursor_pointer()
                                    .border_1()
                                    .border_color(t.border)
                                    .bg(t.raised)
                                    .hover((s) => s.bg(t.hover).border_color(t.accent))
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.addProjectFolder(sub.path, sub.isGit ? "git repo" : "", cx);
                                    })
                                    .child(svg(ICON.plus).size(10).text_color(t.accent))
                                    .child(
                                      div()
                                        .text_size(10.5)
                                        .text_color(t.foreground)
                                        .child(sub.isGit ? `${sub.name} (git)` : sub.name)
                                    )
                                )
                              )
                          )
                        )
                        .child(
                          v_flex()
                            .w_full()
                            .min_w(0)
                            .p(8)
                            .gap(6)
                            .rounded(8)
                            .border_1()
                            .border_color(t.border)
                            .bg(t.chrome ?? t.raised)
                            .child(
                              h_flex()
                                .w_full()
                                .min_w(0)
                                .gap(6)
                                .items_center()
                                .child(
                                  div()
                                    .flex_1()
                                    .min_w(0)
                                    .rounded(6)
                                    .border_1()
                                    .border_color(t.border)
                                    .bg(t.background)
                                    .px(8)
                                    .py(4)
                                    .child(
                                      Input.new(this.projFolderInput)
                                        .w_full()
                                        .text_size(11.5)
                                        .text_color(t.foreground)
                                    )
                                )
                                .when(!projOn, (row) =>
                                  row.child(
                                    h_flex()
                                      .id("proj-browse-btn")
                                      .flex_none()
                                      .h(28)
                                      .px(10)
                                      .rounded(6)
                                      .items_center()
                                      .cursor_pointer()
                                      .border_1()
                                      .border_color(t.border)
                                      .bg(t.raised)
                                      .hover((s) => s.bg(t.hover))
                                      .on_mouse_down("left", (_ev, cx) => {
                                        cx.stop_propagation();
                                        this.browseProjectFolder(cx);
                                      })
                                      .child(div().text_size(11.5).text_color(t.muted).child("Browse"))
                                  )
                                )
                            )
                            .child(
                              h_flex()
                                .w_full()
                                .min_w(0)
                                .gap(6)
                                .items_center()
                                .child(
                                  div()
                                    .flex_1()
                                    .min_w(0)
                                    .rounded(6)
                                    .border_1()
                                    .border_color(t.border)
                                    .bg(t.background)
                                    .px(8)
                                    .py(4)
                                    .child(
                                      Input.new(this.projRoleInput)
                                        .w_full()
                                        .text_size(11.5)
                                        .text_color(t.foreground)
                                    )
                                )
                                .child(
                                  h_flex()
                                    .id("proj-add-folder-btn")
                                    .flex_none()
                                    .h(28)
                                    .px(12)
                                    .gap(4)
                                    .rounded(6)
                                    .items_center()
                                    .cursor_pointer()
                                    .border_1()
                                    .border_color(t.accent)
                                    .bg(t.accent + "22")
                                    .hover((s) => s.bg(t.hover))
                                    .on_mouse_down("left", (_ev, cx) => {
                                      cx.stop_propagation();
                                      this.addProjectFolder(
                                        this.projFolderInput.value(),
                                        this.projRoleInput.value(),
                                        cx
                                      );
                                    })
                                    .child(svg(ICON.plus).size(11).text_color(t.accent))
                                    .child(div().text_size(11.5).font_weight(600).text_color(t.accent).child("Add Folder"))
                                )
                            )
                        )
                    )
                    .child(
                      v_flex()
                        .w_full()
                        .min_w(0)
                        .gap(6)
                        .child(div().text_size(12).font_weight(600).child("Project Instructions"))
                        .child(
                          div()
                            .h(110)
                            .rounded(8)
                            .border_1()
                            .border_color(t.border)
                            .bg(t.raised)
                            .p(8)
                            .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
                            .child(
                              Textarea.new(this.projInstrInput)
                                .size_full()
                                .text_size(11.5)
                                .text_color(t.foreground)
                            )
                        )
                    )
                    .child(
                      (() => {
                        const fieldBox = (label, inputState, hint = "") =>
                          v_flex()
                            .flex_1()
                            .min_w(0)
                            .gap(4)
                            .child(
                              div()
                                .text_size(10.5)
                                .font_weight(600)
                                .text_color(t.muted)
                                .child(label)
                            )
                            .child(
                              div()
                                .w_full()
                                .min_w(0)
                                .rounded(6)
                                .border_1()
                                .border_color(t.border)
                                .bg(t.background)
                                .px(8)
                                .py(4)
                                .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
                                .child(
                                  Input.new(inputState)
                                    .w_full()
                                    .text_size(11)
                                    .text_color(t.foreground)
                                )
                            )
                            .when(Boolean(hint), (e) =>
                              e.child(div().text_size(9.5).text_color(t.dim).child(hint))
                            );
                        const leadCliOptions = [
                          { key: "", label: "Default Agent" },
                          ...(this.allInstalledAgents ?? []).map((a) => ({
                            key: (a.run?.[0] ?? "").split("/").pop() || a.key || a.name,
                            label: a.name || a.key,
                          })),
                        ];
                        const curLeadCli = proj.defaultLeadCli || "";
                        const requireMainApproval = proj.requireApprovalForMain !== false;
                        return v_flex()
                          .w_full()
                          .min_w(0)
                          .gap(10)
                          .p(12)
                          .rounded(8)
                          .border_1()
                          .border_color(t.border)
                          .bg(t.raised)
                          .child(
                            v_flex()
                              .gap(2)
                              .child(div().text_size(12).font_weight(600).text_color(t.foreground).child("Orchestration Defaults"))
                              .child(
                                div()
                                  .text_size(10.5)
                                  .text_color(t.dim)
                                  .child("Per-project Lead/Worker CLI, worktree isolation, quality gate, integration branch, and safety limits.")
                              )
                          )
                          .child(
                            v_flex()
                              .gap(5)
                              .child(div().text_size(10.5).font_weight(600).text_color(t.muted).child("Default Lead CLI"))
                              .child(
                                h_flex()
                                  .w_full()
                                  .min_w(0)
                                  .gap(5)
                                  .flex_wrap()
                                  .children(
                                    leadCliOptions.map((opt) => {
                                      const active = curLeadCli === opt.key;
                                      return h_flex()
                                        .id(`proj-lead-cli-${opt.key || "default"}`)
                                        .h(24)
                                        .px(9)
                                        .rounded(5)
                                        .items_center()
                                        .cursor_pointer()
                                        .border_1()
                                        .border_color(active ? t.accent : t.border)
                                        .when(active, (el) => el.bg(t.accent + "22"))
                                        .hover((s) => s.bg(t.hover))
                                        .on_mouse_down("left", (_ev, cx) => {
                                          cx.stop_propagation();
                                          this.mutateProject(
                                            proj.id,
                                            (p) => {
                                              const next = { ...p };
                                              if (opt.key) next.defaultLeadCli = opt.key;
                                              else delete next.defaultLeadCli;
                                              return next;
                                            },
                                            cx,
                                          );
                                          cx.notify();
                                        })
                                        .child(
                                          div()
                                            .text_size(10.5)
                                            .font_weight(active ? 600 : 400)
                                            .text_color(active ? t.accent : t.muted)
                                            .child(opt.label)
                                        );
                                    })
                                  )
                              )
                          )
                          .child(
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .gap(8)
                              .child(fieldBox("Default Lead Model", this.projLeadModelInput))
                              .child(fieldBox("Default Worker Model", this.projWorkerModelInput))
                          )
                          .child(
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .gap(8)
                              .child(fieldBox("Default Quality Gate", this.projQualityGateInput))
                              .child(fieldBox("Integration Branch", this.projIntegrationBranchInput))
                          )
                          .child(
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .gap(8)
                              .child(fieldBox("Worktree Base Directory", this.projWorktreeBaseInput))
                              .child(fieldBox(".env Allowlist Patterns (comma-separated)", this.projEnvPatternsInput))
                          )
                          .child(
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .gap(8)
                              .child(fieldBox("Max Concurrent Workers", this.projMaxConcurrentInput, "Default: 4"))
                              .child(fieldBox("Stuck Timeout (min)", this.projStuckTimeoutInput, "Default: 15"))
                              .child(fieldBox("Worker Timeout (min)", this.projWorkerTimeoutInput, "Default: 60"))
                          )
                          .child(
                            h_flex()
                              .w_full()
                              .min_w(0)
                              .items_center()
                              .justify_between()
                              .pt(4)
                              .border_t(1)
                              .border_color(t.border)
                              .child(
                                v_flex()
                                  .gap(1)
                                  .child(
                                    div()
                                      .text_size(11)
                                      .font_weight(600)
                                      .text_color(t.foreground)
                                      .child("Require human approval before merging into main")
                                  )
                                  .child(
                                    div()
                                      .text_size(10)
                                      .text_color(t.dim)
                                      .child("Blocks direct merge-worker calls targeting main/master unless --approve-main is passed.")
                                  )
                              )
                              .child(
                                h_flex()
                                  .id("proj-require-main-approval")
                                  .flex_none()
                                  .h(24)
                                  .px(10)
                                  .rounded(5)
                                  .items_center()
                                  .cursor_pointer()
                                  .border_1()
                                  .border_color(requireMainApproval ? t.accent : t.border)
                                  .when(requireMainApproval, (el) => el.bg(t.accent + "22"))
                                  .hover((s) => s.bg(t.hover))
                                  .on_mouse_down("left", (_ev, cx) => {
                                    cx.stop_propagation();
                                    this.mutateProject(
                                      proj.id,
                                      (p) => ({ ...p, requireApprovalForMain: !requireMainApproval }),
                                      cx,
                                    );
                                    cx.notify();
                                  })
                                  .child(
                                    div()
                                      .text_size(10.5)
                                      .font_weight(600)
                                      .text_color(requireMainApproval ? t.accent : t.muted)
                                      .child(requireMainApproval ? "On" : "Off")
                                  )
                              )
                          );
                      })()
                    )
                    .child(
                      h_flex()
                        .gap(8)
                        .items_center()
                        .child(
                          h_flex()
                            .id("proj-copy-ctx")
                            .px(12)
                            .py(6)
                            .gap(6)
                            .rounded(6)
                            .items_center()
                            .cursor_pointer()
                            .border_1()
                            .border_color(t.accent)
                            .bg(t.selected)
                            .hover((s) => s.bg(t.hover))
                            .on_mouse_down("left", (_ev, cx) => {
                              cx.stop_propagation();
                              this.copyProjectContext(cx);
                            })
                            .child(svg(ICON.copy).size(12).text_color(t.accent))
                            .child(div().text_size(11.5).font_weight(600).text_color(t.foreground).child("Copy Initial Prompt"))
                        )
                    )
                    .when(Boolean(this.projSyncStatus), (e) =>
                      e.child(
                        div()
                          .text_size(11)
                          .text_color(t.muted)
                          .child(this.projSyncStatus)
                      )
                    )
                )
            );
          })
      )
      .child(
        h_flex()
          .h(36)
          .flex_none()
          .px(20)
          .items_center()
          .justify_between()
          .border_t(1)
          .border_color(t.border)
          .bg(t.chrome ?? t.raised)
          .child(
            div()
              .text_size(10.5)
              .text_color(t.dim)
              .child("All changes are saved automatically")
          )
          .child(
            h_flex()
              .gap(12)
              .items_center()
              .child(
                h_flex()
                  .gap(6)
                  .items_center()
                  .child(
                    div()
                      .px(6)
                      .py(1)
                      .rounded(4)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .text_size(10)
                      .text_color(t.muted)
                      .child("Ctrl+Tab")
                  )
                  .child(div().text_size(10.5).text_color(t.dim).child("Sections"))
              )
              .child(
                h_flex()
                  .gap(6)
                  .items_center()
                  .child(
                    div()
                      .px(6)
                      .py(1)
                      .rounded(4)
                      .border_1()
                      .border_color(t.border)
                      .bg(t.raised)
                      .text_size(10)
                      .text_color(t.muted)
                      .child("Esc")
                  )
                  .child(div().text_size(10.5).text_color(t.dim).child("Close"))
              )
          )
      );
  }
}
