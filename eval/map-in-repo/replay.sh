#!/usr/bin/env bash
# Replays a repository's last 90 days through the drift rule (step 8 of docs/plans/map-in-repo.md) and exits nonzero when it warns more than 1.5 times per anchored file per quarter. The source repository is only read: it is cloned bare into a scratch folder first.
#
#   eval/map-in-repo/replay.sh <repo> <backup.db> [days]
#
# <backup.db> is a scratch copy of the project's database; only the paths of the file and range anchors of its entries are read from it, read-only. Set TRAILS_REPLAY_GATE=0 to replay the touch-based rule (the revert), TRAILS_REPLAY_MAX to move the limit.
set -euo pipefail
repo=${1:?usage: replay.sh <repo> <backup.db> [days]}
db=${2:?usage: replay.sh <repo> <backup.db> [days]}
days=${3:-90}
here=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

git clone --quiet --bare --local --no-hardlinks "$repo" "$work/repo.git"
python3 -I - "$db" >"$work/files.txt" <<'PY'
import sqlite3, sys
c = sqlite3.connect("file:%s?mode=ro&immutable=1" % sys.argv[1], uri=True)
for (p,) in c.execute("select distinct path_or_url from anchors where type in ('file','range') order by 1"):
    print(p)
PY

cd "$here/server"
TRAILS_REPLAY_REPO="$work/repo.git" TRAILS_REPLAY_FILES="$work/files.txt" TRAILS_REPLAY_DAYS="$days" \
	go test ./internal/drift -run TestReplayWarningsPerFilePerQuarter -count=1 -v
