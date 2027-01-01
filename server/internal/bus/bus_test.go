package bus

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }

func newBus(t *testing.T, cpu int) (*Bus, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)}
	n := 0
	b, err := New(Config{CPU: cpu, Rules: []Rule{{Match: `build`, CPU: 4}, {Match: `test`, CPU: 2}}}, c.now, func() string { n++; return fmt.Sprintf("L%d", n) })
	if err != nil {
		t.Fatal(err)
	}
	return b, c
}

func ask(b *Bus, ticket, command string) Outcome {
	return b.Ask(Request{Ticket: ticket, Holder: "h-" + ticket, Command: command})
}

func TestACommandNoRulePricesIsWatchedAtNoCost(t *testing.T) {
	b, _ := newBus(t, 4)
	if got := ask(b, "full", "pnpm build"); got.State != Granted || got.Lease.CPU != 4 {
		t.Fatalf("build: %+v", got)
	}
	got := ask(b, "t1", "./release.sh")
	if got.State != Granted || got.Lease.CPU != 0 || !got.Lease.Unruled || !got.Lease.Learns {
		t.Fatalf("an unruled command with every slot taken: %+v, want a lease that costs nothing and is measured", got)
	}
	if s := b.Status(); s.Used != 4 || len(s.Queue) != 0 || len(s.Leases) != 2 {
		t.Fatalf("status after a watched ask: %+v", s)
	}
}

func TestAnUnruledCommandMeasuredHeavyIsChargedFromItsNextRun(t *testing.T) {
	b, _ := newBus(t, 8)
	run(b, "web", "./release.sh", 7.6, 300)
	first := b.Ask(Request{Ticket: "a", Project: "web", Command: "./release.sh"})
	if first.State != Granted || first.Lease.CPU != 8 || !first.Lease.Learned {
		t.Fatalf("the run after one measured at 7.6 cores: %+v, want 8 measured slots", first)
	}
	if got := b.Ask(Request{Ticket: "b", Project: "web", Command: "./release.sh"}); got.State != Waiting {
		t.Fatalf("a second release.sh on an 8-slot machine: %+v, want it to wait", got)
	}
	if got := b.Ask(Request{Ticket: "c", Project: "api", Command: "./release.sh"}); got.State != Granted || got.Lease.CPU != 0 {
		t.Fatalf("the same text in a project where it was never measured: %+v", got)
	}
	if e := b.Estimates(); len(e) != 1 || !e[0].InUse || !e[0].Unruled {
		t.Fatalf("estimates: %+v", e)
	}
}

func TestAnUnruledCommandIsForgottenOnceItsHeavyRunHasAgedOut(t *testing.T) {
	b, _ := newBus(t, 8)
	run(b, "web", "./release.sh", 7.6, 300)
	for range KeepSamples - 1 {
		run(b, "web", "./release.sh", 1.2, 300)
	}
	if got := b.Ask(Request{Ticket: "a", Project: "web", Command: "./release.sh"}); got.Lease.CPU != 8 {
		t.Fatalf("nine small runs after the heavy one: charged %d, want the heavy run's 8 kept", got.Lease.CPU)
	} else {
		b.Release(got.Lease.ID, &Sample{WallMS: 60000, PeakCores: 1.2, PeakRSSMB: 300})
	}
	if got := b.Ask(Request{Ticket: "b", Project: "web", Command: "./release.sh"}); got.Lease.CPU != 0 || got.Lease.Learned {
		t.Fatalf("after ten small runs in a row: %+v, want it charged nothing again", got.Lease)
	}
	if l := b.Learned(); len(l) != 0 {
		t.Fatalf("still remembered: %+v", l)
	}
}

func TestASmallUnruledRunIsNotRemembered(t *testing.T) {
	b, _ := newBus(t, 8)
	run(b, "web", "python3 fmt.py", 2.04, 900)
	if l := b.Learned(); len(l) != 0 {
		t.Fatalf("a run at 2 cores and 900 MB was remembered: %+v", l)
	}
	run(b, "web", "python3 train.py", 1, 1000)
	if got := b.Ask(Request{Ticket: "t", Project: "web", Command: "python3 train.py"}); got.Lease.CPU != 1 || got.Lease.RAMMB != 1100 {
		t.Fatalf("a run at 1 core and 1000 MB, a tenth over which is heavy: %+v, want 1 slot and 1100 MB", got.Lease)
	}
}

func TestWhatRunsInsideAWatchedLeaseAsksForItself(t *testing.T) {
	b, _ := newBus(t, 4)
	outer := b.Ask(Request{Ticket: "o", Claim: "100@1", Command: "./release.sh"})
	if outer.State != Granted || outer.Lease.CPU != 0 {
		t.Fatalf("outer: %+v", outer)
	}
	if got := b.Ask(Request{Ticket: "i", Claim: "200@2", Under: []string{"100@1"}, Command: "pnpm build"}); got.State != Granted || got.Lease.CPU != 4 {
		t.Fatalf("a build started under a lease that costs nothing: %+v, want its own 4 slots", got)
	}
}

func TestCostSaysWhichCommandsAreAskedFor(t *testing.T) {
	b, _ := newBus(t, 4)
	if err := b.SetConfig(Config{CPU: 4, Rules: []Rule{{Match: `build`, CPU: 4}, {Match: `seed`, Locks: []string{"db"}}}, Light: DefaultLight}); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]int{
		"pnpm build":                            4,
		"psql -f seed.sql":                      1,
		"ls -la | head -3":                      0,
		"cd web && FOO=1 git status; echo done": 0,
		"for f in *.go; do wc -l $f; done":      0,
		"if [ -f x ]; then cat x; else ls; fi":  0,
		"grep -rn 'a && ./b.sh | c' src 2>&1":   0,
		"# make\nls":                            0,
		"":                                      0,
		"./release.sh":                          1,
		"cd web && python3 gen.py > out.txt":    1,
		"cat data.csv | python3 -":              1,
		"echo $(make all)":                      1,
		"echo `make all`":                       1,
		"(cd web; node big.js)":                 1,
		"/usr/bin/ls":                           1,
		"sudo ls":                               1,
		"ls &\nnode x.js":                       1,
		"cat > f.txt <<'EOF'\nmake\nEOF":        1,
		"python3 - <<'EOF'\nimport build\nEOF":  1,
		"cat > n.txt <<EOF\npnpm build\nEOF\npnpm build": 4,
	} {
		if got := b.Cost(command); got != want {
			t.Errorf("Cost(%q) = %d, want %d", command, got, want)
		}
	}
	if err := b.SetConfig(Config{CPU: 4, Light: []string{}}); err != nil {
		t.Fatal(err)
	}
	if got := b.Cost("ls"); got != 1 {
		t.Errorf("with an empty light list ls costs %d, want 1: everything is watched", got)
	}
}

func TestSecondCommandWaitsUntilTheFirstIsReleased(t *testing.T) {
	b, _ := newBus(t, 4)
	first := ask(b, "t1", "pnpm build")
	if first.State != Granted || first.Lease.CPU != 4 {
		t.Fatalf("first: %+v", first)
	}
	second := ask(b, "t2", "pnpm build")
	if second.State != Waiting || second.Position != 1 || second.Ahead != "pnpm build" {
		t.Fatalf("second: %+v", second)
	}
	if !b.Release(first.Lease.ID, nil) {
		t.Fatal("release of a held lease reported false")
	}
	if again := ask(b, "t2", "pnpm build"); again.State != Granted {
		t.Fatalf("second after release: %+v", again)
	}
}

func TestAskRepeatedAfterAGrantReturnsTheSameLease(t *testing.T) {
	b, _ := newBus(t, 8)
	one, two := ask(b, "t1", "pnpm build"), ask(b, "t1", "pnpm build")
	if one.Lease.ID != two.Lease.ID {
		t.Fatalf("leases %s and %s for one ticket", one.Lease.ID, two.Lease.ID)
	}
	if s := b.Status(); s.Used != 4 {
		t.Fatalf("used %d, want 4", s.Used)
	}
}

func TestSmallCommandDoesNotJumpALargeOneAhead(t *testing.T) {
	b, _ := newBus(t, 4)
	running := ask(b, "t1", "go test ./...") // 2 of 4
	if got := ask(b, "t2", "pnpm build"); got.State != Waiting {
		t.Fatalf("build with 2 free: %+v", got)
	}
	if got := ask(b, "t3", "go test ./..."); got.State != Waiting || got.Position != 2 {
		t.Fatalf("test behind a waiting build: %+v, want waiting at 2 though 2 slots are free", got)
	}
	b.Release(running.Lease.ID, nil)
	if got := ask(b, "t3", "go test ./..."); got.State != Waiting || got.Position != 2 {
		t.Fatalf("test asked before the build ahead of it: %+v", got)
	}
	if got := ask(b, "t2", "pnpm build"); got.State != Granted {
		t.Fatalf("build at the head with 4 free: %+v", got)
	}
}

func TestCostIsCappedAtCapacity(t *testing.T) {
	b, _ := newBus(t, 2)
	if got := ask(b, "t1", "pnpm build"); got.State != Granted || got.Lease.CPU != 2 {
		t.Fatalf("a 4-slot command on a 2-slot bus: %+v", got)
	}
}

func TestLeaseWithNoHeartbeatExpires(t *testing.T) {
	b, c := newBus(t, 4)
	first := ask(b, "t1", "pnpm build")
	c.add(30 * time.Second)
	if !b.Beat(first.Lease.ID) {
		t.Fatal("heartbeat of a live lease reported false")
	}
	c.add(30 * time.Second)
	if got := ask(b, "t2", "pnpm build"); got.State != Waiting {
		t.Fatalf("lease 30s after its heartbeat should stand: %+v", got)
	}
	c.add(30 * time.Second)
	if got := ask(b, "t2", "pnpm build"); got.State != Granted {
		t.Fatalf("lease 60s after its heartbeat should be gone: %+v", got)
	}
	if b.Beat(first.Lease.ID) {
		t.Fatal("heartbeat of an expired lease reported true")
	}
}

func TestWaiterWhoStopsAskingLosesItsPlace(t *testing.T) {
	b, c := newBus(t, 4)
	first := ask(b, "t1", "pnpm build")
	ask(b, "t2", "pnpm build")
	c.add(40 * time.Second)
	b.Beat(first.Lease.ID)
	if got := ask(b, "t3", "pnpm build"); got.Position != 2 {
		t.Fatalf("t3 behind a waiter seen 40s ago: %+v", got)
	}
	c.add(40 * time.Second)
	b.Beat(first.Lease.ID)
	if got := ask(b, "t3", "pnpm build"); got.Position != 1 {
		t.Fatalf("t3 after t2 went 80s without asking: %+v", got)
	}
}

func TestRestoredLeasesHoldTheirSlots(t *testing.T) {
	b, c := newBus(t, 4)
	held := ask(b, "t1", "pnpm build")
	c.add(40 * time.Second)
	fresh, _ := newBus(t, 4)
	fresh.now = c.now
	fresh.Restore([]Lease{*held.Lease})
	c.add(40 * time.Second)
	if got := ask(fresh, "t2", "pnpm build"); got.State != Waiting {
		t.Fatalf("after a restart the old lease should still hold: %+v", got)
	}
	if !fresh.Beat(held.Lease.ID) {
		t.Fatal("the old holder's heartbeat was not accepted after a restart")
	}
}

func TestChangedFiresOnRelease(t *testing.T) {
	b, _ := newBus(t, 4)
	first := ask(b, "t1", "pnpm build")
	ch := b.Changed()
	b.Release(first.Lease.ID, nil)
	select {
	case <-ch:
	default:
		t.Fatal("a release did not wake the waiters")
	}
}

func TestBadRuleIsRefused(t *testing.T) {
	if _, err := New(Config{CPU: 4, Rules: []Rule{{Match: `(`, CPU: 1}}}, time.Now, func() string { return "x" }); err == nil {
		t.Fatal("a pattern that does not compile was accepted")
	}
}

func TestTheSameCommandRunTwiceAtOnceHoldsTwoLeases(t *testing.T) {
	b, _ := newBus(t, 8)
	one := b.Ask(Request{Ticket: "t1", Claim: "shell-1", Command: "pnpm build"})
	lost := b.Ask(Request{Ticket: "t1", Claim: "shell-1", Command: "pnpm build"})
	two := b.Ask(Request{Ticket: "t1", Claim: "shell-2", Command: "pnpm build"})
	if lost.Lease.ID != one.Lease.ID {
		t.Fatalf("the same run asking again got %s, want its lease %s", lost.Lease.ID, one.Lease.ID)
	}
	if two.State != Granted || two.Lease.ID == one.Lease.ID {
		t.Fatalf("a second run of the command: %+v, want a lease of its own", two)
	}
	if s := b.Status(); s.Used != 8 {
		t.Fatalf("used %d with two builds running, want 8", s.Used)
	}
	b.Release(one.Lease.ID, nil)
	if got := ask(b, "t3", "pnpm build"); got.State != Granted {
		t.Fatalf("after the first run ended: %+v", got)
	}
	if got := ask(b, "t4", "pnpm build"); got.State != Waiting {
		t.Fatalf("a build was admitted over the second run, still going: %+v", got)
	}
}

func TestAWaiterThatStoppedAskingIsNotWaitedFor(t *testing.T) {
	b, c := newBus(t, 4)
	running := ask(b, "t1", "pnpm build")
	ask(b, "t2", "pnpm build")
	ask(b, "t3", "pnpm build")
	b.Release(running.Lease.ID, nil)
	if got := ask(b, "t3", "pnpm build"); got.State != Waiting || got.Position != 2 {
		t.Fatalf("t3 right behind a waiter that has just asked: %+v", got)
	}
	c.add(13 * time.Second)
	if got := ask(b, "t3", "pnpm build"); got.State != Granted {
		t.Fatalf("t3 with every slot free and t2 silent for 13s: %+v", got)
	}
	if got := ask(b, "t2", "pnpm build"); got.State != Waiting || got.Position != 1 {
		t.Fatalf("t2 coming back inside its 45s: %+v, want its place at the head", got)
	}
}

func TestAWaiterWhoseCommandBecameFreeLeavesTheQueue(t *testing.T) {
	b, _ := newBus(t, 4)
	running := ask(b, "t1", "pnpm build")
	ask(b, "t2", "go test ./...")
	if err := b.SetConfig(Config{CPU: 4, Rules: []Rule{{Match: `build`, CPU: 4}}}); err != nil {
		t.Fatal(err)
	}
	if got := ask(b, "t2", "go test ./..."); got.State != Granted || got.Lease.CPU != 0 {
		t.Fatalf("t2 after its rule went: %+v, want it run at no cost", got)
	}
	if s := b.Status(); len(s.Queue) != 0 {
		t.Fatalf("t2 is still queued: %+v", s.Queue)
	}
	b.Release(running.Lease.ID, nil)
	if got := ask(b, "t3", "pnpm build"); got.State != Granted {
		t.Fatalf("t3 behind a waiter that was told it is free: %+v", got)
	}
}

func TestACostOrCapacityUnderOneIsRefused(t *testing.T) {
	b, _ := newBus(t, 4)
	for _, cfg := range []Config{
		{CPU: 0},
		{CPU: 4, Rules: []Rule{{Match: `build`, CPU: -4}}},
		{CPU: 4, Rules: []Rule{{Match: `build`, CPU: 0}}},
	} {
		if err := b.SetConfig(cfg); !errors.Is(err, ErrBadConfig) {
			t.Fatalf("%+v: %v, want ErrBadConfig", cfg, err)
		}
	}
	if got := ask(b, "t1", "pnpm build"); got.Lease == nil || got.Lease.CPU != 4 {
		t.Fatalf("a refused configuration changed the rules: %+v", got)
	}
}

func TestReleaseOfAGoneLeaseReportsTheLeasesItsSweepDropped(t *testing.T) {
	b, c := newBus(t, 4)
	held := ask(b, "t1", "pnpm build")
	c.add(46 * time.Second)
	changed, saved := b.Changed(), -1
	b.OnChange = func(l []Lease) { saved = len(l) }
	if b.Release("no-such-lease", nil) {
		t.Fatal("release of an unknown lease reported true")
	}
	select {
	case <-changed:
	default:
		t.Fatalf("waiters were not woken when %s expired", held.Lease.ID)
	}
	if saved != 0 {
		t.Fatalf("OnChange saw %d leases, want 0 after the expiry", saved)
	}
}

func lockBus(t *testing.T) (*Bus, *clock) {
	t.Helper()
	b, c := newBus(t, 8)
	err := b.SetConfig(Config{CPU: 8, RAMMB: 8000, ReserveMB: 1000, Rules: []Rule{
		{Match: `build`, CPU: 4},
		{Match: `e2e`, CPU: 2, Locks: []string{"browser"}},
		{Match: `migrate`, Locks: []string{"db"}},
		{Match: `pinned`, CPU: 6, Fixed: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return b, c
}

func TestALockIsHeldByOneCommandAtATime(t *testing.T) {
	b, _ := lockBus(t)
	first := ask(b, "t1", "pnpm e2e")
	if first.State != Granted || len(first.Lease.Locks) != 1 || first.Lease.Locks[0] != "browser" {
		t.Fatalf("first e2e: %+v", first)
	}
	second := ask(b, "t2", "pnpm e2e --shard 2")
	if second.State != Waiting || second.Ahead != `the lock "browser", held by: pnpm e2e` {
		t.Fatalf("second e2e with 6 slots free: %+v", second)
	}
	b.Release(first.Lease.ID, nil)
	if got := ask(b, "t2", "pnpm e2e --shard 2"); got.State != Granted {
		t.Fatalf("second e2e after the lock came back: %+v", got)
	}
}

func TestAWaiterHeldUpOnlyByALockDoesNotHoldUpOthers(t *testing.T) {
	b, _ := lockBus(t)
	ask(b, "t1", "pnpm e2e")
	ask(b, "t2", "pnpm e2e --shard 2") // waits for the browser, with room to spare
	if got := ask(b, "t3", "pnpm build"); got.State != Granted {
		t.Fatalf("a build behind a waiter that only lacks a lock: %+v", got)
	}
	if got := ask(b, "t4", "pnpm e2e --shard 3"); got.State != Waiting || got.Position != 2 {
		t.Fatalf("a third e2e must stay behind the second, which wants the same lock: %+v", got)
	}
}

func TestACallerMayAskForALockItsRuleDoesNotName(t *testing.T) {
	b, _ := lockBus(t)
	held := b.Ask(Request{Ticket: "t1", Command: "psql -f seed.sql", Locks: []string{"db"}})
	if held.State != Granted || held.Lease.CPU != 0 {
		t.Fatalf("an unpriced command asking for a lock: %+v", held)
	}
	if got := ask(b, "t2", "pnpm migrate"); got.State != Waiting {
		t.Fatalf("migrate while the db lock is held: %+v", got)
	}
	if got := ask(b, "t3", "ls"); got.State != Granted || got.Lease.CPU != 0 || len(got.Lease.Locks) != 0 {
		t.Fatalf("ls: %+v", got)
	}
}

func TestMemoryHandedOutIsBounded(t *testing.T) {
	b, _ := newBus(t, 16)
	if err := b.SetConfig(Config{CPU: 16, RAMMB: 8000, Rules: []Rule{{Match: `build`, CPU: 2, RAMMB: 5000}, {Match: `huge`, CPU: 1, RAMMB: 64000}}}); err != nil {
		t.Fatal(err)
	}
	first := ask(b, "t1", "pnpm build")
	second := ask(b, "t2", "pnpm build")
	if second.State != Waiting || second.Ahead != "memory (5000 of 8000 MB handed out, this command takes 5000), oldest holder: pnpm build" {
		t.Fatalf("second build, 10000 MB asked of 8000: %+v", second)
	}
	b.Release(first.Lease.ID, nil)
	if got := ask(b, "t2", "pnpm build"); got.State != Granted {
		t.Fatalf("second build after the first ended: %+v", got)
	}
	b.Release(b.Leases()[0].ID, nil)
	if got := ask(b, "t3", "huge"); got.State != Granted || got.Lease.RAMMB != 8000 {
		t.Fatalf("a command priced above the machine must run alone, charged the whole of it: %+v", got)
	}
}

func TestANewCommandLeavesTheReserveFreeWhileOthersRun(t *testing.T) {
	b, _ := lockBus(t)
	free := 900
	b.FreeMB = func() (int, bool) { return free, true }
	first := ask(b, "t1", "pnpm build")
	if first.State != Granted {
		t.Fatalf("with nothing running, low memory is not the bus's to wait out: %+v", first)
	}
	second := ask(b, "t2", "pnpm build")
	if second.State != Waiting || second.Ahead != "free memory (900 MB free, 1000 MB kept in reserve), oldest holder: pnpm build" {
		t.Fatalf("second build with 900 MB free and 1000 in reserve: %+v", second)
	}
	if got := ask(b, "t9", "pnpm migrate"); got.State != Granted {
		t.Fatalf("a lock-only command takes no memory and must not wait for the reserve: %+v", got)
	}
	free = 4000
	if got := ask(b, "t2", "pnpm build"); got.State != Granted {
		t.Fatalf("second build once memory came back: %+v", got)
	}
}

func run(b *Bus, project, command string, cores float64, rssMB int) {
	out := b.Ask(Request{Ticket: "run", Project: project, Command: command})
	b.Release(out.Lease.ID, &Sample{WallMS: 60000, CPUMS: 90000, PeakCores: cores, PeakRSSMB: rssMB})
}

func TestACommandIsChargedWhatItsRunsUsedOnceThreeAreMeasured(t *testing.T) {
	b, _ := lockBus(t)
	run(b, "web", "pnpm build", 1.6, 900)
	run(b, "web", "pnpm build", 1.9, 1100)
	if got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build"}); got.Lease.CPU != 4 || got.Lease.Learned {
		t.Fatalf("after two runs the rule still prices it: %+v", got.Lease)
	} else {
		b.Release(got.Lease.ID, &Sample{WallMS: 60000, PeakCores: 2.3, PeakRSSMB: 1000})
	}
	got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build"})
	if got.Lease.CPU != 3 || got.Lease.RAMMB != 1210 || !got.Lease.Learned {
		t.Fatalf("after runs peaking at 1.6, 1.9 and 2.3 cores and 1100 MB: %+v, want 3 slots and 1210 MB", got.Lease)
	}
	other := b.Ask(Request{Ticket: "o", Project: "api", Command: "pnpm build"})
	if other.Lease.CPU != 4 || other.Lease.Learned {
		t.Fatalf("the same command in another project is priced by its rule: %+v", other.Lease)
	}
}

func TestALearnedCostCanExceedTheRuleAndIsCappedAtTheMachine(t *testing.T) {
	b, _ := lockBus(t)
	for range 3 {
		run(b, "web", "pnpm build", 11.5, 20000)
	}
	got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build"})
	if got.Lease.CPU != 8 || got.Lease.RAMMB != 8000 {
		t.Fatalf("a build measured at 11.5 cores and 20000 MB on an 8-slot, 8000 MB bus: %+v", got.Lease)
	}
}

func TestAFixedRuleAndAForgottenCommandKeepTheRulesFigures(t *testing.T) {
	b, _ := lockBus(t)
	for range 3 {
		run(b, "web", "pinned job", 1, 100)
		run(b, "web", "pnpm build", 1, 100)
	}
	pinned := b.Ask(Request{Ticket: "p", Project: "web", Command: "pinned job"})
	if pinned.Lease.CPU != 6 || pinned.Lease.Learned {
		t.Fatalf("a fixed rule: %+v", pinned.Lease)
	}
	b.Release(pinned.Lease.ID, nil)
	if got := b.Ask(Request{Ticket: "l", Project: "web", Command: "pnpm build"}); got.Lease.CPU != 1 || !got.Lease.Learned {
		t.Fatalf("before forgetting, three runs at one core: %+v", got.Lease)
	} else {
		b.Release(got.Lease.ID, nil)
	}
	learnt := 0
	b.OnLearn = func() { learnt++ }
	if !b.Forget("web", "", "pnpm build") || b.Forget("web", "", "pnpm build") {
		t.Fatal("forget must report true once and false after")
	}
	if got := b.Ask(Request{Ticket: "b", Project: "web", Command: "pnpm build"}); got.Lease.CPU != 4 || got.Lease.Learned {
		t.Fatalf("after forgetting: %+v, want the rule's 4 slots", got.Lease)
	}
	if learnt != 1 {
		t.Fatalf("OnLearn ran %d times for one forgotten command", learnt)
	}
}

func TestOnlyTheLastTenRunsAreKeptAndTheyComeBackAfterARestart(t *testing.T) {
	b, _ := lockBus(t)
	for i := range 14 {
		run(b, "web", "pnpm build", float64(i), 100)
	}
	kept := b.Learned()
	if len(kept) != 1 || len(kept[0].Samples) != 10 || kept[0].Samples[0].PeakCores != 4 {
		t.Fatalf("kept %+v, want the last ten runs, from the fifth on", kept)
	}
	fresh, _ := lockBus(t)
	fresh.LoadLearned(kept)
	if got := fresh.Estimates(); len(got) != 1 || got[0].Runs != 10 || !got[0].InUse || got[0].CPU != 13 {
		t.Fatalf("after a restart: %+v, want 10 runs in use at 13 slots, the most any of them used", got)
	}
}

func TestASampleOutOfBoundsTeachesNothing(t *testing.T) {
	b, _ := lockBus(t)
	for _, bad := range []Sample{
		{},
		{WallMS: 100, PeakCores: -1},
		{WallMS: 100, PeakCores: 1e300},
		{WallMS: 100, PeakCores: math.NaN()},
		{WallMS: 100, PeakCores: 1, PeakRSSMB: 9e17},
		{WallMS: 100, PeakCores: 1, PeakRSSMB: -5},
	} {
		out := ask(b, "t1", "pnpm build")
		b.Release(out.Lease.ID, &bad)
	}
	if got := b.Learned(); len(got) != 0 {
		t.Fatalf("learned from samples out of bounds: %+v", got)
	}
	b.LoadLearned([]Learned{{Project: "web", Command: "pnpm build", Samples: []Sample{{WallMS: 1, PeakRSSMB: 9e17}, {WallMS: 1, PeakCores: 1e300}, {WallMS: 1, PeakCores: -3}}}})
	if got := b.Learned(); len(got) != 0 {
		t.Fatalf("loaded samples out of bounds from the file: %+v", got)
	}
}

func TestOneColdRunAmongCachedOnesSetsTheCharge(t *testing.T) {
	b, _ := newBus(t, 16)
	run(b, "web", "pnpm build", 12, 4000)
	for range 8 {
		run(b, "web", "pnpm build", 0.9, 300)
	}
	got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build"})
	if got.Lease.CPU != 12 || got.Lease.RAMMB != 4400 {
		t.Fatalf("eight cached runs after one cold one at 12 cores: %+v, want the cold run's 12 slots and 4400 MB", got.Lease)
	}
}

func TestARunOnABusyMachineDoesNotLowerTheCharge(t *testing.T) {
	b, _ := newBus(t, 16)
	for range 3 {
		out := b.Ask(Request{Ticket: "run", Project: "web", Command: "pnpm build"})
		b.Release(out.Lease.ID, &Sample{WallMS: 60000, PeakCores: 1.5, PeakRSSMB: 100, Busy: true})
	}
	if got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build"}); got.Lease.CPU != 4 {
		t.Fatalf("three runs held to 1.5 cores by a machine with none idle: charged %d, want the rule's 4 kept", got.Lease.CPU)
	}
}

func TestAPeakJustOverAWholeCoreIsChargedThatCore(t *testing.T) {
	b, _ := newBus(t, 16)
	for _, cores := range []float64{2.04, 2.04, 2.04} {
		run(b, "a", "pnpm build", cores, 100)
	}
	for _, cores := range []float64{2.2, 2.2, 2.2} {
		run(b, "b", "pnpm build", cores, 100)
	}
	a, c := b.Ask(Request{Ticket: "a", Project: "a", Command: "pnpm build"}), b.Ask(Request{Ticket: "b", Project: "b", Command: "pnpm build"})
	if a.Lease.CPU != 2 || c.Lease.CPU != 3 {
		t.Fatalf("2.04 cores charged %d and 2.2 charged %d, want 2 and 3", a.Lease.CPU, c.Lease.CPU)
	}
}

func TestWhatACommandUsesIsKeptPerDirectoryOfTheProject(t *testing.T) {
	b, _ := newBus(t, 16)
	for range 3 {
		out := b.Ask(Request{Ticket: "run", Project: "mono", Dir: "packages/api", Command: "pnpm build"})
		b.Release(out.Lease.ID, &Sample{WallMS: 60000, PeakCores: 9, PeakRSSMB: 100})
	}
	api := b.Ask(Request{Ticket: "a", Project: "mono", Dir: "packages/api", Command: "pnpm build"})
	ui := b.Ask(Request{Ticket: "u", Project: "mono", Dir: "packages/ui", Command: "pnpm build"})
	if api.Lease.CPU != 9 || ui.Lease.CPU != 4 || ui.Lease.Learned {
		t.Fatalf("api charged %d and ui %d, want api's own 9 and the rule's 4 for ui", api.Lease.CPU, ui.Lease.CPU)
	}
}

func TestOnlyCommandsThatCanBeChargedTheirFiguresAreLearned(t *testing.T) {
	b, _ := lockBus(t)
	for range 3 {
		out := b.Ask(Request{Ticket: "p", Project: "web", Command: "psql -f seed.sql", Locks: []string{"db"}})
		b.Release(out.Lease.ID, &Sample{WallMS: 5000, PeakCores: 2, PeakRSSMB: 100})
		run(b, "web", "pinned job", 1, 100)
		run(b, "web", "pnpm build", 2, 100)
	}
	got := b.Estimates()
	if len(got) != 1 || got[0].Command != "pnpm build" || !got[0].InUse {
		t.Fatalf("learned %+v, want only the build: a small unruled command and a fixed rule are never charged what they measured", got)
	}
	if err := b.SetConfig(Config{CPU: 8, Rules: []Rule{{Match: `build`, CPU: 4, Fixed: true}}}); err != nil {
		t.Fatal(err)
	}
	if got := b.Estimates(); len(got) != 1 || got[0].InUse {
		t.Fatalf("after its rule was fixed: %+v, want the build shown as not in use", got)
	}
}

func TestACallerInsideALeaseIsFree(t *testing.T) {
	b, _ := newBus(t, 4)
	outer := b.Ask(Request{Ticket: "o", Claim: "100@1", Command: "pnpm build"})
	if outer.State != Granted {
		t.Fatalf("outer: %+v", outer)
	}
	if got := b.Ask(Request{Ticket: "i", Claim: "200@2", Under: []string{"150@1", "100@1"}, Command: "pnpm build"}); got.State != Free {
		t.Fatalf("a build started by the build that holds every slot: %+v, want free", got)
	}
	if got := b.Ask(Request{Ticket: "x", Claim: "300@3", Under: []string{"1@0"}, Command: "pnpm build"}); got.State != Waiting {
		t.Fatalf("a build outside the lease: %+v", got)
	}
}

func TestALockOnlyLeaseDoesNotSwitchTheReserveOn(t *testing.T) {
	b, _ := lockBus(t)
	b.FreeMB = func() (int, bool) { return 900, true }
	if got := b.Ask(Request{Ticket: "s", Command: "node server.js", Locks: []string{"port:3000"}}); got.State != Granted {
		t.Fatalf("a dev server holding only a lock: %+v", got)
	}
	if got := ask(b, "t1", "pnpm build"); got.State != Granted {
		t.Fatalf("a build with 900 MB free while only a lock is held: %+v, want it run, as with nothing leased", got)
	}
}

func TestALockOnlyAskDoesNotWaitForSlots(t *testing.T) {
	b, _ := lockBus(t)
	ask(b, "t1", "pnpm build")
	ask(b, "t2", "pnpm build")
	if err := b.SetConfig(Config{CPU: 4, Rules: []Rule{{Match: `build`, CPU: 4}, {Match: `migrate`, Locks: []string{"db"}}}}); err != nil {
		t.Fatal(err)
	}
	if got := ask(b, "t3", "pnpm migrate"); got.State != Granted {
		t.Fatalf("a lock-only command with 8 of 4 slots in use: %+v, want it run, as it takes no slot", got)
	}
}

func TestOrderComesBackOnceTheLockIsFree(t *testing.T) {
	b, _ := lockBus(t)
	first := ask(b, "t1", "pnpm e2e")
	ask(b, "t2", "pnpm e2e --shard 2")
	build := ask(b, "t3", "pnpm build")
	more := ask(b, "t4", "pnpm build")
	if build.State != Granted || more.State != Waiting {
		t.Fatalf("builds while t2 only lacks the lock: %+v, %+v", build, more)
	}
	b.Release(first.Lease.ID, nil)
	b.Release(build.Lease.ID, nil)
	if got := ask(b, "t4", "pnpm build"); got.State != Waiting || got.Position != 2 {
		t.Fatalf("t4 with the lock free again: %+v, want it behind t2, which came first", got)
	}
	if got := ask(b, "t2", "pnpm e2e --shard 2"); got.State != Granted {
		t.Fatalf("t2: %+v", got)
	}
}

func TestARuleMustCostSomething(t *testing.T) {
	b, _ := newBus(t, 4)
	if err := b.SetConfig(Config{CPU: 4, Rules: []Rule{{Match: `migrate`, Locks: []string{"db"}}, {Match: `mem`, RAMMB: 100}}}); err != nil {
		t.Fatalf("a rule that charges only a lock, and one only memory: %v", err)
	}
	if got := b.Cost("pnpm migrate"); got != 1 {
		t.Fatalf("a command priced only in a lock must still count as priced: cost %d, want 1", got)
	}
	if err := b.SetConfig(Config{CPU: 4, RAMMB: -1}); !errors.Is(err, ErrBadConfig) {
		t.Fatalf("ram_mb -1: %v", err)
	}
}

func TestAnAskWaitsForTheMachinesLoadButNotForEver(t *testing.T) {
	b, c := newBus(t, 16)
	idle := 2.0
	b.Idle = func() (float64, bool) { return idle, true }
	first := ask(b, "first", "pnpm build")
	if first.State != Granted {
		t.Fatalf("with nothing of the bus's running, load is not looked at: %+v", first)
	}
	got := ask(b, "t2", "pnpm build")
	if got.State != Waiting || !strings.Contains(got.Ahead, "the machine's load (2.0 cores idle, this command takes 4)") {
		t.Fatalf("4 slots asked with 12 free and 2 cores idle: %+v, want it to wait on the load", got)
	}
	if got := ask(b, "t3", "go test ./..."); got.State != Waiting {
		t.Fatalf("a 2-slot ask behind one waiting on load: %+v, want it to keep its turn", got)
	}
	if got := ask(b, "w", "./release.sh"); got.State != Granted {
		t.Fatalf("a command that takes no slots: %+v, want it granted whatever the load", got)
	}
	// The holder keeps its lease and the waiters keep asking, as live ones do.
	for range 5 {
		c.add(11 * time.Second)
		b.Beat(first.Lease.ID)
		ask(b, "t3", "go test ./...")
		if got := ask(b, "t2", "pnpm build"); got.State != Waiting {
			t.Fatalf("inside its first minute: %+v", got)
		}
	}
	c.add(6 * time.Second)
	b.Beat(first.Lease.ID)
	if got := ask(b, "t2", "pnpm build"); got.State != Granted {
		t.Fatalf("after a minute of waiting on load alone: %+v, want it run: load delays and does not refuse", got)
	}
	if got := ask(b, "t3", "go test ./..."); got.State != Granted {
		t.Fatalf("the one behind it, as long in the queue: %+v", got)
	}
	idle = 4
	if got := ask(b, "t4", "pnpm build"); got.State != Granted {
		t.Fatalf("4 slots asked with 4 cores idle: %+v", got)
	}
	if s := b.Status(); s.IdleCores == nil || *s.IdleCores != 4 {
		t.Fatalf("status idle cores: %v", s.IdleCores)
	}
}

func TestALineThatHidesACommandIsNotLight(t *testing.T) {
	b, _ := newBus(t, 4)
	if err := b.SetConfig(Config{CPU: 4, Light: DefaultLight}); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]int{
		"# don't skip the slow ones\npython train.py":               1,
		"ls # it's fine\n./build.sh":                                1,
		"cat > README.md <<'EOF'\n# Bob's project\nEOF\n./build.sh": 1,
		"echo $'it\\'s' ; ./build.sh":                               1,
		"echo 'never closed ; ./build.sh":                           1,
		`case "$1" in build) ./build.sh;; esac`:                     1,
		"ls | tee >(xz -9 > out.xz)":                                1,
		`find . -name '*.c' -exec gcc -O3 -c {} \;`:                 1,
		"find . -name '*.c' -newer x":                               0,
		"source ./build.sh":                                         1,
		". ./build.sh":                                              1,
		"ls # a comment ; with 'one quote\ncat x":                   0,
		"echo 'a # not a comment' | wc -c":                          0,
	} {
		if got := b.Cost(command); got != want {
			t.Errorf("Cost(%q) = %d, want %d", command, got, want)
		}
	}
	if !b.Watched("./build.sh") || b.Watched("ls") {
		t.Error("Watched: want it true for an unruled script and false for a light line")
	}
}

func TestALongRunIsKeptAtItsAverageCores(t *testing.T) {
	b, _ := newBus(t, 8)
	out := b.Ask(Request{Ticket: "d", Project: "web", Command: "node server.js"})
	// Three hours, 3.4 cores for a moment at the start, 40 seconds of CPU in all.
	b.Release(out.Lease.ID, &Sample{WallMS: 3 * 3600 * 1000, CPUMS: 40000, PeakCores: 3.4, PeakRSSMB: 300})
	if l := b.Learned(); len(l) != 0 {
		t.Fatalf("a server idle for three hours was kept as heavy: %+v", l)
	}
	out = b.Ask(Request{Ticket: "e", Project: "web", Command: "./render.sh"})
	b.Release(out.Lease.ID, &Sample{WallMS: 3600 * 1000, CPUMS: 6 * 3600 * 1000, PeakCores: 7.5, PeakRSSMB: 300})
	if got := b.Ask(Request{Ticket: "f", Project: "web", Command: "./render.sh"}); got.Lease.CPU != 6 {
		t.Fatalf("an hour at 6 cores on average with a 7.5 peak: charged %d, want the average's 6", got.Lease.CPU)
	}
	if b.Watched("./render.sh") {
		t.Error("a command with a heavy run kept is still called watched")
	}
}

func TestTheMinuteOnLoadRunsFromWhenLoadFirstHeldTheWaiter(t *testing.T) {
	b, c := newBus(t, 8)
	idle := 16.0
	b.Idle = func() (float64, bool) { return idle, true }
	big, small := ask(b, "a", "pnpm build"), ask(b, "b", "go test ./...")
	idle = 0
	if got := ask(b, "w", "pnpm build"); got.State != Waiting {
		t.Fatalf("4 slots asked with 2 free: %+v", got)
	}
	for range 7 {
		c.add(10 * time.Second)
		b.Beat(big.Lease.ID)
		b.Beat(small.Lease.ID)
		ask(b, "w", "pnpm build")
	}
	b.Release(small.Lease.ID, nil)
	got := ask(b, "w", "pnpm build")
	if got.State != Waiting || !strings.Contains(got.Ahead, "the machine's load") {
		t.Fatalf("70s waiting on slots, then the slots are there and no core is idle: %+v, want it to wait on the load now", got)
	}
	for range 5 {
		c.add(11 * time.Second)
		b.Beat(big.Lease.ID)
		if got := ask(b, "w", "pnpm build"); got.State != Waiting {
			t.Fatalf("inside its minute on load: %+v", got)
		}
	}
	c.add(6 * time.Second)
	b.Beat(big.Lease.ID)
	if got := ask(b, "w", "pnpm build"); got.State != Granted {
		t.Fatalf("a minute after load first held it: %+v", got)
	}
}

func TestASecondRunKeepsItsPlaceWhenTheFirstEnds(t *testing.T) {
	b, _ := newBus(t, 4)
	first := b.Ask(Request{Ticket: "T", Claim: "c1", Command: "pnpm build"})
	if got := b.Ask(Request{Ticket: "T", Claim: "c2", Command: "pnpm build"}); got.State != Waiting || got.Position != 1 {
		t.Fatalf("second run: %+v", got)
	}
	if got := b.Ask(Request{Ticket: "O", Claim: "c3", Command: "pnpm build"}); got.Position != 2 {
		t.Fatalf("another command behind it: %+v", got)
	}
	b.Release(first.Lease.ID, nil)
	if got := b.Ask(Request{Ticket: "T", Claim: "c2", Command: "pnpm build"}); got.State != Granted {
		t.Fatalf("the second run, first in the queue, after the first ended: %+v", got)
	}
	if s := b.Status(); len(s.Queue) != 1 {
		t.Fatalf("queue after: %+v, want only the other command", s.Queue)
	}
}

func TestWhatARunningCommandUsesIsShownAndSummed(t *testing.T) {
	b, _ := newBus(t, 4)
	first := b.Ask(Request{Ticket: "a", Holder: "s1", Command: "./gen.sh"})
	second := b.Ask(Request{Ticket: "b", Holder: "s2", Command: "./other.sh"})
	if first.Lease == nil || second.Lease == nil {
		t.Fatalf("both commands should run at once: %+v %+v", first, second)
	}
	b.Tell(first.Lease.ID, Use{Cores: 2.5, MB: 900, Units: []string{"gen.service"}})
	b.Tell(second.Lease.ID, Use{Cores: 0.5, MB: 100})
	b.Tell(second.Lease.ID, Use{Cores: -1, MB: 5000})
	b.Tell("gone", Use{Cores: 9, MB: 9000})
	s := b.Status()
	if s.UseCores != 3 || s.UseMB != 1000 {
		t.Errorf("status shows %.1f cores and %d MB in use, want 3 and 1000", s.UseCores, s.UseMB)
	}
	if s.UsedRAMMB != 0 {
		t.Errorf("what a command uses is not what it was charged: %d MB handed out, want 0", s.UsedRAMMB)
	}
	for _, l := range s.Leases {
		if l.ID == first.Lease.ID && (l.Use == nil || len(l.Use.Units) != 1) {
			t.Errorf("the lease does not show its use and its unit: %+v", l.Use)
		}
	}
}
