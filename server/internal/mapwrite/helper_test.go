package mapwrite

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// helperOps are the changes a child process makes for the kill and two-process tests, by name. Each takes the checkout and the child's argument.
var helperOps = map[string]func(top, arg string) error{}

// TestMain runs a helper instead of the tests when the environment names one: the child of a kill or a two-process test.
func TestMain(m *testing.M) {
	if name := os.Getenv("MAPWRITE_HELPER"); name != "" {
		os.Exit(runHelper(name))
	}
	os.Exit(m.Run())
}

// runHelper runs one op. MAPWRITE_KILL_AT=n kills the process with SIGKILL at the n-th step; 0 counts the steps and prints the count.
func runHelper(name string) int {
	op := helperOps[name]
	if op == nil {
		fmt.Fprintln(os.Stderr, "no helper", name)
		return 3
	}
	killAt, _ := strconv.Atoi(os.Getenv("MAPWRITE_KILL_AT"))
	n := 0
	crash = func(string) {
		n++
		if killAt > 0 && n == killAt {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	err := op(os.Getenv("MAPWRITE_TOP"), os.Getenv("MAPWRITE_ARG"))
	fmt.Printf("steps %d\n", n)
	if err != nil {
		fmt.Printf("error %v\n", err)
		return 1
	}
	return 0
}

// child runs helper name against top in a new process.
func child(t *testing.T, name, top, arg string, killAt int) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "MAPWRITE_HELPER="+name, "MAPWRITE_TOP="+top, "MAPWRITE_ARG="+arg, "MAPWRITE_KILL_AT="+strconv.Itoa(killAt))
	out, err := cmd.Output()
	return string(out), err
}

// snapshot is every file under top/.trail but .gitignore, by path, plus the names of any temporary or journal file left over.
func snapshot(t *testing.T, top string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(filepath.Join(top, ".trail"), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(top, p)
		if e.Name() == ".gitignore" {
			return nil
		}
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func diffSnap(a, b map[string]string) string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out bytes.Buffer
	for _, k := range keys {
		av, aok := a[k]
		bv, bok := b[k]
		switch {
		case !aok:
			fmt.Fprintf(&out, "+ %s\n", k)
		case !bok:
			fmt.Fprintf(&out, "- %s\n", k)
		case av != bv:
			fmt.Fprintf(&out, "~ %s\n", k)
		}
	}
	return out.String()
}

// copyTree copies a fixture folder.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a lock file git's background maintenance removed meanwhile
		}
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if e.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if e.Type()&fs.ModeSymlink != 0 {
			l, _ := os.Readlink(p)
			return os.Symlink(l, dst)
		}
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// killEverywhere runs op once to count its steps and see the state it ends in, then once per step on a fresh copy of fixture, killed at that step; after each kill a Recover must leave the old state or the new one, with no temporary or journal file. It returns the number of kills.
// also are further states a kill may leave, for an op whose outcome depends on when the kill lands.
func killEverywhere(t *testing.T, fixture func(dir string), op, arg string, also ...map[string]string) int {
	t.Helper()
	base := t.TempDir()
	fixture(base)
	old := snapshot(t, base)

	whole := t.TempDir()
	copyTree(t, base, whole)
	out, err := child(t, op, whole, arg, 0)
	if err != nil {
		t.Fatalf("op %s failed unkilled: %v\n%s", op, err, out)
	}
	var steps int
	fmt.Sscanf(strings.TrimSpace(out), "steps %d", &steps)
	if steps == 0 {
		t.Fatalf("op %s took no steps: %s", op, out)
	}
	if err := Recover(whole); err != nil {
		t.Fatal(err)
	}
	want := snapshot(t, whole)
	if diffSnap(old, want) == "" {
		t.Fatalf("op %s changed nothing", op)
	}
	for i := 1; i <= steps; i++ {
		dir := t.TempDir()
		copyTree(t, base, dir)
		out, err := child(t, op, dir, arg, i)
		var ee *exec.ExitError
		if err == nil || !(errorsAs(err, &ee) && ee.ProcessState.Sys().(syscall.WaitStatus).Signaled()) {
			t.Fatalf("kill at step %d of %s: the child was not killed (%v): %s", i, op, err, out)
		}
		if err := Recover(dir); err != nil {
			t.Fatalf("recover after kill at step %d of %s: %v", i, op, err)
		}
		got := snapshot(t, dir)
		for p := range got {
			if strings.HasSuffix(p, ".tmp") || strings.HasSuffix(p, ".journal") {
				t.Errorf("kill at step %d of %s: %s left behind", i, op, p)
			}
		}
		ok := false
		for _, a := range also {
			ok = ok || diffSnap(a, got) == ""
		}
		if d1, d2 := diffSnap(old, got), diffSnap(want, got); d1 != "" && d2 != "" && !ok {
			t.Errorf("kill at step %d of %s: neither the old state nor the new one\nagainst old:\n%s\nagainst new:\n%s", i, op, d1, d2)
		}
	}
	return steps
}

func errorsAs(err error, target **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	if ok {
		*target = e
	}
	return ok
}
