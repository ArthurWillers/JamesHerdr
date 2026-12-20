// Terminal link handler for layouts with `"link_handlers": ["better-files"]`.
// Opens Ctrl+Click file paths (with optional :line) in better-files, and warns on
// remote localhost URLs where no SSH port forwarding infrastructure exists.
import { home, notify, panes, run, setShared, shared, spaces } from "herdr";
import { baseName } from "./files/model.js";
import { parseLocalhostUrl, resolveFileLink } from "./files/link.js";

const VIEWERS = "better-files.viewers";
const OPENING_MS = 1500;

function viewerIsLive(entry) {
  return entry?.tab
    ? panes().some((p) => p.tab === entry.tab && p.mod === "better-files")
    : Date.now() - (entry?.at ?? 0) < OPENING_MS;
}

export function handleLink(click) {
  const link = click?.link;
  const source = click?.source ?? {};
  if (!link) return "pass";

  if (link.kind === "url") {
    const local = parseLocalhostUrl(link.url);
    if (!local) return "pass";
    if (source.machine) {
      notify({
        title: "Remote localhost link",
        body: `SSH port forwarding is not configured for ${source.machine} (port ${local.port}).`,
      });
      return "handled";
    }
    return "pass";
  }

  if (link.kind === "file") {
    const resolved = resolveFileLink(link, source, home());
    if (!resolved) return "pass";
    const space = source.space || spaces().find((s) => s.active)?.id;
    if (!space) return "pass";

    const file = { path: resolved.path, root: resolved.root, on: resolved.on };
    const lineAt = resolved.line ? Date.now() : 0;
    const entries = shared(VIEWERS) ?? {};
    const where = new Map(spaces().flatMap((s) => (s.tabs ?? []).map((t) => [t.id, s.id])));
    const live = Object.entries(entries).filter(([, entry]) => {
      if (!entry || entry.space !== space || !viewerIsLive(entry)) return false;
      return !entry.tab || (where.get(entry.tab) ?? entry.space) === entry.space;
    });

    const open = live.find(([, entry]) => entry.file?.path === file.path);
    if (open) {
      const [id, entry] = open;
      setShared(VIEWERS, {
        ...entries,
        [id]: { ...entry, file, line: resolved.line, column: resolved.column, lineAt },
      });
      if (entry.tab) run("tab.select", { id: entry.tab });
      return "handled";
    }

    const preview = live.find(([, entry]) => entry.preview);
    if (preview) {
      const [id, entry] = preview;
      setShared(VIEWERS, {
        ...entries,
        [id]: { ...entry, file, line: resolved.line, column: resolved.column, lineAt },
      });
      if (entry.tab) {
        run("tab.rename", { id: entry.tab, name: baseName(file.path) });
        run("tab.select", { id: entry.tab });
      }
      return "handled";
    }

    const id = `v${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
    const others = panes()
      .filter((p) => p.mod === "better-files")
      .map((p) => p.tab);
    setShared(VIEWERS, {
      ...entries,
      [id]: {
        space,
        file,
        preview: true,
        line: resolved.line,
        column: resolved.column,
        lineAt,
        tab: null,
        others,
        at: Date.now(),
      },
    });
    run("tab.new", {
      space,
      name: baseName(file.path),
      mod: "better-files",
      props: {
        mode: "viewer",
        viewer: id,
        space,
        file,
        line: resolved.line,
        column: resolved.column,
        lineAt,
      },
    });
    return "handled";
  }

  return "pass";
}
