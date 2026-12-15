package doc

import "testing"

func TestHeadingLevelThreeWithReadWhenOpensASection(t *testing.T) {
	src := specHead + "## Parent\nread_when: parent\ncovers:\n\nintro\n\n" +
		"### Child\nread_when: child\ncovers: a.go\n\nchild body\n\n#### Deeper\n\nstill child\n\n" +
		"### Plain\n\nbody heading, no fields\n\n" +
		"## Next\nread_when: next\ncovers:\n\nx\n"
	d, ps := Parse(".trail/spec/t.md", []byte(src))
	if len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	var ids []string
	for _, s := range d.Sections {
		ids = append(ids, s.ID)
	}
	if len(ids) != 3 || ids[0] != "parent" || ids[1] != "child" || ids[2] != "next" {
		t.Fatalf("ids %v", ids)
	}
	if got := d.Sections[0].Body; got != "intro" {
		t.Errorf("parent body %q", got)
	}
	c := d.Sections[1]
	if c.Level != 3 || c.Heading != "Child" || c.Covers[0] != "a.go" || c.Words != 12 {
		t.Errorf("child %+v", c)
	}
	if d.Sections[0].Level != 2 {
		t.Errorf("parent level %d", d.Sections[0].Level)
	}
}

func TestThreeLevelSectionsStillRebuildByteForByte(t *testing.T) {
	src := specHead + "# T\n\n## A\nread_when: a\ncovers:\n\nx\n### B\nread_when: b\ncovers:\n\ny\n"
	d, _ := Parse(".trail/spec/t.md", []byte(src))
	got := d.Head
	for _, s := range d.Sections {
		got += s.Raw
	}
	if got != src {
		t.Fatalf("rebuilt %q", got)
	}
}

func TestHeadingLevelThreeInAFenceOpensNothing(t *testing.T) {
	src := specHead + "## A\nread_when: a\ncovers:\n\n```\n### B\nread_when: b\n```\n"
	d, _ := Parse(".trail/spec/t.md", []byte(src))
	if len(d.Sections) != 1 {
		t.Fatalf("sections %d", len(d.Sections))
	}
}
