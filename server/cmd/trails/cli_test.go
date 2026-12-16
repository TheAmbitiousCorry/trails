package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// repoWithID is a directory holding .trail/id demo, with a subdirectory sub.
func repoWithID(t *testing.T, id string) (repo, sub string) {
	t.Helper()
	repo = t.TempDir()
	sub = filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".trail"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".trail", "id"), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, sub
}

// fakeServer holds the projects demo ("Demo", 12 entries, 3 gaps) and other ("Other", 1 entry, 0 gaps).
func fakeServer(t *testing.T, sessions string) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/projects", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"projects":[{"id":"demo","title":"Demo"},{"id":"other","title":"Other"}]}`))
	})
	mux.HandleFunc("/api/p/demo/map", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"project":{"title":"Demo"},"root":{"entries":12,"open_gaps":3}}`))
	})
	mux.HandleFunc("/api/p/other/map", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"project":{"title":"Other"},"root":{"entries":1,"open_gaps":0}}`))
	})
	mux.HandleFunc("/api/p/demo/sessions", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sessions))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestOpenPrintsURL(t *testing.T) {
	t.Setenv("TRAILS_NO_BROWSER", "1")
	closedFirst := `{"sessions":[{"id":"s3","ended_at":"2026-01-03"},{"id":"s2","ended_at":""},{"id":"s1","ended_at":""}]}`
	allClosed := `{"sessions":[{"id":"s3","ended_at":"x"},{"id":"s2","ended_at":"y"}]}`
	cases := []struct {
		name     string
		sessions string
		args     []string
		path     string
	}{
		{"default is map", closedFirst, nil, "/p/demo/"},
		{"map", closedFirst, []string{"map"}, "/p/demo/"},
		{"graph", closedFirst, []string{"graph"}, "/p/demo/graph"},
		{"trail prefers open", closedFirst, []string{"trail"}, "/p/demo/sessions/s2"},
		{"trail falls back to latest", allClosed, []string{"trail"}, "/p/demo/sessions/s3"},
		{"trail without sessions", `{"sessions":[]}`, []string{"trail"}, "/p/demo/sessions"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			addr := fakeServer(t, c.sessions)
			_, sub := repoWithID(t, "demo")
			t.Chdir(sub)
			var out, errb bytes.Buffer
			code := runOpen(append(c.args, "--addr", addr), &out, &errb)
			want := "http://" + addr + c.path + "\n"
			if code != 0 || out.String() != want {
				t.Fatalf("code %d, out %q, stderr %q, want %q", code, out.String(), errb.String(), want)
			}
		})
	}
}

func TestOpenNamesTheRepoProject(t *testing.T) {
	t.Setenv("TRAILS_NO_BROWSER", "1")
	addr := fakeServer(t, `{"sessions":[]}`)
	repo, _ := repoWithID(t, "other")
	t.Chdir(t.TempDir())
	var out, errb bytes.Buffer
	if code := runOpen([]string{"graph", "--repo", repo, "--addr", addr}, &out, &errb); code != 0 || out.String() != "http://"+addr+"/p/other/graph\n" {
		t.Fatalf("code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestOpenRefusals(t *testing.T) {
	t.Setenv("TRAILS_NO_BROWSER", "1")
	addr := fakeServer(t, `{"sessions":[]}`)
	t.Chdir(t.TempDir())
	var out, errb bytes.Buffer
	if code := runOpen([]string{"--addr", addr}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "no .trail/id at or above") || out.Len() != 0 {
		t.Fatalf("no id: code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
	repo, _ := repoWithID(t, "stranger")
	errb.Reset()
	if code := runOpen([]string{"--repo", repo, "--addr", addr}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "does not hold project stranger") || out.Len() != 0 {
		t.Fatalf("unregistered: code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestNoServer(t *testing.T) {
	t.Setenv("TRAILS_NO_BROWSER", "1")
	_, sub := repoWithID(t, "demo")
	t.Chdir(sub)
	dead := httptest.NewServer(http.NewServeMux())
	addr := strings.TrimPrefix(dead.URL, "http://")
	dead.Close()
	for name, run := range map[string]func([]string, *bytes.Buffer, *bytes.Buffer) int{
		"open":   func(a []string, o, e *bytes.Buffer) int { return runOpen(a, o, e) },
		"trail":  func(a []string, o, e *bytes.Buffer) int { return runOpen(append([]string{"trail"}, a...), o, e) },
		"status": func(a []string, o, e *bytes.Buffer) int { return runStatus(a, o, e) },
	} {
		var out, errb bytes.Buffer
		if code := run([]string{"--addr", addr}, &out, &errb); code != 1 {
			t.Fatalf("%s: code %d", name, code)
		}
		if !strings.HasPrefix(errb.String(), "no Trails server at "+addr+"; start it with: trails serve\n") {
			t.Fatalf("%s: stderr %q", name, errb.String())
		}
	}
}

func TestStatusListsEveryProjectOrTheRepos(t *testing.T) {
	addr := fakeServer(t, `{"sessions":[]}`)
	t.Chdir(t.TempDir())
	var out, errb bytes.Buffer
	if code := runStatus([]string{"--addr", addr}, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if want := "Demo (demo): 12 entries, 3 open gaps\nOther (other): 1 entries, 0 open gaps\n"; out.String() != want {
		t.Fatalf("out %q", out.String())
	}
	repo, _ := repoWithID(t, "other")
	out.Reset()
	if code := runStatus([]string{"--addr", addr, "--repo", repo}, &out, &errb); code != 0 || out.String() != "Other (other): 1 entries, 0 open gaps\n" {
		t.Fatalf("--repo: code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestDefaultAddrFromEnv(t *testing.T) {
	t.Setenv("TRAILS_NO_BROWSER", "1")
	addr := fakeServer(t, `{"sessions":[]}`)
	t.Setenv("TRAILS_ADDR", addr)
	_, sub := repoWithID(t, "demo")
	t.Chdir(sub)
	var out, errb bytes.Buffer
	if code := runStatus([]string{"--repo", "."}, &out, &errb); code != 0 || out.String() != "Demo (demo): 12 entries, 3 open gaps\n" {
		t.Fatalf("status code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := runOpen([]string{"map"}, &out, &errb); code != 0 || out.String() != "http://"+addr+"/p/demo/\n" {
		t.Fatalf("open code %d, out %q, stderr %q", code, out.String(), errb.String())
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TRAILS_HOME", "")
	t.Setenv("TRAILS_ADDR", "")
	t.Setenv("TRAILS_PORT", "")
	if got := defaultAddr(); got != fallbackAddr {
		t.Fatalf("default %q", got)
	}
}

func TestDefaultAddrFromTRAILSPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TRAILS_HOME", "")
	t.Setenv("TRAILS_ADDR", "")
	t.Setenv("TRAILS_PORT", "7701")
	if got := defaultAddr(); got != "127.0.0.1:7701" {
		t.Fatalf("TRAILS_PORT=7701 alone: default %q, want 127.0.0.1:7701", got)
	}
	t.Setenv("TRAILS_ADDR", "127.0.0.1:7702")
	if got := defaultAddr(); got != "127.0.0.1:7702" {
		t.Fatalf("TRAILS_ADDR must win over TRAILS_PORT: default %q, want 127.0.0.1:7702", got)
	}
	t.Setenv("TRAILS_ADDR", "")
	t.Setenv("TRAILS_PORT", "")
	if got := defaultAddr(); got != fallbackAddr {
		t.Fatalf("both unset: default %q, want %s", got, fallbackAddr)
	}
}

func TestDefaultAddrFromServerFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TRAILS_HOME", "")
	t.Setenv("TRAILS_ADDR", "")
	t.Setenv("TRAILS_PORT", "")
	if err := os.MkdirAll(filepath.Join(home, ".trail"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".trail", "server")
	write := func(pid int) {
		if err := os.WriteFile(file, []byte(fmt.Sprintf("127.0.0.1:7700 %d\n", pid)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(os.Getpid())
	if got := defaultAddr(); got != "127.0.0.1:7700" {
		t.Fatalf("live pid: default %q, want 127.0.0.1:7700", got)
	}
	t.Setenv("TRAILS_PORT", "7701")
	if got := defaultAddr(); got != "127.0.0.1:7701" {
		t.Fatalf("TRAILS_PORT must win over the file: default %q", got)
	}
	t.Setenv("TRAILS_PORT", "")
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	write(dead.Process.Pid)
	if got := defaultAddr(); got != fallbackAddr {
		t.Fatalf("dead pid: default %q, want %s", got, fallbackAddr)
	}
}

func TestRegisterCreatesIDAndPosts(t *testing.T) {
	var got string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		got = in["repo"]
		w.Write([]byte(`{"id":"abc","title":"Demo"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")

	repo := t.TempDir()
	var out, errb bytes.Buffer
	if code := runRegister([]string{"--repo", repo, "--addr", addr}, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if got != repo || out.String() != "registered Demo (abc) at "+addr+"\n" {
		t.Fatalf("posted %q, out %q", got, out.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail", "id")); err != nil {
		t.Fatalf("register left no .trail/id: %v", err)
	}
}

func TestRegisterMoveFlagAndConflict(t *testing.T) {
	var move any
	status := http.StatusOK
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		move = in["move"]
		if status == http.StatusConflict {
			w.WriteHeader(status)
			w.Write([]byte(`{"error":"id_bound","fix":"give it its own id"}`))
			return
		}
		w.Write([]byte(`{"id":"abc","title":"Demo"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	repo := t.TempDir()

	var out, errb bytes.Buffer
	if code := runRegister([]string{"--repo", repo, "--addr", addr}, &out, &errb); code != 0 || move != nil {
		t.Fatalf("plain: code %d, move %v", code, move)
	}
	if code := runRegister([]string{"--repo", repo, "--addr", addr, "--move"}, &out, &errb); code != 0 || move != true {
		t.Fatalf("--move: code %d, move %v", code, move)
	}
	status = http.StatusConflict
	errb.Reset()
	if code := runRegister([]string{"--repo", repo, "--addr", addr}, &out, &errb); code != 1 || errb.String() != "trails: give it its own id\n" {
		t.Fatalf("409: code %d, stderr %q", code, errb.String())
	}
}

func TestRegisterWithoutServer(t *testing.T) {
	dead := httptest.NewServer(http.NewServeMux())
	addr := strings.TrimPrefix(dead.URL, "http://")
	dead.Close()
	var out, errb bytes.Buffer
	if code := runRegister([]string{"--repo", t.TempDir(), "--addr", addr}, &out, &errb); code != 1 || !strings.HasPrefix(errb.String(), "no Trails server at "+addr) {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
}

func TestTrailsHomeMovesTheServerFileLookup(t *testing.T) {
	realHome := t.TempDir() // a stand-in for the user's own ~/.trail: must stay unread
	t.Setenv("HOME", realHome)
	os.MkdirAll(filepath.Join(realHome, ".trail"), 0o700)
	os.WriteFile(filepath.Join(realHome, ".trail", "server"), []byte(fmt.Sprintf("127.0.0.1:7777 %d\n", os.Getpid())), 0o600)
	t.Setenv("TRAILS_ADDR", "")
	t.Setenv("TRAILS_PORT", "")
	if got := defaultAddr(); got != "127.0.0.1:7777" {
		t.Fatalf("without TRAILS_HOME: %q", got)
	}
	scratch := t.TempDir()
	t.Setenv("TRAILS_HOME", scratch)
	if got := defaultAddr(); got != fallbackAddr {
		t.Fatalf("TRAILS_HOME is empty, the file under HOME must not be read: %q", got)
	}
	os.WriteFile(filepath.Join(scratch, "server"), []byte(fmt.Sprintf("127.0.0.1:7701 %d\n", os.Getpid())), 0o600)
	if got := defaultAddr(); got != "127.0.0.1:7701" {
		t.Fatalf("TRAILS_HOME file: %q", got)
	}
	if trailsHome() != scratch {
		t.Fatalf("trailsHome %q", trailsHome())
	}
}

// An address that comes only from TRAILS_PORT or TRAILS_ADDR belongs to whatever server the shell was set up for, which may hold another home than TRAILS_HOME names. Register writes to a server, so with a home that is not ~/.trail it posts only when that home's own server file names the address; --addr says the caller means it.
func TestRegisterRefusesAnAddressThatIsNotTheNamedHomesServer(t *testing.T) {
	var posts int
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		posts++
		w.Write([]byte(`{"id":"abc","title":"Demo"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	_, port, _ := strings.Cut(addr, ":")
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("TRAILS_PORT", port)

	repo := t.TempDir()
	var out, errb bytes.Buffer
	if code := runRegister([]string{"--repo", repo}, &out, &errb); code != 1 || posts != 0 {
		t.Fatalf("code %d, posts %d, err %q", code, posts, errb.String())
	}
	if !strings.Contains(errb.String(), "TRAILS_PORT") || !strings.Contains(errb.String(), home) || !strings.Contains(errb.String(), "--addr") {
		t.Fatalf("the refusal does not say what to do: %q", errb.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail", "id")); !os.IsNotExist(err) {
		t.Fatal("a refused register left an id file")
	}

	// the home's own server file names the address and a live pid: the address is that home's server
	os.WriteFile(filepath.Join(home, "server"), []byte(addr+" "+strconv.Itoa(os.Getpid())+"\n"), 0o600)
	out.Reset()
	errb.Reset()
	if code := runRegister([]string{"--repo", repo}, &out, &errb); code != 0 || posts != 1 {
		t.Fatalf("with the server file: code %d, posts %d, err %q", code, posts, errb.String())
	}

	// an explicit --addr is the caller's word, and so is a home that is the default one
	os.Remove(filepath.Join(home, "server"))
	if code := runRegister([]string{"--repo", t.TempDir(), "--addr", addr}, &out, &errb); code != 0 || posts != 2 {
		t.Fatalf("--addr: code %d, posts %d", code, posts)
	}
	t.Setenv("TRAILS_HOME", "")
	if code := runRegister([]string{"--repo", t.TempDir()}, &out, &errb); code != 0 || posts != 3 {
		t.Fatalf("default home: code %d, posts %d", code, posts)
	}
}
