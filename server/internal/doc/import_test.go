package doc

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const importOK = "# Widgets\n\nWidgets are small parts that snap onto a rail. They are cheap.\n\n" +
	"## Shapes\n\nA widget is round or square, e.g. a disc or a tile. Sizes vary.\n\nmore text\n\n" +
	"## Sizes\n\n| size | mm |\n|---|---|\n| s | 4 |\n\n" +
	"## Using `rails` and links\n\n- **Bold item** with text. Second sentence.\n"

func mustImport(t *testing.T, name, src string) *Imported {
	t.Helper()
	im, err := Import(name, []byte(src), ImportOpts{Sign: "widgets", Created: "2026-12-15"})
	if err != nil {
		t.Fatal(err)
	}
	return im
}

func errorsOf(ps []Problem) []Problem {
	var out []Problem
	for _, p := range ps {
		if p.Severity == Error {
			out = append(out, p)
		}
	}
	return out
}

func TestImportGivesAFileThatParsesCleanAndRebuilds(t *testing.T) {
	im := mustImport(t, "widget_notes.md", importOK)
	if im.ID != "widget-notes" || im.Title != "Widgets" {
		t.Fatalf("id %q title %q", im.ID, im.Title)
	}
	d, ps := Parse(".trail/spec/"+im.ID+".md", im.Out)
	if es := errorsOf(ps); len(es) != 0 || d.Broken {
		t.Fatalf("problems: %v", es)
	}
	if d.Sign != "widgets" || d.Kind != "spec" || d.Created != "2026-12-15" {
		t.Fatalf("front matter %+v", d)
	}
	if d.ReadWhen != "Widgets are small parts that snap onto a rail" {
		t.Errorf("doc read_when %q", d.ReadWhen)
	}
	want := []string{"shapes", "sizes", "using-rails-and-links"}
	if len(d.Sections) != 3 {
		t.Fatalf("sections %d", len(d.Sections))
	}
	for i, s := range d.Sections {
		if s.ID != want[i] {
			t.Errorf("section %d id %q", i, s.ID)
		}
	}
	rw := []string{"A widget is round or square, e.g. a disc or a tile", "Sizes", "Bold item with text"}
	for i, s := range d.Sections {
		if s.ReadWhen != rw[i] || s.HasCovers != true || len(s.Covers) != 0 {
			t.Errorf("section %d: read_when %q covers %v", i, s.ReadWhen, s.Covers)
		}
	}
	if !im.Sections[1].Weak || im.Sections[0].Weak || im.Sections[2].Weak {
		t.Errorf("weak flags: %+v", im.Sections)
	}
	back, err := Unimport(im.Out)
	if err != nil || string(back) != importOK {
		t.Fatalf("round trip: %v\n%q", err, back)
	}
}

func TestImportRoundTripKeepsOddBytes(t *testing.T) {
	for name, src := range map[string]string{
		"crlf":         strings.ReplaceAll(importOK, "\n", "\r\n"),
		"bom":          "\xef\xbb\xbf" + importOK,
		"no newline":   strings.TrimRight(importOK, "\n"),
		"heading last": "# T\n\nintro here.\n\n## Last",
		"no title":     "intro only.\n\n## A\n\nbody\n",
		"no sections":  "# T\n\njust text\n",
		"field-like":   "# T\n\n## A\nnote: not a field\nbody\n",
	} {
		im, err := Import("x.md", []byte(src), ImportOpts{Sign: "s", Created: "2026-12-15"})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		d, ps := Parse(".trail/spec/x.md", im.Out)
		if es := errorsOf(ps); len(es) != 0 || d.Broken {
			t.Errorf("%s: problems %v", name, es)
		}
		back, err := Unimport(im.Out)
		if err != nil || !bytes.Equal(back, []byte(src)) {
			t.Errorf("%s: round trip %v\n got %q\nwant %q", name, err, back, src)
		}
	}
}

func TestImportSplitsASectionOverTheCapAtItsThirdLevelHeadings(t *testing.T) {
	big := strings.Repeat("word ", 700)
	src := "# T\n\n## Big\n\nIntro line.\n\n### One\n\n" + big + "\n\n### Two\n\n" + big + "\n\n#### Deep\n\ndeep text\n\n## Small\n\n### Kid\n\nkid text\n"
	im := mustImport(t, "big.md", src)
	d, ps := Parse(".trail/spec/big.md", im.Out)
	if es := errorsOf(ps); len(es) != 0 {
		t.Fatalf("problems %v", es)
	}
	var ids []string
	for _, s := range d.Sections {
		ids = append(ids, s.ID)
		if s.Words > SectionWordCap {
			t.Errorf("%s still over the cap: %d", s.ID, s.Words)
		}
	}
	if strings.Join(ids, ",") != "big,one,two,small" || d.Sections[1].Level != 3 {
		t.Fatalf("ids %v", ids)
	}
	back, _ := Unimport(im.Out)
	if string(back) != src {
		t.Fatalf("round trip lost text")
	}
}

func TestImportGivesRepeatedHeadingsExplicitIDs(t *testing.T) {
	src := "# T\n\n## Notes\n\none.\n\n## Notes\n\ntwo.\n\n## Big\n\n### Examples\n\n" + strings.Repeat("w ", 1300) + "\n\n### Examples\n\nagain\n"
	im := mustImport(t, "d.md", src)
	d, ps := Parse(".trail/spec/d.md", im.Out)
	for _, p := range ps {
		if p.Rule != "over_cap" {
			t.Fatalf("problem %v", p)
		}
	}
	seen := map[string]bool{}
	for _, s := range d.Sections {
		if seen[s.ID] {
			t.Errorf("repeated id %q", s.ID)
		}
		seen[s.ID] = true
	}
	if len(d.Sections) != 5 {
		t.Fatalf("sections %d", len(d.Sections))
	}
}

func TestImportDoesNotSplitInsideFencesAndRefusesAnUnclosedOne(t *testing.T) {
	src := "# T\n\n## A\n\n```\n## not a heading\n```\n\ntext\n"
	im := mustImport(t, "f.md", src)
	d, _ := Parse(".trail/spec/f.md", im.Out)
	if len(d.Sections) != 1 {
		t.Fatalf("sections %d", len(d.Sections))
	}
	if _, err := Import("g.md", []byte("# T\n\n## A\n\n```\ntext\n"), ImportOpts{Sign: "s"}); err == nil {
		t.Fatal("an unclosed fence must be refused")
	}
}

func TestImportNeedsASignAndAnID(t *testing.T) {
	if _, err := Import("x.md", []byte("# T\n"), ImportOpts{}); err == nil {
		t.Error("no sign must be refused")
	}
	if _, err := Import("___.md", []byte("# T\n"), ImportOpts{Sign: "s"}); err == nil {
		t.Error("a name with no id characters must be refused")
	}
}

func TestDraftReadWhen(t *testing.T) {
	cases := []struct {
		body string
		want string
		weak bool
	}{
		{"First one. Second one.", "First one", false},
		{"Uses `code` and **bold** here, see [the doc](a.md#b).", "Uses code and bold here, see the doc", false},
		{"```\ncode first\n```\n\nThen prose. More.", "Then prose", false},
		{"> A quote line.\n", "A quote line", false},
		{"1. Numbered step. Next.", "Numbered step", false},
		{"Is it v1.2 or not? Yes.", "Is it v1.2 or not", false},
		{"| a | b |\n|---|---|\n| 1 | 2 |", "", true},
		{"", "", true},
		{strings.Repeat("longword ", 40) + "end.", "", false},
	}
	for _, c := range cases {
		got, weak := draftReadWhen(strings.Split(c.body, "\n"), "Fallback")
		if c.want == "" && !c.weak {
			if len(got) > 160 || len(got) < 20 {
				t.Errorf("long sentence not capped: %d", len(got))
			}
			continue
		}
		if c.weak {
			c.want = "Fallback"
		}
		if got != c.want || weak != c.weak {
			t.Errorf("%q: got %q weak=%v, want %q weak=%v", c.body, got, weak, c.want, c.weak)
		}
	}
}

func TestImportQuotesAFrontMatterValueThatYAMLWouldMisread(t *testing.T) {
	src := "# Billing: a #1 guide\n\nPay now: it is due. Later.\n\n## A\n\nx\n"
	im := mustImport(t, "b.md", src)
	d, ps := Parse(".trail/spec/b.md", im.Out)
	if len(errorsOf(ps)) != 0 || d.Title != "Billing: a #1 guide" || d.ReadWhen != "Pay now: it is due" {
		t.Fatalf("title %q read_when %q problems %v", d.Title, d.ReadWhen, ps)
	}
}

// TestImportTree imports every Markdown file under TRAILS_IMPORT_TREE (read only), parses the result and checks the original comes back byte for byte. It skips when the variable is unset.
func TestImportTree(t *testing.T) {
	root := os.Getenv("TRAILS_IMPORT_TREE")
	if root == "" {
		t.Skip("TRAILS_IMPORT_TREE not set")
	}
	files, sections, weak, over := 0, 0, 0, 0
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		im, err := Import(filepath.Base(p), src, ImportOpts{Sign: "s", Created: "2026-12-15"})
		if err != nil {
			t.Errorf("%s: import: %v", p, err)
			return nil
		}
		d, ps := Parse(".trail/spec/"+im.ID+".md", im.Out)
		for _, pr := range ps {
			switch {
			case pr.Severity == Error:
				t.Errorf("%s: %v", p, pr)
			case pr.Rule == "over_cap":
				over++
			}
		}
		back, err := Unimport(im.Out)
		if err != nil || !bytes.Equal(back, src) {
			t.Errorf("%s: round trip differs (%v)", p, err)
		}
		files++
		sections += len(d.Sections)
		for _, s := range im.Sections {
			if s.Weak {
				weak++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files, %d sections, %d weak read_when, %d still over the cap", files, sections, weak, over)
}
