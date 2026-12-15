"""Tests for the run records and the questions file, on synthetic data only: python3 -I -m unittest discover -s eval/map-in-repo"""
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


class RecordTest(unittest.TestCase):
    def test_counts_what_was_delivered_and_names_previews(self):
        with tempfile.TemporaryDirectory() as d:
            run = os.path.join(d, "q1-sections-r1.jsonl")
            stream(run, [("Bash", {"command": "trails read a#b"}, PERSISTED), ("Bash", {"command": "ls"}, "abc")])
            r = script("record.py", run, "q1", "sections", "1", "4.5", "0")
            rec = json.loads(r.stdout)
        self.assertEqual(rec["chars_read"], len(PERSISTED) + 3)
        self.assertEqual(rec["previews"], 1)
        self.assertEqual(rec["preview_declared_kb"], [35.0])
        self.assertEqual(rec["tokens"]["total"], 132)
        self.assertTrue(rec["ok"])


class QuestionsTest(unittest.TestCase):
    def convert(self, data):
        with tempfile.TemporaryDirectory() as d:
            src, dst = os.path.join(d, "questions.json"), os.path.join(d, "q.tsv")
            with open(src, "w") as f:
                json.dump(data, f)
            r = script("questions.py", src, dst)
            self.assertEqual(r.returncode, 0, r.stderr)
            return [l.split("\t") for l in open(dst).read().splitlines()]

    def test_shapes(self):
        want = [["a1", "What is x?"], ["a2", "Why y?"]]
        self.assertEqual(self.convert([{"id": "a1", "question": "What is x?"}, {"id": "a2", "question": "Why y?"}]), want)
        self.assertEqual(self.convert({"questions": [{"qid": "a1", "text": "What is x?"}, {"question_id": "a2", "prompt": "Why y?"}]}), want)
        self.assertEqual(self.convert({"a1": "What is x?", "a2": "Why y?"}), want)
        self.assertEqual(self.convert({"a1": {"question": "What is x?"}, "a2": {"question": "Why y?"}}), want)
        self.assertEqual(self.convert(["What is x?", "Why y?"]), [["q1", "What is x?"], ["q2", "Why y?"]])

    def test_newlines_and_tabs_become_spaces_and_bad_input_fails(self):
        self.assertEqual(self.convert([{"id": "a", "question": "one\ntwo\tthree"}]), [["a", "one two three"]])
        with tempfile.TemporaryDirectory() as d:
            src = os.path.join(d, "q.json")
            open(src, "w").write('{"x": 1}')
            self.assertNotEqual(script("questions.py", src, os.path.join(d, "o")).returncode, 0)


class SpecIndexTest(unittest.TestCase):
    def test_one_line_per_spec_without_the_index_itself(self):
        with tempfile.TemporaryDirectory() as d:
            os.makedirs(os.path.join(d, "docs/context/core"))
            open(os.path.join(d, "docs/context/core/zeta.md"), "w").write("# Zeta\n\nZeta holds the zebra rules. More text.\n\n## Part\nx\n")
            open(os.path.join(d, "docs/context/alpha.md"), "w").write("---\ndomain: a\n---\n\n# Alpha thing\n\n> note\n\nAlpha is first.\nSecond line of it.\n")
            open(os.path.join(d, "docs/context/index.md"), "w").write("# Table of Contents\n")
            open(os.path.join(d, "docs/context/specs-index.md"), "w").write("old\n")
            r = script("specindex.py", d, "docs/context", "docs/context/specs-index.md")
            self.assertEqual(r.returncode, 0, r.stderr)
            lines = open(os.path.join(d, "docs/context/specs-index.md")).read().splitlines()
        body = [l for l in lines if l.startswith("- ")]
        self.assertEqual(body, ["- docs/context/alpha.md: Alpha thing. Alpha is first.",
                                "- docs/context/core/zeta.md: Zeta. Zeta holds the zebra rules."])
        self.assertEqual(len(lines), len(body) + 2)  # a title line and a blank line

    def test_a_long_summary_is_cut_on_one_line(self):
        with tempfile.TemporaryDirectory() as d:
            os.makedirs(os.path.join(d, "s"))
            open(os.path.join(d, "s/a.md"), "w").write("# A\n\n" + "word " * 100 + "\n")
            self.assertEqual(script("specindex.py", d, "s", "s/i.md").returncode, 0)
            line = [l for l in open(os.path.join(d, "s/i.md")).read().splitlines() if l.startswith("- ")][0]
        self.assertLessEqual(len(line), 200)


if __name__ == "__main__":
    unittest.main()
