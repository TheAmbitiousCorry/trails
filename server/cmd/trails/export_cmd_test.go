package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func exportCmd(args []string, o, e *bytes.Buffer) int { return runExport(args, o, e) }

// exportRepo makes a repo whose database holds one entry.
func exportRepo(t *testing.T) (repo, home string) {
	t.Helper()
	repo, home = t.TempDir(), t.TempDir()
	s, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	id := s.ProjectID
	s.Close()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, id, "trail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO entries (id, sign_id, kind, title, read_when, body_json, body_schema, tags_json, tier, created_at, updated_at)
		VALUES ('one', 'root', 'summary', 'Title', 'when', '{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Synthetic words."}]}]}', 1, '[]', 'provisional', '2026-10-27T00:00:00Z', '2026-10-27T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	return repo, home
}

func TestExportIsADryRunUntilApplied(t *testing.T) {
	repo, home := exportRepo(t)
	code, out, errs := runCmd(t, exportCmd, "--repo", repo, "--home", home)
	if code != 0 || errs != "" || !strings.Contains(out, "dry run, nothing was written") || !strings.Contains(out, "entries found: 2") || !strings.Contains(out, "0 differences") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail", "entries")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote entries")
	}
	code, out, _ = runCmd(t, exportCmd, "--repo", repo, "--home", home, "--apply")
	if code != 0 || !strings.Contains(out, "applied") || !strings.Contains(out, "backup: ") {
		t.Fatalf("apply: %d\n%s", code, out)
	}
	if code, out, _ := runCmd(t, check, "--repo", repo); code != 0 {
		t.Fatalf("check after export: %d\n%s", code, out)
	}
}

func TestExportRefusesWhileAServerHoldsTheHome(t *testing.T) {
	repo, home := exportRepo(t)
	lock, got, err := lockHome(home)
	if err != nil || !got {
		t.Fatal(err, got)
	}
	defer lock.Close()
	for _, args := range [][]string{{"--repo", repo, "--home", home}, {"--repo", repo, "--home", home, "--apply"}} {
		code, out, errs := runCmd(t, exportCmd, args...)
		if code != 1 || out != "" || !strings.Contains(errs, "a server") {
			t.Fatalf("code %d out %q err %q", code, out, errs)
		}
	}
	if g, _ := filepath.Glob(filepath.Join(home, "*", "trail.db.pre-files-*")); len(g) != 0 {
		t.Fatalf("a backup was made while a server held the home: %v", g)
	}
}

func TestExportRefusalNamesTheServersPidAndHowToStopAndStartIt(t *testing.T) {
	repo, home := exportRepo(t)
	lock, got, err := lockHome(home)
	if err != nil || !got {
		t.Fatal(err, got)
	}
	defer lock.Close()
	if err := os.WriteFile(filepath.Join(home, "server"), []byte("127.0.0.1:7701 "+strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, errs := runCmd(t, exportCmd, "--repo", repo, "--home", home, "--apply")
	for _, want := range []string{"pid " + strconv.Itoa(os.Getpid()), "kill " + strconv.Itoa(os.Getpid()), "trails serve --addr 127.0.0.1:7701", "TRAILS_HOME=" + home} {
		if !strings.Contains(errs, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, errs)
		}
	}
	// With no server file the pid is unknown and the message says how to find it, never a made-up one.
	os.Remove(filepath.Join(home, "server"))
	_, _, errs = runCmd(t, exportCmd, "--repo", repo, "--home", home, "--apply")
	if !strings.Contains(errs, "pid is not known") || !strings.Contains(errs, "pgrep") || !strings.Contains(errs, "trails serve") {
		t.Fatalf("no server file:\n%s", errs)
	}
}

func TestExportExitCodes(t *testing.T) {
	repo, home := exportRepo(t)
	if code, _, _ := runCmd(t, exportCmd, "--bogus"); code != 2 {
		t.Fatalf("bad flag: %d", code)
	}
	if code, _, errs := runCmd(t, exportCmd, "--repo", t.TempDir(), "--home", home); code != 1 || !strings.Contains(errs, "trails register") {
		t.Fatalf("no id: %d %q", code, errs)
	}
	_ = repo
}
