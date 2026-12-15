#!/usr/bin/env python3
"""Write an index of every Markdown spec in a folder, one line each.

usage: specindex.py ROOT DOCS_DIR OUT

ROOT is the checkout, DOCS_DIR the spec folder inside it (docs/context), OUT the index file inside ROOT.
Each line is `- <path>: <title>. <first sentence>`, at most 200 characters, sorted by path. The title is the first `# ` heading after any
front matter; the sentence is the first sentence of the first plain paragraph (headings, quotes, tables, lists, fences and html are skipped).
The folder's own index.md and OUT are left out. Both arms of the probe get the same file, so it is plain text and needs no binary.
"""
import os
import re
import sys

MAX_LINE = 200


def summary(text):
    lines = text.splitlines()
    i = 0
    if lines and lines[0].strip() == "---":
        i = 1
        while i < len(lines) and lines[i].strip() != "---":
            i += 1
        i += 1
    title = ""
    fence = False
    para = []
    for ln in lines[i:]:
        s = ln.strip()
        if s.startswith("```") or s.startswith("~~~"):
            fence = not fence
            continue
        if fence:
            continue
        if not title:
            if s.startswith("# "):
                title = s[2:].strip()
            continue
        if not s:
            if para:
                break
            continue
        if para:
            para.append(s)
        elif not re.match(r"^(#|>|\||[-*+]\s|\d+[.)]\s|<|!\[|---)", s):
            para.append(s)
    sentence = ""
    if para:
        flat = " ".join(para)
        m = re.match(r"(.+?[.!?])(\s|$)", flat)
        sentence = m.group(1) if m else flat
    return title, sentence


def line_for(rel, text):
    title, sentence = summary(text)
    title = title or os.path.splitext(os.path.basename(rel))[0]
    head = f"- {rel}: {title.rstrip('.')}."
    if sentence:
        head += " " + sentence
    if len(head) > MAX_LINE:
        head = head[: MAX_LINE - 3].rsplit(" ", 1)[0].rstrip(",;:") + "..."
    return head


def main():
    root, docs, out = sys.argv[1:4]
    skip = {os.path.normpath(out), os.path.normpath(os.path.join(docs, "index.md"))}
    rels = []
    for dirpath, dirnames, files in os.walk(os.path.join(root, docs)):
        dirnames[:] = sorted(d for d in dirnames if not d.startswith("."))
        for f in files:
            if f.endswith(".md") and not f.startswith("."):
                rel = os.path.relpath(os.path.join(dirpath, f), root)
                if os.path.normpath(rel) not in skip:
                    rels.append(rel)
    rels.sort()
    body = []
    for rel in rels:
        with open(os.path.join(root, rel), encoding="utf-8", errors="replace") as fh:
            body.append(line_for(rel, fh.read()))
    with open(os.path.join(root, out), "w", encoding="utf-8") as fh:
        fh.write("# Specs\n\n" + "\n".join(body) + "\n")


main()
