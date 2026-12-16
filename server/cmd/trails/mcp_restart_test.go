package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func TestADeadServerIsStartedAgainEveryTimeInOneSession(t *testing.T) {
	a, b := connectRetryFor, retryEvery
	connectRetryFor, retryEvery = 100*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { connectRetryFor, retryEvery = a, b })
	home, repo, addr := t.TempDir(), t.TempDir(), freeAddr(t)
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("HOME", t.TempDir())
	if _, err := store.EnsureID(repo); err != nil {
		t.Fatal(err)
	}

	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stdout.Close()
		runMCP([]string{"--addr", addr, "--repo", repo}, stdin, stdout, &stderr)
	}()
	serverPid := func() int {
		_, pid, ok := readServerFile(home)
		if !ok {
			t.Fatal("no live server is recorded")
		}
		return pid
	}
	t.Cleanup(func() {
		send.Close()
		<-done
		if _, pid, ok := readServerFile(home); ok {
			syscall.Kill(pid, syscall.SIGKILL)
			waitFor(t, "the last server to end", func() bool { return !answers(addr) })
		}
	})

	replies := bufio.NewReader(recv)
	for _, when := range []string{"with no server yet", "after the first death", "after the second death"} {
		io.WriteString(send, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
		line, err := replies.ReadString('\n')
		if err != nil || !strings.Contains(line, `"result"`) {
			t.Fatalf("%s: reply %.200q (%v)", when, line, err)
		}
		pid := serverPid()
		syscall.Kill(pid, syscall.SIGKILL)
		waitFor(t, when+": the killed server to be gone, not left defunct", func() bool { return syscall.Kill(pid, 0) != nil })
	}
}

// A shim still running after its file was replaced by rename (an upgrade) reports its path as "<path> (deleted)"; the server must be started from the new file at <path>, as the hooks start it.
func TestAReplacedShimStartsTheServerFromItsPath(t *testing.T) {
	old := executablePath
	t.Cleanup(func() { executablePath = old })
	for path, want := range map[string]string{
		"/home/u/.local/bin/trails (deleted)": "/home/u/.local/bin/trails",
		"/home/u/.local/bin/trails":           "/home/u/.local/bin/trails",
		"/tmp/dir (deleted)/trails":           "/tmp/dir (deleted)/trails",
	} {
		executablePath = func() (string, error) { return path, nil }
		if got, err := startExe(); err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", path, got, err, want)
		}
	}
}
