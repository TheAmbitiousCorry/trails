package mcp

import (
	"context"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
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

// filesEnv is where a files-mode change goes: the session's trusted checkout (the primary when it has none) and this machine's private folder beside the project's database.
func filesEnv(ctx context.Context, p *project.Project) mapwrite.Env {
	top := view.From(ctx).Checkout
	if top == "" {
		top = p.Repo()
	}
	return mapwrite.Env{Top: top, Private: filepath.Join(filepath.Dir(p.Store.Path), "private"), Fetcher: p.Checker().Fetcher}
}

// writeFiles is write for a checkout whose map is its own .trail/ files.
func writeFiles(ctx context.Context, p *project.Project, in writeIn) (*sdk.CallToolResult, writeOut, error) {
	req := mapwrite.WriteRequest{Actor: in.SessionID, Sign: in.ParentSignID, Kind: in.Kind, Title: in.Title, ReadWhen: in.ReadWhen, Body: in.Body,
		Tags: in.Tags, Requires: in.Requires, SeeAlso: in.SeeAlso, DecidedBy: in.DecidedBy, DecidedAt: in.DecidedAt, EntryID: strings.TrimSpace(in.EntryID),
		Base: in.Base, Resolution: in.Resolution, DistinctReason: in.DistinctReason, Private: in.Private}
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
	if res.Conflict != nil {
		trail.SetTarget(ctx, res.EntryID)
	}
	if res.Refusal != nil {
		return nil, writeOut{}, res.Refusal
	}
	if !res.Merged {
		trail.SetTarget(ctx, res.EntryID)
	}
	out := writeOut{EntryID: res.EntryID, Tier: res.Tier, Merged: res.Merged, Base: res.Base, Private: res.Private, Store: noteFiles}
	out.Lines = countLines(out)
	return nil, out, nil
}
