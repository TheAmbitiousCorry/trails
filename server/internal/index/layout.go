package index

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// knownFiles and knownDirs are the names this version reads or writes directly under .trail/. Anything else is reported, so a file in a misspelt folder is not skipped without a word.
var (
	knownFiles = []string{"id", "map.md", "settings.yml", "index.md", "README.md", ".gitattributes", ".gitignore", ".journal", "exports.jsonl"}
	knownDirs  = []string{"entries", "plans", "roadmap", "decisions", "confirm", "comments", "history", "index"}
)

// scratchName is a dot-prefixed temporary file a writer renames into place (`.<name>.tmp`); it is never a document.
func scratchName(name string) bool {
	return strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp")
}

// layoutProblems lists every file and folder under .trail/ that this version does not know, one warning each, with a hint when the name resembles a known one. Inside the document folders only `<id>.md` files count; the append-only folders are checked where they are read.
func layoutProblems(root string) []doc.Problem {
	base := filepath.Join(root, ".trail")
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []doc.Problem
	warn := func(rel, msg string) {
		out = append(out, doc.Problem{Path: rel, Line: 1, Rule: "unknown_file", Severity: doc.Warning, Msg: msg})
	}
	for _, e := range ents {
		name := e.Name()
		rel := path.Join(".trail", name)
		if scratchName(name) {
			continue
		}
		if e.IsDir() {
			if oneOf(name, knownDirs) {
				if oneOf(name, parsedDirs) {
					out = append(out, docFolderProblems(base, name)...)
				}
				if oneOf(name, logDirs) {
					out = append(out, logFolderProblems(base, name)...)
				}
				continue
			}
			warn(rel, "unknown folder under .trail/, so nothing in it is read"+hint(name, true))
			continue
		}
		if !oneOf(name, knownFiles) {
			warn(rel, "unknown file under .trail/, so it is not read"+hint(name, false))
		}
	}
	return out
}

// docFolderProblems reports what a document folder holds besides `<id>.md` files.
func docFolderProblems(base, dir string) []doc.Problem {
	ents, err := os.ReadDir(filepath.Join(base, dir))
	if err != nil {
		return nil
	}
	var out []doc.Problem
	for _, e := range ents {
		name := e.Name()
		if scratchName(name) {
			continue
		}
		rel := path.Join(".trail", dir, name)
		switch {
		case e.IsDir():
			out = append(out, doc.Problem{Path: rel, Line: 1, Rule: "unknown_file", Severity: doc.Warning, Msg: "a folder inside " + dir + "/ is not read: documents sit directly in " + dir + "/"})
		case !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, "."):
			out = append(out, doc.Problem{Path: rel, Line: 1, Rule: "unknown_file", Severity: doc.Warning, Msg: "not an <id>.md file, so it is not read"})
		}
	}
	return out
}

// logFolderProblems reports what an append-only folder holds besides <kind>/<id>.jsonl files.
func logFolderProblems(base, folder string) []doc.Problem {
	ents, err := os.ReadDir(filepath.Join(base, folder))
	if err != nil {
		return nil
	}
	var out []doc.Problem
	warn := func(rel, msg string) {
		out = append(out, doc.Problem{Path: rel, Line: 1, Rule: "unknown_file", Severity: doc.Warning, Msg: msg})
	}
	for _, e := range ents {
		name := e.Name()
		rel := path.Join(".trail", folder, name)
		if scratchName(name) {
			continue
		}
		if !e.IsDir() {
			warn(rel, "lines sit in "+folder+"/<kind>/<id>.jsonl, one folder per kind ("+strings.Join(doc.UnitKinds, ", ")+"), so this file is not read")
			continue
		}
		if !oneOf(name, doc.UnitKinds) {
			h := ""
			for _, k := range doc.UnitKinds {
				if strings.HasPrefix(strings.ToLower(name), k[:3]) {
					h = ": did you mean " + k + "/?"
				}
			}
			warn(rel, "not a kind ("+strings.Join(doc.UnitKinds, ", ")+"), so nothing in it is read"+h)
			continue
		}
		inner, _ := os.ReadDir(filepath.Join(base, folder, name))
		for _, f := range inner {
			if scratchName(f.Name()) {
				continue
			}
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") || strings.HasPrefix(f.Name(), ".") {
				warn(path.Join(rel, f.Name()), "not an <id>.jsonl file, so it is not read")
			}
		}
	}
	return out
}

func oneOf(s string, set []string) bool {
	for _, x := range set {
		if s == x {
			return true
		}
	}
	return false
}

// hint names the known file or folder a name resembles: the same letters in another case, a plural or singular, another extension, or at most two letters apart.
func hint(name string, dir bool) string {
	if dir && strings.EqualFold(name, "spec") {
		return ": the spec kind was removed, specs are plain Markdown in a folder that settings.yml lists under docs:"
	}
	set := knownFiles
	if dir {
		set = knownDirs
	}
	low := strings.ToLower(name)
	stem := strings.TrimSuffix(low, path.Ext(low))
	for _, k := range set {
		kl := strings.ToLower(k)
		kstem := strings.TrimSuffix(kl, path.Ext(kl))
		switch {
		case low == kl,
			kstem != "" && stem == kstem,
			strings.TrimSuffix(low, "s") == strings.TrimSuffix(kl, "s"),
			strings.TrimSuffix(low, "y")+"ies" == kl,
			len(low) >= 4 && distance(low, kl) <= 2:
			if dir {
				return ": did you mean " + k + "/?"
			}
			return ": did you mean " + k + "?"
		}
	}
	return ""
}

// distance is the Levenshtein distance between two short names.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := prev[j-1]
			if a[i-1] != b[j-1] {
				c++
			}
			cur[j] = min(c, prev[j]+1, cur[j-1]+1)
		}
		prev = cur
	}
	return prev[len(b)]
}
