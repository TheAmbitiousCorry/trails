package gitx

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// Uncommitted counts the files under rel (a path inside top) that git shows as changed or new, ignored files left out; 0 when git cannot say. The orient notice and the browser's header both print it, so they agree.
func Uncommitted(top, rel string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, ok, err := Out(ctx, top, "status", "--porcelain", "-uall", "--", rel)
	if err != nil || !ok {
		return 0
	}
	return len(Lines(out))
}

// Branch is the branch top has checked out, or "detached at <short sha>", or "" when git cannot say.
func Branch(ctx context.Context, top string) string {
	if out, ok, _ := Run(ctx, top, []int{1}, "symbolic-ref", "--short", "-q", "HEAD"); ok && out != "" {
		return out
	}
	if out, ok, _ := Out(ctx, top, "rev-parse", "--short", "HEAD"); ok && out != "" {
		return "detached at " + out
	}
	return ""
}

// Busy names the operation a checkout is in the middle of (rebase, merge, cherry-pick or revert), "" when none is. Files written then would be mixed into a half-made result, so the browser refuses to write.
func Busy(top string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, s := range []struct{ name, op string }{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}} {
		out, ok, _ := Out(ctx, top, "rev-parse", "--git-path", s.name)
		if !ok || out == "" {
			continue
		}
		if !filepath.IsAbs(out) {
			out = filepath.Join(top, out)
		}
		if _, err := os.Stat(out); err == nil {
			return s.op
		}
	}
	return ""
}
