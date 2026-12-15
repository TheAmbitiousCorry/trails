package index

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const cranes = "# Cranes\n\nCranes lift loads.\n\n## Hooks\n\nThe hook holds the load. A hook is steel. Hook hook hook.\nNothing about timers here.\n\n## Seals\n\nThe seal is a detached timestamp over the manifest.\nA timestamp that is detached never moves.\nUnrelated line about paint.\n\n## Keys\n\nCall driveObjectKey to build the key for a file.\nThe table drive_files holds one row per file.\nAnother line with the media.Process helper and /roles/{id}/permissions route.\n\n## Loads\n\nThe detached crane arm carries a timestamp label. Weigh it.\n"

// plainRepo is a checkout with a docs folder listed in settings.yml and one entry.
func plainRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest01\n")
	write(t, root, ".trail/settings.yml", "docs: [docs/context]\n")
	write(t, root, "docs/context/cranes.md", cranes)
	write(t, root, "docs/context/core/billing.md", "# Billing\n\n## Voiding\n\nVoid an invoice with server/internal/billing/void.go; numbers come from server/internal/billing/number.go.\nThe whole folder server/internal/billing/ is covered by tests.\n\n## Unrelated\n\nSee server/internal/billing/number.go.bak and xserver/internal/billing/void.go for nothing.\n")
	write(t, root, ".trail/entries/crane-note.md", "---\nkind: summary\nsign: s\ntitle: Crane note\nread_when: you tune a crane\nanchors:\n  - file: server/internal/billing/void.go\n---\nA crane lifts. Tune the rotor weekly.\n")
	return root
}

func ids(ix *Index) string {
	var out []string
	for _, d := range ix.Docs() {
		out = append(out, d.ID)
	}
	return strings.Join(out, " ")
}

func TestSettingsListTheFoldersThatAreRead(t *testing.T) {
	ix := load(t, plainRepo(t))
	if got := ids(ix); got != "docs/context/core/billing.md docs/context/cranes.md crane-note" && got != "crane-note docs/context/core/billing.md docs/context/cranes.md" {
		t.Fatalf("docs: %s", got)
	}
	if ps := ix.Problems(); len(ps) != 0 {
		t.Fatalf("problems %v", ps)
	}
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest02\n")
	write(t, root, "docs/context/cranes.md", cranes)
	if got := ids(load(t, root)); got != "" {
		t.Fatalf("no setting, no documents: %q", got)
	}
}

func TestOnlyMarkdownOutsideDotAndVendorFoldersIsRead(t *testing.T) {
	root := plainRepo(t)
	write(t, root, "docs/context/notes.txt", "## A\n")
	write(t, root, "docs/context/.hidden/x.md", "## A\n")
	write(t, root, "docs/context/node_modules/x.md", "## A\n")
	write(t, root, "docs/context/.draft.md", "## A\n")
	write(t, root, "docs/other/y.md", "## A\n")
	ix := load(t, root)
	if got := ids(ix); strings.Contains(got, "notes") || strings.Contains(got, "hidden") || strings.Contains(got, "node_modules") || strings.Contains(got, "draft") || strings.Contains(got, "other") {
		t.Fatalf("read too much: %s", got)
	}
}

func TestBadSettingsAndUnknownKeysAreProblems(t *testing.T) {
	cases := map[string]string{
		"docs: [../outside]\n":      "bad_setting",
		"docs: [/etc]\n":            "bad_setting",
		"docs: [.trail]\n":          "bad_setting",
		"docs: [.secrets]\n":        "bad_setting",
		"docs: [docs\\\\context]\n": "bad_setting",
		"docs: notalist\n":          "bad_setting",
		"docs: [a: b: c]\n":         "settings_yaml",
		"docs: [nowhere]\n":         "docs_missing",
		"store: files\nfan_out_cap: 8\ndocs: [docs/context]\n": "",
		"format: 1\ncolour: blue\n":                            "unknown_setting",
		"format: one\n":                                        "bad_setting",
		"format: 0\n":                                          "bad_setting",
		"store: sqlite\n":                                      "bad_setting",
	}
	for text, rule := range cases {
		root := plainRepo(t)
		write(t, root, ".trail/settings.yml", text)
		got := ""
		for _, p := range load(t, root).Problems() {
			if p.Path != ".trail/settings.yml" || p.Line < 1 {
				t.Fatalf("%q: problem %+v", text, p)
			}
			got += p.Rule + " "
		}
		if strings.TrimSpace(got) != rule {
			t.Errorf("%q: got %q want %q", text, got, rule)
		}
	}
}

func TestRefreshReparsesOnlyChangedDocsAndForgetsDeleted(t *testing.T) {
	root := plainRepo(t)
	ix := load(t, root)
	if n, _ := ix.Refresh(); n != 0 {
		t.Fatalf("nothing changed, %d reparsed", n)
	}
	write(t, root, "docs/context/cranes.md", cranes+"\n## New\n\nmore\n")
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(root, "docs/context/cranes.md"), future, future)
	if n, _ := ix.Refresh(); n != 1 {
		t.Fatalf("one file changed, %d reparsed", n)
	}
	if d, s, err := ix.Resolve("docs/context/cranes.md#new"); err != nil || d == nil || s == nil {
		t.Fatalf("%v %v %v", d, s, err)
	}
	os.Remove(filepath.Join(root, "docs/context/cranes.md"))
	ix.Refresh()
	if _, _, err := ix.Resolve("docs/context/cranes.md"); err == nil {
		t.Fatal("a deleted file still resolves")
	}
}

func TestADocsFolderSymlinkOutOfTheRepoIsNotRead(t *testing.T) {
	root := plainRepo(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.md"), []byte("## Secret\n\nx\n"), 0o644)
	os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "docs/context/link.md"))
	os.Symlink(outside, filepath.Join(root, "docs/context/linkdir"))
	ix := load(t, root)
	if strings.Contains(ids(ix), "secret") || strings.Contains(ids(ix), "linkdir") {
		t.Fatalf("read through a symlink: %s", ids(ix))
	}
	found := false
	for _, p := range ix.Problems() {
		found = found || (p.Rule == "outside_repo" && p.Path == "docs/context/link.md")
	}
	if !found {
		t.Fatalf("no outside_repo problem: %v", ix.Problems())
	}
}

func TestResolveAPathAndAHeading(t *testing.T) {
	ix := load(t, plainRepo(t))
	for _, ref := range []string{"docs/context/cranes.md#seals", "./docs/context/cranes.md#seals", "docs/context/cranes#seals", "docs/context/cranes.md#Seals", "docs/context/../context/cranes.md#seals", "docs//context/cranes.md#seals", filepath.Join(ix.Root, "docs/context/cranes.md") + "#seals"} {
		d, s, err := ix.Resolve(ref)
		if err != nil || d.ID != "docs/context/cranes.md" || s == nil || s.ID != "seals" {
			t.Errorf("%q: %v %v %v", ref, d, s, err)
		}
	}
	if d, s, err := ix.Resolve("docs/context/cranes.md"); err != nil || d == nil || s != nil {
		t.Fatalf("whole file: %v %v %v", d, s, err)
	}
	if d, _, err := ix.Resolve("crane-note"); err != nil || d.Dir != "entries" {
		t.Fatalf("entry: %v %v", d, err)
	}
	_, _, err := ix.Resolve("docs/context/cranes.md#nope")
	if err == nil || !strings.Contains(err.Error(), "hooks") {
		t.Fatalf("missing heading should list the headings: %v", err)
	}
	if _, _, err := ix.Resolve("docs/context/nope.md"); err == nil {
		t.Fatal("nope resolved")
	}
}

func TestLookPathNamesSectionsThatMentionTheFileOrItsFolderAndAnchoredEntries(t *testing.T) {
	ix := load(t, plainRepo(t))
	h := ix.LookPath("server/internal/billing/void.go")
	if len(h.Sections) == 0 || h.Sections[0].Section.ID != "voiding" || h.Sections[0].Via != "server/internal/billing/void.go" {
		t.Fatalf("sections %+v", h.Sections)
	}
	for _, sh := range h.Sections {
		if sh.Section.ID == "unrelated" {
			t.Fatalf("a longer path or a backup file is not a mention: %+v", sh)
		}
	}
	if len(h.Entries) != 1 || h.Entries[0].ID != "crane-note" {
		t.Fatalf("entries %+v", h.Entries)
	}
	// a file nobody names, in a folder somebody does
	h = ix.LookPath("server/internal/billing/other.go")
	if len(h.Sections) != 1 || h.Sections[0].Via != "server/internal/billing/" || len(h.Entries) != 0 {
		t.Fatalf("folder mention: %+v", h)
	}
	h = ix.LookPath("./server/internal/billing/number.go")
	if len(h.Sections) < 1 || h.Sections[0].Via != "server/internal/billing/number.go" {
		t.Fatalf("number.go: %+v", h)
	}
	if h := ix.LookPath("src/none.go"); len(h.Sections)+len(h.Entries) != 0 {
		t.Fatalf("unrelated path matched: %+v", h)
	}
}

func TestLookPathMentionBoundaries(t *testing.T) {
	root := plainRepo(t)
	write(t, root, "docs/context/b.md", "## A\n\nRead `src/a.go:40-88`, then src/a.go. Also (src/a.go), \"src/a.go\" and src/a.go.\n\n## B\n\nNot src/a.gone, src/a.go2, lib/src/a.go, src/a.go/x, src/a_go or a.go alone.\n")
	h := load(t, root).LookPath("src/a.go")
	if len(h.Sections) != 1 || h.Sections[0].Section.ID != "a" {
		t.Fatalf("%+v", h.Sections)
	}
}

func TestSearchPlainSections(t *testing.T) {
	ix := load(t, plainRepo(t))
	top := func(q, in string) []SearchHit {
		t.Helper()
		hits, err := ix.Search(q, in)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	ref := func(hits []SearchHit) string {
		if len(hits) == 0 {
			return ""
		}
		return hits[0].Ref()
	}
	if got := ref(top("hook load", "")); got != "docs/context/cranes.md#hooks" {
		t.Errorf("ranking: %s", got)
	}
	if got := ref(top(`"detached timestamp"`, "")); got != "docs/context/cranes.md#seals" {
		t.Errorf("quoted: %s", got)
	}
	if got := ref(top("detached timestamp", "")); got != "docs/context/cranes.md#seals" {
		t.Errorf("unquoted: %s", got)
	}
	for _, q := range []string{"driveObjectKey", "drive_files", "media.Process", "/roles/{id}/permissions", "DRIVEOBJECTKEY"} {
		if got := ref(top(q, "")); got != "docs/context/cranes.md#keys" {
			t.Errorf("%q: %s", q, got)
		}
	}
	if got := ref(top("how do I tune the rotor?", "")); got != "crane-note" {
		t.Errorf("entry: %s", got)
	}
	for _, h := range top("crane", "docs/context/cranes.md") {
		if h.Doc.ID != "docs/context/cranes.md" {
			t.Errorf("hit outside the file: %s", h.Ref())
		}
	}
	if _, err := ix.Search("crane", "docs/context/nope.md"); err == nil || !strings.Contains(err.Error(), "cranes.md") {
		t.Errorf("unknown --in: %v", err)
	}
	if hits := top("zebra", ""); len(hits) != 0 {
		t.Errorf("zebra: %v", hits)
	}
}

func TestSearchMatchesThePathAndTitleOfAFile(t *testing.T) {
	ix := load(t, plainRepo(t))
	hits, _ := ix.Search("billing voiding", "")
	if len(hits) == 0 || hits[0].Ref() != "docs/context/core/billing.md#voiding" {
		t.Fatalf("%v", hits)
	}
}

func TestSearchGivesTheMatchingLinesWithFileLines(t *testing.T) {
	ix := load(t, plainRepo(t))
	hits, _ := ix.Search("timestamp", "")
	h := hits[0]
	if len(h.Lines) == 0 || len(h.Lines) > 3 {
		t.Fatalf("lines %v", h.Lines)
	}
	lines := strings.Split(cranes, "\n")
	for _, l := range h.Lines {
		if !strings.Contains(strings.ToLower(lines[l.Line-1]), "timestamp") || !strings.Contains(strings.ToLower(l.Text), "timestamp") {
			t.Errorf("line %d %q is not a match", l.Line, l.Text)
		}
	}
}

func TestSearchHitInAParentCountsOnlyItsOwnText(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest03\n")
	write(t, root, ".trail/settings.yml", "docs: [d]\n")
	write(t, root, "d/a.md", "## Parent\n\nplain intro\n\n### Child\n\nThe zanzibar clause.\n")
	hits, _ := load(t, root).Search("zanzibar", "")
	if len(hits) != 1 || hits[0].Ref() != "d/a.md#child" {
		t.Fatalf("%v", hits)
	}
}

func TestSearchNamesThePartOfALongSection(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest04\n")
	write(t, root, ".trail/settings.yml", "docs: [d]\n")
	var b strings.Builder
	b.WriteString("# Long\n\n## Big\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "Filler paragraph %d. %s\n\n", i, strings.Repeat("ordinary words go here. ", 12))
	}
	b.WriteString("The zanzibar clause sits at the very end.\n")
	write(t, root, "d/long.md", b.String())
	hits, _ := load(t, root).Search("zanzibar", "")
	if len(hits) != 1 || hits[0].Parts < 3 || hits[0].Lines[0].Part != hits[0].Parts {
		t.Fatalf("%+v", hits)
	}
}

func TestSearchShortWordsWithDigitsAndAllStopwords(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest05\n")
	write(t, root, ".trail/settings.yml", "docs: [d]\n")
	write(t, root, "d/x.md", "## Previews\n\nThe P5 previews are eager.\n\n## Other\n\nIt is what it is.\n")
	ix := load(t, root)
	if h, _ := ix.Search("P5", ""); len(h) != 1 || h[0].Ref() != "d/x.md#previews" {
		t.Fatalf("P5: %v", h)
	}
	if h, _ := ix.Search("what is it", ""); len(h) == 0 || h[0].Ref() != "d/x.md#other" {
		t.Fatalf("stopwords only: %v", h)
	}
}

func TestGoodHitsNeedMostOfTheWordsOrAWholeIdentifier(t *testing.T) {
	ix := load(t, plainRepo(t))
	cases := []struct {
		q    string
		good bool
	}{
		{"hook load", true},
		{"hook steel", true},
		{"detached timestamp manifest", true},
		{"zip download size limit hook", false}, // one word of five
		{"driveObjectKey", true},
		{"hook rotor paint manifest", false},
	}
	for _, c := range cases {
		hits, err := ix.Search(c.q, "")
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for _, h := range hits {
			got = got || h.Good
		}
		if got != c.good {
			t.Errorf("%q: good=%v, want %v (%d hits)", c.q, got, c.good, len(hits))
		}
	}
}

func TestNearestGivesTwoHeadingsWhenNoSectionIsAGoodMatch(t *testing.T) {
	ix := load(t, plainRepo(t))
	near := ix.Nearest("zip download size limit hook", 2)
	if len(near) != 2 || near[0].Ref() != "docs/context/cranes.md#hooks" {
		t.Fatalf("%v", near)
	}
	near = ix.Nearest("voiding invoices zzzz", 2)
	if len(near) == 0 || near[0].Ref() != "docs/context/core/billing.md#voiding" {
		t.Fatalf("%v", near)
	}
	if got := ix.Nearest("qqqqqq", 2); len(got) != 0 {
		t.Fatalf("nothing in common, nothing near: %v", got)
	}
}

func TestOnlyParsesTheFilesThatCanNameAPath(t *testing.T) {
	root := plainRepo(t)
	write(t, root, ".trail/entries/dir-note.md", "---\nkind: summary\nsign: s\ntitle: Dir note\nread_when: x\nanchors:\n  - dir: server/internal/billing/\n---\nb\n")
	write(t, root, ".trail/entries/top-note.md", "---\nkind: summary\nsign: s\ntitle: Top note\nread_when: x\nanchors:\n  - {dir: server}\n---\nb\n")
	write(t, root, ".trail/entries/range-note.md", "---\nkind: summary\nsign: s\ntitle: Range note\nread_when: x\nanchors:\n  - range: server/internal/billing/void.go:3-9\n---\nb\n")
	write(t, root, ".trail/entries/elsewhere.md", "---\nkind: summary\nsign: s\ntitle: Elsewhere\nread_when: x\nanchors:\n  - file: web/app.go\n---\nb\n")
	full := load(t, root)
	for _, p := range []string{"server/internal/billing/void.go", "server/internal/billing/other.go", "web/app.go", "src/none.go"} {
		only := New(root).Only(p)
		if _, err := only.Refresh(); err != nil {
			t.Fatal(err)
		}
		want, got := full.LookPath(p), only.LookPath(p)
		var w, g []string
		for _, d := range want.Entries {
			w = append(w, d.ID)
		}
		for _, d := range got.Entries {
			g = append(g, d.ID)
		}
		for _, sh := range want.Sections {
			if sh.Via == p {
				w = append(w, sh.Doc.ID+"#"+sh.Section.ID)
			}
		}
		for _, sh := range got.Sections {
			if sh.Via == p {
				g = append(g, sh.Doc.ID+"#"+sh.Section.ID)
			}
		}
		if strings.Join(w, " ") != strings.Join(g, " ") {
			t.Errorf("%s: full %v, only %v", p, w, g)
		}
	}
	only := New(root).Only("web/app.go")
	only.Refresh()
	if n := len(only.Docs()); n != 1 {
		t.Fatalf("only elsewhere.md can name web/app.go, %d documents parsed", n)
	}
}

func TestOnlyDoesNotTakeADirectoryThatIsOnlyAPrefix(t *testing.T) {
	root := plainRepo(t)
	write(t, root, ".trail/entries/dir-note.md", "---\nkind: summary\nsign: s\ntitle: Dir note\nread_when: x\nanchors:\n  - dir: server/internal/billing/\n---\nb\n")
	write(t, root, ".trail/entries/top-note.md", "---\nkind: summary\nsign: s\ntitle: Top note\nread_when: x\nanchors:\n  - {dir: server}\n---\nb\n")
	only := New(root).Only("server/internal/b.go")
	only.Refresh()
	if got := ids(only); got != "top-note" {
		t.Fatalf("parsed %q: dir: server/internal/billing/ is not an anchor on server/internal", got)
	}
}

func TestSearchFindsWordsInTextWrittenWithoutSpaces(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/id", "plaintest06\n")
	write(t, root, ".trail/settings.yml", "docs: [d]\n")
	write(t, root, "d/x.md", "## Notes\n\n東京は大きい。\n\n## Other\n\nUnrelated line about paint.\n\n## ภาษา\n\nสวัสดีครับ\n")
	ix := load(t, root)
	for q, want := range map[string]string{"東京": "d/x.md#notes", "大きい": "d/x.md#notes", "สวัสดี": "d/x.md#ภาษา"} {
		h, err := ix.Search(q, "")
		if err != nil || len(h) == 0 || h[0].Ref() != want || !h[0].Good {
			t.Errorf("%q: %v %v", q, h, err)
			continue
		}
		if len(h[0].Lines) == 0 {
			t.Errorf("%q: no line shown", q)
		}
	}
}
