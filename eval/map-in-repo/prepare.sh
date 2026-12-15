#!/usr/bin/env bash
# Build the two arms of the section trial from a read-only MyDot checkout.
#   prepare.sh [--scratch DIR] [--mydot DIR] [--trails BIN]
# arm-plain:    MyDot HEAD, the three specs left as they are.
# arm-sections: the same tree, with the three specs moved to .trail/spec/ by `trails import` (stubs at the old paths).
# Both lose project instructions and hooks, and both end as a new repository of one commit: no MyDot history, no remote, so the original
# files cannot be read back from git in either arm (in the sections arm a plain `git show` would otherwise print the unsplit spec). The trails binary is copied to <scratch>/bin-sections, which only the sections arm gets on its PATH.
# The sections arm needs a trails binary built before the commit that removed `trails import` (the trial failed its bar, see docs/plans/map-in-repo.md); this script is kept as the record of how the trial was set up.
#
#   prepare.sh --probe [--scratch DIR] [--mydot DIR] [--trails BIN]
# builds the two arms of the step 3b probe instead, in <scratch> (default $PROBE_SCRATCH, else ~/.cache/claude-scratch/trails-probe):
# arm-a2: MyDot HEAD without MyDot's CLAUDE.md, .claude, hooks, .trail and git history; docs/context as it is plus docs/context/specs-index.md
#         (specindex.py, one line per spec) and a 6-line CLAUDE.md that names docs/context, the index, and to read the governing spec first.
# arm-c:  the same tree and index, plus .trail/{id,settings.yml} (docs: [docs/context]), the three files-only hook stubs in .trail/hooks, .claude/settings.json
#         that loads only those three hooks, and a CLAUDE.md of 6 lines that names the trails commands instead. The trails binary is built from this
#         worktree into <scratch>/bin-c; only arm c gets it on the PATH.
# It never reads the answer key and never touches MyDot, ~/.trail or port 7777.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
ARGS=("$@")
probe=0
scratch=${TRIAL_SCRATCH:-$HOME/.cache/claude-scratch/trails-trial}
mydot=${MYDOT:-$HOME/Work/Nibble/code/MyDot}
bin=""
while [ $# -gt 0 ]; do
  case $1 in
    --scratch) scratch=$2; shift 2 ;;
    --mydot) mydot=$2; shift 2 ;;
    --trails) bin=$2; shift 2 ;;
    --probe) probe=1; shift ;;
    *) echo "prepare.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done
if [ $probe = 1 ]; then
  scratch=${PROBE_SCRATCH:-$HOME/.cache/claude-scratch/trails-probe}
  for ((i = 1; i < ${#ARGS[@]}; i++)); do [ "${ARGS[i-1]}" = --scratch ] && scratch=${ARGS[i]}; done
fi
specs="agreements drive email_signatures"
dir=docs/context/core

if [ $probe = 1 ]; then
  head=$(git -C "$mydot" rev-parse HEAD)
  mkdir -p "$scratch/bin-c"
  if [ -z "$bin" ]; then (cd "$here/../../server" && go build -o "$scratch/bin-c/trails" ./cmd/trails); else cp "$bin" "$scratch/bin-c/trails"; fi
  hooks_src=$here/../../adapters/generic/hooks
  clone_probe() { # arm
    local d=$scratch/arm-$1
    rm -rf "$d"
    git clone -q --depth 1 --no-local "file://$mydot" "$d" 2>/dev/null || git clone -q --depth 1 "file://$mydot" "$d"
    [ "$(git -C "$d" rev-parse HEAD)" = "$head" ] || { echo "prepare.sh: clone is not at MyDot HEAD" >&2; exit 1; }
    (
      cd "$d"
      rm -rf .claude CLAUDE.md .mcp.json lefthook.yml .serena .impeccable .roast .trail
      find . -path ./.git -prune -o \( -name CLAUDE.md -o -name AGENTS.md -o -name GEMINI.md -o -name .claude \) -print0 | xargs -0 -r rm -rf
    )
    python3 -I "$here/specindex.py" "$d" docs/context docs/context/specs-index.md
  }
  clone_probe a2
  cat >"$scratch/arm-a2/CLAUDE.md" <<'EOF'
# Project rules
The written rules for this code are the specs in docs/context/, one Markdown file per area.
docs/context/specs-index.md lists every spec with one line each.
Before you answer about a file or a feature, read the spec that governs it.
Answer from what that spec says, and say so when no spec covers the question.
Do not guess when a spec exists: read it first, then answer from it.
EOF
  clone_probe c
  cat >"$scratch/arm-c/CLAUDE.md" <<'EOF'
# Project rules
The written rules are the specs in docs/context/; docs/context/specs-index.md lists each.
Before you answer about a file or a feature, read the spec that governs it.
Find one with `trails search <words>`; print it with `trails read <path>#<heading>`.
`trails look --path <file>` names what covers a file; `trails outline <path>` lists sections.
Answer from what that spec says, and say so when no spec covers the question.
EOF
  (
    cd "$scratch/arm-c"
    mkdir -p .trail/hooks .claude
    printf 'probe00c001\n' >.trail/id
    printf 'docs: [docs/context]\n' >.trail/settings.yml
    cp "$hooks_src"/trails-hook-subagent-start.sh "$hooks_src"/trails-hook-pre-read.sh "$hooks_src"/trails-hook-bash-read.sh .trail/hooks/
    python3 -I - <<'PY'
import json
def cmd(name):
    return {"type": "command", "command": '"$CLAUDE_PROJECT_DIR/.trail/hooks/trails-hook-%s.sh"' % name, "timeout": 5}
cfg = {"hooks": {
    "SubagentStart": [{"hooks": [cmd("subagent-start")]}],
    "PreToolUse": [{"matcher": "Read|Grep|Glob", "hooks": [cmd("pre-read")]}, {"matcher": "Bash", "hooks": [cmd("bash-read")]}],
}}
with open(".claude/settings.json", "w") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
PY
  )
  for a in a2 c; do
    rm -rf "$scratch/arm-$a/.git"
    git -C "$scratch/arm-$a" init -q -b main
    git -C "$scratch/arm-$a" add -A
    git -C "$scratch/arm-$a" -c user.name=probe -c user.email=probe@example.test -c core.hooksPath=/dev/null commit -q -m "probe setup: no MyDot instructions, hooks or history"
    echo "arm-$a: $(wc -c <"$scratch/arm-$a/CLAUDE.md") bytes in CLAUDE.md, $(grep -c '^- ' "$scratch/arm-$a/docs/context/specs-index.md") specs indexed"
  done
  echo "ready: $scratch/arm-a2 $scratch/arm-c $scratch/bin-c/trails (MyDot $head)"
  exit 0
fi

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
