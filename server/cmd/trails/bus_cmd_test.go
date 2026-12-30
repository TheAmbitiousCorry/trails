package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/bus"
)

// startTestBus runs a bus on a free port with one rule, `build` costing all cpu slots, and points the commands at it.
func startTestBus(t *testing.T, cpu int) (addr, home string) {
	t.Helper()
	home = t.TempDir()
	cfg := `{"cpu": ` + string(rune('0'+cpu)) + `, "rules": [{"match": "build", "cpu": ` + string(rune('0'+cpu)) + `}]}`
	if err := os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan string, 1), make(chan error, 1)
	go func() { done <- serveBus(ctx, "127.0.0.1:0", home, ready) }()
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("bus did not start: %v", err)
	}
	t.Cleanup(func() { cancel(); <-done })
	t.Setenv("TRAILS_BUS_ADDR", addr)
	t.Setenv("TRAILS_HOME", home)
	return addr, home
}

func status(t *testing.T, addr string) bus.Status {
	t.Helper()
	var s bus.Status
	if err := busCall("GET", addr, "/api/bus/status", nil, &s, time.Second); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHoldKeepsTheLeaseUntilTheShellEndsAndTheNextCommandThenRuns(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	var shellAlive atomic.Bool
	shellAlive.Store(true)
	kept := make(chan struct{}, 4)
	oldKeeper := startKeeper
	t.Cleanup(func() { startKeeper = oldKeeper })
	startKeeper = func(addr, lease string, pid int) error {
		go func() {
			keepLease(addr, lease, shellAlive.Load, 10*time.Millisecond, time.Hour)
			kept <- struct{}{}
		}()
		return nil
	}
	var stderr bytes.Buffer
	if code := runBusHold([]string{"--pid", "1", "--holder", "s1/a1", "--command", "pnpm build"}, &stderr); code != 0 {
		t.Fatalf("first hold: exit %d, %s", code, stderr.String())
	}
	if s := status(t, addr); s.Used != 4 || len(s.Leases) != 1 || s.Leases[0].Holder != "s1/a1" {
		t.Fatalf("after the first hold: %+v", s)
	}

	stderr.Reset()
	if code := runBusHold([]string{"--pid", "1", "--holder", "s1/a2", "--command", "pnpm build", "--wait", "300ms"}, &stderr); code != exitBusy {
		t.Fatalf("second hold while the first is kept: exit %d, want %d", code, exitBusy)
	}
	if msg := stderr.String(); !strings.Contains(msg, "number 1 in the queue") || !strings.Contains(msg, "pnpm build") || !strings.Contains(msg, "Run the same command again") {
		t.Fatalf("the busy message does not say where the command stands or what to do: %q", msg)
	}

	shellAlive.Store(false)
	select {
	case <-kept:
	case <-time.After(3 * time.Second):
		t.Fatal("the keeper did not release after the shell ended")
	}
	shellAlive.Store(true)
	stderr.Reset()
	if code := runBusHold([]string{"--pid", "1", "--holder", "s1/a2", "--command", "pnpm build", "--wait", "5s"}, &stderr); code != 0 {
		t.Fatalf("second hold after the release: exit %d, %s", code, stderr.String())
	}
	if s := status(t, addr); len(s.Leases) != 1 || s.Leases[0].Holder != "s1/a2" {
		t.Fatalf("after the second hold: %+v", s)
	}
}

func TestHoldOfAnUnpricedCommandTakesNoLease(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	oldKeeper := startKeeper
	t.Cleanup(func() { startKeeper = oldKeeper })
	startKeeper = func(string, string, int) error { t.Fatal("a keeper was started for a free command"); return nil }
	if code := runBusHold([]string{"--pid", "1", "--command", "ls"}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if s := status(t, addr); s.Used != 0 {
		t.Fatalf("slots in use after ls: %d", s.Used)
	}
}

func TestHoldRunsTheCommandWhenNoBusCanBeStarted(t *testing.T) {
	t.Setenv("TRAILS_BUS_ADDR", "127.0.0.1:1")
	t.Setenv("TRAILS_HOME", t.TempDir())
	old := startBus
	asked := false
	startBus = func(string) bool { asked = true; return false }
	t.Cleanup(func() { startBus = old })
	var stderr bytes.Buffer
	if code := runBusHold([]string{"--pid", "1", "--command", "pnpm build"}, &stderr); code != 0 {
		t.Fatalf("exit %d with no bus, want 0 so the command still runs", code)
	}
	if !asked {
		t.Fatal("hold did not try to start a bus when none answered")
	}
	if !strings.Contains(stderr.String(), "running without a lease") {
		t.Fatalf("no notice that the command runs unheld: %q", stderr.String())
	}
}

func TestLeasesSurviveABusRestart(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 4, "rules": [{"match": "build", "cpu": 4}]}`), 0o600)
	run := func() (string, func()) {
		ctx, cancel := context.WithCancel(context.Background())
		ready, done := make(chan string, 1), make(chan error, 1)
		go func() { done <- serveBus(ctx, "127.0.0.1:0", home, ready) }()
		select {
		case addr := <-ready:
			return addr, func() { cancel(); <-done }
		case err := <-done:
			t.Fatalf("bus did not start: %v", err)
			return "", nil
		}
	}
	addr, stop := run()
	var first bus.Outcome
	busCall("POST", addr, "/api/bus/ask", map[string]any{"v": 1, "ticket": "t1", "holder": "h1", "command": "pnpm build"}, &first, time.Second)
	if first.State != bus.Granted {
		t.Fatalf("first: %+v", first)
	}
	stop()
	addr, stop = run()
	defer stop()
	if s := status(t, addr); len(s.Leases) != 1 || s.Leases[0].ID != first.Lease.ID {
		t.Fatalf("leases after the restart: %+v", s.Leases)
	}
}

func TestSecondBusOnTheSameHomeIsRefused(t *testing.T) {
	_, home := startTestBus(t, 4)
	err := serveBus(context.Background(), "127.0.0.1:0", home, nil)
	if err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("second bus on one home: %v", err)
	}
}

func TestCostIsReadFromTheHomeAndStartsNoBus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("TRAILS_BUS_ADDR", "127.0.0.1:1")
	old := startBus
	startBus = func(string) bool { t.Error("cost tried to start a bus"); return false }
	t.Cleanup(func() { startBus = old })
	cost := func(command ...string) string {
		var out bytes.Buffer
		runBusCost(append([]string{"--"}, command...), &out)
		return strings.TrimSpace(out.String())
	}
	if got := cost("go", "test", "./..."); got != "4" {
		t.Fatalf("go test with no configuration file: %s, want the default 4", got)
	}
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": [{"match": "heavy", "cpu": 3}]}`), 0o600)
	if got := cost("echo heavy"); got != "3" {
		t.Fatalf("with a rule in the home: %s, want 3", got)
	}
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": [{"match": "heavy", "cpu": -3}]}`), 0o600)
	if got := cost("echo heavy"); got != "0" {
		t.Fatalf("with a configuration the bus would refuse: %s, want 0 so the command runs", got)
	}
}

func TestDefaultRulesPriceCommandsAndNotTheirMentions(t *testing.T) {
	b, err := bus.New(defaultBusConfig(), time.Now, newLeaseID)
	if err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]bool{
		"pnpm build":                    true,
		"cd web && pnpm run test":       true,
		"CI=1 npx vitest run":           true,
		"pnpm exec tsc --noEmit":        true,
		"go vet ./... && go test ./...": true,
		"(cd server; cargo build)":      true,
		"echo start\nmake test":         true,
		`git commit -m "make it pass"`:  false,
		`rg "go test" docs/`:            false,
		"ls node_modules/.bin/tsc":      false,
		"cat Makefile":                  false,
		"git log --grep 'pnpm build'":   false,
	} {
		if got := b.Cost(command) > 0; got != want {
			t.Errorf("%q priced: %v, want %v", command, got, want)
		}
	}
}

func TestServeRefusesAConfigurationWithACostUnderOne(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 0, "rules": []}`), 0o600)
	if err := serveBus(context.Background(), "127.0.0.1:0", home, nil); err == nil || !strings.Contains(err.Error(), "must be at least 1") {
		t.Fatalf("serve with cpu 0: %v, want a refusal that names the rule", err)
	}
}
