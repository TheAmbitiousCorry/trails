package hook

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// MaxRefusals is how many times one agent is refused in all.
const MaxRefusals = 3

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// name makes s fit as one path element: itself when it is plain, else a hash of it.
func name(s string) string {
	if s != "" && len(s) <= 80 && !unsafeName.MatchString(s) {
		return s
	}
	sum := sha1.Sum([]byte(s))
	return "h-" + hex.EncodeToString(sum[:8])
}

// gate keeps one agent's refusals: a marker file per document already refused, and numbered slots for the three refusals the agent may get. Every claim is a file created with O_EXCL, so two hooks running at once cannot both refuse the same document, and a hook that cannot write the state refuses nothing.
type gate struct{ dir string }

func newGate(home, project, agent string) (*gate, error) {
	g := &gate{filepath.Join(home, name(project), "hook", name(agent))}
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *gate) claim(file string) bool {
	f, err := os.OpenFile(filepath.Join(g.dir, file), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// take claims the documents not refused to this agent before and, when it won at least one and the agent has a refusal left, one slot. It returns the documents the caller may refuse now; none when the agent has used its three.
func (g *gate) take(docs []string) []string {
	var mine []string
	for _, d := range docs {
		if g.claim("doc-" + name(d)) {
			mine = append(mine, d)
		}
	}
	if len(mine) == 0 {
		return nil
	}
	for n := 1; n <= MaxRefusals; n++ {
		if g.claim(fmt.Sprintf("refusal-%d", n)) {
			return mine
		}
	}
	return nil
}
