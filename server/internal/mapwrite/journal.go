package mapwrite

import (
	"encoding/json"
	"fmt"
	"strings"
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

// journalItem is one file of a journaled change. Data is the new bytes, kept exactly (encoding/json writes a []byte as base64, a string would lose bytes that are not UTF-8); nil removes the file.
type journalItem struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
	Data []byte `json:"data,omitempty"`
}

type journal struct {
	Op    string        `json:"op"`
	Items []journalItem `json:"items"`
}

// apply makes every change or none: each file must still be what its Base says. One file is swapped in place; several are written to the journal first and then one by one, so after a crash at any point the next lock finishes them (recover) and the files are the old state or the new one, never a mix.
func (h *held) apply(op string, cs []change) error {
	if len(cs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	for _, c := range cs {
		if seen[c.Path] {
			return fmt.Errorf("%s: %s is changed twice in one change", op, c.Path)
		}
		seen[c.Path] = true
		_, cur, _, err := h.fs.read(c.Path)
		if err != nil {
			return err
		}
		if cur != c.Base {
			return stale(c.Path)
		}
	}
	if err := h.ensureIgnore(); err != nil {
		return err
	}
	if len(cs) == 1 {
		return h.fs.put(cs[0].Path, cs[0].Base, cs[0].Data)
	}
	j := journal{Op: op}
	for _, c := range cs {
		it := journalItem{Path: c.Path, From: c.Base}
		if c.Data != nil {
			it.Data, it.To = c.Data, Hash(c.Data)
		}
		j.Items = append(j.Items, it)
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

// finish carries a journal through: each file already at its new state is left, each still at its old state is written, and one that is neither (somebody edited it after a crash) is left as it is and reported, so their text is not overwritten. Then the journal goes.
func (h *held) finish(j journal, jhash string) error {
	for _, it := range j.Items {
		if (it.Data == nil) != (it.To == "") || it.Data != nil && Hash(it.Data) != it.To {
			return fmt.Errorf("%s: the item for %s does not hash to what it records, so the journal is damaged; nothing is written until it is moved away", h.journalPath(), it.Path)
		}
	}
	var kept []string
	for _, it := range j.Items {
		_, cur, _, err := h.fs.read(it.Path)
		if err != nil {
			return err
		}
		switch cur {
		case it.To:
		case it.From:
			if err := h.fs.put(it.Path, it.From, it.Data); err != nil {
				return err
			}
		default:
			kept = append(kept, it.Path)
		}
		step("item-done:" + it.Path)
	}
	if err := h.fs.put(h.journalPath(), jhash, nil); err != nil {
		return err
	}
	step("journal-removed")
	if len(kept) > 0 {
		return fmt.Errorf("an interrupted %s was finished, but %s changed in the meantime and kept its own text: check those files by hand", j.Op, strings.Join(kept, ", "))
	}
	return nil
}

// recover finishes a change a crash interrupted, then removes the temporary files it may have left. It creates and changes nothing else, so a lock taken only to read leaves a clean checkout clean.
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
			return err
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
