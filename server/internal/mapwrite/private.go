package mapwrite

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// PrivateNotes lists the notes kept on this machine under env.Private, newest first. The index never reads them: they are not the project's map, and only the person who wrote one sees it, here. A file that does not parse is left out.
func PrivateNotes(env Env) ([]*doc.Doc, error) {
	if env.Private == "" {
		return nil, nil
	}
	dir := filepath.Join(env.Private, "entries")
	names, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*doc.Doc
	for _, n := range names {
		if n.IsDir() || !strings.HasSuffix(n.Name(), ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n.Name()))
		if err != nil {
			return nil, err
		}
		if d, _ := doc.Parse(".trail/entries/"+n.Name(), b); d != nil && !d.Broken {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created > out[j].Created
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// PrivatePath is where a private note's file is.
func PrivatePath(env Env, id string) string {
	return filepath.Join(env.Private, "entries", id+".md")
}
