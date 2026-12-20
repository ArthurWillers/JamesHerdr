import { exec, home } from "herdr";

const JH_BIN = () => `${home()}/.local/bin/james-herdr`;

// Shared helper: every mod delegates agent flags, prompt mode, ai-memory wrapping,
// and mise-free binary resolution to `jh --agent harness launch-spec`.
export async function fetchLaunchSpec({
  harness,
  baseBin,
  model,
  mode = "interactive",
  cwd,
  prompt,
  aiMemory,
  wrapOnly,
  extraArgs,
} = {}) {
  const args = ["--agent", "harness", "launch-spec"];
  if (harness) args.push("--harness", harness);
  if (baseBin) args.push("--base-bin", baseBin);
  if (model) args.push("--model", model);
  if (mode) args.push("--mode", mode);
  if (cwd) args.push("--cwd", cwd);
  if (prompt) args.push("--prompt", prompt);
  if (aiMemory === true) args.push("--ai-memory");
  else if (aiMemory === false) args.push("--no-ai-memory");
  if (wrapOnly) args.push("--wrap-only");
  if (Array.isArray(extraArgs)) {
    for (const f of extraArgs) args.push("--flag", f);
  }
  const res = await exec(JH_BIN(), args).catch(() => null);
  if (!res || res.code !== 0 || !res.stdout) return null;
  try {
    const parsed = JSON.parse(res.stdout);
    return parsed?.ok ? parsed.data : null;
  } catch {
    return null;
  }
}
