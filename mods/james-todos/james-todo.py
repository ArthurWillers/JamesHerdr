#!/usr/bin/env python3
"""CLI for JamesHerdr To-dos (~/.local/share/james-herdr/todos.json).

Allows any terminal or CLI agent (agy, claude, codex, opencode, etc.)
to list, add, complete, reopen, annotate, and remove to-dos synced live
with the Herdr `james-todos` and `james-dashboard` panels.
"""

import argparse
import json
import os
import random
import string
import subprocess
import sys
import time
from pathlib import Path

STORE_PATH = Path.home() / ".local" / "share" / "james-herdr" / "todos.json"
GLOBAL_KEY = "__global__"
VALID_PRIOS = ("high", "medium", "low")


def load_store() -> dict:
    if not STORE_PATH.exists():
        return {}
    try:
        data = json.loads(STORE_PATH.read_text(encoding="utf-8"))
        return data if isinstance(data, dict) else {}
    except Exception:
        return {}


def save_store(data: dict) -> None:
    STORE_PATH.parent.mkdir(parents=True, exist_ok=True)
    tmp = STORE_PATH.with_suffix(".json.tmp")
    tmp.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    os.replace(tmp, STORE_PATH)


def detect_bucket(general: bool, space: str | None) -> str:
    if general:
        return GLOBAL_KEY
    if space:
        return os.path.abspath(os.path.expanduser(space))
    cwd = os.getcwd()
    try:
        res = subprocess.run(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=cwd,
            capture_output=True,
            text=True,
            timeout=2,
        )
        if res.returncode == 0 and res.stdout.strip():
            return res.stdout.strip()
    except Exception:
        pass
    return cwd


def new_id() -> str:
    return "".join(random.choices(string.ascii_lowercase + string.digits, k=8))


def find_item(items: list[dict], query: str) -> tuple[int, dict | None, str | None]:
    q = query.strip()
    if not q:
        return -1, None, "Empty query"
    for i, item in enumerate(items):
        if item.get("id") == q:
            return i, item, None
    prefix_matches = [(i, it) for i, it in enumerate(items) if str(it.get("id", "")).startswith(q)]
    if len(prefix_matches) == 1:
        return prefix_matches[0][0], prefix_matches[0][1], None
    if len(prefix_matches) > 1:
        return -1, None, f"Ambiguous id prefix '{q}'"
    low = q.lower()
    text_matches = [(i, it) for i, it in enumerate(items) if low in str(it.get("text", "")).lower()]
    if len(text_matches) == 1:
        return text_matches[0][0], text_matches[0][1], None
    if len(text_matches) > 1:
        return -1, None, f"Multiple to-dos match '{q}'; pass an id prefix"
    return -1, None, f"No to-do matching '{q}'"


def format_item(item: dict) -> str:
    mark = "x" if item.get("done") else " "
    prio = item.get("priority", "medium")
    short_id = str(item.get("id", ""))[:8]
    line = f"[{mark}] {short_id} ({prio}) {item.get('text', '')}"
    note = (item.get("note") or "").strip()
    if note:
        first_note = note.splitlines()[0][:80]
        line += f"\n    note: {first_note}"
    return line


def cmd_list(args: argparse.Namespace) -> int:
    data = load_store()
    if args.all:
        buckets = list(data.keys())
    else:
        buckets = [detect_bucket(args.general, args.space)]

    out = {}
    for b in buckets:
        items = data.get(b, [])
        if args.pending:
            items = [x for x in items if not x.get("done")]
        elif args.done:
            items = [x for x in items if x.get("done")]
        out[b] = items

    if args.json:
        print(json.dumps(out, indent=2, ensure_ascii=False))
        return 0

    any_printed = False
    for b, items in out.items():
        if not items and args.all:
            continue
        label = "General" if b == GLOBAL_KEY else b
        print(f"== {label} ({len(items)}) ==")
        if not items:
            print("  (empty)")
        for it in items:
            print("  " + format_item(it).replace("\n", "\n  "))
        any_printed = True
    if not any_printed:
        print("(no to-dos)")
    return 0


def cmd_add(args: argparse.Namespace) -> int:
    text = " ".join(args.text).strip()
    if not text:
        print("Error: to-do text cannot be empty", file=sys.stderr)
        return 1
    data = load_store()
    bucket = detect_bucket(args.general, args.space)
    items = list(data.get(bucket, []))
    item = {
        "id": new_id(),
        "text": text,
        "note": (args.note or "").strip(),
        "priority": args.prio,
        "done": False,
    }
    items.insert(0, item)
    data[bucket] = items
    save_store(data)
    print(f"Added {item['id'][:8]}: {text}")
    return 0


def mutate_item(args: argparse.Namespace, fn) -> int:
    data = load_store()
    if args.general or args.space:
        search_buckets = [detect_bucket(args.general, args.space)]
    else:
        b = detect_bucket(False, None)
        others = [k for k in data.keys() if k not in (b, GLOBAL_KEY)]
        search_buckets = ([b] if b == GLOBAL_KEY else [b, GLOBAL_KEY]) + others

    for b in search_buckets:
        items = list(data.get(b, []))
        idx, item, err = find_item(items, args.query)
        if item is not None:
            msg = fn(items, idx, item)
            data[b] = items
            save_store(data)
            print(msg)
            return 0
        if err and err.startswith(("Ambiguous", "Multiple")):
            print(f"Error: {err}", file=sys.stderr)
            return 1

    print(f"Error: No to-do matching '{args.query}'", file=sys.stderr)
    return 1


def main() -> int:
    parser = argparse.ArgumentParser(prog="james-todo", description="Manage JamesHerdr to-dos")
    sub = parser.add_subparsers(dest="cmd", required=True)

    def add_scope(p: argparse.ArgumentParser) -> None:
        p.add_argument("-g", "--general", action="store_true", help="Use General (global) scope")
        p.add_argument("-s", "--space", help="Explicit project folder path")

    p_list = sub.add_parser("list", aliases=["ls"], help="List to-dos")
    add_scope(p_list)
    p_list.add_argument("-a", "--all", action="store_true", help="List all spaces and General")
    p_list.add_argument("--pending", action="store_true", help="Show only pending to-dos")
    p_list.add_argument("--done", action="store_true", help="Show only completed to-dos")
    p_list.add_argument("--json", action="store_true", help="Output JSON")
    p_list.set_defaults(func=cmd_list)

    p_add = sub.add_parser("add", help="Add a new to-do")
    add_scope(p_add)
    p_add.add_argument("--prio", choices=VALID_PRIOS, default="medium", help="Priority level")
    p_add.add_argument("--note", default="", help="Optional task note")
    p_add.add_argument("text", nargs="+", help="To-do text")
    p_add.set_defaults(func=cmd_add)

    def mark_done(items, i, it):
        items[i]["done"] = True
        items[i]["doneAt"] = int(time.time() * 1000)
        return f"Done {it['id'][:8]}: {it['text']}"

    def mark_reopen(items, i, it):
        items[i]["done"] = False
        items[i]["doneAt"] = None
        return f"Reopened {it['id'][:8]}: {it['text']}"

    p_done = sub.add_parser("done", aliases=["tick"], help="Mark a to-do as done")
    add_scope(p_done)
    p_done.add_argument("query", help="To-do ID (or prefix) or matching text")
    p_done.set_defaults(func=lambda a: mutate_item(a, mark_done))

    p_reopen = sub.add_parser("reopen", aliases=["undo"], help="Mark a to-do as pending")
    add_scope(p_reopen)
    p_reopen.add_argument("query", help="To-do ID (or prefix) or matching text")
    p_reopen.set_defaults(func=lambda a: mutate_item(a, mark_reopen))

    p_note = sub.add_parser("note", help="Set or update a to-do note")
    add_scope(p_note)
    p_note.add_argument("query", help="To-do ID (or prefix) or matching text")
    p_note.add_argument("note_text", nargs="+", help="Note content")
    p_note.set_defaults(
        func=lambda a: mutate_item(
            a,
            lambda items, i, it: (
                items[i].__setitem__("note", " ".join(a.note_text).strip())
                or f"Updated note on {it['id'][:8]}"
            ),
        )
    )

    p_rm = sub.add_parser("rm", aliases=["del", "delete"], help="Delete a to-do")
    add_scope(p_rm)
    p_rm.add_argument("query", help="To-do ID (or prefix) or matching text")
    p_rm.set_defaults(
        func=lambda a: mutate_item(
            a, lambda items, i, it: (items.pop(i) and f"Removed {it['id'][:8]}: {it['text']}")
        )
    )

    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
