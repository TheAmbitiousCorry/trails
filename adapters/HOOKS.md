# Hook facts per runtime

Verified against each runtime's official documentation on 2026-10-27. Anything marked unverified needs one real stdin payload captured before the wiring is trusted. Step 10 of the walking skeleton builds from this file.

| | Claude Code | Codex CLI | Gemini CLI | Cursor |
|---|---|---|---|---|
| Hooks file | `.claude/settings.json`, key `hooks` | `.codex/hooks.json` (trusted project) | `.gemini/settings.json`, key `hooks` | `.cursor/hooks.json`, `version: 1` |
| MCP file and entry | `.mcp.json`: `{"command":"trails","args":["mcp"]}`, the stdio shim | `.codex/config.toml`: `[mcp_servers.trails] url = ...` | `.gemini/settings.json`: `{"httpUrl": ...}` (`url` means SSE, wrong) | `.cursor/mcp.json`: `{"url": ...}` |
| After-read event | `PostToolUse`, matcher `Read\|Grep\|Glob` | `PostToolUse`, but reads go through shell, no path field: off-trail unsupported | `AfterTool`, matcher `read_.*`, tools `read_file`, `grep_search`, `glob` | `postToolUse`, matcher `Read` |
| Before-read event | `PreToolUse`, matcher `Read\|Grep\|Glob`; unverified, taken from memory and not yet checked against the docs | none recorded: after-read only | none recorded: after-read only | none recorded: after-read only |
| Deny the read | `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":...}}`, exit 0; verified for matcher `Bash` on 2026-12-15 (see Probe below), still unverified for `Read\|Grep\|Glob` (exit 2 with the reason on stderr is the older form) | n/a | n/a | n/a |
| Reply the agent sees | stdout JSON `hookSpecificOutput.additionalContext` | `hookSpecificOutput.additionalContext` | `hookSpecificOutput.additionalContext` | `additional_context` |
| Shell read | `PostToolUse`, matcher `Bash`; paths taken from `tool_input.command` tokens that exist as files, recorded as off-trail and never denied | n/a | n/a | n/a |
| After-edit event | `PostToolUse`, matcher `Edit\|Write\|MultiEdit\|NotebookEdit` | none recorded: no edit gate | none recorded: no edit gate | `afterFileEdit`, unverified |
| Subagent start | `SubagentStart`, prints `Trails project` and `Trails runtime_session_id` | none recorded | none recorded | none recorded |
| Subagent start context | `SubagentStart` `hookSpecificOutput.additionalContext`; verified to reach an `Explore` agent and a custom agent whose tools are `Bash, Read` (Probe below); the parent's `SessionStart` context does not reach a subagent, and `CLAUDE.md` did not reach a haiku one but did reach `general-purpose` workers on sonnet (step 3b), so the notice assumes neither | none recorded | none recorded | none recorded |
| Before shell read | `PreToolUse`, matcher `Bash`: `tool_input.command`, `cwd`, `agent_id`, `agent_type` in the payload; the deny reason reaches the subagent as the tool error `PreToolUse:Bash hook error: <reason>`; verified | none recorded | none recorded | none recorded |
| Refuse a write | `PreToolUse`, matcher `Edit\|Write\|MultiEdit\|NotebookEdit\|Bash`: `tool_input.file_path` (`notebook_path` for NotebookEdit) or `tool_input.command`, and `cwd`; the same deny form as above; the payload of the edit tools is unverified | none recorded | none recorded | none recorded |
| Compaction event | `PostCompact` (and `PreCompact`), `trigger` `manual` or `auto`; wired as `trails hook compact` | `PostCompact` (and `PreCompact`); same | `PreCompress` only, before; `trigger` | `preCompact` only, before; `trigger`; unverified, the docs URL redirects to a Grok Build page |
| Session end event | `SessionEnd` with `reason` (`clear`, `resume`, `logout`, `prompt_input_exit`, `other`); wired as `trails hook session-end` | `SessionEnd` (archive, normal close, 30 minutes idle; not for subagents) | `SessionEnd` with `reason` (`exit`, `clear`, `logout`, `prompt_input_exit`, `other`) | `sessionEnd`; unverified |
| Session restarted after a clear or compaction | `SessionStart` `source` `clear` or `compact` | `SessionStart` `source` `clear` or `compact` | `SessionStart` `source` `clear` | none recorded |
| Stop event | `Stop` | `Stop` | `AfterAgent` | `stop` |
| Block the stop | `{"decision":"block","reason":...}` or exit 2 | same | `{"decision":"deny","reason":...}` or exit 2 | `{"followup_message":...}`, a follow-up turn, capped by `loop_limit` |
| Subagent stop | `SubagentStop`, same block form as `Stop` | none recorded | none recorded | none recorded |
| Re-entry visible | `stop_hook_active` | `stop_hook_active` | `stop_hook_active` | `loop_count` |
| Runtime session id | stdin `session_id`, with `/agent_id` appended inside a subagent | stdin `session_id` | stdin `session_id`, env `GEMINI_SESSION_ID` | stdin `conversation_id` |
| Path field on read | verified: Read `tool_input.file_path`, Grep and Glob `tool_input.path` | n/a | unverified, tool param is `file_path` | unverified |
| Path field on edit | `tool_input.file_path` | n/a | n/a | `file_path` (unverified) |

Every hook takes the repo from `CLAUDE_PROJECT_DIR` when set, else stdin `cwd` when the payload has it, else their own working directory; `cwd` is unverified outside Claude Code. The nearest `.trail/id` at or above the repo gives the project id the scripts send as `project`; the server address is `TRAILS_URL`, else `TRAILS_ADDR`, else `127.0.0.1:7777`; the scripts are stubs for `trails hook <event>`, see adapters.md.

The before-read rows were added with `trails-pre-read.sh` and are not part of the 2026-10-27 verification: a runtime may have a before-tool event that this file does not record (Gemini CLI `BeforeTool`, Cursor `preToolUse`, Codex `PreToolUse` are believed to exist, all unverified), and until one is checked against the docs and a real payload is captured it keeps the after-read signpost. The pre-read script reads the same path fields as the after-read one, `tool_input.file_path` for `Read` and `tool_input.path` for `Grep` and `Glob`, which stay unverified for `PreToolUse`; a `Grep` or `Glob` with no `path` has nothing to ask about and passes.

Known limits: Codex gets the stop check only. Gemini CLI's docs carry a notice that it was replaced by Antigravity CLI in June 2026; check the target before wiring. Cursor's stop hook cannot block, it schedules a follow-up turn, which the server's `blocks` counter still bounds.

The Claude Code MCP entry is the stdio shim `trails mcp`, which sends `X-Trails-Project` from the nearest `.trail/id` at or above `CLAUDE_PROJECT_DIR` (else its working directory), so `session_start` needs no `project` there; the other runtimes keep their HTTP entries and pass `project`.

The hooks know the runtime's session id, not the Trails one. A session-start hook (Claude Code `SessionStart`, Codex `SessionStart`, Gemini `SessionStart`, Cursor `sessionStart`) prints `Trails project: <id>` and `Trails runtime_session_id: <id>` into context; the agent passes both to `session_start`, and the four hook endpoints take the project and the runtime id and resolve the open Trails session from them.

Sources: code.claude.com/docs/en/hooks, code.claude.com/docs/en/mcp, developers.openai.com/codex/hooks, developers.openai.com/codex/mcp, geminicli.com/docs/hooks/reference/, geminicli.com/docs/tools/mcp-server/, cursor.com/docs/hooks, cursor.com/docs/mcp.

## Probe, 2026-12-15

`claude -p --model haiku --setting-sources project` in a scratch repo under bubblewrap (empty home but for the login credentials), with project hooks that only logged and answered: a `SubagentStart` hook printing `additionalContext` with a marker line, and a `PreToolUse` `Bash` hook that denied `cat secret.txt` once per `agent_id` with a marker reason. The parent was told to start one agent and to report any marker line it was given and the result of the `cat`.

- `Explore` (`agent_type: Explore`): the marker line came back verbatim, the `cat` was refused with the reason as the tool error, both hooks logged the same `agent_id`.
- A project agent with `tools: Bash, Read` (`agent_type: few`): the same; the retry of the same command ran and returned the file.
- The parent's own context held no marker line, which is why the subagent hook has to carry its own notice.

The `files-only` hooks (`trails hook subagent-start|pre-read|bash-read`, stubs `adapters/generic/hooks/trails-hook-*.sh`) rely on exactly these: the notice in `SubagentStart`, and a refusal that carries the rule text in `permissionDecisionReason`. `PreToolUse` for `Read`, `Grep` and `Glob` fires in subagents by the plan's earlier measurement (`general-purpose` only); its payload fields are still unverified.
