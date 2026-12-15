#!/usr/bin/env python3
"""Summarise one claude -p stream-json run into a JSON record.

usage: record.py RUN.jsonl QID ARM REP WALL_SECONDS EXIT_CODE [worker QUESTION]

With `worker QUESTION` (the probe) the run is a main agent that hands the question to one worker agent, and every count below is the worker's
only: its events carry parent_tool_use_id. The main agent's own results are main_chars_read, and the tools it called main_tools (the main agent is told to call Agent only; the tools it has are the worker's too, because
the CLI gives a worker only the tools the session has). Added then:
read_spec      the worker read a file under docs/context other than the index (a Read, a path in a Bash command, `trails read`)
ran_trails     the worker ran a `trails` command
refusals       worker tool results that were errors raised by a hook (PreToolUse)
handed_exact   the prompt of the first Agent call is QUESTION word for word; returned_exact: the final answer is the worker's answer word for word
hook_events    the hook_started and hook_response events of the stream, trimmed, so a transcript shows the SubagentStart notice
worker_models  the models the worker's messages name

answer        the final result text
chars_read    the characters the agent was really given: the text of every tool result as it reached the model, all tools alike. A result the CLI cut to a preview
              (it saves the rest to a file) counts as the preview, not as the full output
previews      how many results were cut to a preview, and preview_declared_kb the full size each said it had
chars_by_tool the same, per tool name
files_searched files that Grep or Glob results name
files_read    distinct paths: every Read file_path, plus path-like tokens (`*.md` or holding a `/`) in Bash commands; a heuristic
refs_read     `trails read <ref>` and `trails outline <ref>` calls seen in Bash commands
tokens        input, output, cache read and cache creation, from the result event, and their sum
seconds       wall clock measured by the runner; api_seconds is the duration the CLI reports
init          what the session started with (tools, mcp servers, skills, plugins), to show the isolation held
"""
import json
import re
import sys


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        out = []
        for b in content:
            if isinstance(b, dict) and b.get("type") == "text":
                out.append(b.get("text", ""))
            elif isinstance(b, str):
                out.append(b)
        return "".join(out)
    return ""


def unframe(text):
    """The report inside the harness's hand-back frame: the text after `The report follows:`, up to the agentId line, one indent level removed. Whitespace is collapsed so only words count."""
    if "The report follows:" in text:
        text = text.split("The report follows:", 1)[1]
        text = re.split(r"\nagentId: ", text, 1)[0]
    return " ".join(text.split())


def main():
    path, qid, arm, rep, wall, code = sys.argv[1:7]
    worker = len(sys.argv) > 8 and sys.argv[7] == "worker"
    question = sys.argv[8] if worker else ""
    main_tools, main_chars, agent_calls, agent_results, worker_models = {}, 0, [], [], []
    refusals, hook_events = 0, []
    uses, chars, by_tool = {}, 0, {}
    files, refs, cmds, grepped = [], [], [], []
    init, result = {}, {}
    previews = []
    n_events = 0
    try:
        fh = open(path, encoding="utf-8", errors="replace")
    except OSError:
        fh = []
    for line in fh:
        line = line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        n_events += 1
        t = ev.get("type")
        in_worker = bool(ev.get("parent_tool_use_id"))
        if t == "system" and ev.get("subtype", "").startswith("hook_"):
            hook_events.append({k: (str(v)[:700]) for k, v in ev.items() if k in ("subtype", "hook_name", "hook_event", "output", "stdout", "exit_code", "outcome")})
            continue
        if t == "system" and ev.get("subtype") == "init":
            init = {
                "model": ev.get("model"),
                "cwd": ev.get("cwd"),
                "tools": ev.get("tools"),
                "mcp_servers": ev.get("mcp_servers"),
                "skills": ev.get("skills"),
                "plugins": ev.get("plugins"),
                "slash_commands": ev.get("slash_commands"),
                "agents": ev.get("agents"),
                "memory_paths": ev.get("memory_paths"),
            }
        elif t == "assistant":
            if worker and in_worker and ev.get("message", {}).get("model"):
                worker_models.append(ev["message"]["model"])
            for b in ev.get("message", {}).get("content", []) or []:
                if isinstance(b, dict) and b.get("type") == "tool_use":
                    uses[b.get("id")] = (b.get("name"), b.get("input") or {})
                    name, inp = b.get("name"), b.get("input") or {}
                    if worker and not in_worker:
                        main_tools[name] = main_tools.get(name, 0) + 1
                        if name in ("Agent", "Task"):
                            agent_calls.append((b.get("id"), inp))
                        continue
                    if name == "Read" and inp.get("file_path"):
                        files.append(inp["file_path"])
                    if name == "Bash":
                        cmd = inp.get("command", "")
                        cmds.append(cmd)
                        for m in re.finditer(r"trails\s+(?:read|outline)\s+(?:--repo\s+\S+\s+)?(\S+)", cmd):
                            refs.append(m.group(1).strip("'\""))
                        for tok in re.findall(r"[^\s'\"|;&<>()]+", cmd):
                            if tok.startswith("-"):
                                continue
                            if tok.endswith(".md") or ("/" in tok and "." in tok.rsplit("/", 1)[-1]):
                                files.append(tok)
        elif t == "user":
            c = ev.get("message", {}).get("content", [])
            if isinstance(c, list):
                for b in c:
                    if isinstance(b, dict) and b.get("type") == "tool_result":
                        shown = text_of(b.get("content"))
                        n = len(shown)
                        if worker and not in_worker:
                            main_chars += n
                            if any(b.get("tool_use_id") == cid for cid, _ in agent_calls):
                                agent_results.append(shown)
                            continue
                        if worker and b.get("is_error") and "PreToolUse" in shown:
                            refusals += 1
                        if shown.startswith("<persisted-output>"):
                            m = re.search(r"Output too large \(([\d.]+)\s*(KB|MB|B)\)", shown)
                            kb = float(m.group(1)) * {"B": 1 / 1024, "KB": 1, "MB": 1024}[m.group(2)] if m else None
                            previews.append(kb)
                        chars += n
                        name = uses.get(b.get("tool_use_id"), ("?", {}))[0]
                        by_tool[name] = by_tool.get(name, 0) + n
                        if name in ("Grep", "Glob"):
                            for ln in shown.splitlines():
                                m = re.match(r"^([^\s:]+\.[A-Za-z0-9]+)(?::|$)", ln)
                                if m and m.group(1) not in grepped:
                                    grepped.append(m.group(1))
        elif t == "result":
            result = ev
    u = result.get("usage") or {}
    toks = {
        "input": u.get("input_tokens", 0),
        "output": u.get("output_tokens", 0),
        "cache_read": u.get("cache_read_input_tokens", 0),
        "cache_creation": u.get("cache_creation_input_tokens", 0),
    }
    toks["total"] = sum(toks.values())
    seen, uniq = set(), []
    for f in files:
        if f not in seen:
            seen.add(f)
            uniq.append(f)
    extra = {}
    if worker:
        def is_spec(p):
            p = p.strip("'\"`#").split("#")[0]
            return "docs/context/" in p and not p.endswith(("specs-index.md", "context/index.md")) and p.endswith(".md")
        spec = [f for f in uniq if is_spec(f)] + [r for r in refs if is_spec(r)]
        ran = any(re.search(r"(?:^|[\s;|&(`])trails(?:\s|$)", c) for c in cmds)
        first = agent_calls[0][1].get("prompt", "") if agent_calls else ""
        extra = {
            "read_spec": bool(spec),
            "spec_files": sorted(set(spec)),
            "ran_trails": ran,
            "refusals": refusals,
            "handed_exact": bool(agent_calls) and first.strip() == question.strip(),
            "handed_prompt": first,
            "agent_calls": len(agent_calls),
            "returned_exact": bool(agent_results) and unframe(result.get("result", "")) == unframe(agent_results[-1]),
            "main_chars_read": main_chars,
            "main_tools": main_tools,
            "worker_tool_calls": len(uses) - len(agent_calls),
            "worker_models": sorted(set(worker_models)),
            "hook_events": hook_events,
        }
    rec = {
        "q": qid,
        "arm": arm,
        "rep": int(rep),
        "exit": int(code),
        "ok": bool(result) and not result.get("is_error", False) and int(code) == 0,
        "answer": result.get("result", ""),
        "subtype": result.get("subtype"),
        "turns": result.get("num_turns"),
        "chars_read": chars,
        "chars_by_tool": by_tool,
        "previews": len(previews),
        "preview_declared_kb": previews,
        "tool_calls": len(uses),
        "files_read": uniq,
        "files_searched": grepped,
        "n_files_read": len(uniq),
        "refs_read": refs,
        "bash": cmds,
        "tokens": toks,
        "seconds": float(wall),
        "api_seconds": (result.get("duration_ms") or 0) / 1000.0,
        "cost_usd": result.get("total_cost_usd"),
        "permission_denials": result.get("permission_denials"),
        "init": init,
        "events": n_events,
        **extra,
    }
    print(json.dumps(rec, ensure_ascii=False))


main()
