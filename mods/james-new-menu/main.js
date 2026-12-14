import { View, div, svg, image } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { theme, spaces, panes, knownAgents, exec, run, openOverlay, closeOverlay, props, window, keys, shared, setShared, home, checking } from "herdr";
import { tr } from "./i18n.js";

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

function agentBin(agent) {
  return (agent?.run?.[0] ?? "").split("/").pop();
}

function supportsModelFlag(agent) {
  // OpenCode v2's interactive TUI has no -m/--model flag (it errors out);
  // models only apply to headless `opencode run`. Hide the picker for it.
  return MODEL_BINS.has(agentBin(agent)) && agentBin(agent) !== "opencode";
}

function withModelArg(argv, model) {
  if (!model || !argv?.length) return argv;
  const bin = (argv[0] ?? "").split("/").pop();
  if (bin === "opencode") return argv; // v2 TUI rejects -m at the top level
  const flag = bin === "codex" ? "-m" : "--model";
  return [...argv, flag, model];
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

export default class NewMenu extends View {
  init(_props, cx) {
    const p = props() ?? _props ?? {};
    this.projectId = p.projectId || null;
    this.targetSpaceId = p.spaceId || null;
    // Central mode (opened from the cockpit dock sparkles button only): pick
    // a harness + model, then launch in the local Central space. The normal
    // space "+" menu no longer carries a Central entry.
    this.central = !!p.central;
    this.leadMode = !!p.lead;
    this.leadOpenedDirectly = !!p.lead;
    const projects = shared("james.projects.v2")?.projects ?? [];
    const proj = this.projectId ? projects.find((x) => x.id === this.projectId) : null;
    const targetSpace = this.targetSpaceId
      ? spaces().find((s) => s.id === this.targetSpaceId)
      : spaces().find((s) => s.active);
    this.selectedFolder = proj?.folders?.[0]?.path || "";
    // Central is always local, regardless of the focused/active space.
    const machine = this.central ? undefined : proj ? (proj.machine ?? undefined) : targetSpace?.machine;
    const where = machine ?? "";
    this.agents = shared(KNOWN)?.[where] ?? [];
    this.useAutoPrompt = shared("james.autoPrompt") !== false;
    this.aiMemoryAvailable = !machine && shared("james.aiMemoryAvailable") === true;
    this.useAiMemory = this.aiMemoryAvailable && shared("james.useAiMemory") === true;
    this.selectedModels = {};
    this.launchPreset = "default";
    this.lastConv = null;
    this.lastResumeSpec = null;
    this.modelPickerAgent = null;
    this.loadingModels = false;
    this.machine = machine;
    this.handle = cx.focus_handle();
    this.handle.focus();
    if (!checking() && !machine && !this.central) {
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
        const checkScript =
          'CLEAN_PATH=$(printf "%s" "$PATH" | tr ":" "\\n" | grep -vE "mise/(shims|command-wrappers)" | tr "\\n" ":"); ' +
          "check_one() { " +
          '  bin="$1"; mdir="$2"; ' +
          '  if [ -e "$HOME/.local/share/mise/installs/$mdir/latest" ]; then printf "%s\\n" "$bin"; return; fi; ' +
          '  p=$(PATH="$CLEAN_PATH:$HOME/.local/bin:/usr/local/bin:/usr/bin:/usr/sbin:/sbin" command -v "$bin" 2>/dev/null || true); ' +
          '  if [ -n "$p" ] && ! { head -c 2 "$p" 2>/dev/null | grep -q "^#!" && grep -q "mise" "$p" 2>/dev/null; }; then ' +
          '    printf "%s\\n" "$bin"; ' +
          "  fi; " +
          "}; " +
          "check_one agy antigravity-cli; " +
          "check_one claude claude; " +
          "check_one codex codex; " +
          "check_one opencode opencode; " +
          "check_one pi pi; " +
          "check_one cursor-agent cursor-agent; " +
          "check_one kimi kimi-code; " +
          "check_one qwen qwen-code;";
        const [all, realRes] = await Promise.all([
          knownAgents({ on: machine }),
          machine ? Promise.resolve({ code: 1, stdout: "" }) : exec("sh", ["-c", checkScript]).catch(() => ({ code: 1, stdout: "" })),
        ]);
        const realBins = new Set((realRes.code === 0 ? realRes.stdout : "").split("\n").map(s => s.trim()).filter(Boolean));
        this.agents = (all ?? []).filter(a => {
          if (!a.installed) return false;
          if (realRes.code === 0) {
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
    if (this.leadMode && proj) {
      const configuredLabel = proj.defaultLeadCli || proj.defaultLeadModel
        ? `Project Default (${[proj.defaultLeadCli || defaultAgent?.name || "default", proj.defaultLeadModel].filter(Boolean).join(" · ")})`
        : "Project Default";
      const rows = installedAll;
      return v_flex()
        .min_h(0)
        .w_full()
        .h(Math.min(460, 110 + Math.max(2, rows.length + 1) * 31))
        .bg(t.popover)
        .p(5)
        .text_size(12.8)
        .id("new-menu-lead-picker")
        .track_focus(this.handle)
        .child(
          h_flex()
            .px(6)
            .py(6)
            .gap(8)
            .items_center()
            .when(!this.leadOpenedDirectly, (el) =>
              el.child(
                h_flex()
                  .id("lead-picker-back")
                  .px(7)
                  .py(2)
                  .rounded(4)
                  .cursor_pointer()
                  .border_1()
                  .border_color(t.border)
                  .hover((s) => s.bg(t.hover))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.leadMode = false;
                    cx.notify();
                  })
                  .child(div().text_size(11).text_color(t.muted).child("← Back")),
              ),
            )
            .child(div().flex_1().min_w(0).truncate().font_semibold().text_size(12).child(`Project Lead · ${proj.name}`)),
        )
        .child(div().h(1).mx(4).mb(4).bg(t.border))
        .child(
          this.row(
            "lead-project-default",
            svg("mods/better-sidebar/icons/layers.svg").size(14).flex_none().text_color(t.accent),
            configuredLabel,
            () => {
              setShared("james.projectLaunchReq", {
                projectId: proj.id,
                mode: "lead",
                at: Date.now(),
              });
            },
          ),
        )
        .child(
          v_flex()
            .flex_1()
            .min_h(0)
            .overflow_y_scrollbar()
            .children(
              rows.map((a) =>
                h_flex()
                  .id(`lead-agent-${a.key}`)
                  .h(31)
                  .px(9)
                  .gap(10)
                  .rounded(7)
                  .items_center()
                  .cursor_pointer()
                  .hover((s) => s.bg(t.selected))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    if (supportsModelFlag(a)) {
                      this.leadPickForLaunch = true;
                      this.openModelPicker(a, cx);
                    } else {
                      setShared("james.projectLaunchReq", {
                        projectId: proj.id,
                        mode: "lead",
                        cli: agentBin(a),
                        model: "__default__",
                        at: Date.now(),
                      });
                      closeOverlay(props().overlay);
                    }
                  })
                  .child(
                    a.tint
                      ? svg(a.icon).size(14).flex_none().text_color(t.accent)
                      : image(a.icon).w(14).h(14).flex_none(),
                  )
                  .child(div().flex_1().min_w(0).truncate().child(a.name))
                  .when(supportsModelFlag(a), (el) =>
                    el.child(div().text_size(10.5).text_color(t.dim).child("Choose model →")),
                  ),
              ),
            ),
        );
    }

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

  launchInProject(proj, mode, agent = null) {
    const model = agent ? this.selectedModels[agent.key] || "" : "";
    const withModel = agent ? withModelArg(agent.run, model) : null;
    const baseArgv = withModel ? withPresetArgs(withModel, this.launchPreset) : null;
    const argv = baseArgv && this.useAiMemory && this.aiMemoryAvailable ? ["ai-memory", "run", ...baseArgv] : baseArgv;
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

  resumeLastConversation(space, proj = null) {
    if (!this.lastConv || !this.lastResumeSpec?.argv?.length) return;
    const baseArgv = withPresetArgs(this.lastResumeSpec.argv, this.launchPreset);
    const argv = this.useAiMemory && this.aiMemoryAvailable ? ["ai-memory", "run", ...baseArgv] : baseArgv;
    const label = this.lastConv.title ? `Resume: ${this.lastConv.title.slice(0, 24)}` : "Resume session";
    if (this.leadMode && proj) {
      const configuredLabel = proj.defaultLeadCli || proj.defaultLeadModel
        ? `Project Default (${[proj.defaultLeadCli || defaultAgent?.name || "default", proj.defaultLeadModel].filter(Boolean).join(" · ")})`
        : "Project Default";
      const rows = installedAll;
      return v_flex()
        .min_h(0)
        .w_full()
        .h(Math.min(460, 110 + Math.max(2, rows.length + 1) * 31))
        .bg(t.popover)
        .p(5)
        .text_size(12.8)
        .id("new-menu-lead-picker")
        .track_focus(this.handle)
        .child(
          h_flex()
            .px(6)
            .py(6)
            .gap(8)
            .items_center()
            .when(!this.leadOpenedDirectly, (el) =>
              el.child(
                h_flex()
                  .id("lead-picker-back")
                  .px(7)
                  .py(2)
                  .rounded(4)
                  .cursor_pointer()
                  .border_1()
                  .border_color(t.border)
                  .hover((s) => s.bg(t.hover))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.leadMode = false;
                    cx.notify();
                  })
                  .child(div().text_size(11).text_color(t.muted).child("← Back")),
              ),
            )
            .child(div().flex_1().min_w(0).truncate().font_semibold().text_size(12).child(`Project Lead · ${proj.name}`)),
        )
        .child(div().h(1).mx(4).mb(4).bg(t.border))
        .child(
          this.row(
            "lead-project-default",
            svg("mods/better-sidebar/icons/layers.svg").size(14).flex_none().text_color(t.accent),
            configuredLabel,
            () => {
              setShared("james.projectLaunchReq", {
                projectId: proj.id,
                mode: "lead",
                at: Date.now(),
              });
            },
          ),
        )
        .child(
          v_flex()
            .flex_1()
            .min_h(0)
            .overflow_y_scrollbar()
            .children(
              rows.map((a) =>
                h_flex()
                  .id(`lead-agent-${a.key}`)
                  .h(31)
                  .px(9)
                  .gap(10)
                  .rounded(7)
                  .items_center()
                  .cursor_pointer()
                  .hover((s) => s.bg(t.selected))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    if (supportsModelFlag(a)) {
                      this.leadPickForLaunch = true;
                      this.openModelPicker(a, cx);
                    } else {
                      setShared("james.projectLaunchReq", {
                        projectId: proj.id,
                        mode: "lead",
                        cli: agentBin(a),
                        model: "__default__",
                        at: Date.now(),
                      });
                      closeOverlay(props().overlay);
                    }
                  })
                  .child(
                    a.tint
                      ? svg(a.icon).size(14).flex_none().text_color(t.accent)
                      : image(a.icon).w(14).h(14).flex_none(),
                  )
                  .child(div().flex_1().min_w(0).truncate().child(a.name))
                  .when(supportsModelFlag(a), (el) =>
                    el.child(div().text_size(10.5).text_color(t.dim).child("Choose model →")),
                  ),
              ),
            ),
        );
    }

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
    if (space?.id) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.select", { id: space.id });
    }
    run("tab.new", {
      name: label,
      space: space?.id,
      argv,
    });
  }

  launchAgent(agent, space, central = false) {
    const task = this.buildAgentTask(space, central);
    const bin = agentBin(agent);
    const isAgy = bin === "agy";
    const isOpencode = bin === "opencode";
    const baseArgv = withPresetArgs(withModelArg(agent.run, this.selectedModels[agent.key] || ""), this.launchPreset);
    // agy takes the initial prompt via -i; OpenCode v2 requires -p (its positional is a directory).
    const withTaskArgv = task && isAgy ? [...baseArgv, "-i", task] : task && isOpencode ? [...baseArgv, "-p", task] : baseArgv;
    const finalArgv = !central && this.useAiMemory && this.aiMemoryAvailable ? ["ai-memory", "run", ...withTaskArgv] : withTaskArgv;
    const finalTask = task && !isAgy && !isOpencode ? task : undefined;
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
      if (existing) run("space.select", { id: existing.id });
      // No Central space yet: create it explicitly on THIS machine first —
      // a bare tab.new would start a space inheriting the focused machine.
      if (!existing) run("space.new", { folder: centralDir, name: "Central", machine: "" });
      run("tab.new", {
        name: "Central Agent",
        ...(existing ? { space: existing.id } : {}),
        argv: wrappedArgv,
        ...(finalTask ? { task: finalTask } : {}),
      });
      return;
    }
    if (space?.id) {
      run("layout.select", { stack: "center-stage", child: "work" });
      run("space.select", { id: space.id });
    }
    run("tab.new", {
      name: agent.name,
      space: space?.id,
      argv: finalArgv,
      ...(finalTask ? { task: finalTask } : {}),
    });
  }

  openModelPicker(agent, cx) {
    this.modelPickerAgent = agent;
    const bin = agentBin(agent);
    const cacheKey = `james-new-menu.models.${this.machine ?? "local"}.${bin}`;
    if (!shared(cacheKey)) {
      this.loadingModels = true;
      cx.spawn(async (spawnCx) => {
        try {
          const harnessId = !this.machine ? BIN_TO_HARNESS[bin] : null;
          if (harnessId) {
            const jhRes = await exec(JH_BIN(), ["--agent", "harness", "models", "--harness", harnessId]).catch(() => null);
            if (jhRes?.code === 0 && jhRes.stdout) {
              const parsed = JSON.parse(jhRes.stdout);
              const items = parsed?.data?.models;
              if (Array.isArray(items) && items.length > 0) {
                const list = items.map((m) => m.id || m.label).filter(Boolean);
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
            cmd = pathPrefix + '{ agy models 2>/dev/null | awk -F"\\t" "NF>=2 {print \\$2}"; jq -r ".model // empty" "$HOME/.gemini/antigravity-cli/settings.json" 2>/dev/null; } | awk "NF && !seen[\\$0]++"';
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
            const list = (res.code === 0 ? res.stdout : "")
              .split("\n")
              .map((s) => s.trim())
              .filter(Boolean);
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
    const label = picked ? (picked.length > 18 ? picked.slice(0, 17) + "…" : picked) : "Choose model →";
    return h_flex()
      .id(`pick-model-${agent.key}${idSuffix ? `-${idSuffix}` : ""}`)
      .px(6)
      .py(1)
      .rounded(4)
      .cursor_pointer()
      .when(Boolean(picked), (el) => el.border_1().border_color(t.accent).bg(t.accent + "22"))
      .hover((s) => s.bg(t.hover))
      .tooltip(picked ? `Model: ${picked}` : "Choose model")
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
      () => this.resumeLastConversation(space, proj),
      "",
      true,
      badge,
    );
  }

  renderModelPicker() {
    const t = theme();
    const agent = this.modelPickerAgent;
    const bin = agentBin(agent);
    const cacheKey = `james-new-menu.models.${this.machine ?? "local"}.${bin}`;
    const models = shared(cacheKey) ?? [];
    const current = this.selectedModels[agent.key] || "";
    return v_flex()
      .min_h(0)
      .w_full()
      .h(Math.min(440, 110 + Math.max(2, models.length + 1) * 31))
      .bg(t.popover)
      .p(5)
      .text_size(12.8)
      .id("new-menu-model-picker")
      .track_focus(this.handle)
      .child(
        h_flex()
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
                this.leadPickForLaunch = false;
                cx.notify();
              })
              .child(div().text_size(11).text_color(t.muted).child("← Back")),
          )
          .child(div().flex_1().min_w(0).truncate().font_semibold().text_size(12).child(this.leadPickForLaunch ? `Lead Model · ${agent.name}` : `Model for ${agent.name}`)),
      )
      .child(div().h(1).mx(4).mb(4).bg(t.border))
      .child(
        h_flex()
          .id("model-opt-default")
          .h(31)
          .px(9)
          .gap(8)
          .rounded(7)
          .items_center()
          .cursor_pointer()
          .hover((s) => s.bg(t.selected))
          .on_mouse_down("left", (_ev, cx) => {
            cx.stop_propagation();
            if (this.leadPickForLaunch && this.projectId) {
              setShared("james.projectLaunchReq", {
                projectId: this.projectId,
                mode: "lead",
                cli: agentBin(agent),
                model: "__default__",
                at: Date.now(),
              });
              closeOverlay(props().overlay);
              return;
            }
            delete this.selectedModels[agent.key];
            this.modelPickerAgent = null;
            cx.notify();
          })
          .child(div().flex_1().min_w(0).truncate().text_color(!current ? t.accent : t.foreground).child("Default (agent config)"))
          .when(!current, (el) => el.child(div().text_size(11).text_color(t.accent).child("✓"))),
      )
      .child(
        v_flex()
          .flex_1()
          .min_h(0)
          .overflow_y_scrollbar()
          .when(this.loadingModels && models.length === 0, (el) =>
            el.child(div().px(9).py(8).text_size(11.5).text_color(t.dim).child("Loading models…")),
          )
          .when(!this.loadingModels && models.length === 0, (el) =>
            el.child(div().px(9).py(8).text_size(11.5).text_color(t.dim).child("No models discovered")),
          )
          .children(
            models.map((m, i) => {
              const picked = current === m;
              return h_flex()
                .id(`model-opt-${i}`)
                .h(31)
                .px(9)
                .gap(8)
                .rounded(7)
                .items_center()
                .cursor_pointer()
                .hover((s) => s.bg(t.selected))
                .on_mouse_down("left", (_ev, cx) => {
                  cx.stop_propagation();
                  if (this.leadPickForLaunch && this.projectId) {
                    setShared("james.projectLaunchReq", {
                      projectId: this.projectId,
                      mode: "lead",
                      cli: agentBin(agent),
                      model: m,
                      at: Date.now(),
                    });
                    closeOverlay(props().overlay);
                    return;
                  }
                  this.selectedModels[agent.key] = m;
                  this.modelPickerAgent = null;
                  cx.notify();
                })
                .child(div().flex_1().min_w(0).truncate().text_color(picked ? t.accent : t.foreground).child(m))
                .when(picked, (el) => el.child(div().text_size(11).text_color(t.accent).child("✓")));
            }),
          ),
      );
  }

  row(id, icon, name, action, hint = "", enabled = true, extra = null) {
    const t = theme();
    return h_flex().id(id).h(31).px(9).gap(10).rounded(7).items_center().flex_none()
      .text_color(enabled ? t.foreground : t.dim).when(enabled, el => el.hover(s => s.bg(t.selected)))
      .on_click(() => { if (enabled) { closeOverlay(props().overlay); action(); } })
      .child(icon)
      .child(div().flex_1().min_w(0).truncate().child(name))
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

    if (this.leadMode && proj) {
      const configuredLabel = proj.defaultLeadCli || proj.defaultLeadModel
        ? `Project Default (${[proj.defaultLeadCli || defaultAgent?.name || "default", proj.defaultLeadModel].filter(Boolean).join(" · ")})`
        : "Project Default";
      const rows = installedAll;
      return v_flex()
        .min_h(0)
        .w_full()
        .h(Math.min(460, 110 + Math.max(2, rows.length + 1) * 31))
        .bg(t.popover)
        .p(5)
        .text_size(12.8)
        .id("new-menu-lead-picker")
        .track_focus(this.handle)
        .child(
          h_flex()
            .px(6)
            .py(6)
            .gap(8)
            .items_center()
            .when(!this.leadOpenedDirectly, (el) =>
              el.child(
                h_flex()
                  .id("lead-picker-back")
                  .px(7)
                  .py(2)
                  .rounded(4)
                  .cursor_pointer()
                  .border_1()
                  .border_color(t.border)
                  .hover((s) => s.bg(t.hover))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    this.leadMode = false;
                    cx.notify();
                  })
                  .child(div().text_size(11).text_color(t.muted).child("← Back")),
              ),
            )
            .child(div().flex_1().min_w(0).truncate().font_semibold().text_size(12).child(`Project Lead · ${proj.name}`)),
        )
        .child(div().h(1).mx(4).mb(4).bg(t.border))
        .child(
          this.row(
            "lead-project-default",
            svg("mods/better-sidebar/icons/layers.svg").size(14).flex_none().text_color(t.accent),
            configuredLabel,
            () => {
              setShared("james.projectLaunchReq", {
                projectId: proj.id,
                mode: "lead",
                at: Date.now(),
              });
            },
          ),
        )
        .child(
          v_flex()
            .flex_1()
            .min_h(0)
            .overflow_y_scrollbar()
            .children(
              rows.map((a) =>
                h_flex()
                  .id(`lead-agent-${a.key}`)
                  .h(31)
                  .px(9)
                  .gap(10)
                  .rounded(7)
                  .items_center()
                  .cursor_pointer()
                  .hover((s) => s.bg(t.selected))
                  .on_mouse_down("left", (_ev, cx) => {
                    cx.stop_propagation();
                    if (supportsModelFlag(a)) {
                      this.leadPickForLaunch = true;
                      this.openModelPicker(a, cx);
                    } else {
                      setShared("james.projectLaunchReq", {
                        projectId: proj.id,
                        mode: "lead",
                        cli: agentBin(a),
                        model: "__default__",
                        at: Date.now(),
                      });
                      closeOverlay(props().overlay);
                    }
                  })
                  .child(
                    a.tint
                      ? svg(a.icon).size(14).flex_none().text_color(t.accent)
                      : image(a.icon).w(14).h(14).flex_none(),
                  )
                  .child(div().flex_1().min_w(0).truncate().child(a.name))
                  .when(supportsModelFlag(a), (el) =>
                    el.child(div().text_size(10.5).text_color(t.dim).child("Choose model →")),
                  ),
              ),
            ),
        );
    }

    if (proj) {
      const folders = proj.folders ?? [];
      const folderBarH = folders.length > 0 ? 44 : 0;
      const extraH = defaultAgent ? 40 : 0;
      return v_flex()
        .min_h(0)
        .w_full()
        .h(Math.min(540, 130 + folderBarH + extraH + Math.max(1, choices.length + (this.failed ? 1 : 0)) * 31))
        .bg(t.popover)
        .p(5)
        .text_size(12.8)
        .id("new-menu-project")
        .track_focus(this.handle)
        .child(
          h_flex()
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
        .when(folders.length > 0, (el) =>
          el.child(
            h_flex()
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
        .child(div().h(1).mx(4).mb(4).bg(t.border))
        .when(Boolean(this.lastConv && this.lastResumeSpec?.argv?.length), (el) =>
          el.child(this.resumeLastRow(space, proj)),
        )
        .child(
          h_flex()
            .id("proj-lead")
            .h(31)
            .px(9)
            .gap(10)
            .rounded(7)
            .items_center()
            .cursor_pointer()
            .hover((s) => s.bg(t.selected))
            .on_mouse_down("left", (_ev, cx) => {
              cx.stop_propagation();
              this.leadMode = true;
              cx.notify();
            })
            .child(svg("mods/better-sidebar/icons/layers.svg").size(14).flex_none().text_color(t.accent))
            .child(div().flex_1().min_w(0).truncate().child("Launch Project Lead"))
            .child(div().text_size(10.5).text_color(t.dim).child("Choose model →")),
        )
        .child(
          this.row(
            "proj-term",
            svg("icons/shell.svg").size(14),
            "New Space (Terminal only)",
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
              `New Space + ${defaultAgent.name} (Default)`,
              () => this.launchInProject(proj, "agent", defaultAgent),
              "",
              true,
              this.modelBadge(defaultAgent),
            ),
          ),
        )
        .child(div().px(9).pt(6).pb(3).text_size(11).text_color(t.dim).child("Or start with another agent"))
        .child(
          v_flex()
            .flex_1()
            .min_h(0)
            .overflow_y_scrollbar()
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

    const resumeH = this.lastConv && this.lastResumeSpec?.argv?.length ? 32 : 0;
    const extraH = (defaultAgent ? 78 : 0) + 28 + resumeH;
    // Central mode (dock sparkles button): every pick launches the Central
    // Agent in the local Central space with the chosen harness + model.
    const central = !!this.central;
    const centralDir = `${home()}/.local/share/james-herdr`;
    const centralSpace = central
      ? spaces().find((s) => s.name === "Central" || (s.folder ?? "").replace(/\/+$/, "") === centralDir)
      : null;
    const centralOpenTab =
      centralSpace?.tabs?.find((tb) => tb.name === "Central Agent" && !tb.settled) ?? null;
    const launchTarget = (agent) => this.launchAgent(agent, central ? null : space, central);
    const centralH = central ? 62 + (centralOpenTab ? 31 : 0) : 0;
    return v_flex().min_h(0).w_full().h(Math.min(600, 178 + centralH + extraH + Math.max(1, choices.length + (this.failed ? 1 : 0)) * 31)).bg(t.popover).p(5).text_size(12.8)
      .id("new-menu").track_focus(this.handle)
      .on_key_down((e) => {
        if (e.modifiers.control || e.modifiers.platform || e.modifiers.alt) return;
        const ordered = defaultAgent ? [defaultAgent, ...installed] : installed;
        const agent = /^[1-9]$/.test(e.key) ? ordered[Number(e.key) - 1] : null;
        if (!agent) return;
        closeOverlay(props().overlay);
        launchTarget(agent);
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
      .when(Boolean(!central), (el) => el.child(this.row("terminal", svg("icons/shell.svg").size(14), tr("menu.terminal"), () => {
        if (space?.id) {
          run("layout.select", { stack: "center-stage", child: "work" });
          run("space.select", { id: space.id });
        }
        run("tab.new", { space: space?.id });
      }, shortcut("tab.new"))))
      .when(choices.length > 0 || this.failed || this.agents.length === 0, el => el
        .child(
          h_flex()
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
                      const text = this.buildAgentTask(central ? null : space, central, true);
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
        .child(v_flex().flex_1().min_h(0).overflow_y_scrollbar()
          .children(choices.map((a, i) => {
            const num = defaultAgent ? i + 2 : i + 1;
            return this.row(a.key, a.tint ? svg(a.icon).size(14).flex_none().text_color(t.foreground) : image(a.icon).w(14).h(14).flex_none(), a.name,
              () => launchTarget(a), a.installed ? (num <= 9 ? String(num) : "") : tr("menu.not_installed"), a.installed, this.modelBadge(a));
          }))
          .when(this.failed || this.agents.length === 0, el => el.child(div().px(9).py(6).text_color(t.dim).child(this.failed ? tr("menu.check_failed") : tr("menu.checking_agents"))))))
      .when(Boolean(!central), (el) => el
        .child(div().h(1).mx(4).my(5).bg(t.border))
        .child(this.row("space", div().w(14).child("+"), tr("menu.new_space"), () => run("space.new", { folder: home(), machine: "" }), shortcut("space.new")))
        .child(this.row("worktree", svg("mods/workspace-chrome/branch.svg").size(14), tr("menu.new_worktree"), () => openOverlay({ mod: "worktree", kind: "dialog", width: 460, height: 280, props: { space: space?.id, folder: panes().find(p => p.focused)?.cwd, action: "new" } }), "", Boolean(space)))
        .child(this.row("worktree-open", svg("mods/workspace-chrome/branch.svg").size(14), tr("menu.open_worktree"), () => openOverlay({ mod: "worktree", kind: "dialog", width: 560, height: 480, props: { space: space?.id, folder: panes().find(p => p.focused)?.cwd, action: "open" } }), "", Boolean(space))));
  }
}
