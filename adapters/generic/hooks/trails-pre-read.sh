#!/bin/sh
# Before-read hook: asks the server whether the agent has read the entry that anchors the path it is about to open, and denies the read when it has not, saying why. TRAILS_PATH_FIELD names the stdin JSON field holding the path. Answered by `trails hook read-gate`; a missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook read-gate) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
