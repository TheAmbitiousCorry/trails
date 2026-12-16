package mapwrite

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// journal is where a change of several files is written before any of them, so a crash half way is finished, not left half done.
func (h *held) journalPath() string { return h.fs.sub + "/.journal" }

// gitignorePath keeps the journal and temporary files out of every commit.
const gitignorePath = ".trail/.gitignore"

// ignoreLines are what .trail/.gitignore must hold.
var ignoreLines = []string{".journal", ".*.tmp"}

// change is one file of a change: Base is its hash as the caller read it ("" for a file that must not exist), Data what it becomes (nil to remove it).
type change struct {
	Path string
	Base string
	Data []byte
}

// journalItem is one file of a journaled change. Data and Old are the new and the old bytes, kept exactly (encoding/json writes a []byte as base64, a string would lose bytes that are not UTF-8); nil Data removes the file, nil Old means it did not exist.
type journalItem struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
	Data []byte `json:"data,omitempty"`
	Old  []byte `json:"old,omitempty"`
}

type journal struct {
	Op    string        `json:"op"`
	Items []journalItem `json:"items"`
	// Reindex is set when the checkout keeps an index: it is regenerated from the documents before the journal goes, so a crash leaves it current with whichever state the documents end in
	Reindex bool `json:"reindex,omitempty"`
}

// apply makes every change or none: each file must still be what its Base says. One file is swapped in place; several are written to the journal first and then one by one, so after a crash at any point the next lock finishes them (recover) and the files are the old state or the new one, never a mix.
func (h *held) apply(op string, cs []change) error {
	if len(cs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	j := journal{Op: op}
	for _, c := range cs {
		if seen[c.Path] {
			return fmt.Errorf("%s: %s is changed twice in one change", op, c.Path)
		}
		seen[c.Path] = true
		old, cur, exists, err := h.fs.read(c.Path)
		if err != nil {
			return err
		}
		if cur != c.Base {
			return stale(c.Path)
		}
		it := journalItem{Path: c.Path, From: c.Base, Data: c.Data}
		if c.Data != nil {
			it.To = Hash(c.Data)
		}
		if exists {
			it.Old = old
		}
		j.Items = append(j.Items, it)
	}
	if err := h.ensureIgnore(); err != nil {
		return err
	}
	j.Reindex = op != "index" && h.hasIndex()
	if len(cs) == 1 && !j.Reindex {
		return h.fs.put(cs[0].Path, cs[0].Base, cs[0].Data)
	}
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := h.fs.put(h.journalPath(), "", b); err != nil {
		return err
	}
	step("journal-written")
	return h.finish(j, Hash(b))
}

// hasIndex reports whether the checkout keeps a generated index, which only trails init starts.
func (h *held) hasIndex() bool {
	if h.fs.sub != ".trail" {
		return false
	}
	_, _, exists, _ := h.fs.read(".trail/index.md")
	return exists
}

// reindex brings .trail/index.md and .trail/index/ up to date with the documents as one change of its own, returning the files it wrote or removed; nothing when the checkout has no index.md. trails sync uses it after a hand edit or a merge.
func (h *held) reindex() ([]string, error) {
	cs, err := h.indexChanges()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, c := range cs {
		files = append(files, c.Path)
	}
	return files, h.apply("index", cs)
}

// indexChanges are the changes that bring the index up to date with the documents on disk (index.IndexChanges).
func (h *held) indexChanges() ([]change, error) {
	if !h.hasIndex() {
		return nil, nil
	}
	ix, err := h.index()
	if err != nil {
		return nil, err
	}
	write, remove := index.IndexChanges(ix)
	var cs []change
	for _, f := range write {
		_, cur, _, err := h.fs.read(f.Path)
		if err != nil {
			return nil, err
		}
		cs = append(cs, change{Path: f.Path, Base: cur, Data: []byte(f.Text)})
	}
	for _, rel := range remove {
		_, cur, _, err := h.fs.read(rel)
		if err != nil {
			return nil, err
		}
		cs = append(cs, change{Path: rel, Base: cur})
	}
	return cs, nil
}

// finish carries a journal through. When every file is at its old state or its new one, each old one is written, so the change lands whole. When one is neither (somebody edited it after a crash, or while the change was being made), or an edit lands while it is written, the change is undone instead: each file already at its new state gets its old bytes back, the edited file keeps its edit, and the result is a stale_edit refusal naming it. Either way the journal goes, so nothing is left for the next call.
func (h *held) finish(j journal, jhash string) error {
	for _, it := range j.Items {
		if (it.Data == nil) != (it.To == "") || it.Data != nil && Hash(it.Data) != it.To || (it.Old == nil) != (it.From == "") || it.Old != nil && Hash(it.Old) != it.From {
			return fmt.Errorf("%s: the item for %s does not hash to what it records, so the journal is damaged; nothing is written until it is moved away", h.journalPath(), it.Path)
		}
	}
	edited := ""
	for _, it := range j.Items {
		_, cur, _, err := h.fs.read(it.Path)
		if err != nil {
			return err
		}
		if cur != it.From && cur != it.To {
			edited = it.Path
			break
		}
	}
	if edited == "" {
		for _, it := range j.Items {
			_, cur, _, err := h.fs.read(it.Path)
			if err != nil {
				return err
			}
			if cur != it.From && cur != it.To {
				edited = it.Path
				break
			}
			if cur != it.To {
				if err := h.fs.put(it.Path, it.From, it.Data); err != nil {
					var r *trail.Refusal
					if !errors.As(err, &r) {
						return err
					}
					edited = it.Path
					break
				}
			}
			step("item-done:" + it.Path)
		}
	}
	var kept []string
	if edited != "" {
		for _, it := range j.Items {
			_, cur, _, err := h.fs.read(it.Path)
			if err != nil {
				return err
			}
			if cur == it.To && cur != it.From {
				if err := h.fs.put(it.Path, it.To, it.Old); err != nil {
					var r *trail.Refusal
					if !errors.As(err, &r) {
						return err
					}
					kept = append(kept, it.Path)
				}
			}
			step("item-undone:" + it.Path)
		}
	}
	if j.Reindex {
		// derived from the documents, so regenerating it again after a crash here gives the same bytes; a file someone edits meanwhile is left for check to report
		cs, err := h.indexChanges()
		if err != nil {
			return err
		}
		for _, c := range cs {
			if err := h.fs.put(c.Path, c.Base, c.Data); err != nil {
				var r *trail.Refusal
				if !errors.As(err, &r) {
					return err
				}
			}
			step("reindexed:" + c.Path)
		}
	}
	if err := h.fs.put(h.journalPath(), jhash, nil); err != nil {
		return err
	}
	step("journal-removed")
	if edited == "" {
		return nil
	}
	fix := fmt.Sprintf("%s changed while this %s was being made (by hand or another tool) and keeps that text; the %s was undone, so read again and make it again", edited, j.Op, j.Op)
	if len(kept) > 0 {
		fix += fmt.Sprintf("; %s also changed after the %s wrote it and keeps that text, so check it", strings.Join(kept, ", "), j.Op)
	}
	return &trail.Refusal{Rule: "stale_edit", Fix: fix}
}

// recover finishes or undoes a change a crash interrupted, then removes the temporary files it may have left. It creates and changes nothing else, so a lock taken only to read leaves a clean checkout clean.
func (h *held) recover() error {
	b, jhash, exists, err := h.fs.read(h.journalPath())
	if err != nil {
		return err
	}
	if exists {
		var j journal
		if err := json.Unmarshal(b, &j); err != nil {
			return fmt.Errorf("%s does not parse (%v): it is the record of an interrupted change; nothing is written until it is moved away", h.journalPath(), err)
		}
		h.report.Finished = j.Op
		if err := h.finish(j, jhash); err != nil {
			var r *trail.Refusal
			if !errors.As(err, &r) {
				return err
			}
			h.report.Undone = r.Fix // nobody waits on an interrupted change: trails sync prints this
		}
	}
	n, err := h.fs.sweepTmp()
	if err != nil {
		return err
	}
	h.report.Swept = n
	return nil
}

// ensureIgnore adds the lines .trail/.gitignore lacks, leaving every other line as it is.
func (h *held) ensureIgnore() error {
	if h.fs.sub != ".trail" {
		return nil
	}
	b, base, _, err := h.fs.read(gitignorePath)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	text := string(b)
	added := false
	for _, l := range ignoreLines {
		if !have[l] {
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			text += l + "\n"
			added = true
		}
	}
	if !added {
		return nil
	}
	return h.fs.put(gitignorePath, base, []byte(text))
}
