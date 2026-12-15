package store

import (
	"os"
	"path/filepath"
	"strings"
)

// movedName is the marker under <home>/<id>/ that says the project's map has moved to .trail/ files on this machine.
const movedName = "store"

// MovedPath is where the marker for project id lives under home.
func MovedPath(home, id string) string { return filepath.Join(home, id, movedName) }

// Moved reports whether the project's map has moved to files, and since when: the time of the export that moved it, "" when the marker does not say. A checkout whose settings do not say `store: files` is then a branch from before the move.
func Moved(home, id string) (since string, ok bool) {
	b, err := os.ReadFile(MovedPath(home, id))
	if err != nil {
		return "", false
	}
	lines := strings.Split(string(b), "\n")
	if strings.TrimSpace(lines[0]) != "files" {
		return "", false
	}
	for _, l := range lines[1:] {
		if v, found := strings.CutPrefix(strings.TrimSpace(l), "since "); found {
			return strings.TrimSpace(v), true
		}
	}
	return "", true
}

// MarkMoved writes the marker, replacing one that is there, through a temporary file and a rename so a reader never sees half of it. It never touches the database.
func MarkMoved(home, id, since string) error {
	dir := filepath.Join(home, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	text := "files\n"
	if since != "" {
		text += "since " + since + "\n"
	}
	tmp := filepath.Join(dir, "."+movedName+".tmp")
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, MovedPath(home, id))
}
