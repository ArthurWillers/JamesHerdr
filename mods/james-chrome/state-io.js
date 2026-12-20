import { exec, readTextFile } from "herdr";

// Herdr's QuickJS mod runtime has no native flock(2).
// Concurrency safety with the Go CLI (`jh`) relies on:
// 1. Atomic write-to-temp + rename (`mv -f`) in the same directory so readers never see truncated JSON.
// 2. Tolerant reads (`readJsonSafe`) that return the last good in-memory state on parse error
//    so a corrupted/transient file is never overwritten with empty state.
// On the Go side, shared state JSON files are serialized with `withFileLock` (`flock`).

const lastGoodJson = new Map();

export async function writeJsonAtomic(path, obj) {
  const payload = JSON.stringify(obj, null, 2);
  const res = await exec("sh", [
    "-c",
    'dir=$(dirname "$1") && mkdir -p "$dir" && tmp="$1.tmp.$$" && printf %s "$2" > "$tmp" && mv -f "$tmp" "$1" || { rm -f "$tmp"; exit 1; }',
    "state-io",
    path,
    payload,
  ]);
  if (res.code !== 0) {
    throw new Error(`writeJsonAtomic failed for ${path}: ${res.stderr || res.code}`);
  }
  lastGoodJson.set(path, obj);
}

export async function readJsonSafe(path, fallback = null) {
  try {
    const raw = await readTextFile(path);
    if (!raw || !raw.trim()) {
      return lastGoodJson.has(path) ? lastGoodJson.get(path) : fallback;
    }
    const parsed = JSON.parse(raw);
    if (parsed !== null && typeof parsed === "object") {
      lastGoodJson.set(path, parsed);
      return parsed;
    }
  } catch (e) {
    console.warn(`[state-io] failed to read/parse ${path}: ${e?.message ?? e}`);
  }
  return lastGoodJson.has(path) ? lastGoodJson.get(path) : fallback;
}
