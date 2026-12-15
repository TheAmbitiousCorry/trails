"""Tests for blind.py and score.py, on synthetic data only: python3 -I -m unittest discover -s eval/map-in-repo"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)


def script(name, *args):
    return subprocess.run([sys.executable, "-I", os.path.join(HERE, name), *args], capture_output=True, text=True)


def ev(**kw):
    return json.dumps(kw)


def stream(path, results):
    """A stream-json run: one Bash call per result text."""
    lines = [ev(type="system", subtype="init", model="m", tools=["Bash"])]
    for i, (name, inp, text) in enumerate(results):
        lines.append(ev(type="assistant", message={"content": [{"type": "tool_use", "id": f"t{i}", "name": name, "input": inp}]}))
        lines.append(ev(type="user", message={"content": [{"type": "tool_result", "tool_use_id": f"t{i}", "content": text}]}))
    lines.append(ev(type="result", subtype="success", is_error=False, result="the answer", num_turns=3, duration_ms=1000,
                    usage={"input_tokens": 5, "output_tokens": 7, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 20}))
    with open(path, "w") as f:
        f.write("\n".join(lines) + "\n")


PERSISTED = "<persisted-output>\nOutput too large (35KB). Full output saved to: /x/y.txt\n\nPreview (first 2KB):\n" + "p" * 2000 + "\n...\n</persisted-output>"


def run_folder(d, answers):
    """answers: (q, arm, rep, answer)"""
    with open(os.path.join(d, "questions.tsv"), "w") as f:
        f.write("q1\tHow is x done?\nq2\tWhy y?\n")
    for i, (q, arm, rep, ans) in enumerate(answers):
        rec = {"q": q, "arm": arm, "rep": rep, "ok": True, "answer": ans, "chars_read": 1000 * (i + 1), "tokens": {"total": 50 * (i + 1)}, "seconds": 10.0 + i}
        with open(os.path.join(d, f"{q}-{arm}-r{rep}.json"), "w") as f:
            json.dump(rec, f)
    open(os.path.join(d, "summary.tsv"), "w").write("x")


ANSWERS = [
    ("q1", "plain", 1, "It is in docs/context/core/drive.md:885, see `grep -n quota docs/context/core/drive.md`. Answer: 5."),
    ("q1", "sections", 1, "Run `trails read drive#quotas --part 2` or spec:drive#quotas; found by trails search. See .trail/spec/drive.md. Part 2 of 3. Answer: 5."),
    ("q2", "plain", 1, "Because of lines 12-15 of drive.md."),
    ("q2", "sections", 1, "Because the trails outline of agreements#seal says so."),
]


class BlindTest(unittest.TestCase):
    def test_blind_file_shows_no_arm_and_the_mapping_is_apart(self):
        with tempfile.TemporaryDirectory() as d:
            run_folder(d, ANSWERS)
            r = script("blind.py", d, "--seed", "3")
            self.assertEqual(r.returncode, 0, r.stderr)
            blind = json.load(open(os.path.join(d, "blind.json")))
            mapping = json.load(open(os.path.join(d, "mapping.json")))
        self.assertEqual(len(blind), 4)
        for b in blind:
            self.assertEqual(sorted(b), ["answer", "answer_id", "question", "question_id"])
        text = json.dumps(blind).lower()
        for leak in ("trails", ".trail", "drive.md", "docs/context", "agreements#", "drive#", "plain", "sections", "grep", "--part", "line 12", "lines 12"):
            self.assertNotIn(leak, text)
        self.assertIn("[source]", text)
        self.assertIn("answer: 5.", text)
        ids = {b["answer_id"] for b in blind}
        self.assertEqual(set(mapping["answers"]), ids)
        m = mapping["answers"][next(b["answer_id"] for b in blind if "Answer: 5" in b["answer"] and "[source]" in b["answer"] and b["question_id"] == "q1" and mapping["answers"][b["answer_id"]]["arm"] == "sections")]
        self.assertEqual((m["question_id"], m["arm"], m["rep"]), ("q1", "sections", 1))
        self.assertEqual(m["chars_read"], 2000)

    def test_order_is_shuffled_by_seed(self):
        orders = set()
        for seed in range(8):
            with tempfile.TemporaryDirectory() as d:
                run_folder(d, ANSWERS)
                script("blind.py", d, "--seed", str(seed))
                m = json.load(open(os.path.join(d, "mapping.json")))["answers"]
                blind = json.load(open(os.path.join(d, "blind.json")))
                orders.add(tuple(m[b["answer_id"]]["arm"] + m[b["answer_id"]]["question_id"] for b in blind))
        self.assertGreater(len(orders), 1)


class ScoreTest(unittest.TestCase):
    def test_tallies_disagreements_and_medians(self):
        mapping = {"answers": {
            "a1": {"question_id": "q1", "arm": "plain", "rep": 1, "chars_read": 1000, "tokens": 100, "seconds": 10},
            "a2": {"question_id": "q1", "arm": "plain", "rep": 2, "chars_read": 3000, "tokens": 300, "seconds": 30},
            "a3": {"question_id": "q1", "arm": "sections", "rep": 1, "chars_read": 500, "tokens": 50, "seconds": 5},
            "a4": {"question_id": "q2", "arm": "sections", "rep": 1, "chars_read": 700, "tokens": 70, "seconds": 7},
        }}
        g1 = [{"answer_id": "a1", "grade": "right"}, {"answer_id": "a2", "grade": "wrong"}, {"answer_id": "a3", "grade": "partial"}, {"answer_id": "a4", "grade": "right"}]
        g2 = {"a1": "right", "a2": "partial", "a3": "partial", "a4": "right"}
        with tempfile.TemporaryDirectory() as d:
            paths = []
            for name, data in (("m.json", mapping), ("g1.json", g1), ("g2.json", g2)):
                paths.append(os.path.join(d, name))
                json.dump(data, open(paths[-1], "w"))
            r = script("score.py", *paths)
        self.assertEqual(r.returncode, 0, r.stderr)
        out = r.stdout
        self.assertIn("disagreements: 1", out)
        self.assertRegex(out, r"a2\s+q1\s+plain\s+wrong\s+partial")
        plain = [l for l in out.splitlines() if l.startswith("plain ")][0].split()
        self.assertEqual(plain[1:4], ["1", "0", "1"])  # grader 1: right, partial, wrong
        self.assertIn("2000", out)  # median of 1000 and 3000
        self.assertRegex(out, r"q1\s+plain\s+2\s+2000")

    def test_missing_grade_is_an_error(self):
        with tempfile.TemporaryDirectory() as d:
            p = [os.path.join(d, n) for n in ("m", "a", "b")]
            json.dump({"answers": {"a1": {"question_id": "q", "arm": "plain", "rep": 1, "chars_read": 1, "tokens": 1, "seconds": 1}}}, open(p[0], "w"))
            json.dump({"a1": "right"}, open(p[1], "w"))
            json.dump({}, open(p[2], "w"))
            r = script("score.py", *p)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("a1", r.stderr)


if __name__ == "__main__":
    unittest.main()
