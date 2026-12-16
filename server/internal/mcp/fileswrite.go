package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// withheld replaces a logged target that looks like a credential: the event row is written before the handler refuses the call, so the value must not reach it.
const withheld = "(withheld: looks like a secret)"

func safeTarget(s string) string {
	if mapwrite.HasSecret(s) {
		return withheld
	}
	return s
}

// shownText is what a whole read of a unit from files records in shown_json: the hash of the words served.
func shownText(d *doc.Doc) []string { return []string{"text:" + doc.UnitHash(d)} }

// filesEnv is where a files-mode change goes: the session's trusted checkout (the primary when it has none) and this machine's private folder beside the project's database.
func filesEnv(ctx context.Context, p *project.Project) mapwrite.Env {
	top := view.From(ctx).Checkout
	if top == "" {
		top = p.Repo()
	}
	return mapwrite.Env{Top: top, Private: filepath.Join(filepath.Dir(p.Store.Path), "private"), Fetcher: p.Checker().Fetcher}
}

// eventSession answers the engine's questions about a session from the events table of this machine.
type eventSession struct {
	db *sql.DB
	id string
}

func (s eventSession) ID() string { return s.id }

func unitTarget(u doc.Unit) string {
	if u.Kind == "entry" {
		return u.ID
	}
	return u.String()
}

func (s eventSession) Peers(ctx context.Context) ([]string, error) {
	return trail.Peers(ctx, s.db, s.id)
}

// Wrote counts any write by this session or a session of its runtime that left a file with its words, an accepted write or the conflict copy a refused verified write leaves: one that targeted the unit's id, or one whose words (recorded as text:<hash> in shown_json) are the unit's words now, under whatever id trails mv or a conflict copy gave them.
func (s eventSession) Wrote(ctx context.Context, u doc.Unit, text string) (bool, error) {
	peers, err := s.Peers(ctx)
	if err != nil {
		return false, err
	}
	b, _ := json.Marshal(peers)
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id IN (SELECT value FROM json_each(?)) AND tool = 'write' AND result IN ('ok', 'refused:verified')
		AND (target = ? OR instr(shown_json, ?) > 0)`, string(b), unitTarget(u), `"text:`+text+`"`).Scan(&n)
	return n > 0, err
}

// ReadFull is a completed full read of the whole unit while its words hashed to text.
func (s eventSession) ReadFull(ctx context.Context, u doc.Unit, text string) (bool, error) {
	floor, err := trail.ReadFloor(ctx, s.db, s.id)
	if err != nil {
		return false, err
	}
	after, args := "", []any{s.id, unitTarget(u), `"text:` + text + `"`}
	if floor != "" {
		after, args = " AND "+trail.AtKey("at")+" > ?", append(args, floor)
	}
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND tool = 'read' AND depth = 'full' AND result = 'ok' AND target = ? AND instr(shown_json, ?) > 0`+after, args...).Scan(&n)
	return n > 0, err
}

// writeFiles is write for a checkout whose map is its own .trail/ files.
func writeFiles(ctx context.Context, p *project.Project, in writeIn) (*sdk.CallToolResult, writeOut, error) {
	req := mapwrite.WriteRequest{Actor: in.SessionID, Sign: in.ParentSignID, Kind: in.Kind, Title: in.Title, ReadWhen: in.ReadWhen, Body: in.Body,
		Tags: in.Tags, Requires: in.Requires, SeeAlso: in.SeeAlso, DecidedBy: in.DecidedBy, DecidedAt: in.DecidedAt, EntryID: strings.TrimSpace(in.EntryID),
		Base: in.Base, Resolution: in.Resolution, DistinctReason: in.DistinctReason, Private: in.Private}
	// a note is named private:<id> wherever it is served, so that is also how an update names it
	if id, ok := strings.CutPrefix(req.EntryID, doc.PrivatePrefix); ok {
		req.EntryID, req.Private = id, true
	}
	if in.Anchors != nil {
		req.Anchors = []anchor.Anchor{}
	}
	for _, a := range in.Anchors {
		req.Anchors = append(req.Anchors, a.toAnchor())
	}
	res, err := mapwrite.Write(ctx, filesEnv(ctx, p), req)
	if err != nil {
		return nil, writeOut{}, err
	}
	if res.Private && res.EntryID != "" {
		res.EntryID = doc.PrivatePrefix + res.EntryID
	}
	if res.Conflict != nil || !res.Merged && res.Refusal == nil {
		trail.SetTarget(ctx, res.EntryID)
	}
	if res.Text != "" {
		trail.SetShown(ctx, []string{"text:" + res.Text})
	}
	if res.Refusal != nil {
		return nil, writeOut{}, res.Refusal
	}
	out := writeOut{EntryID: res.EntryID, Tier: res.Tier, Merged: res.Merged, Base: res.Base, Private: res.Private, Corrected: res.Corrected, Retired: res.Retired, Store: noteFiles}
	out.Lines = countLines(out)
	return nil, out, nil
}

// confirmFiles is confirm for a checkout whose map is its own .trail/ files: a line in .trail/confirm/, or with retract a line withdrawing this session's own.
func confirmFiles(ctx context.Context, p *project.Project, in confirmIn) (*sdk.CallToolResult, confirmOut, error) {
	res, err := mapwrite.Confirm(ctx, filesEnv(ctx, p), eventSession{db: p.DB(), id: in.SessionID}, strings.TrimSpace(in.EntryID), in.Retract)
	if err != nil {
		return nil, confirmOut{}, err
	}
	trail.SetTarget(ctx, res.ID)
	need := res.StillNeeded
	out := confirmOut{EntryID: res.ID, Tier: res.Tier, ConfirmedBy: res.ConfirmedBy, PreviousTier: res.Previous, StillNeeded: &need, Store: noteFiles}
	out.Lines = countLines(out)
	return nil, out, nil
}

// writeSignFiles is write_sign for a checkout whose map is .trail/ files: a bullet in its map.md, and the moved entries' sign lines.
func writeSignFiles(ctx context.Context, p *project.Project, in writeSignIn) (*sdk.CallToolResult, writeSignOut, error) {
	c, err := mapwrite.WriteSign(ctx, filesEnv(ctx, p), mapwrite.SignRequest{Parent: in.ParentSignID, Title: in.Title, Move: in.Move})
	if err != nil {
		return nil, writeSignOut{}, err
	}
	trail.SetTarget(ctx, c.ID)
	out := writeSignOut{SignID: c.ID, Title: c.Title, Moved: c.Moved, Store: noteFiles}
	out.Lines = countLines(out)
	return nil, out, nil
}

// planStepFiles is plan_step for a checkout whose map is its own .trail/ files: one tick on one task line of a plan.
func planStepFiles(ctx context.Context, p *project.Project, in planStepIn) (*sdk.CallToolResult, planStepOut, error) {
	done := in.Done == nil || *in.Done
	res, err := mapwrite.PlanStep(ctx, filesEnv(ctx, p), mapwrite.StepRequest{Plan: in.PlanID, Step: in.Step, Done: done, Base: in.Base})
	if err != nil {
		return nil, planStepOut{}, err
	}
	out := planStepOut{PlanID: res.Plan, Step: res.Step, Done: res.Done, Changed: res.Changed, Base: res.Base, StepsDone: res.DoneCount, StepsTotal: res.Total,
		Next: res.Next, Status: res.Status, Store: noteFiles}
	out.Lines = countLines(out)
	return nil, out, nil
}
