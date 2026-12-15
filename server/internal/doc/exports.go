package doc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
)

// ExportsPath is the record of every export run: one line per run listing a sum of each confirmation line it wrote.
const ExportsPath = ".trail/exports.jsonl"

// ExportRun is one line of exports.jsonl.
type ExportRun struct {
	Run   string   `json:"run"`
	Lines []string `json:"lines"`
	Line  int      `json:"-"`
}

// LineSum names one confirmation line by its content: the first 16 hex characters of the sha256 of the line as MarshalLine writes it. It depends on nothing but the line, so it is the same after a rebase, a squash or a shallow clone.
func LineSum(c Confirm) string {
	b, _ := MarshalLine(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// ExportRecord is the exports.jsonl line for one run and the confirmation lines it wrote.
func ExportRecord(run string, lines []Confirm) ([]byte, error) {
	sums := make([]string, 0, len(lines))
	for _, l := range lines {
		sums = append(sums, LineSum(l))
	}
	sort.Strings(sums)
	return MarshalLine(ExportRun{Run: run, Lines: sums})
}

// ParseExports reads exports.jsonl. A line that does not parse is bad_line, conflict markers are conflict, and the other runs still count.
func ParseExports(rel string, src []byte, format int) ([]ExportRun, []Problem) {
	p := &parser{d: &Doc{Path: rel}}
	if format > Format {
		p.newer = format
	}
	var out []ExportRun
	for i, raw := range bytes.Split(src, []byte("\n")) {
		n := i + 1
		line := strings.TrimRight(string(raw), " \t\r")
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "<<<<<<<") || line == "=======" || strings.HasPrefix(line, ">>>>>>>"):
			p.add(n, "conflict", Error, "git conflict marker: keep the lines of both sides and delete the markers (this file merges by union)")
			continue
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &keys); err != nil {
			p.add(n, "bad_line", Error, "line is not one JSON object: %v", err)
			continue
		}
		for k := range keys {
			if k != "run" && k != "lines" {
				p.unknown(n, "bad_line", "unknown field %s", k)
			}
		}
		var r ExportRun
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Run == "" {
			p.add(n, "bad_line", Error, "an export record is {\"run\": <time>, \"lines\": [<sum>, ...]}")
			continue
		}
		r.Line = n
		out = append(out, r)
	}
	return out, p.ps
}

// ExportOK accepts a confirmation line the export wrote only when exports.jsonl lists it under its run: a line added later by hand, or copied to another unit, is not in the record. Whoever edits exports.jsonl as well can forge one; that edit shows in the diff of a file only the export writes.
func ExportOK(runs []ExportRun) func(Confirm) bool {
	listed := map[string]bool{}
	for _, r := range runs {
		for _, s := range r.Lines {
			listed[r.Run+" "+s] = true
		}
	}
	return func(c Confirm) bool { return listed[c.Export+" "+LineSum(c)] }
}
