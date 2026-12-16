#!/bin/sh
# After-edit hook: on files, names the written rules that name the file just edited; otherwise reports the path to the server and prints the entries anchored to it. Answered by `trails hook edited`; a missing, old or failing binary prints nothing and exits 0, so it never blocks a turn (an old binary exits 2 on "hook", which Claude Code reads as a block).
trails=${TRAILS_BIN:-trails}; command -v "$trails" >/dev/null 2>&1 || exit 0
out=$("$trails" hook edited) || exit 0
[ -z "$out" ] || printf '%s\n' "$out"
