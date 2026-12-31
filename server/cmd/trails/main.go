package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/mcp"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

const sweepEvery = 6 * time.Hour

func main() {
	code, serveArgs := dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if serveArgs == nil {
		os.Exit(code)
	}
	serve(serveArgs)
}

// dispatch runs the command named by args[0] and returns its exit code. For `serve` it runs nothing and returns the flags that follow, never nil, for the caller to start the server with.
func dispatch(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, []string) {
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] == '-' {
		fmt.Fprint(stderr, usage)
		if args[0] == "-h" || args[0] == "--help" || args[0] == "-help" {
			return 0, nil
		}
		fmt.Fprintf(stderr, "trails: %s came before the command; flags follow it, as in: trails status %s\n", args[0], args[0])
		return 2, nil
	}
	if len(args) == 0 || len(args[0]) == 0 {
		fmt.Fprint(stderr, usage)
		fmt.Fprintln(stderr, "trails: no command given; to run the server: trails serve")
		return 2, nil
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "serve":
		return 0, append([]string{}, args...)
	case "register":
		return runRegister(args, stdout, stderr), nil
	case "open":
		return runOpen(args, stdout, stderr), nil
	case "status":
		return runStatus(args, stdout, stderr), nil
	case "mcp":
		return runMCP(args, stdin, stdout, stderr), nil
	case "check":
		return runCheck(args, stdout, stderr), nil
	case "outline":
		return runOutline(args, stdout, stderr), nil
	case "read":
		return runRead(args, stdout, stderr), nil
	case "search":
		return runSearch(args, stdout, stderr), nil
	case "look":
		return runLook(args, stdout, stderr), nil
	case "hook":
		return runHook(args, stdin, stdout, stderr), nil
	case "export":
		return runExport(args, stdout, stderr), nil
	case "init":
		return runInit(args, stdout, stderr), nil
	case "mv":
		return runMv(args, stdout, stderr), nil
	case "prune":
		return runPrune(args, stdout, stderr), nil
	case "sync":
		return runSync(args, stdout, stderr), nil
	case "bus":
		return runBus(args, stdout, stderr), nil
	}
	fmt.Fprintf(stderr, "trails: unknown command %q, want serve, register, open, status, mcp, check, outline, read, search, look, hook, export, init, mv, prune, sync or bus\n", cmd)
	return 2, nil
}

const usage = `usage: trails <command> [flags]

  serve     run the server (--repo <path> repeatable, --addr host:port)
  register  tell the running server about this repository
  open      open the browser at the trail, map or graph
  status    list every project the server holds
  mcp       stdio relay for an MCP client, started in the project directory
  check     report every problem in .trail/ (no server needed; exit 1 on an error)
  outline   a document's sections with their read_when and covers
  read      print one section (id#section) or one document
  search    the best matching sections for some words (--in <spec>)
  look      list the documents, or --path <file> to see what names that file
  hook      what a runtime's hook scripts run (session-start, pre-read, guard, edited, stop and more), payload on stdin
  init      make a repo ready to keep its map in files: id, README, index, merge rules, the block in CLAUDE.md and AGENTS.md
  export    write an old database out as files under .trail/ (a dry run; --apply writes; the server must be stopped)
  mv        give an entry, plan, roadmap item or decision a new id and point every link at it
  prune     list entries off their signs; --apply <id>... removes them (git keeps them)
  sync      finish a change a crash left half done in .trail/
  bus       share the machine between agents' shell commands (serve, status, cost, hold)

Flags go after the command; each command takes --help.
`

// repoFlags collects every --repo value.
type repoFlags []string

func (r *repoFlags) String() string     { return strings.Join(*r, ",") }
func (r *repoFlags) Set(v string) error { *r = append(*r, v); return nil }

func serve(args []string) {
	var repos repoFlags
	flag.Var(&repos, "repo", "repository to serve, its .trail/id created when absent; repeatable")
	listenDefault := envAddr()
	if listenDefault == "" {
		listenDefault = fallbackAddr
	}
	addr := flag.String("addr", listenDefault, "listen address (default $TRAILS_ADDR, else 127.0.0.1 on $TRAILS_PORT, else "+fallbackAddr+")")
	home := flag.String("home", trailsHome(), "Trail home (default $TRAILS_HOME, else ~/.trail)")
	flag.CommandLine.Parse(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, repos, *addr, *home)
	var held *errHeld
	if errors.As(err, &held) {
		fmt.Fprintln(os.Stderr, held)
		stop()
		os.Exit(1)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// errHeld is returned by run when another server already holds the home.
type errHeld struct {
	home, addr string
	pid        int
}

func (e *errHeld) Error() string {
	if e.addr == "" {
		return fmt.Sprintf("Trails: a server is starting or running on %s; use it, or stop it first", e.home)
	}
	return fmt.Sprintf("Trails: a server already holds %s at %s (pid %d); use it, or stop it first", e.home, e.addr, e.pid)
}

// run serves until ctx ends. It returns *errHeld, having opened nothing, when another server holds home.
func run(ctx context.Context, repos []string, addr, home string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	// Check first, open after: nothing below this block runs when another server holds the home.
	lock, got, err := lockHome(home)
	if err != nil {
		return err
	}
	if !got {
		held := &errHeld{home: home}
		held.addr, held.pid, _ = readServerFile(home)
		return held
	}
	defer lock.Close()
	if held, pid, ok := readServerFile(home); ok && answers(held) {
		return &errHeld{home: home, addr: held, pid: pid}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	reg := project.NewRegistry(home, sweepEvery)
	defer reg.Close()
	reg.OpenKnown()
	for _, repo := range repos {
		repo, err := filepath.Abs(repo)
		if err != nil {
			return err
		}
		if _, err := store.EnsureID(repo); err != nil {
			return err
		}
		if _, err := reg.Open(repo); err != nil {
			return err
		}
	}
	serverFile := filepath.Join(home, "server")
	line := fmt.Sprintf("%s %d\n", ln.Addr(), os.Getpid())
	if err := os.WriteFile(serverFile, []byte(line), 0o600); err != nil {
		return err
	}
	defer func() {
		if b, err := os.ReadFile(serverFile); err == nil && string(b) == line {
			os.Remove(serverFile)
		}
	}()
	for _, p := range reg.List() {
		fmt.Printf("trails: project %s, db %s, repo %s\n", p.ID, p.Store.Path, p.Repo())
	}
	fmt.Printf("trails: listening on http://%s\n", ln.Addr())
	srv := &http.Server{Handler: mcp.Handler(reg, ln.Addr().String(), mountBusProxy)}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		time.AfterFunc(shutdownLimit, func() {
			fmt.Fprintf(os.Stderr, "trails: still stopping after %v, exiting now\n", shutdownLimit)
			os.Exit(1)
		})
		drain(srv, shutdownGrace)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-drained // the projects close after the requests that use them have ended or been cut
	return nil
}

// A stopping server lets requests in flight finish for shutdownGrace and then cuts them; shutdownLimit is the time after which the process exits whatever is still running, so the home lock is free for the next server by then. The upgrade script waits on the process, not on the port.
const (
	shutdownGrace = 5 * time.Second
	shutdownLimit = 20 * time.Second
)

// drain stops srv: no new connections, requests in flight get grace to finish, then their connections are closed.
func drain(srv *http.Server, grace time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		srv.Close()
	}
}

// answers reports whether a Trails server replies 200 on /api/projects at addr.
func answers(addr string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://" + addr + "/api/projects")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
