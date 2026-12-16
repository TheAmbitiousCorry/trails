package index

import (
	"fmt"
	"strings"
	"testing"
)

func entryFile(kind, sign, title string) string {
	return "---\nkind: " + kind + "\nsign: " + sign + "\ntitle: " + title + "\nread_when: r\n---\nText.\n"
}

// A merge of two branches that each stayed within the cap can leave a sign over it; check warns at the sign's line in map.md. Dormant and superseded entries are off signs and a lone summary is no edge, as in the database.
func TestCheckWarnsOfASignOverTheFanOutCap(t *testing.T) {
	files := map[string]string{
		".trail/id":           "p\n",
		".trail/settings.yml": "fan_out_cap: 3\n",
		".trail/map.md":       "# Signs\n\n- Billing\n  - Invoices\n- Search\n",
	}
	kinds := []string{"decision", "procedure", "example"}
	for i, k := range kinds {
		files[fmt.Sprintf(".trail/entries/b%d.md", i)] = entryFile(k, "billing", fmt.Sprintf("B %d", i))
	}
	files[".trail/entries/s1.md"] = entryFile("summary", "search", "S one")
	files[".trail/entries/s2.md"] = "---\nkind: reference\nsign: search\ntitle: Gone\nread_when: r\ndormant: true\n---\nText.\n"
	files[".trail/entries/s3.md"] = entryFile("procedure", "search", "S three")
	files[".trail/entries/s4.md"] = "---\nkind: example\nsign: search\ntitle: New\nread_when: r\nlinks: {supersedes: [s5]}\n---\nText.\n"
	files[".trail/entries/s5.md"] = entryFile("decision", "search", "Old")
	root := gitRepo(t, files)
	ix := load(t, root)
	var got []string
	for _, p := range ix.Problems() {
		if p.Rule == "fan_out" {
			got = append(got, fmt.Sprintf("%s:%d %s", p.Path, p.Line, p.Msg))
		}
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], ".trail/map.md:3 sign billing has 4 edges and the cap is 3") {
		t.Fatalf("fan_out problems = %q, want one for billing (Invoices and three kinds) at line 3", got)
	}
	if n := ix.Tree().Edges("search"); n != 2 {
		t.Errorf("search edges = %d, want 2: a lone summary, a dormant and a superseded entry are no edges", n)
	}
	if ix.FanOutCap() != 3 || ix.Settings.Number("duplicate_threshold", 0.8) != 0.8 {
		t.Errorf("settings: cap %d, duplicate %v", ix.FanOutCap(), ix.Settings.Number("duplicate_threshold", 0.8))
	}
}

// The numeric settings are numbers of 0 or more; anything else is bad_setting at its line.
func TestANegativeOrNonNumericSettingIsBad(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".trail/id":           "p\n",
		".trail/settings.yml": "fan_out_cap: -1\nduplicate_threshold: high\ncap_summary_words: 250\n",
	})
	ix := load(t, root)
	bad := map[int]bool{}
	for _, p := range ix.Problems() {
		if p.Rule == "bad_setting" {
			bad[p.Line] = true
		}
	}
	if !bad[1] || !bad[2] || bad[3] || len(bad) != 2 {
		t.Errorf("bad_setting at lines %v, want 1 and 2", bad)
	}
	if ix.FanOutCap() != DefaultFanOutCap || ix.Settings.Number("cap_summary_words", 300) != 250 {
		t.Errorf("cap %d, summary words %v", ix.FanOutCap(), ix.Settings.Number("cap_summary_words", 300))
	}
}

// A sign's decisions, with every other kind of document, are one edge, "documents"; a decision that a later one supersedes is off the sign.
func TestDocumentsAreOneEdgeOfTheirSign(t *testing.T) {
	dec := func(title, extra string) string {
		return "---\nkind: decision\nsign: billing\ntitle: " + title + "\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\nwords: w\n" + extra + "---\n"
	}
	root := gitRepo(t, map[string]string{
		".trail/id": "p\n", ".trail/settings.yml": "fan_out_cap: 3\n", ".trail/map.md": "# Signs\n\n- Billing\n",
		".trail/entries/a.md":     entryFile("procedure", "billing", "A"),
		".trail/entries/b.md":     entryFile("example", "billing", "B"),
		".trail/decisions/d1.md":  dec("D one", ""),
		".trail/decisions/d2.md":  dec("D two", ""),
		".trail/decisions/old.md": dec("Old", ""),
		".trail/decisions/new.md": dec("New", "supersedes: [decision:old]\n"),
	})
	ix := load(t, root)
	if n := ix.Tree().Edges("billing"); n != 3 {
		t.Fatalf("billing edges = %d, want 3: procedure, example and one documents edge however many decisions", n)
	}
	for _, p := range ix.Problems() {
		if p.Rule == "fan_out" {
			t.Fatalf("%s", p)
		}
	}
}
