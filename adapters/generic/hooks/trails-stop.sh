#!/bin/sh
# Stop hook: blocks the stop while the Trails session is open. TRAILS_BLOCK_FORMAT is block (default), deny or cursor. Answered by `trails hook stop`; a missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook stop) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
