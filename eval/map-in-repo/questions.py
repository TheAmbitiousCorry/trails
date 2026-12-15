#!/usr/bin/env python3
"""Turn a questions.json into the TSV the runner reads: ID<TAB>question, one per line.

usage: questions.py QUESTIONS.json OUT.tsv

The file is taken as it is. Accepted shapes: a list of objects, an object holding such a list under "questions",
an object mapping an id to a question text or to an object with the text, or a plain list of texts (ids q1, q2, ...).
In an object the id is the first of id, qid, question_id, name; the text is the first of question, text, prompt, q.
Newlines and tabs inside a question become spaces. Anything else is an error.
"""
import json
import sys

ID_KEYS = ("id", "qid", "question_id", "name")
TEXT_KEYS = ("question", "text", "prompt", "q")


def pick(obj, keys):
    for k in keys:
        if isinstance(obj.get(k), str) and obj[k].strip():
            return obj[k]
    return None


def rows(data):
    if isinstance(data, dict) and isinstance(data.get("questions"), (list, dict)):
        data = data["questions"]
    out = []
    if isinstance(data, list):
        for i, item in enumerate(data, 1):
            if isinstance(item, str):
                out.append((f"q{i}", item))
            elif isinstance(item, dict):
                qid, text = pick(item, ID_KEYS) or f"q{i}", pick(item, TEXT_KEYS)
                if text is None:
                    raise ValueError(f"item {i} has no question text (looked for {', '.join(TEXT_KEYS)})")
                out.append((str(qid), text))
            else:
                raise ValueError(f"item {i} is neither text nor an object")
    elif isinstance(data, dict):
        for qid, v in data.items():
            text = v if isinstance(v, str) else pick(v, TEXT_KEYS) if isinstance(v, dict) else None
            if text is None:
                raise ValueError(f"{qid!r} has no question text")
            out.append((str(qid), text))
    if not out:
        raise ValueError("no questions found")
    return out


def main():
    src, dst = sys.argv[1:3]
    try:
        with open(src, encoding="utf-8") as f:
            rs = rows(json.load(f))
    except (OSError, ValueError) as e:
        print(f"questions.py: {src}: {e}", file=sys.stderr)
        sys.exit(1)
    ids = [r[0] for r in rs]
    if len(set(ids)) != len(ids):
        print(f"questions.py: {src}: an id is used twice", file=sys.stderr)
        sys.exit(1)
    with open(dst, "w", encoding="utf-8") as f:
        for qid, text in rs:
            f.write(qid.replace("\t", " ") + "\t" + " ".join(text.split()) + "\n")


main()
