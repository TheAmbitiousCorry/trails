#!/usr/bin/env python3
"""Summarise one claude -p stream-json run into a JSON record.

usage: record.py RUN.jsonl QID ARM REP WALL_SECONDS EXIT_CODE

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


def main():
    path, qid, arm, rep, wall, code = sys.argv[1:7]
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
            for b in ev.get("message", {}).get("content", []) or []:
                if isinstance(b, dict) and b.get("type") == "tool_use":
                    uses[b.get("id")] = (b.get("name"), b.get("input") or {})
                    name, inp = b.get("name"), b.get("input") or {}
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
    }
    print(json.dumps(rec, ensure_ascii=False))


main()
