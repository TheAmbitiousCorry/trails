package anchor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/TheAmbitiousCorry/trails/internal/gitx"
)

// Read is the bytes of a file under the checker's repository: the working tree, or with Ref the blob at that ref.
func (c Checker) Read(ctx context.Context, rel string) ([]byte, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("path %q is not inside the repository", rel)
	}
	return c.read(ctx, rel)
}

// TrackedFiles are the regular files git tracks under dir, relative to dir and sorted; an error when the folder is gone.
func (c Checker) TrackedFiles(ctx context.Context, dir string) ([]string, error) {
	return c.trackedFiles(ctx, dir)
}

// GitID is the git object a file or range anchor's file, or a dir anchor's folder, is in this repository now: blob:<sha> for the working tree's bytes (written to the object database when git does not hold them yet, so a later reader can fetch them), tree:<sha> for a folder whose tracked files are all as HEAD has them. ok is false for any other anchor, for a path git cannot name, and for a folder with uncommitted changes, which has no tree to name.
func (c Checker) GitID(ctx context.Context, a Anchor) (id string, ok bool) {
	if c.Ref != "" || !filepath.IsLocal(a.PathOrURL) {
		return "", false
	}
	rel := filepath.ToSlash(filepath.Clean(a.PathOrURL))
	switch a.Type {
	case "file", "range":
		fi, err := os.Lstat(filepath.Join(c.Repo, filepath.FromSlash(rel)))
		if err != nil || !fi.Mode().IsRegular() {
			return "", false
		}
		out, ok, _ := gitx.Out(ctx, c.Repo, "hash-object", "-w", "--", rel)
		return "blob:" + out, ok && out != ""
	case "dir":
		if out, ok, _ := gitx.Out(ctx, c.Repo, "status", "--porcelain", "--untracked-files=no", "--", rel); !ok || out != "" {
			return "", false
		}
		out, ok, _ := gitx.Out(ctx, c.Repo, "rev-parse", "--verify", "--quiet", "HEAD:"+rel)
		return "tree:" + out, ok && out != ""
	}
	return "", false
}
