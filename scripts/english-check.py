#!/usr/bin/env python3
"""English-only rule (CLAUDE.md): code comments and commit messages contain no Chinese; UI strings may.

  scripts/english-check.py msg <file>     the commit message in <file> (commit-msg hook)
  scripts/english-check.py staged         comment lines added in the staged diff (pre-commit hook)
  scripts/english-check.py all            every comment line in tracked source files

Comments are recognised by their markers (//, /* */, *, #, --) per file type; a marker inside a string literal can
give a false positive, which is reported with its line so it can be reworded or ignored with --no-verify.
"""
from __future__ import annotations

import re
import subprocess
import sys

CJK = re.compile(r"[　-〿㐀-鿿豈-﫿＀-￯]")
SOURCE = re.compile(r"\.(ts|tsx|js|mjs|go|css|sh|py|sql|ya?ml)$")
SKIP = ("vendor/", "node_modules/", "package-lock.json")


def comment_of(path: str, line: str) -> str | None:
    s = line.strip()
    if path.endswith((".sh", ".py", ".yml", ".yaml")):
        i = line.find("#")
        return line[i:] if i >= 0 else None
    if path.endswith(".sql"):
        i = line.find("--")
        return line[i:] if i >= 0 else None
    if s.startswith(("//", "/*", "{/*")) or re.match(r"\*(\s|/|$)", s):  # "* " continues a block comment; "*x" is code
        return s
    for marker in (" // ", "/*"):
        i = line.find(marker)
        if i >= 0:
            return line[i:]
    return None


def check_lines(items):
    bad = [(p, n, l) for p, n, l in items if SOURCE.search(p) and not p.startswith(SKIP) and "/vendor/" not in p
           and (c := comment_of(p, l)) is not None and CJK.search(c)]
    for p, n, l in bad:
        print(f"{p}:{n}: {l.strip()[:160]}")
    return bad


def main() -> int:
    mode = sys.argv[1] if len(sys.argv) > 1 else "all"
    if mode == "msg":
        text = "\n".join(l for l in open(sys.argv[2], encoding="utf-8").read().splitlines() if not l.startswith("#"))
        hits = [l for l in text.splitlines() if CJK.search(l)]
        for l in hits:
            print(l)
        if hits:
            print("english-check: the commit message must be in English (no Chinese characters)", file=sys.stderr)
            return 1
        return 0
    if mode == "staged":
        diff = subprocess.check_output(["git", "diff", "--cached", "-U0", "--no-color", "--diff-filter=ACMR"], text=True, encoding="utf-8")
        items, path, n = [], "", 0
        for l in diff.splitlines():
            if l.startswith("+++ "):
                path = l[6:] if l.startswith("+++ b/") else ""
            elif l.startswith("@@"):
                n = int(re.search(r"\+(\d+)", l).group(1))
            elif l.startswith("+") and path:
                items.append((path, n, l[1:]))
                n += 1
        bad = check_lines(items)
    else:
        root = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
        items = []
        for p in subprocess.check_output(["git", "ls-files"], cwd=root, text=True).splitlines():
            if not SOURCE.search(p) or p.startswith(SKIP) or "/vendor/" in p:
                continue
            try:
                lines = open(f"{root}/{p}", encoding="utf-8").read().splitlines()
            except (OSError, UnicodeDecodeError):
                continue
            items += [(p, i, l) for i, l in enumerate(lines, 1)]
        bad = check_lines(items)
    if bad:
        print("english-check: code comments must be in English (UI strings may stay Chinese)", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
