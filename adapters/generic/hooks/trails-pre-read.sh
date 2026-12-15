#!/bin/sh
# Before-read hook: asks the server whether the agent has read the entry that anchors the path it is about to open, and denies the read when it has not, saying why and that an entry the file has outgrown is to be updated.
# TRAILS_PATH_FIELD names the stdin JSON field holding the path; by default the first present of tool_input.file_path and tool_input.path (Grep and Glob).
# Prints the Claude Code PreToolUse deny form on turned_back and unstarted; prints nothing, and so lets the read through, on checked, unmapped or an unreachable server.
. "$(dirname "$0")/trails-common.sh"
input=$(cat)
trails_init "$input"
id=$(trails_session_id "$input")
[ -n "$id" ] || exit 0
if [ -n "$TRAILS_PATH_FIELD" ]; then
  body=$(printf '%s' "$input" | jq -c --arg s "$id" --arg f "$TRAILS_PATH_FIELD" '{runtime_session_id: $s, path: (getpath($f | split(".")) // "" | tostring)}' 2>/dev/null) || exit 0
else
  body=$(printf '%s' "$input" | jq -c --arg s "$id" '{runtime_session_id: $s, path: ((.tool_input.file_path // .tool_input.path) // "" | tostring)}' 2>/dev/null) || exit 0
fi
[ "$(printf '%s' "$body" | jq -r .path)" != "" ] || exit 0
reply=$(printf '%s' "$body" | post_hook pre-read) || exit 0
reason=$(printf '%s' "$reply" | jq -r --arg p "$TRAILS_PROJECT" '
  def signposts: [.entries[] | "\(.entry_id) (\(.read_when))"] | join("; ");
  def update(id): "If \(if id == "<id>" then "an" else "the" end) entry no longer matches the file, update it with write(entry_id: \(id)) so it is current.";
  if .decision == "turned_back" and .total > 1 then "Read refused because Trails has \(.total) entries for this file and this session has read none of them. Read the one whose read_when matches your task, then open the file: \(signposts). \(update("<id>"))"
  elif .decision == "turned_back" then "Read refused because Trails has an entry for this file and this session has not read it: \(.entry_id), \(.read_when). Read it with read(\(.entry_id)) first, then open the file. \(update(.entry_id))"
  elif .decision == "unstarted" and .total > 1 then "Read refused because this repo has a Trails map with \(.total) entries for this file and no session is started. Start with session_start(task, project: \($p)), read the one whose read_when matches your task, then open the file: \(signposts). \(update("<id>"))"
  elif .decision == "unstarted" then "Read refused because this repo has a Trails map with an entry for this file (\(.entry_id), \(.read_when)) and no session is started. Start with session_start(task, project: \($p)), read it with read(\(.entry_id)), then open the file. \(update(.entry_id))"
  else empty end' 2>/dev/null)
[ -n "$reason" ] || exit 0
jq -cn --arg r "$reason" '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}'
