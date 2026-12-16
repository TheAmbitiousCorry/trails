# Shared hook scripts

Every script here is a stub: it runs `trails hook <event>` and prints what that prints. Copy this directory to `.trail/hooks/` in the project and point each runtime's hook wiring at it. The `trails` binary does the work, so the scripts need neither `curl` nor `jq`. A missing, old or failing `trails` (an old one exits 2 on `hook`, which Claude Code reads as a block) prints nothing and exits 0, so a hook never blocks a turn. The one line a stub does print is the session-start notice `Trails: the trails binary is not on PATH; the MCP entry runs trails mcp, see adapters/README.md`, followed by the project id and runtime session id it can read from `.trail/id` and the payload.

| Script | Runs | Event | Does |
|---|---|---|---|
| `trails-session-start.sh` | `trails hook session-start` | session start | Registers the repo with the server, starting it first when none answers (`trails serve --addr <addr>`, output to `<home>/server.log`); prints `Trails project: <id>` and `Trails runtime_session_id: <id>`; in a checkout on files adds one line saying where the map is, the commands that find the right file and how many files under `.trail/` are uncommitted. |
| `trails-pre-read.sh` | `trails hook read-gate` | before a file read | Asks the server (`/api/pre-read`); on `turned_back` or `unstarted` denies the read in the Claude Code `PreToolUse` form with a reason that opens `Read refused because`, names the entry, and ends with the `write(entry_id: <id>)` call that updates an entry the file has outgrown. Nothing on `checked`, `unmapped` or an unreachable server. |
| `trails-off-trail.sh` | `trails hook off-trail` | after a file read, for runtimes with no before-read event | Posts the path to `/api/off-trail`; prints a signpost when an entry anchors it. |
| `trails-edited.sh` | `trails hook edited` | after a file edit | On files: names the written rules that name the edited file, once per agent and document. Otherwise posts the path to `/api/edited` and prints the entries anchored to it, to update or confirm before the session ends. |
| `trails-compact.sh`, `trails-session-end.sh` | `trails hook compact`, `session-end` | compaction, end of session | Tell the server the runtime compacted the agent's context or ended its session; print nothing. |
| `trails-stop.sh` | `trails hook stop` | stop | Posts to `/api/stop-check`; prints the runtime's block form while gaps or edited entries remain. |
| `trails-subagent-start.sh` | `trails hook subagent-ids` | subagent start | Prints the subagent's project id and its own runtime session id. |
| `trails-bash-read.sh` | `trails hook bash-off-trail` | after a shell command | Records each repo file the command names (five at most) as off-trail; prints a signpost when an entry anchors one. Denies nothing. |
| `trails-hook-subagent-start.sh`, `trails-hook-pre-read.sh`, `trails-hook-bash-read.sh` | `trails hook subagent-start`, `pre-read`, `bash-read` | subagent start, before a read, before a shell read | Answer from the checkout's files, no server: a notice for a subagent, and a refusal that carries the text of the written rules naming the file, once per agent and document, three per agent. |
| `trails-hook-guard.sh` | `trails hook guard` | before an edit, write or shell command | Refuses a change to `.trail/confirm/` or `.trail/exports.jsonl`. Below. |

Environment, set in the hook command (read by `trails hook`):

| Variable | Default | Meaning |
|---|---|---|
| `TRAILS_URL` | `http://` plus `TRAILS_ADDR`, else `http://127.0.0.1:` plus `TRAILS_PORT`, else the address in `<home>/server` while its process is alive, else `http://127.0.0.1:7777` | Server address. The repo is `CLAUDE_PROJECT_DIR` when set, else the payload `cwd`, else the working directory; its project id is read from the nearest `.trail/id` at or above it and sent as `project`. |
| `TRAILS_HOME` | `~/.trail` | Where the server file, the server log and each agent's gate state live. |
| `TRAILS_BIN` | `trails` | The binary the stubs run, and the one session start runs as `serve` when it autostarts; a second `trails serve` on the same home exits 1. |
| `TRAILS_GATE` | on | `off` switches the read gates off (`pre-read`, `bash-read`). It does not touch the guard. |
| `TRAILS_SESSION_FIELD` | `session_id` | Dotted stdin JSON path holding the runtime session id; inside a subagent `/<agent_id>` is appended. |
| `TRAILS_SESSION_ENV` | unset | Name of an environment variable that holds the id; wins over the stdin field when set. |
| `TRAILS_PATH_FIELD` | per script | Dotted stdin JSON path holding the read or edited path. |
| `TRAILS_CONTEXT_FORMAT` | `plain` | `plain` prints text, `hook-json` prints `hookSpecificOutput.additionalContext`, `cursor` prints `additional_context`. |
| `TRAILS_EVENT` | per script | `hookEventName` in the `hook-json` form, for runtimes that name the event differently (Gemini CLI `AfterTool`). |
| `TRAILS_BLOCK_FORMAT` | `block` | `block` prints `{"decision":"block"}`, `deny` prints `{"decision":"deny"}`, `cursor` prints `followup_message`. |

## The guard

`trails-hook-guard.sh` refuses an edit, write or shell command that changes `.trail/confirm/` or `.trail/exports.jsonl`, in a checkout on files (or one that already has either), with the reason `confirm(entry_id) through the MCP` or `trails export`. `TRAILS_GATE=off` does not lift it. It reads the command text and is a net with holes: a script run by name (`bash forge.sh`), what git does on a branch switch or merge, a folder above `.trail` (`rm -rf .`), a path built at run time (`read p; echo x >> $p`), a link the same command makes, a tool other than Edit, Write, MultiEdit, NotebookEdit and Bash. The full list and what it refuses are in [adapters](../../../docs/context/core/adapters.md#the-guard).
