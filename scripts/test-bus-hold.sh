#!/usr/bin/env bash
# Runs the shell text the Claude Code bus module puts in front of a priced command, with stand-ins for the binary: only exit 75 from the hold may stop the command.
set -u
cd "$(dirname "$0")/.."
module=adapters/claude-code/bus/register.ts

# The text between the quoted command and the newline before the command itself, as the module writes it.
tail=$(sed -n 's/.*--command ${quote(command)}\(.*\)\\n${command}`.*/\1/p' "$module")
[ -n "$tail" ] || { echo "FAIL: could not read the hold line out of $module"; exit 1; }

fails=0
check() { # name, stand-in for the hold, expected exit, expected stdout
  out=$(bash -c "$2 bus hold --pid \$\$ --command 'echo ran'$tail
echo ran" 2>/dev/null); code=$?
  if [ "$code" != "$3" ] || [ "$out" != "$4" ]; then
    echo "FAIL: $1: exit $code, stdout '$out'; want exit $3, stdout '$4'"; fails=$((fails + 1))
  fi
}
check "the hold succeeds" true 0 ran
check "the hold fails" false 0 ran
check "the binary has no bus command" "sh -c 'exit 2' --" 0 ran
check "the binary is missing" /no/such/trails 0 ran
check "the queue says not yet" "sh -c 'exit 75' --" 75 ""

[ "$fails" = 0 ] && echo "bus hold line: ok" || exit 1
