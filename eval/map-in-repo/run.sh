#!/usr/bin/env bash
# The section trial runner.
#
#   run.sh trial QUESTIONS [--repeats N] [--jobs N] [--out DIR] [--arms "plain sections"] [--only QID]
#
# QUESTIONS is questions.json as it is (see questions.py for the shapes it takes) or a text file, one question per line: `ID<TAB>question text`.
# Blank lines and lines starting with # are skipped.
# For each question, each arm and each repeat it starts one fresh headless agent (claude -p, model sonnet, project settings only,
# strict MCP config, no session persistence, stream-json saved) in that arm's folder, with Read, Grep, Glob and Bash and no
# write tool, inside a bubblewrap sandbox: the arm is mounted read-only, the home directory is empty except for the login
# credentials, and the answer key, ~/.trail and the other arm are not there. At most --jobs (default 3) run at once.
# Both arms have the same four tools. The prompt is the question and one line per arm saying where the specs are and the commands to read them:
# the sections arm gets search, outline and read, the plain arm grep and reading by line range. It never names a file or section.
#
# Output, under --out (default <scratch>/runs/<UTC time>):
#   <q>-<arm>-r<k>.jsonl   the stream-json transcript     <q>-<arm>-r<k>.json   the record (answer, characters delivered, files, tokens, seconds)
#   records.jsonl          every record                    summary.tsv           one row per run
# The runner records; it does not score: `blind.py RUN_DIR` makes the files for the graders and `score.py` tallies their grades. Exit 0 when every run finished and produced an answer, 1 otherwise.
# Arms are built by prepare.sh. Scratch folder: $TRIAL_SCRATCH, default ~/.cache/claude-scratch/trails-trial.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
scratch=${TRIAL_SCRATCH:-$HOME/.cache/claude-scratch/trails-trial}
# one equal line per arm: where the specs are and how to read them
line_plain='The specs are in docs/context/core/. Find lines with grep, and read a file by line range (Read with offset and limit, or sed -n).'
line_sections='The specs are in .trail/spec/. Find sections with `trails search <words> [--in <spec>]`, list a spec'"'"'s sections with `trails outline <spec>`, and print one with `trails read <spec>#<section>` (a long one comes in parts).'

# sandbox_args ARM fills SB (bwrap arguments) and SB_PATH. The arm folder is read-only; the home directory is empty but for the login credentials.
sandbox_args() {
  local arm=$1 dir=$scratch/arm-$1
  SB_PATH=/usr/local/bin:/usr/bin:/bin
  [ "$arm" = sections ] && SB_PATH=$scratch/bin-sections:$SB_PATH
  SB=(--ro-bind / / --dev /dev --proc /proc --tmpfs /tmp --tmpfs "$HOME"
    --bind "$HOME/.claude/.credentials.json" "$HOME/.claude/.credentials.json"
    --ro-bind "$dir" "$dir" --chdir "$dir" --unshare-pid --die-with-parent)
  [ "$arm" = sections ] && SB+=(--ro-bind "$scratch/bin-sections" "$scratch/bin-sections")
  return 0
}

one() { # out questions qid arm rep
  local out=$1 qf=$2 qid=$3 arm=$4 rep=$5
  local q name=$qid-$arm-r$rep
  q=$(awk -F'\t' -v id="$qid" '$1==id {sub(/^[^\t]*\t/, ""); print; exit}' "$qf")
  [ -n "$q" ] || { echo "run.sh: no question $qid" >&2; return 1; }
  local armline=$line_plain
  [ "$arm" = sections ] && armline=$line_sections
  local prompt="$q

$armline"
  sandbox_args "$arm"
  local t0 t1 code
  t0=$(date +%s.%N)
  env -i HOME="$HOME" PATH="$SB_PATH" TERM=dumb LANG=C.UTF-8 CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 \
    bwrap "${SB[@]}" \
    timeout 1500 /usr/bin/claude -p "$prompt" \
      --model sonnet --setting-sources project --strict-mcp-config --no-session-persistence \
      --output-format stream-json --verbose --disable-slash-commands \
      --tools "Read,Grep,Glob,Bash" --allowedTools "Read,Grep,Glob,Bash" \
      >"$out/$name.jsonl" 2>"$out/$name.err" </dev/null
  code=$?
  t1=$(date +%s.%N)
  python3 -I "$here/record.py" "$out/$name.jsonl" "$qid" "$arm" "$rep" "$(awk -v a="$t0" -v b="$t1" 'BEGIN{printf "%.2f", b-a}')" "$code" >"$out/$name.json"
}

if [ "${1:-}" = _one ]; then shift; one "$@"; exit $?; fi

# selftest: show, from inside each arm's sandbox, what an agent can and cannot see. Exit 1 on a leak.
if [ "${1:-}" = selftest ]; then
  rc=0
  for arm in plain sections; do
    sandbox_args "$arm"
    echo "== $arm"
    env -i HOME="$HOME" PATH="$SB_PATH" bwrap "${SB[@]}" bash -c '
      fail=0
      chk() { if eval "$2"; then echo "ok    $1"; else echo "LEAK  $1"; fail=1; fi; }
      if [ "$1" = sections ]; then chk "trails on the PATH" "command -v trails >/dev/null"; else chk "no trails on the PATH" "! command -v trails >/dev/null"; fi
      chk "no ~/.trail" "[ ! -e \"$HOME/.trail\" ]"
      chk "no Work folder, so no MyDot source" "[ ! -e \"$HOME/Work\" ]"
      chk "no answer key or other arm" "[ ! -e \"$2/key\" ] && [ ! -e \"$2/arm-$([ $1 = plain ] && echo sections || echo plain)\" ]"
      chk "no CLAUDE.md or .claude in the arm" "[ ! -e CLAUDE.md ] && [ ! -e .claude ] && [ ! -e .mcp.json ] && [ ! -e lefthook.yml ]"
      chk "arm is read-only" "! touch probe 2>/dev/null"
      chk "one commit and no remote, so no history of the original files" "[ \$(git rev-list --all | wc -l) = 1 ] && [ -z \"\$(git remote)\" ] && [ -z \"\$(git stash list)\" ]"
      chk "no user CLAUDE.md or settings" "[ ! -e \"$HOME/.claude/CLAUDE.md\" ] && [ ! -e \"$HOME/.claude/settings.json\" ]"
      exit $fail' _ "$arm" "$scratch" || rc=1
  done
  exit $rc
fi

mode=${1:-}
[ "$mode" = trial ] || { echo "usage: run.sh trial QUESTIONS [--repeats N] [--jobs N] [--out DIR] [--arms \"plain sections\"] [--only QID]" >&2; exit 2; }
shift
qf=${1:-}
[ -n "$qf" ] && [ -f "$qf" ] || { echo "run.sh: questions file needed: run.sh trial QUESTIONS" >&2; exit 2; }
shift
repeats=2 jobs=3 arms="plain sections" only="" out=""
while [ $# -gt 0 ]; do
  case $1 in
    --repeats) repeats=$2; shift 2 ;;
    --jobs) jobs=$2; shift 2 ;;
    --out) out=$2; shift 2 ;;
    --arms) arms=$2; shift 2 ;;
    --only) only=$2; shift 2 ;;
    *) echo "run.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done
[ "$jobs" -le 3 ] || { echo "run.sh: at most 3 runs at a time" >&2; exit 2; }
for a in $arms; do [ -d "$scratch/arm-$a" ] || { echo "run.sh: $scratch/arm-$a is missing: run prepare.sh" >&2; exit 2; }; done
command -v bwrap >/dev/null || { echo "run.sh: bwrap is needed for the sandbox" >&2; exit 2; }
[ -n "$out" ] || out=$scratch/runs/$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$out"
case $qf in
  *.json) python3 -I "$here/questions.py" "$qf" "$out/questions.tsv" || exit 2 ;;
  *) cp "$qf" "$out/questions.tsv" ;;
esac
qf=$out/questions.tsv

# canary: the real server must not be touched; a 7777 answer is only reported, the sandbox has no route to ~/.trail
jobsfile=$out/jobs.txt
: >"$jobsfile"
ids=$(grep -v '^[[:space:]]*\(#\|$\)' "$qf" | cut -f1)
for r in $(seq 1 "$repeats"); do
  for id in $ids; do
    [ -z "$only" ] || [ "$only" = "$id" ] || continue
    for a in $arms; do printf '%s\t%s\t%s\n' "$id" "$a" "$r" >>"$jobsfile"; done
  done
done
echo "runs: $(wc -l <"$jobsfile"), jobs: $jobs, out: $out" >&2

before=$(stat -c %Y "$HOME/.trail" 2>/dev/null || echo none)
xargs -a "$jobsfile" -d '\n' -P "$jobs" -I{} bash -c 'IFS=$'"'"'\t'"'"' read -r id arm rep <<<"$1"; "$0" _one "$2" "$3" "$id" "$arm" "$rep"' "$here/run.sh" {} "$out" "$out/questions.tsv"
after=$(stat -c %Y "$HOME/.trail" 2>/dev/null || echo none)
[ "$before" = "$after" ] || echo "run.sh: WARNING ~/.trail changed during the run" >&2

cat "$out"/*.json >"$out/records.jsonl" 2>/dev/null
python3 -I - "$out" <<'PY'
import json, sys, statistics as st
out = sys.argv[1]
rows = [json.loads(l) for l in open(out + "/records.jsonl") if l.strip()]
rows.sort(key=lambda r: (r["q"], r["arm"], r["rep"]))
with open(out + "/summary.tsv", "w") as f:
    f.write("q\tarm\trep\tok\tchars_read\tfiles\ttool_calls\ttokens\tseconds\n")
    for r in rows:
        f.write("\t".join(str(x) for x in (r["q"], r["arm"], r["rep"], r["ok"], r["chars_read"], r["n_files_read"], r["tool_calls"], r["tokens"]["total"], round(r["seconds"], 1))) + "\n")
print(open(out + "/summary.tsv").read())
for arm in sorted({r["arm"] for r in rows}):
    c = [r["chars_read"] for r in rows if r["arm"] == arm]
    print(f"{arm}: {len(c)} runs, median chars read {st.median(c):.0f}")
bad = [r for r in rows if not r["ok"] or not r["answer"].strip()]
sys.exit(1 if bad else 0)
PY
