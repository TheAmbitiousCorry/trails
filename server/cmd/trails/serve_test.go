package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// knownProject makes a repo with a .trail/id and tells home about it, as a server that served it before would have.
func knownProject(t *testing.T, home string) (id, repo string) {
	t.Helper()
	repo = t.TempDir()
	id, err := store.EnsureID(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, id, "repo"), []byte(repo+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return id, repo
}

func hasDB(home, id string) bool {
	_, err := os.Stat(filepath.Join(home, id, "trail.db"))
	return err == nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSecondStartOpensNothing(t *testing.T) {
	home := t.TempDir()
	firstID, _ := knownProject(t, home)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, "127.0.0.1:0", home) }()
	waitFor(t, "the first server", func() bool { _, _, ok := readServerFile(home); return ok && hasDB(home, firstID) })
	defer func() { stop(); <-done }()

	lateID, _ := knownProject(t, home)
	fresh := t.TempDir()
	err := run(context.Background(), []string{fresh}, "127.0.0.1:0", home)
	var held *errHeld
	if !errors.As(err, &held) {
		t.Fatalf("second start: got %v, want *errHeld", err)
	}
	if hasDB(home, lateID) {
		t.Errorf("the second start opened the database of project %s, which the first server is serving", lateID)
	}
	if _, err := os.Stat(filepath.Join(fresh, ".trail", "id")); err == nil {
		t.Errorf("the second start wrote .trail/id into a --repo before checking the home")
	}
}

func TestSimultaneousStartsLeaveOneServer(t *testing.T) {
	home := t.TempDir()
	id, _ := knownProject(t, home)
	const n = 8
	ctx, stop := context.WithCancel(context.Background())
	results := make(chan error, n)
	gate := make(chan struct{})
	var ready sync.WaitGroup
	for i := 0; i < n; i++ {
		ready.Add(1)
		go func() {
			ready.Done()
			<-gate
			results <- run(ctx, nil, "127.0.0.1:0", home)
		}()
	}
	ready.Wait()
	close(gate)

	losers := 0
	deadline := time.After(10 * time.Second)
	for losers < n-1 {
		select {
		case err := <-results:
			var held *errHeld
			if !errors.As(err, &held) {
				t.Fatalf("a start ended with %v, want *errHeld", err)
			}
			losers++
		case <-deadline:
			stop()
			t.Fatalf("%d of %d starts were refused; the rest are serving at once", losers, n)
		}
	}
	waitFor(t, "the winner's database", func() bool { return hasDB(home, id) })
	stop()
	select {
	case err := <-results:
		if err != nil {
			t.Errorf("the winner ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the winner did not stop")
	}
}

func TestNoCommandPrintsUsageAndStartsNothing(t *testing.T) {
	var out, errb strings.Builder
	code, serveArgs := dispatch(nil, strings.NewReader(""), &out, &errb)
	if code != 2 || serveArgs != nil {
		t.Fatalf("no arguments: code %d, serve args %v; want 2 and no server", code, serveArgs)
	}
	if !strings.Contains(errb.String(), "usage: trails <command>") || !strings.Contains(errb.String(), "serve") {
		t.Errorf("stderr %q should be the usage naming serve", errb.String())
	}
}

func TestServeNamesTheServerStart(t *testing.T) {
	var out, errb strings.Builder
	code, serveArgs := dispatch([]string{"serve", "--addr", "127.0.0.1:0"}, strings.NewReader(""), &out, &errb)
	if code != 0 || len(serveArgs) != 2 || serveArgs[0] != "--addr" {
		t.Fatalf("serve: code %d, serve args %v", code, serveArgs)
	}
}

// A server file whose pid now belongs to another program names no server. The pid below is this test's own: alive, and started long after the file was written.
func TestServerFileOfAReusedPidIsStale(t *testing.T) {
	other := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, "127.0.0.1:0", other) }()
	waitFor(t, "the other home's server", func() bool { _, _, ok := readServerFile(other); return ok })
	defer func() { stop(); <-done }()
	otherAddr, _, _ := readServerFile(other)

	home := t.TempDir()
	file := filepath.Join(home, "server")
	if err := os.WriteFile(file, []byte(fmt.Sprintf("%s %d\n", otherAddr, os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	long := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(file, long, long); err != nil {
		t.Fatal(err)
	}
	if addr, pid, ok := readServerFile(home); ok {
		t.Fatalf("a file written in 2001 whose pid started today names a server: %s %d", addr, pid)
	}

	ctx2, stop2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- run(ctx2, nil, "127.0.0.1:0", home) }()
	waitFor(t, "this home's own server", func() bool {
		b, err := os.ReadFile(file)
		return err == nil && !strings.HasPrefix(string(b), otherAddr)
	})
	stop2()
	if err := <-done2; err != nil {
		t.Errorf("start over a stale file: %v", err)
	}
}
