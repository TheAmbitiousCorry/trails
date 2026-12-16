# Shared hook scripts

Five POSIX `sh` scripts that need only `curl` and `jq`. Copy this directory to `.trail/hooks/` in the project and point each runtime's hook wiring at them. All five exit 0 with no output when `jq` or `curl` is missing, the server is unreachable, or no session matches, so a stopped server never blocks a turn.

| Script | Event | Does |
|---|---|---|
| `trails-session-start.sh` | session start | When the repo has `.trail/id` at or above it, registers the repo with the server, starting the server first when none answers; prints `Trails: the trails binary is not on PATH; the MCP entry runs trails mcp, see adapters/README.md` whenever `trails` (or `TRAILS_BIN`) is not found; prints `Trails project: <id>` and `Trails runtime_session_id: <id>` into the agent's context. |
| `trails-pre-read.sh` | before a file read | Posts the path to `/api/pre-read`; when the reply is `turned_back`, denies the read in the Claude Code `PreToolUse` form with the reason `Read refused because Trails has an entry for this file and this session has not read it: <id>, <read_when>. Read it with read(<id>) first, then open the file. If the entry no longer matches the file, update it with write(entry_id: <id>) so it is current.`; when it is `unstarted`, denies with `Read refused because this repo has a Trails map with an entry for this file (<id>, <read_when>) and no session is started. Start with session_start(task, project: <project id>), read it with read(<id>), then open the file. If the entry no longer matches the file, update it with write(entry_id: <id>) so it is current.`; prints nothing on `checked` or `unmapped`. |
| `trails-off-trail.sh` | after a file read, for runtimes with no before-read event | Posts the path to `/api/off-trail`; prints a signpost when an entry anchors it. Not wired where `trails-pre-read.sh` is. |
| `trails-edited.sh` | after a file edit | Posts the path to `/api/edited`; prints the entries anchored to it, to update or confirm before the session ends. |
| `trails-stop.sh` | stop | Posts to `/api/stop-check`; prints the runtime's block form while gaps or edited entries remain. |

Environment, set in the hook command:

| Variable | Default | Meaning |
|---|---|---|
| `TRAILS_URL` | `http://` plus `TRAILS_ADDR`, else `http://127.0.0.1:7777` | Server address. The repo is `CLAUDE_PROJECT_DIR` when set, else the payload `cwd`, else the working directory; its project id is read from the nearest `.trail/id` at or above it and sent as `project`. |
| `TRAILS_ADDR` | `127.0.0.1:7777` | Host and port of the server, the same variable the `trails` commands read. |
| `TRAILS_BIN` | `trails` | Binary the session-start hook runs as `trails serve --addr <addr>` when it autostarts; a second `trails serve` on the same home exits 1. |
| `TRAILS_SESSION_FIELD` | `session_id` | Dotted stdin JSON path holding the runtime session id. |
| `TRAILS_SESSION_ENV` | unset | Name of an environment variable that holds the id; wins over the stdin field when set. |
| `TRAILS_PATH_FIELD` | `tool_input.file_path` | Dotted stdin JSON path holding the read or edited path. |
| `TRAILS_CONTEXT_FORMAT` | `plain` | `plain` prints text, `hook-json` prints `hookSpecificOutput.additionalContext`, `cursor` prints `additional_context`. |
| `TRAILS_EVENT` | per script | `hookEventName` in the `hook-json` form, for runtimes that name the event differently (Gemini CLI `AfterTool`). |
| `TRAILS_BLOCK_FORMAT` | `block` | `block` prints `{"decision":"block"}`, `deny` prints `{"decision":"deny"}`, `cursor` prints `followup_message`. |

## Hooks that read the files

Four stubs, `trails-hook-subagent-start.sh`, `trails-hook-pre-read.sh`, `trails-hook-bash-read.sh` and `trails-hook-guard.sh`, run `trails hook <event>`, which answers from the checkout's files with no server, `curl` or `jq`. A missing, old or failing `trails` prints nothing and exits 0.

`trails-hook-guard.sh` refuses an edit, write or shell command that changes `.trail/confirm/` or `.trail/exports.jsonl`, in a checkout on files (or one that already has either), with the reason `confirm(entry_id) through the MCP` or `trails export`. `TRAILS_GATE=off` does not lift it. It reads the command text and is a net with holes: a script run by name (`bash forge.sh`), what git does on a branch switch or merge, a folder above `.trail` (`rm -rf .`), a path built at run time (`read p; echo x >> $p`), a link the same command makes, a tool other than Edit, Write, MultiEdit, NotebookEdit and Bash. The full list and what it refuses are in [adapters](../../../docs/context/core/adapters.md#the-guard).
