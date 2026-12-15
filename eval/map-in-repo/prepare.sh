#!/usr/bin/env bash
# Build the two arms of the section trial from a read-only MyDot checkout.
#   prepare.sh [--scratch DIR] [--mydot DIR] [--trails BIN]
# arm-plain:    MyDot HEAD, the three specs left as they are.
# arm-sections: the same tree, with the three specs moved to .trail/spec/ by `trails import` (stubs at the old paths).
# Both lose project instructions and hooks, and both end as a new repository of one commit: no MyDot history, no remote, so the original
# files cannot be read back from git in either arm (in the sections arm a plain `git show` would otherwise print the unsplit spec). The trails binary is copied to <scratch>/bin-sections, which only the sections arm gets on its PATH.
# The sections arm needs a trails binary built before the commit that removed `trails import` (the trial failed its bar, see docs/plans/map-in-repo.md); this script is kept as the record of how the trial was set up.
# It never reads the answer key and never touches MyDot, ~/.trail or port 7777.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
scratch=${TRIAL_SCRATCH:-$HOME/.cache/claude-scratch/trails-trial}
mydot=${MYDOT:-$HOME/Work/Nibble/code/MyDot}
bin=""
while [ $# -gt 0 ]; do
  case $1 in
    --scratch) scratch=$2; shift 2 ;;
    --mydot) mydot=$2; shift 2 ;;
    --trails) bin=$2; shift 2 ;;
    *) echo "prepare.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done
specs="agreements drive email_signatures"
dir=docs/context/core

if [ -z "$bin" ]; then
  mkdir -p "$scratch/bin-sections"
  (cd "$here/../../server" && go build -o "$scratch/bin-sections/trails" ./cmd/trails)
else
  mkdir -p "$scratch/bin-sections"
  cp "$bin" "$scratch/bin-sections/trails"
fi
trails=$scratch/bin-sections/trails
head=$(git -C "$mydot" rev-parse HEAD)

clone() { # arm
  local d=$scratch/arm-$1
  rm -rf "$d"
  git clone -q --depth 1 --no-local "file://$mydot" "$d" 2>/dev/null || git clone -q --depth 1 "file://$mydot" "$d"
  [ "$(git -C "$d" rev-parse HEAD)" = "$head" ] || { echo "prepare.sh: clone is not at MyDot HEAD" >&2; exit 1; }
  (
    cd "$d"
    # project instructions, hooks and agent tooling: neither arm gets any
    rm -rf .claude CLAUDE.md .mcp.json lefthook.yml .serena .impeccable .roast .trail
    find . -path ./.git -prune -o \( -name CLAUDE.md -o -name AGENTS.md -o -name GEMINI.md -o -name .claude \) -print0 | xargs -0 -r rm -rf
    rm -rf .git/hooks && mkdir .git/hooks
  )
}

commit() { # arm message: throw the clone's history away and start one commit
  rm -rf "$scratch/arm-$1/.git"
  git -C "$scratch/arm-$1" init -q -b main
  git -C "$scratch/arm-$1" add -A
  git -C "$scratch/arm-$1" -c user.name=trial -c user.email=trial@example.test -c core.hooksPath=/dev/null commit -q -m "$2"
}

clone plain
commit plain "trial setup: no project instructions or hooks"

clone sections
(
  cd "$scratch/arm-sections"
  for s in $specs; do
    "$trails" import --repo . --init --sign docs --created 2026-12-15 "$dir/$s.md" | tee "$scratch/import-$s.txt"
  done
  "$trails" check --repo . | tee "$scratch/import-check.txt"
)
commit sections "trial setup: no project instructions or hooks, three specs imported"
echo "ready: $scratch/arm-plain $scratch/arm-sections (MyDot $head)"
