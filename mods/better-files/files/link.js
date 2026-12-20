// Pure link parsing helpers for Herdr terminal link clicks (no runtime imports).

const LOCALHOST_RE = /^https?:\/\/(?:localhost|127\.0\.0\.1|\[::1\]):(\d+)(?:\/|$|\?|#)/i;

export function parseLocalhostUrl(url) {
  if (typeof url !== "string") return null;
  const m = LOCALHOST_RE.exec(url.trim());
  if (!m) return null;
  const port = Number(m[1]);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
  return { port, url: url.trim() };
}

export function normalizePosixPath(p) {
  const parts = String(p || "").split("/");
  const out = [];
  for (const part of parts) {
    if (!part || part === ".") continue;
    if (part === "..") {
      if (out.length > 0) out.pop();
    } else {
      out.push(part);
    }
  }
  return "/" + out.join("/");
}

export function resolveFileLink(link, source, homeDir = "") {
  if (!link || link.kind !== "file") return null;
  let rawPath = typeof link.path === "string" && link.path ? link.path : "";
  let line = Number.isInteger(link.line) && link.line > 0 ? link.line : null;
  let column = Number.isInteger(link.column) && link.column > 0 ? link.column : null;

  if (!rawPath && typeof link.raw === "string") {
    const m = /^(.+?):(\d+)(?::(\d+))?$/.exec(link.raw.trim());
    if (m) {
      rawPath = m[1];
      if (!line) line = Number(m[2]) || null;
      if (!column && m[3]) column = Number(m[3]) || null;
    } else {
      rawPath = link.raw.trim();
    }
  }
  if (!rawPath) return null;

  let absPath = rawPath;
  if (rawPath.startsWith("~/") && homeDir) {
    absPath = `${homeDir.replace(/\/+$/, "")}/${rawPath.slice(2)}`;
  } else if (!rawPath.startsWith("/")) {
    const cwd = source?.cwd;
    if (!cwd) return null;
    absPath = `${cwd.replace(/\/+$/, "")}/${rawPath}`;
  }
  absPath = normalizePosixPath(absPath);

  const cwdNorm = source?.cwd ? normalizePosixPath(source.cwd) : "";
  const root =
    cwdNorm && (absPath === cwdNorm || absPath.startsWith(`${cwdNorm}/`))
      ? cwdNorm
      : absPath.slice(0, absPath.lastIndexOf("/")) || "/";

  return {
    path: absPath,
    root,
    line,
    column,
    on: source?.machine ?? null,
  };
}
