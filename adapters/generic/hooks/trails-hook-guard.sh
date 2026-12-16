#!/bin/sh
# trails hook guard: refuses an edit, write or Bash command that changes .trail/confirm/ or .trail/exports.jsonl. Answered by the trails binary from the payload alone, no server. A missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook guard) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
