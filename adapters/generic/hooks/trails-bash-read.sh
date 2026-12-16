#!/bin/sh
# After-shell hook: records each repo file a shell command names as off-trail. Nothing is denied. Answered by `trails hook bash-off-trail`; a missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook bash-off-trail) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
