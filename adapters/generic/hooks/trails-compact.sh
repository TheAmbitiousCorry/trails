#!/bin/sh
# Compaction hook: tells the server the runtime compacted (or is about to compact) the agent's context, so reads made before it stop counting. Prints nothing. Answered by `trails hook compact`; a missing, old or failing binary prints nothing and exits 0.
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook compact) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
