package drift_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/drift"
)

var ctx = context.Background()

func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "gc.auto=0"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, repo, rel, content string) {
	t.Helper()
	p := filepath.Join(repo, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// body is n numbered lines; from the lines of `edit` on, the number is replaced by a word, so edit..edit+k rewrites k lines.
func body(n int, rewritten ...int) string {
	re := map[int]bool{}
	for _, i := range rewritten {
		re[i] = true
	}
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if re[i] {
			fmt.Fprintf(&b, "rewritten %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return b.String()
}

func span(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func repo(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	git(t, r, "init", "-q", "-b", "main")
	write(t, r, "src/a.go", body(60))
	write(t, r, "src/pkg/x.go", body(40))
	write(t, r, "src/pkg/y.go", body(40))
	git(t, r, "add", ".")
	git(t, r, "commit", "-q", "-m", "first")
	return r
}

// confirmed is what a confirmation of an entry anchored on a records: the git object of each anchor as it is now.
func confirmed(t *testing.T, r string, anchors ...doc.Anchor) map[string]string {
	t.Helper()
	ck := anchor.Checker{Repo: r}
	seen := map[string]string{}
	for _, a := range anchors {
		id, ok := ck.GitID(ctx, anchor.Anchor{Type: a.Type, PathOrURL: a.Path, RangeStart: a.Start, RangeEnd: a.End})
		if !ok {
			t.Fatalf("no git object for %s", a.Value)
		}
		seen[a.Value] = id
	}
	return seen
}

var (
	file = doc.Anchor{Type: "file", Value: "src/a.go", Path: "src/a.go"}
	dir  = doc.Anchor{Type: "dir", Value: "src/pkg", Path: "src/pkg"}
)

func check(r string, g drift.Gate, seen map[string]string, as ...doc.Anchor) []drift.Finding {
	return drift.Check(ctx, anchor.Checker{Repo: r}, g, as, seen)
}

func TestAOneLineTouchIsNotDrift(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file)
	write(t, r, "src/a.go", body(60, 7))
	git(t, r, "commit", "-qam", "touch")
	if got := check(r, drift.Default, seen, file); len(got) != 0 {
		t.Fatalf("one changed line of 60 is not drift: %+v", got)
	}
}

func TestAFunctionRewriteIsDrift(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file)
	write(t, r, "src/a.go", body(60, span(11, 30)...))
	got := check(r, drift.Default, seen, file)
	if len(got) != 1 || got[0].Anchor != "src/a.go" || !strings.Contains(got[0].Why, "20 of 60 lines") {
		t.Fatalf("a 20 line rewrite of 60 must warn once, naming the file and the size: %+v", got)
	}
}

func TestTheGateIsTheLargerOfTenLinesAndAQuarter(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file)
	write(t, r, "src/a.go", body(60, span(1, 14)...))
	if got := check(r, drift.Default, seen, file); len(got) != 0 {
		t.Errorf("14 of 60 is under a quarter (15): %+v", got)
	}
	write(t, r, "src/a.go", body(60, span(1, 15)...))
	if got := check(r, drift.Default, seen, file); len(got) != 1 {
		t.Errorf("15 of 60 is a quarter: %+v", got)
	}

	write(t, r, "src/small.go", body(8))
	git(t, r, "add", ".")
	git(t, r, "commit", "-qm", "small")
	small := doc.Anchor{Type: "file", Value: "src/small.go", Path: "src/small.go"}
	seen = confirmed(t, r, small)
	write(t, r, "src/small.go", body(8, span(1, 8)...))
	if got := check(r, drift.Default, seen, small); len(got) != 0 {
		t.Errorf("rewriting all of 8 lines is under 10: %+v", got)
	}
	write(t, r, "src/small.go", body(12, span(1, 12)...))
	if got := check(r, drift.Default, seen, small); len(got) != 1 {
		t.Errorf("12 lines changed is over 10: %+v", got)
	}
}

// Gate 0 is the revert: any change warns, which is the touch-based rule step 8 exists to replace.
func TestAGateOfZeroWarnsOnAnyTouchAndNeverOnNoChange(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file)
	if got := check(r, drift.Gate{}, seen, file); len(got) != 0 {
		t.Fatalf("an unchanged file is never drift: %+v", got)
	}
	write(t, r, "src/a.go", body(60, 7))
	if got := check(r, drift.Gate{}, seen, file); len(got) != 1 {
		t.Fatalf("gate 0 and one changed line: %+v", got)
	}
}

func TestGoneIsDrift(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file, dir)
	os.Remove(filepath.Join(r, "src/a.go"))
	os.RemoveAll(filepath.Join(r, "src/pkg"))
	got := check(r, drift.Default, seen, file, dir)
	if len(got) != 2 || !strings.Contains(got[0].Why, "gone") || !strings.Contains(got[1].Why, "gone") {
		t.Fatalf("a linked file and folder that are gone: %+v", got)
	}
}

func TestARangeDriftsWhenItsLinesChangeAndNotWhenOthersDo(t *testing.T) {
	r := repo(t)
	rng := doc.Anchor{Type: "range", Value: "src/a.go:5-10", Path: "src/a.go", Start: 5, End: 10}
	ck := anchor.Checker{Repo: r}
	h, err := ck.FileHash(ctx, anchor.Anchor{Type: "range", PathOrURL: "src/a.go", RangeStart: 5, RangeEnd: 10})
	if err != nil {
		t.Fatal(err)
	}
	rng.Hash = h
	seen := confirmed(t, r, rng)

	write(t, r, "src/a.go", body(60, span(20, 59)...))
	if got := check(r, drift.Default, seen, rng); len(got) != 0 {
		t.Fatalf("lines the range does not hold changed: %+v", got)
	}
	write(t, r, "src/a.go", body(60, 7))
	got := check(r, drift.Default, seen, rng)
	if len(got) != 1 || got[0].Anchor != "src/a.go:5-10" {
		t.Fatalf("one line inside the range changed: %+v", got)
	}
}

func TestAFolderCountsEveryFileUnderIt(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, dir)
	write(t, r, "src/pkg/x.go", body(40, 3))
	if got := check(r, drift.Default, seen, dir); len(got) != 0 {
		t.Fatalf("one line in a folder of 80: %+v", got)
	}
	write(t, r, "src/pkg/x.go", body(40, span(1, 12)...))
	write(t, r, "src/pkg/y.go", body(40, span(1, 12)...))
	if got := check(r, drift.Default, seen, dir); len(got) != 1 || !strings.Contains(got[0].Why, "24 of 80 lines") {
		t.Fatalf("24 of 80 lines is over a quarter and over ten: %+v", got)
	}
	git(t, r, "commit", "-qam", "rewrite")
	seen = confirmed(t, r, dir)
	write(t, r, "src/pkg/new.go", body(30))
	git(t, r, "add", "src/pkg/new.go")
	got := check(r, drift.Default, seen, dir)
	if len(got) != 1 {
		t.Fatalf("a new file of 30 lines in a folder of 80 is a change of 30: %+v", got)
	}
}

// The seen blob is found by its id, so rewriting history (a rebase, an amend, a filter-branch) that gives every commit a new id leaves it readable.
func TestARewrittenHistoryStillFindsTheBlob(t *testing.T) {
	r := repo(t)
	seen := confirmed(t, r, file)
	write(t, r, "src/a.go", body(60, span(11, 30)...))
	git(t, r, "commit", "-qam", "rewrite the function")
	before := git(t, r, "rev-parse", "HEAD")
	git(t, r, "rebase", "-q", "--root", "--exec", "git commit -q --amend --reset-author -m rewritten")
	if after := git(t, r, "rev-parse", "HEAD"); after == before {
		t.Fatal("fixture: the history was not rewritten")
	}
	git(t, r, "reflog", "expire", "--expire=now", "--all")
	git(t, r, "gc", "-q", "--prune=now")
	if got := check(r, drift.Default, seen, file); len(got) != 1 {
		t.Fatalf("the blob of the confirmation is still in the rewritten history: %+v", got)
	}
}

// A blob git no longer has (a squash that dropped it, then gc, or a clone that never fetched it) cannot be compared: no warning, no error.
func TestABlobGitNoLongerHasGivesNoVerdict(t *testing.T) {
	r := repo(t)
	write(t, r, "src/a.go", body(60, span(1, 40)...))
	seen := confirmed(t, r, file) // an uncommitted version, written to the object database by GitID
	git(t, r, "checkout", "-q", "--", "src/a.go")
	write(t, r, "src/a.go", body(60, span(20, 59)...))
	git(t, r, "commit", "-qam", "other")
	git(t, r, "reflog", "expire", "--expire=now", "--all")
	git(t, r, "gc", "-q", "--prune=now")
	if got := check(r, drift.Default, seen, file); len(got) != 0 {
		t.Fatalf("the seen blob is gone, so the file cannot be judged: %+v", got)
	}
}

func TestWhatIsNotJudged(t *testing.T) {
	r := repo(t)
	write(t, r, "src/a.go", body(60, span(1, 50)...))
	other := []doc.Anchor{
		{Type: "url", Value: "https://example.com/x"},
		{Type: "commit", Value: "abc1234"},
		{Type: "transcript", Value: "claude:1"},
		{Type: "file", Value: "src/a.go", Path: "src/a.go", Unchecked: true},
	}
	if got := check(r, drift.Default, nil, other...); len(got) != 0 {
		t.Errorf("anchors with nothing to compare: %+v", got)
	}
	// no seen map, a seen value of another kind (the export keeps the database's sha256), or one for another anchor: no size verdict, gone still counts
	for _, seen := range []map[string]string{nil, {"src/a.go": "sha256:" + strings.Repeat("0", 64)}, {"other": "blob:" + strings.Repeat("0", 40)}} {
		if got := check(r, drift.Default, seen, file); len(got) != 0 {
			t.Errorf("seen %v: %+v", seen, got)
		}
	}
	os.Remove(filepath.Join(r, "src/a.go"))
	if got := check(r, drift.Default, nil, file); len(got) != 1 {
		t.Errorf("a path that is gone is drift with no seen map: %+v", got)
	}
}

func TestABinaryFileIsNotCounted(t *testing.T) {
	r := repo(t)
	write(t, r, "bin/blob.dat", "a\x00b\nc\n")
	git(t, r, "add", ".")
	git(t, r, "commit", "-qm", "bin")
	bin := doc.Anchor{Type: "file", Value: "bin/blob.dat", Path: "bin/blob.dat"}
	seen := confirmed(t, r, bin)
	write(t, r, "bin/blob.dat", strings.Repeat("z\x00\n", 100))
	if got := check(r, drift.Default, seen, bin); len(got) != 0 {
		t.Fatalf("lines of a binary file mean nothing: %+v", got)
	}
}

// A seen value comes from a committed file, so it is not trusted to name an object: only a full lower-case hex id after blob: or tree: is looked up, and anything else is no verdict.
func TestAMalformedSeenValueIsNotJudged(t *testing.T) {
	r := repo(t)
	write(t, r, "src/a.go", body(60, span(1, 50)...))
	write(t, r, "src/pkg/x.go", body(40, span(1, 40)...))
	head := git(t, r, "rev-parse", "HEAD")
	bad := []string{
		"HEAD:src/a.go", "HEAD", "--all", "-h", head[:12], strings.ToUpper(head), head + "\n" + head, head + "\n", " " + head,
		strings.Repeat("a", 39), strings.Repeat("a", 41), strings.Repeat("g", 40),
	}
	for _, v := range bad {
		for _, seen := range []map[string]string{
			{"src/a.go": "blob:" + v, "src/pkg": "tree:" + v},
			{"src/a.go": "tree:" + v, "src/pkg": "blob:" + v},
		} {
			if got := check(r, drift.Default, seen, file, dir); len(got) != 0 {
				t.Errorf("seen %q gave a verdict: %+v", v, got)
			}
		}
	}
	if got := check(r, drift.Default, map[string]string{"src/a.go": "blob:" + head, "src/pkg": "tree:" + head}, file, dir); len(got) != 0 {
		t.Errorf("a well formed id of the wrong kind of object: %+v", got)
	}
}
