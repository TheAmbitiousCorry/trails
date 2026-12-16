#!/bin/sh
# SessionStart hook: registers the repo with the server (starting it when none answers), then prints the project id, the runtime session id and, on files, where the map is. Answered by `trails hook session-start`.
# With no trails binary it prints the line below and, from .trail/id and the payload, what it can: a missing binary must not hide the project id. A binary that fails prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}
if command -v "$trails" >/dev/null 2>&1; then
  out=$("$trails" hook session-start) || exit 0
  [ -z "$out" ] || printf '%s\n' "$out"
  exit 0
fi
nl='
'
text="Trails: the trails binary is not on PATH; the MCP entry runs trails mcp, see adapters/README.md"
input=$(cat)
have_jq=; command -v jq >/dev/null 2>&1 && have_jq=1
field() { [ -n "$have_jq" ] && printf '%s' "$input" | jq -r --arg f "$1" 'getpath($f | split(".")) // empty | tostring' 2>/dev/null; }
dir=${CLAUDE_PROJECT_DIR:-}; [ -n "$dir" ] || dir=$(field cwd); [ -n "$dir" ] || dir=$PWD
while [ ! -f "$dir/.trail/id" ]; do
  [ "$dir" != / ] && [ "$dir" != . ] || { dir=; break; }
  dir=$(dirname "$dir")
done
if [ -z "$dir" ]; then
  text="$text${nl}Trails: this repo has no .trail/id; run trails register to put it on the trail"
else
  text="$text${nl}Trails project: $(tr -d ' \t\r\n' < "$dir/.trail/id")"
  sid=
  case "${TRAILS_SESSION_ENV:-}" in ''|*[!A-Za-z0-9_]*) ;; *) eval "sid=\${$TRAILS_SESSION_ENV:-}" ;; esac
  if [ -z "$sid" ]; then
    sid=$(field "${TRAILS_SESSION_FIELD:-session_id}"); aid=$(field agent_id)
    [ -z "$sid" ] || [ -z "$aid" ] || sid=$sid/$aid
  fi
  [ -z "$sid" ] || text="$text${nl}Trails runtime_session_id: $sid"
fi
case "${TRAILS_CONTEXT_FORMAT:-plain}" in
  hook-json) [ -n "$have_jq" ] && { jq -cn --arg e "${TRAILS_EVENT:-SessionStart}" --arg t "$text" '{hookSpecificOutput: {hookEventName: $e, additionalContext: $t}}'; exit 0; } ;;
  cursor) [ -n "$have_jq" ] && { jq -cn --arg t "$text" '{additional_context: $t}'; exit 0; } ;;
esac
printf '%s\n' "$text"
