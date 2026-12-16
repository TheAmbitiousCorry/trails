package drift_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/drift"
)

// TestReplayWarningsPerFilePerQuarter replays a real repository's history through the real rule and fails when it warns too often. It runs only under eval/map-in-repo/replay.sh, which names the repository (a bare clone, only read), the files an entry anchors, and the window.
//
// The replay stands for an owner who confirms every anchored file on the first day and, each time a warning fires, looks and confirms again. It walks the commits of the window, and for each file a commit touched asks drift.Check at that commit against what the last confirmation saw. The touch-based rule (Gate{}) is counted in the same pass for comparison, and the number that matters is cumulative since the confirmation: many small commits add up to one warning when together they pass the gate.
func TestReplayWarningsPerFilePerQuarter(t *testing.T) {
	repo, list := os.Getenv("TRAILS_REPLAY_REPO"), os.Getenv("TRAILS_REPLAY_FILES")
	if repo == "" || list == "" {
		t.Skip("run eval/map-in-repo/replay.sh")
	}
	days, _ := strconv.Atoi(os.Getenv("TRAILS_REPLAY_DAYS"))
	if days == 0 {
		days = 90
	}
	limit, err := strconv.ParseFloat(os.Getenv("TRAILS_REPLAY_MAX"), 64)
	if err != nil {
		limit = 1.5
	}
	gate := drift.Default
	if os.Getenv("TRAILS_REPLAY_GATE") == "0" {
		gate = drift.Gate{}
	}

	run := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	headAt, err := time.Parse(time.RFC3339, run("log", "-1", "--format=%cI", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	start := headAt.AddDate(0, 0, -days).Format(time.RFC3339)
	baseline := run("rev-list", "-1", "--before="+start, "HEAD")
	if baseline == "" {
		t.Fatal("no commit before the window")
	}

	f, err := os.Open(list)
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if p := strings.TrimSpace(sc.Text()); p != "" {
			wanted[p] = true
		}
	}
	f.Close()

	blobAt := func(rev, p string) (string, bool) {
		out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", rev+":"+p).Output()
		return "blob:" + strings.TrimSpace(string(out)), err == nil
	}
	type rule struct {
		gate drift.Gate
		seen map[string]string
		n    map[string]int
	}
	rules := []*rule{{gate: gate, seen: map[string]string{}, n: map[string]int{}}, {gate: drift.Gate{}, seen: map[string]string{}, n: map[string]int{}}}
	tracked := map[string]bool{}
	for p := range wanted {
		if id, ok := blobAt(baseline, p); ok {
			tracked[p] = true
			for _, r := range rules {
				r.seen[p] = id
			}
		}
	}
	if len(tracked) == 0 {
		t.Fatal("none of the anchored files exist on the first day")
	}

	log := run("log", "--reverse", "--no-merges", "--since="+start, "--name-only", "--format=%x00%H")
	touches := 0
	for _, block := range strings.Split(log, "\x00") {
		if block == "" {
			continue
		}
		rev, files, _ := strings.Cut(block, "\n")
		ck := anchor.Checker{Repo: repo, Ref: strings.TrimSpace(rev)}
		for _, p := range strings.Fields(files) {
			if !tracked[p] {
				continue
			}
			touches++
			a := doc.Anchor{Type: "file", Value: p, Path: p}
			for _, r := range rules {
				if r.seen[p] == "" {
					continue
				}
				if len(drift.Check(ctx, ck, r.gate, []doc.Anchor{a}, r.seen)) == 0 {
					continue
				}
				r.n[p]++
				if id, ok := blobAt(ck.Ref, p); ok {
					r.seen[p] = id // the owner looked and confirmed again
				} else {
					r.seen[p] = "" // gone: reported once
				}
			}
		}
	}
	total := func(r *rule) (n int) {
		for _, c := range r.n {
			n += c
		}
		return
	}
	perFile := func(r *rule) float64 { return float64(total(r)) / float64(len(tracked)) }
	quarter := float64(days) / 90
	got, touch := perFile(rules[0])/quarter, perFile(rules[1])/quarter

	var worst []string
	for p, c := range rules[0].n {
		worst = append(worst, fmt.Sprintf("%3d %s", c, p))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(worst)))
	if len(worst) > 5 {
		worst = worst[:5]
	}
	t.Logf("window %d days from %s, %d anchored files on the first day, %d commit-touches of them", days, start[:10], len(tracked), touches)
	t.Logf("gate %+v: %d warnings, %.2f per file per quarter (limit %.2f)", rules[0].gate, total(rules[0]), got, limit)
	t.Logf("touch-based, for comparison: %d warnings, %.2f per file per quarter", total(rules[1]), touch)
	t.Logf("most warned files under the gate:\n%s", strings.Join(worst, "\n"))
	if got > limit {
		t.Errorf("%.2f warnings per file per quarter is over %.2f", got, limit)
	}
}
