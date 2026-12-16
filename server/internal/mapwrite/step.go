package mapwrite

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// StepRequest is one tick of a plan's step. Plan is plan:<id> or the bare id; Step is the step's id (doc.Step.ID); Base is the plan file's hash as read (doc.Doc.Hash), required.
type StepRequest struct {
	Plan, Step string
	Done       bool
	Base       string
}

// StepResult is the plan after the tick. Changed is false when the step already was as asked. Next is the first step still open, "" when none is.
type StepResult struct {
	Plan, Step string
	Done       bool   // the step's state now
	Changed    bool
	Base       string // the plan file's hash now, for the next call
	DoneCount  int
	Total      int
	Next       string
	Status     string
}

// PlanStep ticks or clears one task line of a plan and changes nothing else in the file. Like an entry update it needs the file's hash as the caller read it, so a tick made on a plan that changed since is refused stale_edit; a tick does not change the plan's unit hash (doc.UnitHash clears every tick), so confirmations keep holding.
func PlanStep(ctx context.Context, env Env, req StepRequest) (StepResult, error) {
	ref := strings.TrimSpace(req.Plan)
	if !strings.Contains(ref, ":") {
		ref = "plan:" + ref
	}
	id := strings.TrimSpace(req.Step)
	h, err := lock(env.Top)
	if err != nil {
		return StepResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return StepResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return StepResult{}, refusal("newer_format", "%v", err)
	}
	d, sec, err := ix.Resolve(ref)
	if err != nil || d == nil || sec != nil || d.Dir != "plans" {
		return StepResult{}, refusal("unknown_entry", "%s names no plan in this checkout; plan ids come from search, look or a read of plan:<id>", ref)
	}
	if d.Broken {
		return StepResult{}, refusal("unknown_entry", "%s does not parse, so its steps cannot be told apart: run trails check, fix the file", ref)
	}
	raw, cur, exists, err := h.fs.read(d.Path)
	if err != nil {
		return StepResult{}, err
	}
	if !exists {
		return StepResult{}, refusal("unknown_entry", "%s is gone from this checkout", ref)
	}
	if cur != d.Hash {
		if _, err := ix.Refresh(); err != nil {
			return StepResult{}, err
		}
		if d, _, err = ix.Resolve(ref); err != nil || d == nil || d.Hash != cur {
			return StepResult{}, refusal("stale_edit", "%s changed while it was being ticked; read it again", ref)
		}
	}
	if req.Base == "" || req.Base != cur {
		return StepResult{}, refusal("stale_edit", "%s is not the file this call was based on: read plan %s at depth full again and pass the base that read returned", ref, d.ID)
	}
	var hit []doc.Step
	for _, st := range d.Steps {
		if st.ID() == id && id != "" {
			hit = append(hit, st)
		}
	}
	switch len(hit) {
	case 0:
		ids := make([]string, len(d.Steps))
		for i, st := range d.Steps {
			ids[i] = st.ID()
		}
		return StepResult{}, refusal("unknown_step", "%s has no step with the id %q; its steps are: %s", ref, id, strings.Join(ids, ", "))
	case 1:
	default:
		return StepResult{}, refusal("unknown_step", "%s has two steps with the id %q, on lines %d and %d: reword one in the file, then tick", ref, id, hit[0].Line, hit[1].Line)
	}
	st := hit[0]
	res := StepResult{Plan: d.Ref(), Step: id, Done: req.Done, Base: cur, Total: len(d.Steps), Status: ix.State(d)}
	next := raw
	if st.Done != req.Done {
		lines := strings.SplitAfter(string(raw), "\n")
		if st.Line < 1 || st.Line > len(lines) {
			return StepResult{}, refusal("stale_edit", "%s changed while it was being ticked; read it again", ref)
		}
		l := lines[st.Line-1]
		if len(l) < 5 || l[:3] != "- [" || !strings.Contains(" xX", l[3:4]) || l[4] != ']' {
			return StepResult{}, refusal("stale_edit", "%s line %d is not the task line it was; read it again", ref, st.Line)
		}
		mark := " "
		if req.Done {
			mark = "x"
		}
		lines[st.Line-1] = l[:3] + mark + l[4:]
		next = []byte(strings.Join(lines, ""))
		if nd, err := parseClean(d.Path, next); err != nil || doc.UnitHash(nd) != doc.UnitHash(d) {
			return StepResult{}, fmt.Errorf("%s: ticking %q would change more than the tick; nothing was written", d.Path, id)
		}
		if err := h.apply("plan_step", []change{{Path: d.Path, Base: cur, Data: next}}); err != nil {
			var r *trail.Refusal
			if errors.As(err, &r) {
				return StepResult{}, r
			}
			return StepResult{}, err
		}
		res.Changed, res.Base = true, Hash(next)
		if _, err := ix.Refresh(); err != nil {
			return StepResult{}, err
		}
		if nd, _, err := ix.Resolve(ref); err == nil && nd != nil {
			d = nd
		}
	}
	for _, s := range d.Steps {
		if s.Done {
			res.DoneCount++
		} else if res.Next == "" {
			res.Next = s.Text
		}
	}
	return res, nil
}
