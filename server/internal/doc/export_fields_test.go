package doc

import (
	"strings"
	"testing"
)

func parseEntry(t *testing.T, front string) (*Doc, []Problem) {
	t.Helper()
	return Parse(".trail/entries/x.md", []byte("---\n"+front+"---\nbody\n"))
}

func TestDecisionEntryNeedsDecidedFields(t *testing.T) {
	d, ps := parseEntry(t, "kind: decision\nsign: root\ntitle: T\nread_when: R\ndecided_by: someone\ndecided_at: 2026-10-27\n")
	if len(ps) != 0 || d.Kind != "decision" || d.DecidedBy != "someone" {
		t.Fatalf("decision entry: %v %+v", ps, d)
	}
	_, ps = parseEntry(t, "kind: decision\nsign: root\ntitle: T\nread_when: R\n")
	got := strings.Join(problemLines(ps), ",")
	if got != "missing_key 1,missing_key 1" {
		t.Fatalf("want missing decided_by and decided_at, got %s", got)
	}
}

func TestCreatedTakesADateOrAUTCTimestamp(t *testing.T) {
	for _, ok := range []string{"2026-10-27", "2026-10-27T19:02:22Z", "2026-10-27T19:02:22.366318424Z"} {
		d, ps := parseEntry(t, "kind: summary\nsign: root\ntitle: T\nread_when: R\ncreated: "+ok+"\n")
		if len(ps) != 0 || d.Created != ok {
			t.Fatalf("created %s: %v %q", ok, ps, d.Created)
		}
	}
	for _, bad := range []string{"yesterday", "2026-10-27T19:02:22+02:00", "2026-13-01"} {
		_, ps := parseEntry(t, "kind: summary\nsign: root\ntitle: T\nread_when: R\ncreated: "+bad+"\n")
		if len(ps) != 1 || ps[0].Rule != "bad_value" {
			t.Fatalf("created %s: %v", bad, ps)
		}
	}
}

func TestDistinctReasonIsRead(t *testing.T) {
	d, ps := parseEntry(t, "kind: summary\nsign: root\ntitle: T\nread_when: R\ndistinct_reason: covers the other half\n")
	if len(ps) != 0 || d.DistinctReason != "covers the other half" {
		t.Fatalf("distinct_reason: %v %q", ps, d.DistinctReason)
	}
}

func TestProducedByIsAnAnchor(t *testing.T) {
	d, ps := parseEntry(t, "kind: render\nsign: root\ntitle: T\nread_when: R\nanchors:\n  - produced_by: {cmd: make docs, head: abc1234}\n")
	if len(ps) != 0 || len(d.Anchors) != 1 {
		t.Fatalf("produced_by: %v %+v", ps, d.Anchors)
	}
	a := d.Anchors[0]
	if a.Type != "produced_by" || a.Value != "make docs" || a.Hash != "abc1234" {
		t.Fatalf("anchor %+v", a)
	}
	_, ps = parseEntry(t, "kind: render\nsign: root\ntitle: T\nread_when: R\nanchors:\n  - produced_by: {cmd: make docs}\n")
	if len(ps) != 1 || ps[0].Rule != "bad_anchor" {
		t.Fatalf("produced_by with no head: %v", ps)
	}
	_, ps = parseEntry(t, "kind: summary\nsign: root\ntitle: T\nread_when: R\nanchors:\n  - produced_by: {cmd: make docs, head: abc1234}\n")
	if len(ps) != 1 || ps[0].Rule != "bad_anchor" {
		t.Fatalf("produced_by on a summary: %v", ps)
	}
}

func TestTextHashIgnoresTrailingSpaceAndBlankRuns(t *testing.T) {
	a := TextHash("Title", "when", "", "one  \n\n\n\ntwo\n")
	b := TextHash("Title", "when", "", "one\n\ntwo")
	if a != b || !strings.HasPrefix(a, "sha256:") || len(a) != len("sha256:")+64 {
		t.Fatalf("hashes %s %s", a, b)
	}
	if a == TextHash("Title", "when", "", "one\n\nthree") || a == TextHash("Title2", "when", "", "one\n\ntwo") || a == TextHash("Title", "when2", "", "one\n\ntwo") {
		t.Fatal("a change of text must change the hash")
	}
}
