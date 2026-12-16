package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sha(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(b)
	return string(s[:])
}

func run(t *testing.T, f *fixture, apply bool) *Report {
	t.Helper()
	rep, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, Apply: apply, Now: func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestDryRunRebuildsEveryColumnAndWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.standard()
	before := sha(t, f.dbPath)
	rep := run(t, f, false)
	if rep.Found != 10 || len(rep.Written) != 10 || len(rep.Held) != 0 || rep.Rebuilt != 10 {
		t.Fatalf("counts: found %d written %d held %v rebuilt %d", rep.Found, len(rep.Written), rep.Held, rep.Rebuilt)
	}
	if rep.Blocked() {
		t.Fatalf("differences: %v %v", rep.Diffs, rep.Problems)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "entries")); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote .trail/entries")
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail.new")); !os.IsNotExist(err) {
		t.Fatal("a dry run left .trail.new")
	}
	if g, _ := filepath.Glob(filepath.Join(f.home, f.id, "trail.db.pre-files-*")); len(g) != 0 {
		t.Fatalf("a dry run wrote a backup: %v", g)
	}
	if sha(t, f.dbPath) != before {
		t.Fatal("the database file changed")
	}
}

func TestApplyThenSecondRunWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.standard()
	rep := run(t, f, true)
	if !rep.Applied || rep.Blocked() || len(rep.Held) != 0 || !rep.StoreFlipped {
		t.Fatalf("apply: %+v", rep)
	}
	if rep.Backup == "" || !strings.Contains(filepath.Base(rep.Backup), "pre-files-20261216T090000Z") {
		t.Fatalf("backup %q", rep.Backup)
	}
	if _, err := os.Stat(rep.Backup); err != nil {
		t.Fatal(err)
	}
	st, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "settings.yml"))
	if string(st) != "format: 1\nstore: files\n" {
		t.Fatalf("settings.yml %q", st)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail.new")); !os.IsNotExist(err) {
		t.Fatal("left .trail.new")
	}
	// the written tree reads back on its own
	rb, err := Rebuild(filepath.Join(f.repo, ".trail"))
	if err != nil || len(rb.Rows) != 10 || len(rb.Problems) != 0 {
		t.Fatalf("rebuild: %v %d %v", err, len(rb.Rows), rb.Problems)
	}
	// second run
	again := run(t, f, true)
	if len(again.Written) != 0 || len(again.Wrote) != 0 || again.Present != 10 || len(again.Differs) != 0 || again.Blocked() {
		t.Fatalf("second run: written %v wrote %v present %d differs %v", again.Written, again.Wrote, again.Present, again.Differs)
	}
	if again.Backup != "" {
		t.Fatalf("a run that changes nothing made a backup: %s", again.Backup)
	}
	if !again.StoreAlready {
		t.Fatal("store: files should already be set")
	}
}

func TestTiersAndPromotersComeBackFromConfirmLines(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	rb, _ := Rebuild(filepath.Join(f.repo, ".trail"))
	want := map[string][2]string{"sum-ok": {"verified", "agents"}, "proc-stale": {"verified", "agents"}, "dec-user": {"verified", "user"}, "ex-dorm": {"provisional", ""}, "ref-url": {"provisional", ""}}
	for id, w := range want {
		r := rb.Rows[id]
		if r.Base != w[0] || r.Promoted != w[1] {
			t.Errorf("%s: base %s promoted %s, want %v", id, r.Base, r.Promoted, w)
		}
	}
	if !rb.Rows["ex-dorm"].Dormant || rb.Rows["sum-ok"].Dormant {
		t.Error("dormant flag")
	}
	// the index a files-mode server reads gives the same trust as the export's own check
	ix := index.New(f.repo)
	ix.Refresh()
	for _, d := range ix.Docs() {
		if r := rb.Rows[d.ID]; d.Dir == "entries" && (ix.Trust(d).Tier() != r.Base || ix.Trust(d).Promoted() != r.Promoted) {
			t.Errorf("%s: index says %s by %q, the export %s by %q", d.ID, ix.Trust(d).Tier(), ix.Trust(d).Promoted(), r.Base, r.Promoted)
		}
	}
	if b, err := os.ReadFile(filepath.Join(f.repo, ".trail", "confirm", "entry", "sum-ok.jsonl")); err != nil || bytes.Count(b, []byte("\n")) != 2 || !bytes.Contains(b, []byte(`"unit":"entry:sum-ok"`)) || !bytes.Contains(b, []byte(`"export":"2026-12-16T09:00:00Z"`)) || !bytes.Contains(b, []byte(`"agent:s-1"`)) {
		t.Fatalf("confirm lines: %v %s", err, b)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "confirm", "entry", "ex-dorm.jsonl")); !os.IsNotExist(err) {
		t.Fatal("an unverified entry got a confirmation")
	}
}

func TestAChangeInTheRepoSinceTheLastCheckIsReportedNotALoss(t *testing.T) {
	f := newFixture(t)
	f.standard()
	// sum-ok is recorded verified with good anchors; the file then changes under it
	os.WriteFile(filepath.Join(f.repo, "src", "sub", "b.go"), []byte("changed\n"), 0o644)
	f.exec(`UPDATE entries SET tier = 'verified', promoted_by = 'agents' WHERE id = 'sup-old'`)
	rep := run(t, f, false)
	if rep.Blocked() {
		t.Fatalf("a moved repo blocked the export: %v", rep.Diffs)
	}
	if rep.Moved.Anchors == 0 || rep.Moved.Entries == 0 {
		t.Fatalf("moved %+v", rep.Moved)
	}
}

func TestFailureInjectionWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.standard()
	testHook = func(stage string) error {
		p := filepath.Join(stage, "entries", "ref-url.md")
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, bytes.Replace(b, []byte("first point"), []byte("first pointer"), 1), 0o644)
	}
	defer func() { testHook = nil }()
	rep := run(t, f, true)
	if !rep.Blocked() || len(rep.Diffs) != 1 || rep.Diffs[0].String() != "ref-url: body" {
		t.Fatalf("diffs %v", rep.Diffs)
	}
	if rep.Applied {
		t.Fatal("applied over a difference")
	}
	for _, p := range []string{".trail/entries", ".trail/confirm", ".trail/settings.yml", ".trail/map.md", ".trail.new"} {
		if _, err := os.Stat(filepath.Join(f.repo, p)); !os.IsNotExist(err) {
			t.Errorf("%s exists after a refused export", p)
		}
	}
	if g, _ := filepath.Glob(filepath.Join(f.home, f.id, "trail.db.pre-files-*")); len(g) != 1 {
		t.Fatalf("the backup is made first and stays: %v", g)
	}

	testHook = func(string) error { return errors.New("disk gone") }
	if _, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, Apply: true}); err == nil {
		t.Fatal("a failing stage must fail the run")
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "entries")); !os.IsNotExist(err) {
		t.Fatal("entries written after a failed run")
	}
}

func TestExistingEntriesAreMergedById(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	ents := filepath.Join(f.repo, ".trail", "entries")
	os.WriteFile(filepath.Join(ents, "ref-url.md"), []byte("---\nkind: reference\nsign: arch\ntitle: edited by a teammate\nread_when: x\n---\nhi\n"), 0o644)
	rep := run(t, f, true)
	if len(rep.Written) != 0 || len(rep.Differs) != 1 || rep.Differs[0] != "ref-url" || rep.Present != 9 {
		t.Fatalf("merge: written %v differs %v present %d", rep.Written, rep.Differs, rep.Present)
	}
	b, _ := os.ReadFile(filepath.Join(ents, "ref-url.md"))
	if !strings.Contains(string(b), "edited by a teammate") {
		t.Fatal("an existing file was overwritten")
	}
}

func TestEntryTheFormatCannotHoldIsHeldBackAndStoreStaysOff(t *testing.T) {
	f := newFixture(t)
	f.standard()
	f.add(ent{id: "env-held", kind: "summary", tier: "provisional"})
	os.WriteFile(filepath.Join(f.repo, ".env.local"), []byte("KEY=\n"), 0o644)
	f.anchor("env-held", "file", ".env.local", 0, 0, true, false)
	f.link("env-held", "sum-ok", "see_also")
	f.link("sum-ok", "env-held", "see_also")
	rep := run(t, f, true)
	if len(rep.Held) != 1 || rep.Held[0].ID != "env-held" || !strings.Contains(rep.Held[0].Why, "bad_anchor") {
		t.Fatalf("held %v", rep.Held)
	}
	if rep.Blocked() || !rep.Applied || rep.StoreFlipped || !rep.Incomplete() {
		t.Fatalf("held run: blocked %v applied %v flipped %v", rep.Blocked(), rep.Applied, rep.StoreFlipped)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "settings.yml")); !os.IsNotExist(err) {
		t.Fatal("store: files written while an entry is held back")
	}
	if rep.Found != 11 || len(rep.Written) != 10 {
		t.Fatalf("found %d written %d", rep.Found, len(rep.Written))
	}
	if _, ok := store.Moved(f.home, f.id); ok || rep.Marked {
		t.Fatal("the project was marked moved while an entry is only in the database")
	}
}

func TestStagedEntriesFollowTheirBranch(t *testing.T) {
	f := newFixture(t)
	f.standard()
	f.add(ent{id: "staged-here", kind: "summary", tier: "provisional", staged: "main"})
	f.add(ent{id: "staged-else", kind: "summary", tier: "provisional", staged: "feature"})
	rep := run(t, f, false)
	if len(rep.OtherBranch) != 1 || rep.OtherBranch[0].ID != "staged-else" || len(rep.Written) != 11 || rep.Found != 12 {
		t.Fatalf("staged: other %v written %d found %d", rep.OtherBranch, len(rep.Written), rep.Found)
	}
}

func TestPromotersGoneFromEventsAreCountedNotInvented(t *testing.T) {
	f := newFixture(t)
	f.standard()
	f.add(ent{id: "lonely", kind: "summary", tier: "verified", promoted: "agents"})
	f.confirm("lonely", "s-9", "2026-11-03T10:00:00Z")
	rep := run(t, f, true)
	if rep.Blocked() || len(rep.Held) != 0 {
		t.Fatalf("blocked %v held %v", rep.Diffs, rep.Held)
	}
	n := 0
	for _, d := range rep.Dropped {
		if strings.Contains(d.Name, "promoting sessions are gone") {
			n = d.N
		}
	}
	if n != 1 {
		t.Fatalf("dropped %v", rep.Dropped)
	}
	rb, _ := Rebuild(filepath.Join(f.repo, ".trail"))
	if rb.Rows["lonely"].Base != "verified" || rb.Rows["lonely"].Promoted != "" {
		t.Fatalf("lonely: %+v", rb.Rows["lonely"])
	}
}

func TestMapMdKeepsWhatIsThereAndAddsWhatIsMissing(t *testing.T) {
	f := newFixture(t)
	f.standard()
	os.MkdirAll(filepath.Join(f.repo, ".trail"), 0o755)
	orig := "notes before\n\n# Signs\n- Arch\n  - Other\n- Zed\n\nnotes between\n\n# Tags\n- backend: server side\n\nnotes after\n"
	os.WriteFile(filepath.Join(f.repo, ".trail", "map.md"), []byte(orig), 0o644)
	rep := run(t, f, true)
	if rep.NewSigns != 1 || rep.NewTags != 0 || rep.Blocked() {
		t.Fatalf("map: signs %d tags %d %v", rep.NewSigns, rep.NewTags, rep.Diffs)
	}
	got, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "map.md"))
	want := "notes before\n\n# Signs\n- Arch\n  - Other\n  - Sub\n- Zed\n\nnotes between\n\n# Tags\n- backend: server side\n\nnotes after\n"
	if string(got) != want {
		t.Fatalf("map.md:\n%s\nwant:\n%s", got, want)
	}
	again := run(t, f, true)
	if again.NewSigns != 0 || len(again.Wrote) != 0 {
		t.Fatalf("second run changed the map: %+v", again.Wrote)
	}
}

func TestMapMdIsCreatedWithSignsAndDefinedTags(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	got, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "map.md"))
	want := "# Signs\n- Arch\n  - Sub\n\n# Tags\n- backend: server side\n"
	if string(got) != want {
		t.Fatalf("map.md:\n%s", got)
	}
}

func TestHistoryIsWrittenUnlessLeftOut(t *testing.T) {
	f := newFixture(t)
	f.standard()
	f.exec(`INSERT INTO versions (entry_id, body_json, title, read_when, anchors_json, actor, created_at) VALUES ('sum-ok', '{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"older words"}]}]}', 'Old title', 'old rw', '[{"type":"file","path_or_url":"src/a.go","hash":"abc","ok":true},{"type":"dir","path_or_url":"src/sub","hash":"def","ok":true},{"type":"commit","hash":"0123abc","ok":true}]', 's-0', '2026-10-28T00:00:00Z')`)
	left, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, NoHistory: true})
	if err != nil {
		t.Fatal(err)
	}
	counted := false
	for _, d := range left.Dropped {
		counted = counted || strings.HasPrefix(d.Name, "versions")
	}
	if !counted {
		t.Errorf("history left out must be counted as dropped: %v", left.Dropped)
	}
	rep := run(t, f, true)
	b, err := os.ReadFile(filepath.Join(f.repo, ".trail", "history", "entry", "sum-ok.jsonl"))
	if err != nil || !strings.Contains(string(b), "older words") || !strings.Contains(string(b), `"actor":"s-0"`) || !strings.HasPrefix(string(b), `{"unit":"entry:sum-ok",`) {
		t.Fatalf("history: %v %s", err, b)
	}
	// an earlier version's anchors are written in the file form, each hash saying what it is
	if !strings.Contains(string(b), `{"file":"src/a.go","hash":"sha256:abc"}`) || !strings.Contains(string(b), `{"dir":"src/sub","hash":"walk:def"}`) || !strings.Contains(string(b), `{"commit":"0123abc"}`) {
		t.Fatalf("history anchors: %s", b)
	}
	for _, d := range rep.Dropped {
		if strings.HasPrefix(d.Name, "versions") {
			t.Fatalf("history was kept but counted as dropped: %v", d)
		}
	}
}

func TestOldSchemaWithoutStagedColumnsIsRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "trail.db")
	f := newFixture(t)
	_ = f
	db, err := openOld(p)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	src, err := Read(context.Background(), p)
	if err != nil || len(src.Entries) != 1 || src.Entries[0].Tier != "verified" || src.Entries[0].StagedBranch != "" {
		t.Fatalf("old schema: %v %+v", err, src)
	}
}

func TestRefusesWhatIsNotAProject(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	if _, err := Run(context.Background(), Options{Repo: repo, Home: home}); err == nil || !strings.Contains(err.Error(), "trails register") {
		t.Fatalf("no id: %v", err)
	}
	os.MkdirAll(filepath.Join(repo, ".trail"), 0o755)
	os.WriteFile(filepath.Join(repo, ".trail", "id"), []byte("nope\n"), 0o644)
	if _, err := Run(context.Background(), Options{Repo: repo, Home: home}); !errors.Is(err, errNoDB) {
		t.Fatalf("no database: %v", err)
	}
}

func TestAWordChangedUnderAConfirmationDropsTheTier(t *testing.T) {
	f := newFixture(t)
	f.standard()
	testHook = func(stage string) error {
		p := filepath.Join(stage, "entries", "sum-ok.md")
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, bytes.Replace(b, []byte("first point"), []byte("first pointer"), 1), 0o644)
	}
	defer func() { testHook = nil }()
	rep := run(t, f, false)
	if got := fmt.Sprint(rep.Diffs); got != "[sum-ok: body sum-ok: tier sum-ok: promoted_by]" {
		t.Fatalf("diffs %s", got)
	}
}

// The export leaves a marker in the project's folder under the home, so a server serves a checkout from before the export read-only; it never changes the database file to do so.
func TestApplyLeavesTheMovedMarkerAndADryRunDoesNot(t *testing.T) {
	f := newFixture(t)
	f.standard()
	before := sha(t, f.dbPath)
	if rep := run(t, f, false); rep.Marked {
		t.Fatal("a dry run says it marked the project")
	}
	if _, ok := store.Moved(f.home, f.id); ok {
		t.Fatal("a dry run left the marker")
	}
	rep := run(t, f, true)
	if !rep.StoreFlipped || !rep.Marked {
		t.Fatalf("apply: flipped %v marked %v", rep.StoreFlipped, rep.Marked)
	}
	if since, ok := store.Moved(f.home, f.id); !ok || since != "2026-12-16T09:00:00Z" {
		t.Fatalf("marker after apply: %q %v", since, ok)
	}
	if sha(t, f.dbPath) != before {
		t.Fatal("the database file changed")
	}
	var out strings.Builder
	rep.Print(&out)
	if !strings.Contains(out.String(), filepath.Join(f.home, f.id, "store")) {
		t.Fatalf("the report does not name the marker:\n%s", out.String())
	}
	// A second run finds it in place and writes nothing.
	if rep := run(t, f, true); rep.Marked || len(rep.Wrote) != 0 {
		t.Fatalf("second run: marked %v wrote %v", rep.Marked, rep.Wrote)
	}
}

// A run killed after store: files and before the marker is finished by the next run; one with entries held back writes no marker, since the database still holds the map.
func TestMarkerFollowsTheStoreLine(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	os.Remove(filepath.Join(f.home, f.id, "store"))
	if rep := run(t, f, true); !rep.Marked {
		t.Fatal("a run on a store already files did not put the missing marker back")
	}
	if _, ok := store.Moved(f.home, f.id); !ok {
		t.Fatal("no marker")
	}
}

// An export applied after the files have moved on puts back only what the database took after the first export. Entry files that were pruned, renamed or deleted since would come back from the database's old copy, so the run refuses and writes nothing.
func TestApplyAfterTheFilesMovedOnRefusesToPutBackWhatTheyDropped(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	gone := filepath.Join(f.repo, ".trail", "entries", "dec-user.md")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, Apply: true, Now: func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC) }})
	if err == nil || !strings.Contains(err.Error(), "moved on") || !strings.Contains(err.Error(), "dec-user") {
		t.Fatalf("the export did not refuse: %v", err)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatal("the refused export put the file back")
	}
	if since, _ := store.Moved(f.home, f.id); since != "2026-12-16T09:00:00Z" {
		t.Errorf("the refused export moved the marker: %q", since)
	}
	if rep := run(t, f, false); len(rep.Written) != 1 || rep.Written[0] != "dec-user" {
		t.Errorf("a dry run still says what it would write: %v", rep.Written)
	}
}

// What a program that did not know the move wrote into the database after the export is exactly what the command is for: a new entry still comes in.
func TestApplyAfterTheExportStillBringsInWhatTheDatabaseTookLater(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	f.add(ent{id: "late-one", kind: "summary", tier: "provisional", created: "2026-12-16T09:30:00Z"})
	rep, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, Apply: true, Now: func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC) }})
	if err != nil || len(rep.Written) != 1 || rep.Written[0] != "late-one" {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "entries", "late-one.md")); err != nil {
		t.Fatal(err)
	}
}
