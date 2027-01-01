package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/bus"
)

const (
	busFallbackAddr = "127.0.0.1:7778"
	// exitBusy is what `trails bus hold` exits with when the wait ran out: EX_TEMPFAIL, "try again later".
	exitBusy = 75
	// busBeat is how often a kept lease tells the bus it is still held and what its command uses now: often enough for the page to show a build as it runs, and well inside the bus's 45 seconds.
	busBeat = 5 * time.Second
	// busAskWait is how long one ask is left open at the bus, under its 25-second cap.
	busAskWait = 20 * time.Second
	// busWatch is how often the keeper looks whether the shell it keeps the lease for is still there.
	busWatch = 500 * time.Millisecond
)

const busUsage = `usage: trails bus <command> [flags]

  serve   run the bus (--addr host:port, --home)
  status  print the slots and memory in use, the leases and the queue (--json)
  cost    print how many slots a command costs: trails bus cost -- pnpm build
  hold    wait for what a command costs, then keep it until the shell --pid ends (--lock name)
  run     wait for a command's turn, run it, and give back what it held: trails bus run --lock db -- pnpm test
  learned print what each measured command is charged (--json)

The bus listens at $TRAILS_BUS_ADDR, else 127.0.0.1 on $TRAILS_BUS_PORT, else ` + busFallbackAddr + `.
`

// defaultBusConfig prices the commands that load a machine on most projects. A person replaces it in <home>/bus-config.json or with PUT /api/bus/config.
// ruleStart matches where a shell starts a command: the start of the text or after ; & | ( or a newline, then any VAR=value words and any of the runners that take a command. Without it a rule would price `git commit -m "make it pass"` for the word make.
const ruleStart = `(?:^|[;&|(\n])\s*(?:\w+=\S*\s+)*(?:(?:npx|bunx|pnpm\s+exec|pnpm|yarn|bun|time|sudo|env|nice)\s+)*`

func defaultBusConfig() bus.Config {
	cfg := bus.Config{CPU: runtime.NumCPU()}
	// Four fifths of the machine's memory is handed out, and a new command must leave a tenth free while others run. Nothing is charged until a command has been measured, so the figures only bind learned commands.
	if total, ok := meminfoMB("MemTotal:"); ok {
		cfg.RAMMB, cfg.ReserveMB = total*4/5, total/10
	}
	cfg.Rules = []bus.Rule{
		{Match: ruleStart + `(pnpm|npm|yarn|bun)\s+(run\s+)?(build|test|install|i|ci|typecheck|lint)\b`, CPU: 4},
		{Match: ruleStart + `(vitest|jest|playwright|tsc|eslint|webpack|vite build)\b`, CPU: 4},
		{Match: ruleStart + `go\s+(build|test|vet|install)\b`, CPU: 4},
		{Match: ruleStart + `cargo\s+(build|test|check|clippy|run)\b`, CPU: 8},
		{Match: ruleStart + `(make|cmake|ninja|mvn)\b`, CPU: 4},
		// These hand the work to a daemon outside the shell's process tree, where it cannot be measured: their figures stay as written.
		{Match: ruleStart + `(gradle|\./gradlew)\b`, CPU: 4, Fixed: true},
		{Match: ruleStart + `docker\s+(build|buildx|compose\s+build)\b`, CPU: 4, Fixed: true},
		{Match: ruleStart + `(pytest|tox|mypy)\b`, CPU: 2},
	}
	cfg.Light = slices.Clone(bus.DefaultLight)
	return cfg
}

// busEnvAddr is the bus address the environment names, or "".
func busEnvAddr() string {
	if a := os.Getenv("TRAILS_BUS_ADDR"); a != "" {
		return a
	}
	if p := os.Getenv("TRAILS_BUS_PORT"); p != "" {
		return "127.0.0.1:" + p
	}
	return ""
}

// busAddr is where a client finds the bus: the environment, else the address in <home>/bus while its pid is alive, else busFallbackAddr.
func busAddr() string {
	if a := busEnvAddr(); a != "" {
		return a
	}
	if home := trailsHome(); home != "" {
		if addr, _, ok := readAddrFile(filepath.Join(home, "bus")); ok {
			return addr
		}
	}
	return busFallbackAddr
}

func runBus(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, busUsage)
		return 2
	}
	switch args[0] {
	case "serve":
		return runBusServe(args[1:], stderr)
	case "status":
		return runBusStatus(args[1:], stdout, stderr)
	case "cost":
		return runBusCost(args[1:], stdout)
	case "hold":
		return runBusHold(args[1:], stderr)
	case "keep":
		return runBusKeep(args[1:])
	case "run":
		return runBusRun(args[1:], stdout, stderr)
	case "learned":
		return runBusLearned(args[1:], stdout, stderr)
	case "-h", "--help", "-help":
		fmt.Fprint(stderr, busUsage)
		return 0
	}
	fmt.Fprintf(stderr, "trails bus: unknown command %q, want serve, status, cost, hold, run or learned\n", args[0])
	return 2
}

func newLeaseID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// writeFileAtomic replaces path with data, so a reader never sees half a file.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func runBusServe(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listenDefault := busEnvAddr()
	if listenDefault == "" {
		listenDefault = busFallbackAddr
	}
	addr := fs.String("addr", listenDefault, "listen address (default $TRAILS_BUS_ADDR, else 127.0.0.1 on $TRAILS_BUS_PORT, else "+busFallbackAddr+")")
	home := fs.String("home", trailsHome(), "Trail home (default $TRAILS_HOME, else ~/.trail)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveBus(ctx, *addr, *home, nil); err != nil {
		fmt.Fprintln(stderr, "trails bus:", err)
		return 1
	}
	return 0
}

// loadBus returns a bus with the configuration in home, or the defaults when home has none; written says the file exists.
func loadBus(home string) (b *bus.Bus, written bool, err error) {
	path := filepath.Join(home, "bus-config.json")
	cfg := defaultBusConfig()
	if raw, err := os.ReadFile(path); err == nil {
		written = true
		// Read apart from the defaults: decoded over them, a rule in the file would keep the fields of the default rule in its place.
		var file struct {
			CPU       *int        `json:"cpu"`
			RAMMB     *int        `json:"ram_mb"`
			ReserveMB *int        `json:"reserve_mb"`
			Rules     *[]bus.Rule `json:"rules"`
			Light     *[]string   `json:"light"`
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			return nil, true, fmt.Errorf("%s does not parse: %w; fix it or delete it to get the defaults back", path, err)
		}
		if file.CPU != nil {
			cfg.CPU = *file.CPU
		}
		if file.RAMMB != nil {
			cfg.RAMMB = *file.RAMMB
		}
		if file.ReserveMB != nil {
			cfg.ReserveMB = *file.ReserveMB
		}
		if file.Rules != nil {
			cfg.Rules = *file.Rules
		}
		if file.Light != nil {
			cfg.Light = *file.Light
		}
	}
	if b, err = bus.New(cfg, time.Now, newLeaseID); err != nil {
		return nil, written, fmt.Errorf("%s: %w; fix it or delete it to get the defaults back", path, err)
	}
	return b, written, nil
}

// serveBus runs the bus until ctx ends. ready, when not nil, is sent the address once the bus listens.
func serveBus(ctx context.Context, addr, home string, ready chan<- string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(home, "bus.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("a bus already runs on %s; use it, or stop it first", home)
	}
	configPath, leasesPath := filepath.Join(home, "bus-config.json"), filepath.Join(home, "bus-leases.json")
	b, written, err := loadBus(home)
	if err != nil {
		return err
	}
	if !written {
		if raw, err := json.MarshalIndent(b.Config(), "", "  "); err == nil {
			writeFileAtomic(configPath, append(raw, '\n'))
		}
	}
	if raw, err := os.ReadFile(leasesPath); err == nil {
		var held []bus.Lease
		if json.Unmarshal(raw, &held) == nil {
			b.Restore(held)
		}
	}
	b.FreeMB = freeMemoryMB
	gauge := newLoadGauge()
	go gauge.watch(ctx)
	b.Idle = gauge.idle
	b.Cores = gauge.cores
	b.TotalMB, _ = meminfoMB("MemTotal:")
	learnedPath := filepath.Join(home, "bus-learned.json")
	if raw, err := os.ReadFile(learnedPath); err == nil {
		var learned []bus.Learned
		if err := json.Unmarshal(raw, &learned); err != nil {
			fmt.Fprintf(os.Stderr, "trails bus: %s does not parse (%v); every command starts from its rule's figures again\n", learnedPath, err)
		} else {
			b.LoadLearned(learned)
		}
	}
	var learning sync.Mutex
	b.OnLearn = func() {
		learning.Lock()
		defer learning.Unlock()
		if raw, err := json.Marshal(b.Learned()); err == nil {
			writeFileAtomic(learnedPath, raw)
		}
	}
	// Changes arrive from many requests at once; each writer takes the leases as they stand when its turn comes, so the last write is never an older state.
	var saving sync.Mutex
	b.OnChange = func([]bus.Lease) {
		saving.Lock()
		defer saving.Unlock()
		if raw, err := json.Marshal(b.Leases()); err == nil {
			writeFileAtomic(leasesPath, raw)
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	saveConfig := func(c bus.Config) error {
		raw, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			return err
		}
		return writeFileAtomic(configPath, append(raw, '\n'))
	}
	srv := &http.Server{Handler: bus.Handler(b, saveConfig)}
	addrFile := filepath.Join(home, "bus")
	if err := writeFileAtomic(addrFile, []byte(fmt.Sprintf("%s %d\n", ln.Addr(), os.Getpid()))); err != nil {
		ln.Close()
		return err
	}
	defer os.Remove(addrFile)
	if ready != nil {
		ready <- ln.Addr().String()
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	// A held ask would keep Shutdown waiting its whole 25 seconds: cut connections after one.
	end, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if srv.Shutdown(end) != nil {
		srv.Close()
	}
	return nil
}

var errNoBus = errors.New("no bus")

// busCall sends one request and decodes the answer; errNoBus means nothing listens at addr.
func busCall(method, addr, path string, body, out any, timeout time.Duration) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://"+addr+path, rd)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			return errNoBus
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var refused struct{ Error, Fix string }
		json.NewDecoder(res.Body).Decode(&refused)
		return fmt.Errorf("%s: %s", refused.Error, refused.Fix)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

// startBus runs `trails bus serve` detached, as the shim starts the server, and waits up to three seconds for it to answer.
var startBus = func(addr string) bool {
	exe, err := startExe()
	if err != nil {
		return false
	}
	cmd := exec.Command(exe, "bus", "serve", "--addr", addr)
	if dir := trailsHome(); dir != "" {
		os.MkdirAll(dir, 0o700)
		if log, err := os.OpenFile(filepath.Join(dir, "bus.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			defer log.Close()
			cmd.Stdout, cmd.Stderr = log, log
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() != nil {
		return false
	}
	go cmd.Wait()
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if busCall("GET", addr, "/api/bus/status", nil, nil, time.Second) == nil {
			return true
		}
	}
	return false
}

// busFirstAsk is how long the first ask of a hold may take.
const busFirstAsk = 2 * time.Second

// busRetryStart is how long a bus that could not be started is left alone. Every command that is not light asks, and each would otherwise spend three seconds finding out again.
const busRetryStart = time.Minute

// busCallStarting is busCall that starts the bus once when none answers. A start that failed, or a bus that did not answer in time, is marked in <home>/bus-down, and for busRetryStart no call is made at all.
func busCallStarting(method, addr, path string, body, out any, timeout time.Duration) error {
	down := ""
	if home := trailsHome(); home != "" {
		down = filepath.Join(home, "bus-down")
		if at, err := os.Stat(down); err == nil && time.Since(at.ModTime()) < busRetryStart {
			return errNoBus
		}
	}
	err := busCall(method, addr, path, body, out, timeout)
	var slow net.Error
	switch {
	case errors.Is(err, errNoBus):
		if startBus(addr) {
			return busCall(method, addr, path, body, out, timeout)
		}
	case errors.As(err, &slow) && slow.Timeout():
		// A bus that is there and does not answer would hold every command for the whole timeout.
	default:
		return err
	}
	if down != "" {
		os.WriteFile(down, nil, 0o600)
	}
	return err
}

// busRuled says a rule in the configuration file prices command, read without the bus.
func busRuled(command string) bool {
	b, _, err := loadBus(trailsHome())
	return err == nil && b.Ruled(command)
}

func runBusCost(args []string, stdout io.Writer) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	// Priced from the configuration file, with no call to the bus: this runs before every shell command an agent starts, and a bus that is slow or cannot start must not slow each one. A file that cannot be used prices nothing.
	answer := "0"
	home, command := trailsHome(), strings.Join(args, " ")
	if b, _, err := loadBus(home); err == nil {
		// The kept runs say whether an unruled command has been seen to be heavy, and so may wait.
		if raw, err := os.ReadFile(filepath.Join(home, "bus-learned.json")); err == nil {
			var learned []bus.Learned
			if json.Unmarshal(raw, &learned) == nil {
				b.LoadLearned(learned)
			}
		}
		if answer = fmt.Sprint(b.Cost(command)); b.Watched(command) {
			answer = "watch"
		}
	}
	fmt.Fprintln(stdout, answer)
	return 0
}

func runBusStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the status as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	addr := busAddr()
	var s bus.Status
	if err := busCall("GET", addr, "/api/bus/status", nil, &s, 2*time.Second); err != nil {
		if errors.Is(err, errNoBus) {
			fmt.Fprintf(stderr, "trails bus: no bus answers at %s; one starts with the first command that asks, or run: trails bus serve\n", addr)
			return 1
		}
		fmt.Fprintln(stderr, "trails bus:", err)
		return 1
	}
	if *asJSON {
		json.NewEncoder(stdout).Encode(s)
		return 0
	}
	fmt.Fprintf(stdout, "%d of %d slots in use", s.Used, s.CPU)
	if s.IdleCores != nil {
		fmt.Fprintf(stdout, ", %.1f cores idle on the machine", *s.IdleCores)
	}
	fmt.Fprintln(stdout)
	if s.RAMMB > 0 {
		fmt.Fprintf(stdout, "%d of %d MB handed out", s.UsedRAMMB, s.RAMMB)
		if s.FreeMB != nil {
			fmt.Fprintf(stdout, ", %d MB free on the machine", *s.FreeMB)
		}
		fmt.Fprintln(stdout)
	}
	if s.UseMB > 0 || s.UseCores > 0 {
		fmt.Fprintf(stdout, "%.1f cores and %d MB used now by the commands below\n", s.UseCores, s.UseMB)
	}
	for _, l := range s.Leases {
		// A lease that costs nothing is there to be measured.
		if l.CPU == 0 && l.RAMMB == 0 && len(l.Locks) == 0 {
			fmt.Fprintf(stdout, "watching  %s%s  %s  (%s)\n", busUse(l.Use), time.Since(l.Granted).Round(time.Second), l.Command, l.Holder)
			continue
		}
		fmt.Fprintf(stdout, "running  %s  %s%s  %s  (%s)\n", busCharge(l.CPU, l.RAMMB, l.Locks, l.Learned), busUse(l.Use), time.Since(l.Granted).Round(time.Second), l.Command, l.Holder)
	}
	for i, w := range s.Queue {
		fmt.Fprintf(stdout, "waiting  %s  #%d %s  %s  (%s)\n", busCharge(w.CPU, w.RAMMB, w.Locks, w.Learned), i+1, time.Since(w.Since).Round(time.Second), w.Command, w.Holder)
	}
	return 0
}

// busUse prints what a running command uses now, with a gap after it, or nothing before its holder has measured it.
func busUse(u *bus.Use) string {
	if u == nil {
		return ""
	}
	out := fmt.Sprintf("using %.1f cores %d MB", u.Cores, u.MB)
	if len(u.Units) > 0 {
		out += " with " + strings.Join(u.Units, ", ")
	}
	return out + "  "
}

// busCharge prints what a command is charged: its slots, then its memory, its locks and whether the figures were measured, each only when there is one.
func busCharge(cpu, ramMB int, locks []string, learned bool) string {
	out := fmt.Sprint(cpu)
	if ramMB > 0 {
		out += fmt.Sprintf(" +%dMB", ramMB)
	}
	for _, l := range locks {
		out += " lock:" + l
	}
	if learned {
		out += " measured"
	}
	return out
}

// lockFlags collects a flag given several times.
type lockFlags []string

func (l *lockFlags) String() string     { return strings.Join(*l, ",") }
func (l *lockFlags) Set(v string) error { *l = append(*l, v); return nil }

// startKeeper runs `trails bus keep` detached; a variable so tests start none.
var startKeeper = func(addr, lease string, pid int, units []string) error {
	exe, err := startExe()
	if err != nil {
		return err
	}
	args := []string{"bus", "keep", "--addr", addr, "--lease", lease, "--pid", fmt.Sprint(pid)}
	for _, u := range units {
		args = append(args, "--unit", u)
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func runBusHold(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus hold", flag.ContinueOnError)
	fs.SetOutput(stderr)
	holder := fs.String("holder", "", "the name the status shows for who asks (default $CLAUDE_CODE_SESSION_ID, else $TRAILS_RUNTIME_SESSION_ID, else pid-<pid>, with /<agent> when --agent is given)")
	agent := fs.String("agent", "", "the subagent that asks, when one does")
	pid := fs.Int("pid", 0, "the shell that runs the command; the lease is kept until it ends")
	command := fs.String("command", "", "the command text, which the bus prices")
	wait := fs.Duration("wait", 90*time.Second, "how long to wait in the queue before giving up")
	var locks lockFlags
	fs.Var(&locks, "lock", "a named lock to hold while the command runs, beyond those its rule names (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *pid <= 0 || *command == "" {
		fmt.Fprintln(stderr, "trails bus hold: --pid and --command are required, as in: trails bus hold --pid $$ --command 'pnpm build'")
		return 2
	}
	ask := busAsk(*holder, *agent, *pid, *command, locks)
	addr := busAddr()
	lease, code := waitForLease(addr, ask, *wait, stderr)
	if lease == "" {
		return code
	}
	if err := startKeeper(addr, lease, *pid, unitsNamedIn(*command)); err != nil {
		busCall("POST", addr, "/api/bus/release", map[string]any{"v": bus.Version, "lease": lease}, nil, time.Second)
		fmt.Fprintf(stderr, "trails bus: running without a lease (the keeper did not start: %v)\n", err)
	}
	return 0
}

// busAsk builds the ask for command, run by process pid, from where this process stands.
func busAsk(holder, agent string, pid int, command string, locks []string) map[string]any {
	cwd, _ := os.Getwd()
	// The ticket is the same for the same command asked again from the same place, so a caller that gave up and came back keeps its place. A pid is no part of it: a caller that comes back is a new process.
	sum := sha256.Sum256([]byte(busSession() + "\x00" + agent + "\x00" + cwd + "\x00" + command))
	// A command that starts by changing directory runs there: that is the project and directory its runs are kept under.
	keyed := ""
	if to, rest, ok := bus.SplitCd(command); ok {
		if home, err := os.UserHomeDir(); err == nil && (to == "~" || strings.HasPrefix(to, "~/")) {
			to = filepath.Join(home, to[1:])
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(cwd, to)
		}
		if at, err := os.Stat(to); err == nil && at.IsDir() {
			cwd, keyed = filepath.Clean(to), rest
		}
	}
	project, root, _ := projectRoot(cwd)
	dir := ""
	if rel, err := filepath.Rel(root, cwd); root != "" && err == nil && rel != "." {
		dir = rel
	}
	session := busSession()
	if holder == "" {
		holder = session
		if holder == "" {
			holder = fmt.Sprintf("pid-%d", pid)
		}
		if agent != "" {
			holder += "/" + agent
		}
	}
	return map[string]any{
		"v": bus.Version, "ticket": hex.EncodeToString(sum[:8]),
		// The claim is this run of it, so the same command started twice at once holds two leases.
		"claim": claimOf(pid), "under": claimsAbove(pid),
		"holder": holder, "project": project, "cwd": cwd, "dir": dir, "command": command, "keyed": keyed, "locks": locks,
	}
}

// busSession is the runtime's session id, where the runtime gives its shells one.
func busSession() string {
	if s := os.Getenv("CLAUDE_CODE_SESSION_ID"); s != "" {
		return s
	}
	return os.Getenv("TRAILS_RUNTIME_SESSION_ID")
}

// waitForLease asks until the command may run or wait has passed. It returns the lease to keep, or "" with the exit code: 0 when the command is free or the bus cannot be asked, and then it runs unheld, exitBusy when it is still queued.
func waitForLease(addr string, ask map[string]any, wait time.Duration, stderr io.Writer) (lease string, code int) {
	started, deadline := time.Now(), time.Now().Add(wait)
	for first := true; ; first = false {
		var out bus.Outcome
		ask["wait_ms"] = max(0, min(busAskWait, time.Until(deadline)).Milliseconds())
		timeout := busAskWait + 10*time.Second
		// The first ask does not wait in the queue and is given two seconds: most commands are granted at once, and a bus that hangs must not cost each of them half a minute.
		if first {
			ask["wait_ms"], timeout = 0, busFirstAsk
		}
		if err := busCallStarting("POST", addr, "/api/bus/ask", ask, &out, timeout); err != nil {
			// A bus that is down or refuses must not stop work: the command runs unheld. It is said only for a command a rule prices; the others ask on every run and would say it on every run.
			if command, _ := ask["command"].(string); busRuled(command) {
				fmt.Fprintf(stderr, "trails bus: running without a lease (%v)\n", err)
			}
			return "", 0
		}
		switch out.State {
		case bus.Free:
			return "", 0
		case bus.Granted:
			if waited := time.Since(started); waited > time.Second {
				fmt.Fprintf(stderr, "trails bus: waited %s for the machine\n", waited.Round(time.Second))
			}
			return out.Lease.ID, 0
		}
		if time.Now().After(deadline) {
			fmt.Fprintf(stderr, "trails bus: the machine is busy and this command was not run. It is number %d in the queue, behind: %s\nRun the same command again from the same directory to keep waiting; its place is kept for 45 seconds.\n", out.Position, out.Ahead)
			return "", exitBusy
		}
	}
}

// runBusRun is the hold for a caller with no hook: it waits for the command's turn, runs it, and gives the lease back with what the run used.
func runBusRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	holder := fs.String("holder", "", "who asks (default as for hold)")
	agent := fs.String("agent", "", "the subagent that asks, when one does")
	wait := fs.Duration("wait", 10*time.Minute, "how long to wait in the queue before giving up")
	var locks lockFlags
	fs.Var(&locks, "lock", "a named lock to hold while the command runs (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	argv := fs.Args()
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "trails bus run: name the command after --, as in: trails bus run --lock db -- pnpm test")
		return 2
	}
	ask := busAsk(*holder, *agent, os.Getpid(), strings.Join(argv, " "), locks)
	addr := busAddr()
	lease, code := waitForLease(addr, ask, *wait, stderr)
	if lease == "" && code != 0 {
		return code
	}
	release := func() {
		if lease != "" {
			busCall("POST", addr, "/api/bus/release", map[string]any{"v": bus.Version, "lease": lease}, nil, time.Second)
		}
	}
	child := exec.Command(argv[0], argv[1:]...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, stdout, stderr
	started := time.Now()
	if err := child.Start(); err != nil {
		release()
		fmt.Fprintf(stderr, "trails bus run: %v\n", err)
		return 127
	}
	// A signal meant to stop the command reaches this process: it goes on to the child, and this process stays to give the lease back.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			child.Process.Signal(sig)
		}
	}()
	var running atomic.Bool
	running.Store(true)
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		if lease != "" {
			keepLease(addr, lease, running.Load, busWatch, busBeat, newMeter(child.Process.Pid, started), func() *bus.Sample {
				return usageSample(child.ProcessState, started, time.Now())
			})
		}
	}()
	err := child.Wait()
	running.Store(false)
	<-kept
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 1
	}
	// A command a signal ended reports 128 plus the signal, as a shell does, so a kill for memory does not read as a failed test.
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return exit.ExitCode()
}

func runBusLearned(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus learned", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the answer as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	addr := busAddr()
	var out struct {
		MinRuns int            `json:"min_runs"`
		Learned []bus.Estimate `json:"learned"`
	}
	if err := busCall("GET", addr, "/api/bus/learned", nil, &out, 2*time.Second); err != nil {
		if errors.Is(err, errNoBus) {
			fmt.Fprintf(stderr, "trails bus: no bus answers at %s; one starts with the first command that asks, or run: trails bus serve\n", addr)
			return 1
		}
		fmt.Fprintln(stderr, "trails bus:", err)
		return 1
	}
	if *asJSON {
		json.NewEncoder(stdout).Encode(out)
		return 0
	}
	if len(out.Learned) == 0 {
		fmt.Fprintln(stdout, "no command has been measured yet")
		return 0
	}
	for _, e := range out.Learned {
		note := ""
		switch {
		case e.InUse:
		case e.Unruled:
			note = "  (not charged: no rule prices it and these runs are small)"
		default:
			note = fmt.Sprintf("  (rule's figures charged until %d runs)", out.MinRuns)
		}
		project := e.Project
		if project == "" {
			project = "-"
		}
		if e.Dir != "" {
			project += "/" + e.Dir
		}
		fmt.Fprintf(stdout, "%d slots  %d MB  %s  %d runs  %s  %s%s\n", e.CPU, e.RAMMB, (time.Duration(e.WallMS) * time.Millisecond).Round(time.Second), e.Runs, project, e.Command, note)
	}
	return 0
}

func runBusKeep(args []string) int {
	fs := flag.NewFlagSet("bus keep", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", busAddr(), "")
	lease := fs.String("lease", "", "")
	pid := fs.Int("pid", 0, "")
	var units lockFlags
	fs.Var(&units, "unit", "")
	if err := fs.Parse(args); err != nil || *lease == "" || *pid <= 0 {
		return 2
	}
	// A pid is reused: the shell is the process with this pid that started when this one did.
	born, known := processStart(*pid)
	alive := func() bool {
		if !known {
			return syscall.Kill(*pid, 0) == nil
		}
		now, ok := processStart(*pid)
		return ok && now.Equal(born)
	}
	m := newMeter(*pid, time.Now())
	for _, u := range units {
		m.follow(u, false)
	}
	keepLease(*addr, *lease, alive, busWatch, busBeat, m, nil)
	return 0
}

// keepLease holds lease until alive reports false and no systemd unit the command started is still running, then releases it with what m measured, or with what short reports for a run that ended before m measured anything. It stops early when the bus no longer holds the lease.
func keepLease(addr, lease string, alive func() bool, watch, beat time.Duration, m *meter, short func() *bus.Sample) {
	body := map[string]any{"v": bus.Version, "lease": lease}
	last := time.Now()
	for alive() || m.unitsRunning() {
		if m != nil {
			m.tick(time.Now())
		}
		time.Sleep(watch)
		if time.Since(last) >= beat {
			last = time.Now()
			if m != nil && !m.last.IsZero() {
				body["use"] = bus.Use{Cores: m.nowCores, MB: int(m.nowKB >> 10), Units: m.unitNames()}
			}
			var out struct{ Held bool }
			if busCall("POST", addr, "/api/bus/beat", body, &out, 2*time.Second) == nil && !out.Held {
				return
			}
		}
	}
	var measured *bus.Sample
	if m != nil {
		measured = m.sample(time.Now())
	}
	if measured == nil && short != nil {
		measured = short()
	}
	if measured != nil {
		body["sample"] = measured
	}
	busCall("POST", addr, "/api/bus/release", body, nil, 2*time.Second)
}
