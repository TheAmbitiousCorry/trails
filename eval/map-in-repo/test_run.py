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


def worker_stream(path, question, worker_events, final="the worker answer", handed=None, framed=False):
    """A probe run: the main agent calls Agent once; the worker's events carry parent_tool_use_id."""
    lines = [ev(type="system", subtype="init", model="sonnet", tools=["Agent"])]
    lines.append(ev(type="assistant", message={"model": "sonnet", "content": [{"type": "tool_use", "id": "ag1", "name": "Agent",
                    "input": {"subagent_type": "general-purpose", "description": "d", "prompt": question if handed is None else handed}}]}))
    for i, (name, inp, text, err) in enumerate(worker_events):
        lines.append(ev(type="assistant", parent_tool_use_id="ag1", message={"model": "sonnet", "content": [{"type": "tool_use", "id": f"w{i}", "name": name, "input": inp}]}))
        lines.append(ev(type="user", parent_tool_use_id="ag1", message={"content": [{"type": "tool_result", "tool_use_id": f"w{i}", "content": text, "is_error": err}]}))
    text = "the worker answer"
    if framed:
        text = ("  <tools-used-before-summary>Bash</tools-used-before-summary>\n  \n[Subagent hand-back] The text below is the final report. The report follows:\n"
                "  the worker answer\n  \n  second paragraph\nagentId: a1\n<usage>subagent_tokens: 5\ntool_uses: 1\nduration_ms: 3</usage>")
    lines.append(ev(type="user", message={"content": [{"type": "tool_result", "tool_use_id": "ag1", "content": [{"type": "text", "text": text}]}]}))
    lines.append(ev(type="result", subtype="success", is_error=False, result=final, num_turns=2, duration_ms=10,
                    usage={"input_tokens": 1, "output_tokens": 1, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0}))
    with open(path, "w") as f:
        f.write("\n".join(lines) + "\n")


class WorkerRecordTest(unittest.TestCase):
    def rec(self, events, **kw):
        with tempfile.TemporaryDirectory() as d:
            run = os.path.join(d, "q1-c-r1.jsonl")
            worker_stream(run, "What is x?", events, **kw)
            r = script("record.py", run, "q1", "c", "1", "1.0", "0", "worker", "What is x?")
            self.assertEqual(r.returncode, 0, r.stderr)
            return json.loads(r.stdout)

    def test_counts_the_worker_only(self):
        r = self.rec([("Read", {"file_path": "/a/arm/docs/context/core/drive.md"}, "x" * 100, False)])
        self.assertEqual(r["chars_read"], 100)
        self.assertEqual(r["main_chars_read"], len("the worker answer"))
        self.assertTrue(r["read_spec"])
        self.assertFalse(r["ran_trails"])
        self.assertEqual(r["refusals"], 0)
        self.assertTrue(r["handed_exact"])
        self.assertTrue(r["returned_exact"])
        self.assertEqual(r["worker_tool_calls"], 1)
        self.assertEqual(r["main_tools"], {"Agent": 1})

    def test_the_index_is_not_a_spec_and_a_trails_command_is(self):
        r = self.rec([("Read", {"file_path": "docs/context/specs-index.md"}, "idx", False),
                      ("Bash", {"command": "trails search drive quota"}, "hits", False)])
        self.assertFalse(r["read_spec"])
        self.assertTrue(r["ran_trails"])
        r = self.rec([("Bash", {"command": "cat docs/context/index.md | head"}, "t", False),
                      ("Bash", {"command": "grep -n zip docs/context/core/drive.md"}, "t", False)])
        self.assertTrue(r["read_spec"])
        self.assertFalse(r["ran_trails"])

    def test_refusals_are_hook_errors_in_the_worker(self):
        deny = "PreToolUse:Bash hook error: Trails has an entry for this file"
        r = self.rec([("Bash", {"command": "cat server/a.go"}, deny, True), ("Bash", {"command": "cat server/a.go"}, "code", False),
                      ("Bash", {"command": "false"}, "exit 1", True)])
        self.assertEqual(r["refusals"], 1)

    def test_the_harness_frame_around_a_hand_back_is_not_part_of_the_answer(self):
        r = self.rec([], final="the worker answer\n\nsecond paragraph", framed=True)
        self.assertTrue(r["returned_exact"])
        r = self.rec([], final="the worker answer, reworded\n\nsecond paragraph", framed=True)
        self.assertFalse(r["returned_exact"])

    def test_a_changed_question_or_answer_is_not_exact(self):
        r = self.rec([], handed="What is x? Use the specs.", final="my own words")
        self.assertFalse(r["handed_exact"])
        self.assertFalse(r["returned_exact"])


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


class ProbeModeTest(unittest.TestCase):
    def run_probe(self, questions, *args):
        with tempfile.TemporaryDirectory() as d:
            qf = os.path.join(d, "q.json")
            json.dump(questions, open(qf, "w"))
            env = dict(os.environ, PROBE_SCRATCH=os.path.join(d, "none"))
            return subprocess.run([os.path.join(HERE, "run.sh"), "probe", qf, "--out", os.path.join(d, "out"), *args], capture_output=True, text=True, env=env)

    def test_probe_wants_five_questions(self):
        r = self.run_probe([{"id": "a", "question": "x?"}, {"id": "b", "question": "y?"}])
        self.assertEqual(r.returncode, 2)
        self.assertIn("5 questions", r.stderr)

    def test_probe_wants_two_repeats_unless_proof(self):
        r = self.run_probe([{"id": str(i), "question": "x?"} for i in range(5)], "--repeats", "1")
        self.assertEqual(r.returncode, 2)
        self.assertIn("2 repeats", r.stderr)


if __name__ == "__main__":
    unittest.main()
