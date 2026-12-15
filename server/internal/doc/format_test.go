package doc

import (
	"strings"
	"testing"
)

const newerEntry = `---
kind: summary
sign: arch
title: Widgets
read_when: you touch widgets
owner: corry
anchors:
  - file: src/a.go
  - symbol: Widget.Render
    hash: tree-sitter:abc
links: {requires: [b], blocks: [c]}
---
Body.
`

func TestANewerFormatIsReadWithWarningsAndKeepsUnknownAnchorsUnchecked(t *testing.T) {
	d, ps := ParseAt(".trail/entries/widgets.md", []byte(newerEntry), Format+1)
	for _, p := range ps {
		if p.Severity == Error {
			t.Errorf("a newer format must not be an error here: %v", p)
		}
	}
	rules := map[string]bool{}
	for _, p := range ps {
		rules[p.Rule] = true
	}
	for _, r := range []string{"unknown_key", "unchecked_anchor"} {
		if !rules[r] {
			t.Errorf("no %s warning in %v", r, ps)
		}
	}
	if d.Title != "Widgets" || d.Body != "Body." || len(d.Links["requires"]) != 1 {
		t.Errorf("what this version knows must still be read: %+v", d)
	}
	if len(d.Anchors) != 2 || d.Anchors[1].Type != "symbol" || !d.Anchors[1].Unchecked || d.Anchors[0].Unchecked {
		t.Fatalf("the unknown anchor must stay visible and unchecked: %+v", d.Anchors)
	}
	if d.Anchors[1].Value != "Widget.Render" {
		t.Errorf("unknown anchor value: %q", d.Anchors[1].Value)
	}
}

func TestWithinFormatOneAnUnknownKeyStaysAnError(t *testing.T) {
	_, ps := Parse(".trail/entries/widgets.md", []byte(newerEntry))
	errs := map[string]bool{}
	for _, p := range ps {
		if p.Severity == Error {
			errs[p.Rule] = true
		}
	}
	for _, r := range []string{"unknown_key", "bad_anchor"} {
		if !errs[r] {
			t.Errorf("format 1 must report %s as an error: %v", r, ps)
		}
	}
	if !strings.Contains(newerEntry, "owner:") {
		t.Fatal("fixture")
	}
}

func anchorEntry(anchors string) []byte {
	return []byte("---\nkind: summary\nsign: arch\ntitle: T\nread_when: r\nanchors:\n" + anchors + "---\nb\n")
}

func TestEveryAnchorHashSaysWhatItIs(t *testing.T) {
	cases := map[string]string{
		"  - file: src/a.go\n    hash: sha256:00ff\n":                                              "",
		"  - range: src/a.go:1-2\n    hash: sha256:00ff\n":                                         "",
		"  - dir: src\n    hash: tracked:00ff\n":                                                   "",
		"  - dir: src\n    hash: walk:00ff\n":                                                      "",
		"  - url: https://example.com\n    hash: sha256:00ff\n    fetched: 2026-12-01T00:00:00Z\n": "",
		"  - file: src/a.go\n    hash: 00ff\n":                                                     "bad_anchor",
		"  - file: src/a.go\n    hash: tracked:00ff\n":                                             "bad_anchor",
		"  - dir: src\n    hash: sha256:00ff\n":                                                    "bad_anchor",
		"  - file: src/a.go\n    hash: md5:00ff\n":                                                 "bad_anchor",
	}
	for anchors, rule := range cases {
		_, ps := Parse(".trail/entries/t.md", anchorEntry(anchors))
		got := ""
		for _, p := range ps {
			got += p.Rule
		}
		if got != rule {
			t.Errorf("%q: got %q, want %q", anchors, got, rule)
		}
	}
	d, ps := ParseAt(".trail/entries/t.md", anchorEntry("  - file: src/a.go\n    hash: blake3:00ff\n"), Format+1)
	if len(d.Anchors) != 1 || !d.Anchors[0].Unchecked || len(ps) != 1 || ps[0].Rule != "unchecked_anchor" {
		t.Errorf("a newer format's hash kind is kept unchecked: %+v %v", d.Anchors, ps)
	}
}
