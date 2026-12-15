#!/usr/bin/env python3
"""Tally two graders' grades per arm and report what the runs cost.

usage: score.py MAPPING.json GRADER1.json GRADER2.json

A grader's file is a list of {answer_id, grade} or an object {answer_id: grade}; a grade is right, partial or wrong.
Prints, per arm, right/partial/wrong from each grader and from the answers both graded the same way, the list of disagreements,
and the median and spread (min, max) of characters read, tokens and seconds per arm and per question. Exit 2 when an answer has no grade.
"""
import json
import statistics as st
import sys

GRADES = ("right", "partial", "wrong")


def load_grades(path):
    data = json.load(open(path, encoding="utf-8"))
    if isinstance(data, list):
        data = {g["answer_id"]: g["grade"] for g in data}
    out = {}
    for k, v in data.items():
        v = str(v).strip().lower()
        if v not in GRADES:
            raise ValueError(f"{path}: {k}: grade {v!r} is not right, partial or wrong")
        out[k] = v
    return out


def spread(vals):
    return f"{st.median(vals):.0f} {min(vals):.0f} {max(vals):.0f}"


def main():
    if len(sys.argv) != 4:
        print(__doc__, file=sys.stderr)
        sys.exit(2)
    mapping = json.load(open(sys.argv[1], encoding="utf-8"))["answers"]
    try:
        g1, g2 = load_grades(sys.argv[2]), load_grades(sys.argv[3])
    except (OSError, ValueError, KeyError) as e:
        print(f"score.py: {e}", file=sys.stderr)
        sys.exit(2)
    missing = [a for a in mapping if a not in g1 or a not in g2]
    if missing:
        print("score.py: no grade from both graders for: " + ", ".join(sorted(missing)), file=sys.stderr)
        sys.exit(2)
    arms = sorted({m["arm"] for m in mapping.values()})
    print(f"{len(mapping)} answers, {len(arms)} arms")
    print("grades per arm: right partial wrong from grader 1 | grader 2 | answers graded the same by both")
    for arm in arms:
        ids = [a for a, m in mapping.items() if m["arm"] == arm]
        c = lambda g, only=None: [sum(1 for a in ids if g[a] == k and (only is None or g1[a] == g2[a])) for k in GRADES]
        print(f"{arm:<10} " + " ".join(map(str, c(g1))) + "  |  " + " ".join(map(str, c(g2))) + "  |  " + " ".join(map(str, c(g1, True))))
    dis = sorted((a for a in mapping if g1[a] != g2[a]), key=lambda a: (mapping[a]["question_id"], mapping[a]["arm"], a))
    print(f"\ndisagreements: {len(dis)}")
    if dis:
        print("answer  question  arm  grader1  grader2")
        for a in dis:
            m = mapping[a]
            print(f"{a}  {m['question_id']}  {m['arm']}  {g1[a]}  {g2[a]}")
    print("\ncost per arm: median min max, for characters read, tokens, seconds")
    for arm in arms:
        ms = [m for m in mapping.values() if m["arm"] == arm]
        print(f"{arm:<10} n={len(ms)}  chars {spread([m['chars_read'] for m in ms])}  tokens {spread([m['tokens'] for m in ms])}  seconds {spread([m['seconds'] for m in ms])}")
    print("\ncost per question and arm: question arm n, then median min max for characters, tokens, seconds")
    for q in sorted({m["question_id"] for m in mapping.values()}):
        for arm in arms:
            ms = [m for m in mapping.values() if m["question_id"] == q and m["arm"] == arm]
            if ms:
                print(f"{q}  {arm}  {len(ms)}  {spread([m['chars_read'] for m in ms])}  {spread([m['tokens'] for m in ms])}  {spread([m['seconds'] for m in ms])}")


main()
