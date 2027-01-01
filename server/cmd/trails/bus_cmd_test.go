package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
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
	startKeeper = func(addr, lease string, pid int, _ []string) error {
		go func() {
			keepLease(addr, lease, shellAlive.Load, 10*time.Millisecond, time.Hour, nil, nil)
			kept <- struct{}{}
		}()
		return nil
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("TRAILS_RUNTIME_SESSION_ID", "s1")
	var stderr bytes.Buffer
	if code := runBusHold([]string{"--pid", "1", "--agent", "a1", "--command", "pnpm build"}, &stderr); code != 0 {
		t.Fatalf("first hold: exit %d, %s", code, stderr.String())
	}
	if s := status(t, addr); s.Used != 4 || len(s.Leases) != 1 || s.Leases[0].Holder != "s1/a1" {
		t.Fatalf("after the first hold: %+v", s)
	}

	stderr.Reset()
	if code := runBusHold([]string{"--pid", "1", "--agent", "a2", "--command", "pnpm build", "--wait", "300ms"}, &stderr); code != exitBusy {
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
	if code := runBusHold([]string{"--pid", "1", "--agent", "a2", "--command", "pnpm build", "--wait", "5s"}, &stderr); code != 0 {
		t.Fatalf("second hold after the release: exit %d, %s", code, stderr.String())
	}
	if s := status(t, addr); len(s.Leases) != 1 || s.Leases[0].Holder != "s1/a2" {
		t.Fatalf("after the second hold: %+v", s)
	}
}

func TestHoldOfAnUnruledCommandIsWatchedAtNoCost(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	oldKeeper := startKeeper
	t.Cleanup(func() { startKeeper = oldKeeper })
	kept := 0
	startKeeper = func(string, string, int, []string) error { kept++; return nil }
	if code := runBusHold([]string{"--pid", "1", "--command", "./release.sh"}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if s := status(t, addr); s.Used != 0 || len(s.Leases) != 1 || !s.Leases[0].Unruled || kept != 1 {
		t.Fatalf("after holding an unruled command: %+v, keepers %d; want one lease that costs nothing and a keeper to measure it", s, kept)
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

func TestABusThatCannotStartCostsUnruledCommandsOneTryAMinuteAndNoNoise(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TRAILS_BUS_ADDR", "127.0.0.1:1")
	t.Setenv("TRAILS_HOME", home)
	old := startBus
	tries := 0
	startBus = func(string) bool { tries++; return false }
	t.Cleanup(func() { startBus = old })
	var stderr bytes.Buffer
	for range 3 {
		if code := runBusHold([]string{"--pid", "1", "--command", "./release.sh"}, &stderr); code != 0 {
			t.Fatalf("exit %d with no bus, want 0 so the command still runs", code)
		}
	}
	if tries != 1 {
		t.Fatalf("three holds tried to start the bus %d times, want once", tries)
	}
	if stderr.Len() != 0 {
		t.Fatalf("an unruled command was told about the bus on every run: %q", stderr.String())
	}
	if code := runBusHold([]string{"--pid", "1", "--command", "go test ./..."}, &stderr); code != 0 || !strings.Contains(stderr.String(), "running without a lease") {
		t.Fatalf("a ruled command with no bus: exit %d, %q, want it run and told", code, stderr.String())
	}
	// The mark is old: the next command tries again.
	past := time.Now().Add(-2 * busRetryStart)
	if err := os.Chtimes(filepath.Join(home, "bus-down"), past, past); err != nil {
		t.Fatal(err)
	}
	runBusHold([]string{"--pid", "1", "--command", "./release.sh"}, &stderr)
	if tries != 2 {
		t.Fatalf("after the mark aged past a minute: %d tries, want 2", tries)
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
	if light, watched := cost("ls -la | head"), cost("./release.sh"); light != "0" || watched != "watch" {
		t.Fatalf("with no configuration file ls costs %s and release.sh %s, want 0 and watch", light, watched)
	}
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": [{"match": "heavy", "cpu": 3}]}`), 0o600)
	if got := cost("echo heavy"); got != "3" {
		t.Fatalf("with a rule in the home: %s, want 3", got)
	}
	if light, watched := cost("ls -la | head"), cost("./release.sh"); light != "0" || watched != "watch" {
		t.Fatalf("with a file written before light existed ls costs %s and release.sh %s, want the default list: 0 and watch", light, watched)
	}
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": [], "light": ["release.sh"]}`), 0o600)
	if ls, named := cost("ls"), cost("release.sh"); ls != "watch" || named != "0" {
		t.Fatalf("with light set to release.sh alone, ls costs %s and release.sh %s, want watch and 0", ls, named)
	}
	// A run of release.sh measured at 6 cores, in whatever project: it may now wait, and the answer is a number so its caller leaves time for that.
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": []}`), 0o600)
	os.WriteFile(filepath.Join(home, "bus-learned.json"), []byte(`[{"project":"web","command":"./release.sh","samples":[{"at":"2026-12-31T00:00:00Z","wall_ms":4000,"cpu_ms":20000,"peak_cores":5.7,"peak_rss_mb":100}]}]`), 0o600)
	if got := cost("./release.sh > out.log 2>&1"); got != "1" {
		t.Fatalf("an unruled command with a heavy run kept: %s, want 1", got)
	}
	os.Remove(filepath.Join(home, "bus-learned.json"))
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 16, "rules": [{"match": "heavy", "cpu": 3}]}`), 0o600)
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

func TestMeterMeasuresABusyTree(t *testing.T) {
	if _, ok := readProcStat(os.Getpid()); !ok {
		t.Skip("no /proc on this system")
	}
	// A shell that starts a child, so the tree has two levels, each spinning one core.
	child := exec.Command("sh", "-c", "sh -c 'while :; do :; done' & held=$(head -c 30000000 /dev/zero | tr '\\0' a); while :; do :; done")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-child.Process.Pid, syscall.SIGKILL); child.Wait() })
	m := newMeter(child.Process.Pid, time.Now())
	for range 5 {
		m.tick(time.Now())
		time.Sleep(550 * time.Millisecond)
	}
	got := m.sample(time.Now())
	if got == nil {
		t.Fatal("no sample after 2.7s")
	}
	if got.PeakCores < 1.2 || got.PeakCores > 2.6 {
		t.Fatalf("two spinning processes measured at %.2f cores, want about 2", got.PeakCores)
	}
	if got.PeakRSSMB < 25 || got.PeakRSSMB > 200 || got.CPUMS < 2000 || got.WallMS < 2500 {
		t.Fatalf("sample %+v: want the 30 MB the shell holds, CPU time over 2s and wall time over 2.5s", *got)
	}
}

func TestMeterCountsChildrenThatComeAndGoBetweenReadings(t *testing.T) {
	if _, ok := readProcStat(os.Getpid()); !ok {
		t.Skip("no /proc on this system")
	}
	// A build in small: two workers, each running one 0.2s spinner after another, none alive for a whole second.
	spin := `end=$(( $(date +%s%N) + 200000000 )); while [ $(date +%s%N) -lt $end ]; do :; done`
	worker := `for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do sh -c '` + spin + `'; done`
	child := exec.Command("sh", "-c", "("+worker+") & ("+worker+") & wait")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-child.Process.Pid, syscall.SIGKILL); child.Wait() })
	m := newMeter(child.Process.Pid, time.Now())
	for range 6 {
		m.tick(time.Now())
		time.Sleep(550 * time.Millisecond)
	}
	got := m.sample(time.Now())
	if got == nil || got.PeakCores < 1.2 || got.CPUMS < 3000 {
		t.Fatalf("two workers of short-lived spinners over 3.3s: %+v, want about 2 cores and over 3s of CPU time", got)
	}
}

func TestMeterReportsNothingForARunItReadOnce(t *testing.T) {
	started := time.Now()
	m := newMeter(os.Getpid(), started)
	m.tick(started)
	if got := m.sample(started.Add(500 * time.Millisecond)); got != nil {
		t.Fatalf("a sample from one reading, taken as the run started: %+v", *got)
	}
	gone := newMeter(1<<30, started)
	gone.tick(started)
	if got := gone.sample(started.Add(time.Second)); got != nil {
		t.Fatalf("a sample for a process that was never there: %+v", *got)
	}
}

func TestRunWaitsRunsTheCommandAndTeachesTheBusWhatItUsed(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	held := make(chan bus.Status, 1)
	go func() {
		for {
			if s := status(t, addr); len(s.Leases) == 1 {
				held <- s
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	var stdout, stderr bytes.Buffer
	code := runBusRun([]string{"--holder", "codex-1", "--lock", "db", "--", "sh", "-c", "echo build output; end=$(( $(date +%s) + 3 )); while [ $(date +%s) -lt $end ]; do :; done; exit 7"}, &stdout, &stderr)
	if code != 7 {
		t.Fatalf("exit %d, want the command's own 7; stderr %q", code, stderr.String())
	}
	if stdout.String() != "build output\n" {
		t.Fatalf("the command's output: %q", stdout.String())
	}
	if during := <-held; during.Used != 4 || during.Leases[0].Holder != "codex-1" || len(during.Leases[0].Locks) != 1 || during.Leases[0].Locks[0] != "db" {
		t.Fatalf("while the command ran: %+v, want 4 slots and the db lock held by codex-1", during)
	}
	if s := status(t, addr); s.Used != 0 || len(s.Leases) != 0 {
		t.Fatalf("after the run: %+v", s)
	}
	var learned struct{ Learned []bus.Estimate }
	if err := busCall("GET", addr, "/api/bus/learned", nil, &learned, time.Second); err != nil {
		t.Fatal(err)
	}
	// On a machine with no idle CPU, as when every package's tests run at once, the run is kept at the 4 slots it was charged.
	if len(learned.Learned) != 1 || learned.Learned[0].Runs != 1 || (learned.Learned[0].CPU != 1 && learned.Learned[0].CPU != 4) || learned.Learned[0].WallMS < 2000 || learned.Learned[0].InUse {
		t.Fatalf("learned %+v, want one run of about one core over two seconds or more, not yet in use", learned.Learned)
	}
}

func TestRunTeachesTheBusAboutARunTooShortToMeter(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	if code := runBusRun([]string{"--", "sh", "-c", "end=$(( $(date +%s%N) + 300000000 )); while [ $(date +%s%N) -lt $end ]; do :; done # build"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	var raw struct{ Learned []bus.Estimate }
	if err := busCall("GET", addr, "/api/bus/learned", nil, &raw, time.Second); err != nil {
		t.Fatal(err)
	}
	if len(raw.Learned) != 1 || raw.Learned[0].WallMS < 250 || raw.Learned[0].WallMS > 2000 || raw.Learned[0].CPU != 1 {
		t.Fatalf("a 0.3s run: %+v, want it recorded at about a third of a second and one slot", raw.Learned)
	}
}

func TestRunPassesASignalOnAndReportsHowTheCommandEnded(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	go func() {
		for len(status(t, addr).Leases) == 0 {
			time.Sleep(20 * time.Millisecond)
		}
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	started := time.Now()
	code := runBusRun([]string{"--", "sh", "-c", "exec sleep 30 # build"}, &bytes.Buffer{}, &bytes.Buffer{})
	if code != 128+int(syscall.SIGTERM) || time.Since(started) > 10*time.Second {
		t.Fatalf("exit %d after %s, want 143 soon after the signal", code, time.Since(started))
	}
	if s := status(t, addr); len(s.Leases) != 0 {
		t.Fatalf("the lease was not given back: %+v", s)
	}
}

func TestACommandInsideALeaseIsNotChargedAgain(t *testing.T) {
	addr, _ := startTestBus(t, 4)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAILS_TEST_BUS_RUN", "1")
	var stdout, stderr bytes.Buffer
	// The outer run holds all 4 slots; the inner one, a child of the outer's command, asks for the same 4.
	code := runBusRun([]string{"--", exe, "-test.run", "TestHelperInnerBusRun", "build"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "inner ran") {
		t.Fatalf("exit %d, stdout %q, stderr %q: the inner run must not wait on the lease it runs inside", code, stdout.String(), stderr.String())
	}
	if s := status(t, addr); len(s.Leases) != 0 {
		t.Fatalf("leases left: %+v", s)
	}
}

// TestHelperInnerBusRun is the command of the test above, not a test: it runs `bus run` from inside a lease.
func TestHelperInnerBusRun(t *testing.T) {
	if os.Getenv("TRAILS_TEST_BUS_RUN") != "1" {
		t.Skip("helper")
	}
	t.Setenv("TRAILS_TEST_BUS_RUN", "")
	os.Exit(runBusRun([]string{"--wait", "2s", "--", "sh", "-c", "echo inner ran # build"}, os.Stdout, os.Stderr))
}

func TestConfigurationFileIsReadAsWrittenAndNotOverTheDefaults(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 8, "ram_mb": 0, "rules": [{"match": "migrate", "locks": ["db"]}]}`), 0o600)
	b, written, err := loadBus(home)
	if err != nil || !written {
		t.Fatalf("load: %v, written %v", err, written)
	}
	cfg := b.Config()
	if cfg.RAMMB != 0 || len(cfg.Rules) != 1 || cfg.Rules[0].CPU != 0 {
		t.Fatalf("config %+v: want memory off as written and the one rule with no slots, not the first default rule's 4", cfg)
	}
	if def := defaultBusConfig(); cfg.ReserveMB != def.ReserveMB {
		t.Fatalf("reserve_mb %d, want the default %d for a field the file leaves out", cfg.ReserveMB, def.ReserveMB)
	}
	os.WriteFile(filepath.Join(home, "bus-config.json"), []byte(`{"cpu": 8, "rules": [{"match": "nothing"}]}`), 0o600)
	if _, _, err := loadBus(home); err == nil {
		t.Fatal("a rule that costs nothing was accepted")
	}
}

func TestRunOfAnUnpricedCommandWithNoBusJustRunsIt(t *testing.T) {
	t.Setenv("TRAILS_BUS_ADDR", "127.0.0.1:1")
	t.Setenv("TRAILS_HOME", t.TempDir())
	old := startBus
	startBus = func(string) bool { return false }
	t.Cleanup(func() { startBus = old })
	var stdout, stderr bytes.Buffer
	if code := runBusRun([]string{"--", "echo", "ran"}, &stdout, &stderr); code != 0 || stdout.String() != "ran\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestAnAskForACommandThatChangesDirectoryIsMadeFromThere(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "server"), 0o755)
	t.Chdir(root)
	here, _ := os.Getwd()
	ask := busAsk("h", "", 1, "cd server && go vet ./...", nil)
	if ask["cwd"] != filepath.Join(here, "server") || ask["keyed"] != "go vet ./..." {
		t.Fatalf("cwd %q keyed %q, want the server directory and the command after the cd", ask["cwd"], ask["keyed"])
	}
	if ask := busAsk("h", "", 1, "cd nowhere && go vet ./...", nil); ask["cwd"] != here || ask["keyed"] != "" {
		t.Fatalf("a cd to a directory that is not there: cwd %q keyed %q, want the ask left as it stands", ask["cwd"], ask["keyed"])
	}
	if a, b := busAsk("h", "", 1, "cd server && go vet ./...", nil), busAsk("h", "", 1, "cd server && go vet ./...", nil); a["ticket"] != b["ticket"] {
		t.Fatal("the same command from the same place got two tickets")
	}
}

func TestLoadGaugeReadsIdleCoresOverItsLastReadings(t *testing.T) {
	g := &loadGauge{cores: 16}
	if _, ok := g.idle(); ok {
		t.Fatal("an idle figure before two readings")
	}
	// 100 ticks a second on each of 16 cores: 1600 ticks of machine time a second.
	g.read(0, 0)
	g.read(1600, 1600)
	if idle, ok := g.idle(); !ok || idle != 16 {
		t.Fatalf("a second fully idle: %v %v, want 16", idle, ok)
	}
	g.read(1600, 3200)
	if idle, _ := g.idle(); idle != 8 {
		t.Fatalf("one idle second and one busy: %v, want 8 over the two", idle)
	}
	for range loadSpan {
		g.read(1600, 9999999)
	}
	if idle, ok := g.idle(); ok {
		t.Fatalf("readings with no time between them gave %v", idle)
	}
}

func TestABusThatDoesNotAnswerIsLeftAloneForAMinute(t *testing.T) {
	// A listener that accepts and never answers.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	home := t.TempDir()
	t.Setenv("TRAILS_BUS_ADDR", ln.Addr().String())
	t.Setenv("TRAILS_HOME", home)
	started := time.Now()
	if code := runBusHold([]string{"--pid", "1", "--command", "./release.sh"}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d from a bus that hangs, want 0 so the command runs", code)
	}
	if took := time.Since(started); took > busFirstAsk+2*time.Second {
		t.Fatalf("the hold took %s behind a bus that hangs, want about %s", took, busFirstAsk)
	}
	started = time.Now()
	runBusHold([]string{"--pid", "1", "--command", "./release.sh"}, &bytes.Buffer{})
	if took := time.Since(started); took > 500*time.Millisecond {
		t.Fatalf("the next hold took %s, want none: the bus is marked down", took)
	}
}

func TestTheUnitsACommandStartsAreReadFromItsWords(t *testing.T) {
	for command, want := range map[string][]string{
		"systemd-run --user --wait --collect --unit=navvy-ui-r2 tools/test.sh":        {"navvy-ui-r2.service"},
		"cd web; systemd-run --user -u build.service -p MemoryMax=4G make; sleep 590": {"build.service"},
		"/usr/bin/systemd-run --user --unit 'nightly' ./run.sh && echo ok":            {"nightly.service"},
		"systemd-run --user -p MemoryMax=4G -E CI=1 -qu packed make":                  {"packed.service"},
		"systemd-run --user -ubuild make":                                             {"build.service"},
		"systemd-run --user --scope --unit=inline make":                               nil,
		"systemd-run --user --on-calendar=daily --unit=later make":                    nil,
		"systemd-run --user --unit=navvy-$n tools/test.sh":                            nil,
		"systemd-run --user --unit=system.slice make":                                 nil,
		"systemd-run --user make":                                                     nil,
		"systemd-run --user -- make --unit=other":                                     nil,
		"systemd-run --user --wait make -C dir --unit=other":                          nil,
		"systemd-run --user --wait docker run -u 1000 img":                            nil,
		"systemd-run --wait sort -u big.txt":                                          nil,
		"make dist":                                                                   nil,
	} {
		got := unitsNamedIn(command)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("unitsNamedIn(%q) = %v, want %v", command, got, want)
		}
	}
	// A program's own --scope is not the call's: the unit systemd names is still followed.
	if name, follow := startedUnit([]string{"--user", "--wait", "mytool", "--scope"}); name != "" || !follow {
		t.Errorf("startedUnit read the program's --scope as its own: %q, %v", name, follow)
	}
}

// unitTree makes a control group tree with two units the command started and returns a meter that looks there; every process began at tick 500 but those in old, which began at 100.
func unitTree(t *testing.T, old ...int) (*meter, string) {
	t.Helper()
	root := t.TempDir()
	write := func(dir, pids string) {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "cgroup.procs"), []byte(pids), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.slice/app-jobs.slice/build.service", "11\n12\n")
	write("app.slice/app-jobs.slice/build.service/worker", "13\n")
	write("other.scope/build.service", "99\n")
	write("app.slice/run-p77-i1.service", "21\n")
	write("system.slice/journal.service", "5\n")
	m := &meter{root: 1, rootStart: 400, cgroups: []string{root}}
	m.stat = func(pid int) (procStat, bool) {
		for _, o := range old {
			if o == pid {
				return procStat{start: 100}, true
			}
		}
		return procStat{start: 500}, true
	}
	return m, root
}

func TestAUnitIsFoundInsideSlicesAndItsProcessesCounted(t *testing.T) {
	m, root := unitTree(t)
	m.follow("build.service", false)
	m.follow("build.service", false)
	m.follow("run-p77-", true)
	m.follow("absent.service", false)
	if pids := m.unitRoots(); !m.joined || fmt.Sprint(pids) != "[11 12 13 21]" {
		t.Fatalf("unitRoots = %v, joined %v: want the four processes of the two units that exist", pids, m.joined)
	}
	if got := fmt.Sprint(m.unitNames()); got != "[build.service run-p77-i1.service]" {
		t.Errorf("unitNames = %s", got)
	}
	m.joined = false
	if m.unitRoots(); m.joined {
		t.Error("a unit found before was reported as found again")
	}
	if !m.unitsRunning() {
		t.Error("units with processes must count as running")
	}
	os.RemoveAll(filepath.Join(root, "app.slice"))
	if m.unitsRunning() {
		t.Error("units whose groups are gone must not count as running")
	}
	if got := fmt.Sprint(m.unitNames()); got != "[]" {
		t.Errorf("ended units are still listed: %s", got)
	}
	if len(m.units) != 2 {
		t.Errorf("%d units still followed, want 2: the named ones, which the command may start again", len(m.units))
	}
}

func TestAUnitThatRanBeforeTheCommandIsNotCountedWithIt(t *testing.T) {
	// A command that only names a running service (in a commit message, or a second run of a job still going) did not start it.
	m, _ := unitTree(t, 5, 12)
	m.follow("journal.service", false)
	m.follow("build.service", false)
	if pids := m.unitRoots(); len(pids) != 0 || m.joined {
		t.Fatalf("unitRoots = %v: a unit with a process older than the shell is another program's", pids)
	}
	if m.unitsRunning() {
		t.Error("an older unit must not keep the lease")
	}
	// Without the shell's start there is no telling, so nothing is followed.
	m, _ = unitTree(t)
	m.rootStart = 0
	m.follow("build.service", false)
	if pids := m.unitRoots(); len(pids) != 0 {
		t.Errorf("unitRoots = %v with no shell start known, want none", pids)
	}
}

func TestAUnitSystemdNamedIsNotLookedForForever(t *testing.T) {
	m, _ := unitTree(t)
	m.follow("run-p4242-", true)
	m.units[0].added = time.Now().Add(-2 * unfoundFor)
	m.follow("later.service", false)
	m.units[1].added = time.Now().Add(-2 * unfoundFor)
	m.unitRoots()
	if len(m.units) != 1 || m.units[0].name != "later.service" {
		t.Errorf("followed after the wait: %d units, want only the named one", len(m.units))
	}
	for i := range 2 * maxFollowed {
		m.follow(fmt.Sprintf("job-%d.service", i), false)
	}
	if len(m.units) != maxFollowed {
		t.Errorf("%d units followed, want the cap of %d", len(m.units), maxFollowed)
	}
}
