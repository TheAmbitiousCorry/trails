package mapwrite

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// A person's approval of a private note is refused with the rule private, the same as an agent's confirm; nothing is written.
func TestApprovingAPrivateNoteIsRefused(t *testing.T) {
	top, env := newRepo(t)
	req := searchProcedure()
	req.Private = true
	res := create(t, env, req)
	before := gitStatus(t, top)
	_, err := ApproveAs(context.Background(), env, "ana", doc.PrivatePrefix+res.EntryID, res.Text)
	var ref *trail.Refusal
	if !errors.As(err, &ref) || ref.Rule != "private" {
		t.Fatalf("approval = %v, want private", err)
	}
	if got := gitStatus(t, top); len(got) != len(before) {
		t.Errorf("status moved: %q to %q", before, got)
	}
}

// The notes are served under private:<id>; the index, index.md and the checkout's files never hold one.
func TestServedNotesAreNamedPrivateAndTheIndexNeverHoldsThem(t *testing.T) {
	top, env := newRepo(t)
	req := searchProcedure()
	req.Private = true
	res := create(t, env, req)
	notes, err := ServedNotes(env)
	if err != nil || len(notes) != 1 || notes[0].ID != "private:"+res.EntryID || !doc.IsPrivate(notes[0]) {
		t.Fatalf("served %v %v", notes, err)
	}
	ix := loadIndex(t, top)
	if d, _, err := ix.Resolve("private:" + res.EntryID); err == nil && d != nil {
		t.Errorf("the index resolves %s", d.ID)
	}
	for _, d := range ix.Docs() {
		if strings.Contains(d.Raw, req.Title) {
			t.Errorf("the index holds %s", d.Path)
		}
	}
	for _, f := range index.Generate(ix) {
		if strings.Contains(f.Text, req.Title) || strings.Contains(f.Text, "private:") {
			t.Errorf("%s lists the private note", f.Path)
		}
	}
	if ps := ix.Problems(); len(ps) > 0 {
		t.Errorf("problems %v", ps)
	}
}
