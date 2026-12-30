package bus

import (
	"errors"
	"fmt"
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

func TestUnpricedCommandIsFree(t *testing.T) {
	b, _ := newBus(t, 4)
	if got := ask(b, "t1", "ls -la"); got.State != Free || got.Lease != nil {
		t.Fatalf("ls: %+v", got)
	}
	if s := b.Status(); s.Used != 0 || len(s.Queue) != 0 {
		t.Fatalf("status after a free ask: %+v", s)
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
	if !b.Release(first.Lease.ID) {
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
	b.Release(running.Lease.ID)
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
	b.Release(first.Lease.ID)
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
	b.Release(one.Lease.ID)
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
	b.Release(running.Lease.ID)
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
	if got := ask(b, "t2", "go test ./..."); got.State != Free {
		t.Fatalf("t2 after its rule went: %+v", got)
	}
	b.Release(running.Lease.ID)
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
	if b.Release("no-such-lease") {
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
