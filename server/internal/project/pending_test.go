package project

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

func hookProject(t *testing.T) (*Registry, *Project, string, string) {
	t.Helper()
	home, repo := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".trail"), 0o755)
	os.WriteFile(filepath.Join(repo, ".trail", "id"), []byte("hk\n"), 0o644)
	reg := NewRegistry(home, 0)
	t.Cleanup(func() { reg.Close() })
	p, err := reg.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := trail.StartSession(context.Background(), p.DB(), "s1", "agent", "task", "", "rt-1"); err != nil {
		t.Fatal(err)
	}
	return reg, p, home, repo
}

func eventRows(t *testing.T, p *Project) []string {
	t.Helper()
	rows, err := p.DB().Query(`SELECT tool || '|' || target || '|' || depth || '|' || result || '|' || at FROM events WHERE session_id = 's1' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func TestAHookEventIsRecordedOnTheSessionWithItsOwnTimeAndOnce(t *testing.T) {
	reg, p, _, _ := hookProject(t)
	ctx := context.Background()
	e := hookevent.New("hk", "", "rt-1", hookevent.Read, "base-rule")
	e.Depth, e.At = "full", "2026-12-01T10:00:00Z"
	res, err := reg.ApplyHookEvent(ctx, e)
	if err != nil || !res.Recorded || res.SessionID != "s1" {
		t.Fatalf("res %+v err %v", res, err)
	}
	if again, _ := reg.ApplyHookEvent(ctx, e); !again.Recorded {
		t.Errorf("a repeated id answered %+v", again)
	}
	rows := eventRows(t, p)
	if len(rows) != 1 || rows[0] != "read|base-rule|full|ok|2026-12-01T10:00:00Z" {
		t.Errorf("rows %q", rows)
	}
	// The runtime reports compactions, so no read lifetime hides a read from 2026-12-01.
	p.DB().Exec(`UPDATE sessions SET reports_compaction = 1 WHERE id = 's1'`)
	if full, _ := trail.FullReadIDs(ctx, p.DB(), "s1"); !full["base-rule"] {
		t.Error("a read reported by the CLI does not count as a full read for the session")
	}
	// No open session: nothing is recorded and it is not an error.
	other := hookevent.New("hk", "", "rt-none", hookevent.Edit, "a.go")
	if res, err := reg.ApplyHookEvent(ctx, other); err != nil || res.Recorded || res.Reason != "no_session" {
		t.Errorf("no session: %+v %v", res, err)
	}
	if _, err := reg.ApplyHookEvent(ctx, hookevent.New("nope", "", "rt-1", hookevent.Edit, "a.go")); err != ErrProjectUnknown {
		t.Errorf("unknown project: %v", err)
	}
	// A second turned_back on one path and session records nothing new.
	tb := hookevent.New("hk", "", "rt-1", hookevent.OffTrail, "a.go")
	tb.Result, tb.Shown = "turned_back", []string{"base-rule"}
	reg.ApplyHookEvent(ctx, tb)
	tb2 := tb
	tb2.ID = "other-id"
	reg.ApplyHookEvent(ctx, tb2)
	n := 0
	for _, r := range eventRows(t, p) {
		if strings.HasPrefix(r, "off_trail|a.go") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d turned_back rows", n)
	}
}

func TestThePendingFileIsDrainedOnceAndKeepsWhatItCouldNotApply(t *testing.T) {
	reg, p, home, _ := hookProject(t)
	ctx := context.Background()
	old := hookevent.New("hk", "", "rt-1", hookevent.Edit, "old.go")
	old.At = time.Now().Add(-8 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	good := hookevent.New("hk", "", "rt-1", hookevent.Read, "r1")
	good.Depth = "summary"
	hookevent.AppendPending(home, old)
	hookevent.AppendPending(home, good)
	f, _ := os.OpenFile(hookevent.PendingPath(home, "hk"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("not json\n")
	f.Close()
	reg.DrainPending(ctx, p)
	if rows := eventRows(t, p); len(rows) != 1 || !strings.HasPrefix(rows[0], "read|r1|summary") {
		t.Errorf("rows after the drain: %q", rows)
	}
	if _, err := os.Stat(hookevent.PendingPath(home, "hk")); err == nil {
		t.Error("the pending file is still there")
	}
	matches, _ := filepath.Glob(filepath.Join(home, "hk", "pending.ndjson.*"))
	if len(matches) != 0 {
		t.Errorf("a drain file was left: %v", matches)
	}
	// A line for a session that is not open yet waits for the next drain.
	late := hookevent.New("hk", "", "rt-later", hookevent.Edit, "late.go")
	hookevent.AppendPending(home, late)
	reg.DrainPending(ctx, p)
	if b, _ := os.ReadFile(hookevent.PendingPath(home, "hk")); !strings.Contains(string(b), late.ID) {
		t.Errorf("a line with no session was dropped: %q", b)
	}
	if err := trail.StartSession(ctx, p.DB(), "s2", "agent", "later", "", "rt-later"); err != nil {
		t.Fatal(err)
	}
	reg.DrainPending(ctx, p)
	var n int
	p.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE session_id = 's2' AND target = 'late.go'`).Scan(&n)
	if n != 1 {
		t.Errorf("the waiting line was applied %d times", n)
	}
}

// A server killed after it renamed the pending file and before it removed it leaves pending.ndjson.<number>. The next drain applies it.
func TestADrainFileLeftByAKilledServerIsAppliedByTheNextDrain(t *testing.T) {
	reg, p, home, _ := hookProject(t)
	e := hookevent.New("hk", "", "rt-1", hookevent.Read, "left-behind")
	e.Depth = "full"
	line, _ := e.Line()
	left := hookevent.PendingPath(home, "hk") + ".1797380000000000000"
	if err := os.WriteFile(left, append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	reg.DrainPending(context.Background(), p)
	if rows := eventRows(t, p); len(rows) != 1 || !strings.HasPrefix(rows[0], "read|left-behind|full") {
		t.Errorf("rows after the drain: %q", rows)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("the leftover file was not removed")
	}
}

// The ids a project has seen live in memory, so the same line replayed after a restart must still count once.
func TestAnEventReplayedAfterARestartCountsOnce(t *testing.T) {
	reg, p, home, repo := hookProject(t)
	ctx := context.Background()
	e := hookevent.New("hk", "", "rt-1", hookevent.Read, "once")
	e.Depth = "full"
	if res, err := reg.ApplyHookEvent(ctx, e); err != nil || !res.Recorded {
		t.Fatalf("%+v %v", res, err)
	}
	reg.Close()
	// The server was killed before it removed the drain file that held this line; a new one starts on the same home.
	line, _ := e.Line()
	left := hookevent.PendingPath(home, "hk") + ".1797380000000000001"
	if err := os.WriteFile(left, append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	reg2 := NewRegistry(home, 0)
	t.Cleanup(func() { reg2.Close() })
	p2, err := reg2.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	reg2.DrainPending(ctx, p2)
	if rows := eventRows(t, p2); len(rows) != 1 {
		t.Errorf("the replayed event counts %d times: %q", len(rows), rows)
	}
	_ = p
}

// A sender that opened the pending file just before the server renamed it, and writes after the server has read the renamed file, must not lose its line.
func TestASenderThatOpenedBeforeTheDrainIsNotLost(t *testing.T) {
	reg, p, home, _ := hookProject(t)
	ctx := context.Background()
	opened, release := make(chan struct{}), make(chan struct{})
	hookevent.BeforeAppendWrite = func() { close(opened); <-release }
	t.Cleanup(func() { hookevent.BeforeAppendWrite = nil })
	e := hookevent.New("hk", "", "rt-1", hookevent.Read, "late-writer")
	e.Depth = "full"
	sent := make(chan error, 1)
	go func() { sent <- hookevent.AppendPending(home, e) }()
	<-opened
	drained := make(chan struct{})
	go func() { reg.DrainPending(ctx, p); close(drained) }()
	time.Sleep(100 * time.Millisecond) // lets a drain that does not wait get past its read
	close(release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	<-drained
	reg.DrainPending(ctx, p) // a late line may wait for the next drain, never vanish
	reg.DrainPending(ctx, p)
	if rows := eventRows(t, p); len(rows) != 1 || !strings.HasPrefix(rows[0], "read|late-writer|full") {
		t.Errorf("the late line is gone: %q", rows)
	}
}

// A compaction reported while the server was down waits in the pending file with the time the hook sent, and counts once when the server drains it, however often it is drained.
func TestACompactionReportedWhileTheServerWasDownCountsOnceItIsBack(t *testing.T) {
	reg, p, home, _ := hookProject(t)
	ctx := context.Background()
	p.DB().Exec(`UPDATE sessions SET reports_compaction = 1 WHERE id = 's1'`)
	sent := time.Now().Add(-10 * time.Minute)
	before := hookevent.New("hk", "", "rt-1", hookevent.Read, "r-before")
	before.Depth, before.At = "full", sent.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	after := hookevent.New("hk", "", "rt-1", hookevent.Read, "r-after")
	after.Depth, after.At = "full", sent.Add(time.Minute).UTC().Format(time.RFC3339Nano)
	m := hookevent.New("hk", "", "rt-1", hookevent.Compact, "compact")
	m.At = sent.UTC().Format(time.RFC3339Nano)
	for _, e := range []hookevent.Event{before, m, after} {
		if err := hookevent.AppendPending(home, e); err != nil {
			t.Fatal(err)
		}
	}
	reg.DrainPending(ctx, p)
	hookevent.AppendPending(home, m)
	reg.DrainPending(ctx, p)
	var marks int
	p.DB().QueryRow(`SELECT COUNT(*) FROM marks WHERE session_id = 's1'`).Scan(&marks)
	if marks != 1 {
		t.Errorf("%d marks, want 1", marks)
	}
	full, _ := trail.FullReadIDs(ctx, p.DB(), "s1")
	if full["r-before"] || !full["r-after"] {
		t.Errorf("reads that count = %v, want only the one after the mark's own time", full)
	}
}
