#!/usr/bin/env python3
"""Make a finished run folder ready for blind grading.

usage: blind.py RUN_DIR [--seed N]

Reads the run records (<q>-<arm>-r<k>.json) and questions.tsv in RUN_DIR and writes
  blind.json    a list of {answer_id, question_id, question, answer} in random order, for the graders. Anything that shows the arm is
                replaced by [source]: trails commands, refs such as drive#quotas or spec:drive, .trail and docs paths, file names ending
                in .md, line numbers, part numbers, grep and sed commands, the word trails.
  mapping.json  {"answers": {answer_id: {question_id, arm, rep, file, ok, chars_read, tokens, seconds}}}, for score.py only. Keep it from the graders.
"""
import glob
import json
import os
import random
import re
import sys

SOURCE = "[source]"
# a command quoted in backticks runs to the closing one; written in a sentence it stops at the end of the sentence
REST = r"[^\n`]*?(?=`|\n|\.\s|\.$|$)"
RULES = [
    (r"\btrails\s+(?:read|outline|search|look|check|import)\b" + REST, SOURCE),
    (r"(?<![\w-])(?:grep|egrep|rg|sed|awk|head|tail|cat|wc)\s+-?" + REST, SOURCE),
    (r"\bspec:[\w.-]+(?:#[\w.-]+)?", SOURCE),
    (r"(?<![\w-])[\w.-]+#[\w-]+", SOURCE),
    (r"(?:\./)?(?:\.trail|docs)/[^\s`'\")\],;]*", SOURCE),
    (r"[\w.-]*\.md\b(?::\d+(?:-\d+)?)?", SOURCE),
    (r"\blines?\s+\d+(?:\s*(?:-|to|and)\s*\d+)?", SOURCE),
    (r"\bpart\s+\d+\s+of\s+\d+", SOURCE),
    (r"--part\s+\d+", SOURCE),
    (r"\btrails\b", SOURCE),
]
COMPILED = [(re.compile(p, re.I), r) for p, r in RULES]


def sanitize(text):
    for rx, rep in COMPILED:
        text = rx.sub(rep, text)
    return text


def main():
    args = sys.argv[1:]
    seed = None
    if "--seed" in args:
        i = args.index("--seed")
        seed = int(args[i + 1])
        del args[i:i + 2]
    if len(args) != 1:
        print("usage: blind.py RUN_DIR [--seed N]", file=sys.stderr)
        sys.exit(2)
    run = args[0]
    questions = {}
    with open(os.path.join(run, "questions.tsv"), encoding="utf-8") as f:
        for line in f:
            if line.strip() and not line.startswith("#"):
                qid, _, text = line.rstrip("\n").partition("\t")
                questions[qid] = text
    recs = []
    for path in sorted(glob.glob(os.path.join(run, "*-r*.json"))):
        try:
            r = json.load(open(path, encoding="utf-8"))
        except ValueError:
            continue
        if isinstance(r, dict) and "q" in r and "arm" in r:
            recs.append((os.path.basename(path), r))
    if not recs:
        print(f"blind.py: no run records in {run}", file=sys.stderr)
        sys.exit(1)
    rng = random.Random(seed) if seed is not None else random.SystemRandom()
    ids = set()
    while len(ids) < len(recs):
        ids.add("a%06x" % rng.randrange(1 << 24))
    ids = sorted(ids)
    rng.shuffle(ids)
    blind, mapping = [], {}
    for aid, (name, r) in zip(ids, recs):
        ans = r.get("answer", "").strip()
        blind.append({"answer_id": aid, "question_id": r["q"], "question": questions.get(r["q"], ""), "answer": sanitize(ans) if ans else "(no answer)"})
        mapping[aid] = {"question_id": r["q"], "arm": r["arm"], "rep": r.get("rep"), "file": name, "ok": bool(r.get("ok")),
                        "chars_read": r.get("chars_read", 0), "tokens": (r.get("tokens") or {}).get("total", 0), "seconds": r.get("seconds", 0)}
    rng.shuffle(blind)
    with open(os.path.join(run, "blind.json"), "w", encoding="utf-8") as f:
        json.dump(blind, f, indent=1, ensure_ascii=False)
    with open(os.path.join(run, "mapping.json"), "w", encoding="utf-8") as f:
        json.dump({"answers": mapping}, f, indent=1, ensure_ascii=False)
    print(f"{len(blind)} answers: {os.path.join(run, 'blind.json')} (give to the graders), {os.path.join(run, 'mapping.json')} (keep apart)")


main()
