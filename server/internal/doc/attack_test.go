package doc

import (
	"strings"
	"testing"
)

const specHead = "---\nkind: spec\nsign: x\ntitle: T\nread_when: r\n---\n"
const secFields = "\nread_when: r\ncovers: a.go\n\nbody\n"
const entryHead = "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n"

func rules(ps []Problem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Rule)
	}
	return strings.Join(out, ",")
}

func TestByteOrderMarkIsNotAFrontMatterFault(t *testing.T) {
	d, ps := Parse(".trail/spec/t.md", []byte("\xef\xbb\xbf"+specHead+"## A"+secFields))
	if d.Broken || len(ps) != 0 || len(d.Sections) != 1 {
		t.Fatalf("broken=%v problems=%v sections=%d", d.Broken, ps, len(d.Sections))
	}
}
