package hook

import (
	"fmt"
	"os"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// EditNoticeMax is the most references one edit note names.
const EditNoticeMax = 5

// filesEdited is the edit hook for a checkout on files: after an agent edits a code file, it names the written rules that name that file, once for each agent and document, so a rule the edit has made stale gets fixed in the same turn. It prints the references and the way to fix each, not the rule text, which the read gate carries. Edits under .trail/ and in the docs folders are not code and name nothing.
func filesEdited(h hookIn, env Env, path string, st index.Settings) string {
	cwd := h.p.field("cwd")
	if cwd == "" {
		cwd = env.Cwd
	}
	if cwd == "" {
		cwd = h.root
	}
	rel := coveredCandidate(h.root, cwd, path, st.Docs)
	if rel == "" {
		return ""
	}
	report(env, h.root, h.project, h.id, "edit", rel, "", nil)
	ix := index.New(h.root).Only(rel)
	if _, err := ix.Refresh(); err != nil {
		return ""
	}
	cands := candidates(ix, []string{rel})
	if len(cands) == 0 || !filepathAbs(env.Home) {
		return ""
	}
	agent := h.p.field("agent_id")
	if agent == "" {
		agent = "session-" + h.p.field("session_id")
	}
	g, err := newGate(env.Home, h.project, agent)
	if err != nil {
		return ""
	}
	var lines, fix, firstRef []string
	for _, c := range cands {
		if !g.claim("edit-" + name(c.doc)) {
			continue
		}
		if len(lines) == EditNoticeMax {
			break
		}
		first := strings.TrimLeft(strings.TrimSpace(strings.SplitN(c.text, "\n", 2)[0]), "# ")
		lines = append(lines, fmt.Sprintf("%s (%s)", c.ref, first))
		firstRef = append(firstRef, c.ref)
		if !strings.Contains(c.ref, "#") && !strings.HasSuffix(c.ref, ".md") {
			fix = append(fix, "write(entry_id: "+c.ref+")")
		}
	}
	if len(lines) == 0 {
		return ""
	}
	note := "Trails: written rules name " + rel + ", which you edited: " + strings.Join(lines, "; ") + ". Print one with `trails read " + doc.ShellQuote(firstRef[0]) + "`. If your edit means one no longer matches the file, fix it in this turn:"
	if len(fix) > 0 {
		note += " update an entry with " + strings.Join(fix, " or ") + " through the MCP;"
	}
	note += " change a section of a plain file by editing that file."
	return env.context("PostToolUse", note)
}

func filepathAbs(p string) bool { return p != "" && p[0] == os.PathSeparator }
