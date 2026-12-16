package project

import (
	"context"

	"github.com/TheAmbitiousCorry/trails/internal/gitx"
)

// Bound returns the project's own path for claimed when it is one of the checkouts bound to the project, the primary first. Unlike a session's claim (Registry.Place), it never attaches a worktree git lists but nobody bound: the browser's selector offers what is bound and nothing else.
func (p *Project) Bound(claimed string) (string, bool) {
	if claimed == "" {
		return "", false
	}
	want := realPath(claimed)
	for _, b := range p.Paths() {
		if realPath(b) == want {
			return b, true
		}
	}
	return "", false
}

// CheckoutInfo is one bound checkout as the browser lists it.
type CheckoutInfo struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Primary bool   `json:"primary"`
	// Store is where this checkout's map lives: "files", "moved" (a branch from before the export) or "" for the database.
	Store string `json:"store"`
}

// Checkouts lists every bound checkout with its branch and where its map lives, the primary first.
func (p *Project) Checkouts(ctx context.Context) []CheckoutInfo {
	var out []CheckoutInfo
	for i, path := range p.Paths() {
		out = append(out, CheckoutInfo{Path: path, Branch: gitx.Branch(ctx, path), Primary: i == 0, Store: p.StoreOf(path)})
	}
	return out
}
