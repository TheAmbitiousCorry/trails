#!/bin/sh
# End-of-session hook: tells the server the runtime's session ended. Prints nothing. Answered by `trails hook session-end`; a missing, old or failing binary prints nothing and exits 0.
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook session-end) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
