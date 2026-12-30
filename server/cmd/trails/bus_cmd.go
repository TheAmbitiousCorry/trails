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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/bus"
)

const (
	busFallbackAddr = "127.0.0.1:7778"
	// exitBusy is what `trails bus hold` exits with when the wait ran out: EX_TEMPFAIL, "try again later".
	exitBusy = 75
	// busBeat is how often a kept lease tells the bus it is still held, a third of the bus's 45 seconds.
	busBeat = 15 * time.Second
	// busAskWait is how long one ask is left open at the bus, under its 25-second cap.
	busAskWait = 20 * time.Second
	// busWatch is how often the keeper looks whether the shell it keeps the lease for is still there.
	busWatch = 500 * time.Millisecond
)

const busUsage = `usage: trails bus <command> [flags]

  serve   run the bus (--addr host:port, --home)
  status  print the slots in use, the leases and the queue (--json)
  cost    print how many slots a command costs: trails bus cost -- pnpm build
  hold    wait for the slots a command costs, then keep them until the shell --pid ends

The bus listens at $TRAILS_BUS_ADDR, else 127.0.0.1 on $TRAILS_BUS_PORT, else ` + busFallbackAddr + `.
`

// defaultBusConfig prices the commands that load a machine on most projects. A person replaces it in <home>/bus-config.json or with PUT /api/bus/config.
// ruleStart matches where a shell starts a command: the start of the text or after ; & | ( or a newline, then any VAR=value words and any of the runners that take a command. Without it a rule would price `git commit -m "make it pass"` for the word make.
const ruleStart = `(?:^|[;&|(\n])\s*(?:\w+=\S*\s+)*(?:(?:npx|bunx|pnpm\s+exec|pnpm|yarn|bun|time|sudo|env|nice)\s+)*`

func defaultBusConfig() bus.Config {
	return bus.Config{CPU: runtime.NumCPU(), Rules: []bus.Rule{
		{Match: ruleStart + `(pnpm|npm|yarn|bun)\s+(run\s+)?(build|test|install|i|ci|typecheck|lint)\b`, CPU: 4},
		{Match: ruleStart + `(vitest|jest|playwright|tsc|eslint|webpack|vite build)\b`, CPU: 4},
		{Match: ruleStart + `go\s+(build|test|vet|install)\b`, CPU: 4},
		{Match: ruleStart + `cargo\s+(build|test|check|clippy|run)\b`, CPU: 8},
		{Match: ruleStart + `(make|cmake|ninja|gradle|mvn)\b`, CPU: 4},
		{Match: ruleStart + `docker\s+(build|compose\s+build)\b`, CPU: 4},
		{Match: ruleStart + `(pytest|tox|mypy)\b`, CPU: 2},
	}}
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
	case "-h", "--help", "-help":
		fmt.Fprint(stderr, busUsage)
		return 0
	}
	fmt.Fprintf(stderr, "trails bus: unknown command %q, want serve, status, cost or hold\n", args[0])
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
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, true, fmt.Errorf("%s does not parse: %w; fix it or delete it to get the defaults back", path, err)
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

// busCallStarting is busCall that starts the bus once when none answers.
func busCallStarting(method, addr, path string, body, out any, timeout time.Duration) error {
	err := busCall(method, addr, path, body, out, timeout)
	if errors.Is(err, errNoBus) && startBus(addr) {
		return busCall(method, addr, path, body, out, timeout)
	}
	return err
}

func runBusCost(args []string, stdout io.Writer) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	// Priced from the configuration file, with no call to the bus: this runs before every shell command an agent starts, and a bus that is slow or cannot start must not slow each one. A file that cannot be used prices nothing.
	cpu := 0
	if b, _, err := loadBus(trailsHome()); err == nil {
		cpu = b.Cost(strings.Join(args, " "))
	}
	fmt.Fprintln(stdout, cpu)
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
	fmt.Fprintf(stdout, "%d of %d slots in use\n", s.Used, s.CPU)
	for _, l := range s.Leases {
		fmt.Fprintf(stdout, "running  %d  %s  %s  (%s)\n", l.CPU, time.Since(l.Granted).Round(time.Second), l.Command, l.Holder)
	}
	for i, w := range s.Queue {
		fmt.Fprintf(stdout, "waiting  %d  #%d %s  %s  (%s)\n", w.CPU, i+1, time.Since(w.Since).Round(time.Second), w.Command, w.Holder)
	}
	return 0
}

// busHolder names who asks the way the hooks name a session: the runtime's session id, with /<agent> for a subagent.
func busHolder(pid int, agent string) string {
	session := os.Getenv("CLAUDE_CODE_SESSION_ID")
	if session == "" {
		session = os.Getenv("TRAILS_RUNTIME_SESSION_ID")
	}
	if session == "" {
		session = fmt.Sprintf("pid-%d", pid)
	}
	if agent != "" {
		return session + "/" + agent
	}
	return session
}

// startKeeper runs `trails bus keep` detached; a variable so tests start none.
var startKeeper = func(addr, lease string, pid int) error {
	exe, err := startExe()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "bus", "keep", "--addr", addr, "--lease", lease, "--pid", fmt.Sprint(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func runBusHold(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("bus hold", flag.ContinueOnError)
	fs.SetOutput(stderr)
	holder := fs.String("holder", "", "who asks (default $CLAUDE_CODE_SESSION_ID, else $TRAILS_RUNTIME_SESSION_ID, else pid-<pid>, with /<agent> when --agent is given)")
	agent := fs.String("agent", "", "the subagent that asks, when one does")
	pid := fs.Int("pid", 0, "the shell that runs the command; the lease is kept until it ends")
	command := fs.String("command", "", "the command text, which the bus prices")
	wait := fs.Duration("wait", 90*time.Second, "how long to wait in the queue before giving up")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *pid <= 0 || *command == "" {
		fmt.Fprintln(stderr, "trails bus hold: --pid and --command are required, as in: trails bus hold --pid $$ --command 'pnpm build'")
		return 2
	}
	cwd, _ := os.Getwd()
	project, _, _ := projectRoot(cwd)
	if *holder == "" {
		*holder = busHolder(*pid, *agent)
	}
	// The ticket is the same for the same command asked again, so a caller that gave up and came back keeps its place.
	sum := sha256.Sum256([]byte(*holder + "\x00" + cwd + "\x00" + *command))
	// The claim is this run of it: the shell, so the same command started twice at once holds two leases.
	claim := fmt.Sprint(*pid)
	if born, ok := processStart(*pid); ok {
		claim += "@" + fmt.Sprint(born.UnixNano())
	}
	ask := map[string]any{"v": bus.Version, "ticket": hex.EncodeToString(sum[:8]), "claim": claim, "holder": *holder, "project": project, "cwd": cwd, "command": *command}
	addr, started, deadline := busAddr(), time.Now(), time.Now().Add(*wait)
	for {
		var out bus.Outcome
		ask["wait_ms"] = max(0, min(busAskWait, time.Until(deadline)).Milliseconds())
		if err := busCallStarting("POST", addr, "/api/bus/ask", ask, &out, busAskWait+10*time.Second); err != nil {
			// A bus that is down or refuses must not stop work: the command runs unheld.
			fmt.Fprintf(stderr, "trails bus: running without a lease (%v)\n", err)
			return 0
		}
		switch out.State {
		case bus.Free:
			return 0
		case bus.Granted:
			if err := startKeeper(addr, out.Lease.ID, *pid); err != nil {
				busCall("POST", addr, "/api/bus/release", map[string]any{"v": bus.Version, "lease": out.Lease.ID}, nil, time.Second)
				fmt.Fprintf(stderr, "trails bus: running without a lease (the keeper did not start: %v)\n", err)
				return 0
			}
			if waited := time.Since(started); waited > time.Second {
				fmt.Fprintf(stderr, "trails bus: waited %s for the machine\n", waited.Round(time.Second))
			}
			return 0
		}
		if time.Now().After(deadline) {
			fmt.Fprintf(stderr, "trails bus: the machine is busy and this command was not run. It is number %d in the queue, behind: %s\nRun the same command again to keep waiting; its place is kept for 45 seconds.\n", out.Position, out.Ahead)
			return exitBusy
		}
	}
}

func runBusKeep(args []string) int {
	fs := flag.NewFlagSet("bus keep", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", busAddr(), "")
	lease := fs.String("lease", "", "")
	pid := fs.Int("pid", 0, "")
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
	keepLease(*addr, *lease, alive, busWatch, busBeat)
	return 0
}

// keepLease holds lease until alive reports false, then releases it. It stops early when the bus no longer holds the lease.
func keepLease(addr, lease string, alive func() bool, watch, beat time.Duration) {
	body := map[string]any{"v": bus.Version, "lease": lease}
	last := time.Now()
	for alive() {
		time.Sleep(watch)
		if time.Since(last) >= beat {
			last = time.Now()
			var out struct{ Held bool }
			if busCall("POST", addr, "/api/bus/beat", body, &out, 2*time.Second) == nil && !out.Held {
				return
			}
		}
	}
	busCall("POST", addr, "/api/bus/release", body, nil, 2*time.Second)
}
