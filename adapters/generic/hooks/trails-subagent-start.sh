#!/bin/sh
# SubagentStart hook: tells a subagent its project id and its own runtime session id. Answered by `trails hook subagent-ids`; a missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook subagent-ids) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
