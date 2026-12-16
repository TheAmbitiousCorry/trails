// Package index holds the parsed files of one checkout's .trail/ directory in memory. It is rebuilt from the files: a stat walk finds what changed and only those files are parsed again.
package index

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// parsedDirs are the .trail subdirectories whose files are parsed.
var parsedDirs = []string{"decisions", "entries", "plans", "roadmap"}

type stat struct {
	mtime time.Time
	size  int64
}

type file struct {
	stat     stat
	doc      *doc.Doc
	log      *doc.Log        // an append-only file under confirm/, comments/ or history/
	runs     []doc.ExportRun // exports.jsonl
	isRuns   bool
	problems []doc.Problem
}

// logDirs are the append-only folders, read line by line; git merges them by union.
var logDirs = []string{"confirm", "comments", "history"}

// Index is the in-memory view of one checkout. It is not safe for concurrent use.
type Index struct {
	Root        string // checkout top level
	Settings    Settings
	files       map[string]*file
	settings    []doc.Problem       // problems of .trail/settings.yml, from the last Refresh
	layout      []doc.Problem       // unknown files and folders under .trail/, from the last Refresh
	signs       map[string]bool     // the sign ids map.md lists, nil when it has no "# Signs"
	signTree    map[string]SignStep // each listed sign's parent id and title
	signOrder   []string            // the sign ids in the order map.md lists them
	tags        []Tag               // the tags map.md defines
	signLine    map[string]int      // the map.md line of each listed sign
	mapProblems []doc.Problem
	cache       *view    // links and states across files, dropped when a refresh changes anything
	format      int      // the format the files were parsed at; a change re-reads every file
	only        bool     // see Only
	needles     [][]byte // Only: a file holding one of these may name the path
	dirs        [][]byte // Only: a file with one of these as a whole `dir:` anchor may name it
}

// New returns an empty index for the checkout at root; call Refresh to fill it.
func New(root string) *Index {
	return &Index{Root: root, files: map[string]*file{}}
}

// Only makes the index parse only the files that can name p: an entry or a plain file whose text holds p, or for an entry an ancestor directory of p written as a `dir:` anchor (the key, a colon and a space, then the whole path, bare or quoted, with or without a trailing slash). Every other file is read and set aside unparsed, so a hook that asks about one path does not pay to parse 2,000 entries. Call it before Refresh. LookPath(p) answers the same as on a full index for the entries and for the sections that name p; sections that only name its folder, other documents, problems and everything else are not loaded.
func (ix *Index) Only(p string) *Index {
	p = path.Clean(filepath.ToSlash(p))
	ix.needles = [][]byte{[]byte(p)}
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		ix.dirs = append(ix.dirs, []byte("dir: "+dir), []byte("code:"+dir))
	}
	ix.only = true
	return ix
}

// mayName reports whether src holds p or a `dir:` anchor on one of its ancestors; always true on a full index.
func (ix *Index) mayName(src []byte) bool {
	if !ix.only {
		return true
	}
	for _, n := range ix.needles {
		if bytes.Contains(src, n) {
			return true
		}
	}
	for _, d := range ix.dirs {
		for from := 0; ; {
			i := bytes.Index(src[from:], d)
			if i < 0 {
				break
			}
			end := from + i + len(d)
			from = from + i + 1
			rest := src[end:]
			if len(rest) > 0 && rest[0] == '/' {
				rest = rest[1:]
			}
			if len(rest) == 0 || bytes.IndexByte([]byte("\n\r }, ]"), rest[0]) >= 0 || rest[0] == '"' || rest[0] == '\'' {
				return true
			}
		}
	}
	return false
}

// Refresh stat-walks .trail/ and parses the files that are new or whose mtime or size changed, and forgets deleted ones. It returns how many files it added, changed or dropped.
func (ix *Index) Refresh() (int, error) {
	seen := map[string]bool{}
	changed := 0
	st, sp := LoadSettings(ix.Root)
	ix.Settings, ix.settings = st, sp
	if st.Format != ix.format {
		ix.format = st.Format
		for rel := range ix.files {
			ix.files[rel].stat = stat{} // parsed under another format: read again
		}
	}
	realRoot, err := filepath.EvalSymlinks(ix.Root)
	if err != nil {
		realRoot = ix.Root
	}
	scan := func(dir string) error {
		base := filepath.Join(ix.Root, ".trail", dir)
		ents, err := os.ReadDir(base)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range ents {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
				continue
			}
			rel := path.Join(".trail", dir, name)
			fi, err := e.Info()
			if err != nil {
				continue
			}
			seen[rel] = true
			if bad := unreadable(realRoot, rel, fi); bad != nil {
				ix.files[rel] = &file{problems: []doc.Problem{*bad}}
				continue
			}
			st := stat{fi.ModTime(), fi.Size()}
			if old := ix.files[rel]; old != nil && old.stat == st {
				continue
			}
			changed++
			src, err := os.ReadFile(filepath.Join(ix.Root, filepath.FromSlash(rel)))
			if err != nil {
				if os.IsNotExist(err) { // deleted between the directory listing and the read
					delete(ix.files, rel)
					seen[rel] = false
					continue
				}
				// keep what was parsed before and report; no stat is stored, so the next refresh tries again
				old := ix.files[rel]
				f := &file{problems: []doc.Problem{{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: "cannot read the file: " + err.Error()}}}
				if old != nil {
					f.doc = old.doc
				}
				ix.files[rel] = f
				continue
			}
			if !ix.mayName(src) {
				ix.files[rel] = &file{stat: st}
				continue
			}
			d, ps := doc.ParseAt(rel, src, ix.format)
			if d.Broken {
				if old := ix.files[rel]; old != nil && old.doc != nil {
					kept := *old.doc
					kept.Broken, kept.Raw = true, d.Raw
					d = &kept
				}
			}
			ix.files[rel] = &file{stat: st, doc: d, problems: ps}
		}
		return nil
	}
	for _, d := range parsedDirs {
		if err := scan(d); err != nil {
			return changed, err
		}
	}
	if !ix.only {
		changed += ix.refreshLogs(realRoot, seen)
	}
	if !ix.only {
		ix.layout = layoutProblems(ix.Root)
		ix.signs, ix.signTree, ix.mapProblems, ix.signOrder, ix.tags, ix.signLine = readMap(ix.Root)
	}
	for _, dir := range st.Docs {
		n, err := ix.refreshDocs(dir, realRoot, seen)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	for rel := range ix.files {
		if !seen[rel] {
			delete(ix.files, rel)
			changed++
		}
	}
	if changed > 0 {
		ix.cache = nil
	}
	return changed, nil
}

// Writable says why nothing may be written into this checkout's .trail/, or is nil. A checkout at a newer format than this version is read for what it knows and never written, so a field this version cannot see is never lost.
func (ix *Index) Writable() error {
	if ix.Settings.Format > doc.Format {
		return fmt.Errorf(".trail/ in %s is format %d, newer than this Trails (format %d): it is read for what this version knows and nothing is written; update Trails", ix.Root, ix.Settings.Format, doc.Format)
	}
	return nil
}

// refreshLogs reads the append-only files, .trail/<folder>/<kind>/<id>.jsonl, parsing only those whose mtime or size changed. A hook that asks about one path does not need them, so Only skips them.
func (ix *Index) refreshLogs(realRoot string, seen map[string]bool) int {
	changed := 0
	if fi, err := os.Lstat(filepath.Join(ix.Root, filepath.FromSlash(doc.ExportsPath))); err == nil {
		rel := doc.ExportsPath
		seen[rel] = true
		st := stat{fi.ModTime(), fi.Size()}
		if bad := unreadable(realRoot, rel, fi); bad != nil {
			ix.files[rel] = &file{problems: []doc.Problem{*bad}, isRuns: true}
		} else if old := ix.files[rel]; old == nil || old.stat != st {
			changed++
			src, err := os.ReadFile(filepath.Join(ix.Root, filepath.FromSlash(rel)))
			if err != nil {
				ix.files[rel] = &file{problems: []doc.Problem{{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: err.Error()}}, isRuns: true}
			} else {
				runs, ps := doc.ParseExports(rel, src, ix.format)
				ix.files[rel] = &file{stat: st, runs: runs, problems: ps, isRuns: true}
			}
		}
	}
	for _, folder := range logDirs {
		for _, kind := range doc.UnitKinds {
			dir := filepath.Join(ix.Root, ".trail", folder, kind)
			ents, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range ents {
				name := e.Name()
				if e.IsDir() || !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, ".") {
					continue
				}
				rel := path.Join(".trail", folder, kind, name)
				fi, err := e.Info()
				if err != nil {
					continue
				}
				seen[rel] = true
				if bad := unreadable(realRoot, rel, fi); bad != nil {
					ix.files[rel] = &file{problems: []doc.Problem{*bad}}
					continue
				}
				st := stat{fi.ModTime(), fi.Size()}
				if old := ix.files[rel]; old != nil && old.stat == st {
					continue
				}
				changed++
				src, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					ix.files[rel] = &file{problems: []doc.Problem{{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: "cannot read the file: " + err.Error()}}}
					continue
				}
				lg, ps := doc.ParseLog(rel, src, ix.format)
				ix.files[rel] = &file{stat: st, log: lg, problems: ps}
			}
		}
	}
	return changed
}

// Logs returns every parsed append-only file, by path.
func (ix *Index) Logs() []*doc.Log {
	var out []*doc.Log
	for _, f := range ix.files {
		if f.log != nil {
			out = append(out, f.log)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Trust is what the committed confirmation lines say about d's current text, by the rule in doc.Judge; a plain file has none.
func (ix *Index) Trust(d *doc.Doc) doc.Trust {
	u := doc.UnitOf(d)
	if u.Kind == "" {
		return doc.Trust{}
	}
	v := ix.view()
	return doc.Judge(v.confirms, u.Kind, doc.UnitHash(d), v.exportOK)
}

// AgentOnly is what every reader says of a decision no owner's line confirms.
const AgentOnly = "recorded by an agent, not confirmed by the owner"

// Vouch is AgentOnly for a decision file whose current words, decider and date no user's confirmation line holds, and "" otherwise. Agents' lines alone never clear it: a decision is the owner's, so only the owner's line does. It still shows and still guides agents.
func (ix *Index) Vouch(d *doc.Doc) string {
	if d.Dir != "decisions" || ix.Trust(d).User {
		return ""
	}
	return AgentOnly
}

// maxDocBytes is the largest plain Markdown file read in place; a bigger one is a warning and is left out.
const maxDocBytes = 4 << 20

// skipDir names folders under a docs folder that hold no documents of the checkout.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor"
}

// HasDocs reports whether the docs folder dir (relative to root) holds at least one Markdown file that would be read. It stops at the first.
func HasDocs(root, dir string) bool {
	base := filepath.Join(root, filepath.FromSlash(dir))
	found := false
	filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
		switch {
		case found:
			return filepath.SkipAll
		case err != nil:
			return nil
		case e.IsDir():
			if p != base && skipDir(e.Name()) {
				return filepath.SkipDir
			}
		case strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), "."):
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// refreshDocs walks one docs folder from settings.yml and loads its Markdown files as plain documents, parsing only those whose mtime or size changed. Nothing in the folder is written.
func (ix *Index) refreshDocs(dir, realRoot string, seen map[string]bool) (int, error) {
	changed := 0
	base := filepath.Join(ix.Root, filepath.FromSlash(dir))
	if fi, err := os.Stat(base); err != nil || !fi.IsDir() {
		ix.settings = append(ix.settings, doc.Problem{Path: settingsPath, Line: 1, Rule: "docs_missing", Severity: doc.Warning, Msg: "docs folder " + dir + " does not exist in this checkout"})
		return 0, nil
	}
	err := filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return nil // a folder that cannot be listed is skipped; the rest still loads
		}
		name := e.Name()
		if e.IsDir() {
			if p != base && skipDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			return nil
		}
		relOS, _ := filepath.Rel(ix.Root, p)
		rel := filepath.ToSlash(relOS)
		fi, err := e.Info()
		if err != nil {
			return nil
		}
		seen[rel] = true
		if bad := unreadable(realRoot, rel, fi); bad != nil {
			ix.files[rel] = &file{problems: []doc.Problem{*bad}}
			return nil
		}
		st := stat{fi.ModTime(), fi.Size()}
		if old := ix.files[rel]; old != nil && old.stat == st {
			return nil
		}
		changed++
		if fi.Size() > maxDocBytes {
			ix.files[rel] = &file{stat: st, problems: []doc.Problem{{Path: rel, Line: 1, Rule: "too_large", Severity: doc.Warning, Msg: "file is over 4 MB, so it is not read"}}}
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				delete(ix.files, rel)
				seen[rel] = false
				return nil
			}
			ix.files[rel] = &file{problems: []doc.Problem{{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: "cannot read the file: " + err.Error()}}}
			return nil
		}
		if !ix.mayName(src) {
			ix.files[rel] = &file{stat: st}
			return nil
		}
		d, ps := doc.Split(rel, src)
		ix.files[rel] = &file{stat: st, doc: d, problems: ps}
		return nil
	})
	return changed, err
}

// unreadable returns the problem for a directory entry that must not be opened: not a regular file (a pipe or socket would block the read), or a symlink that leads outside the checkout. A symlink to a regular file inside the checkout is read.
func unreadable(realRoot, rel string, fi os.FileInfo) *doc.Problem {
	full := filepath.Join(realRoot, filepath.FromSlash(rel))
	mode := fi.Mode()
	if mode&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(full)
		if err != nil {
			return &doc.Problem{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: "symbolic link that leads nowhere: " + err.Error()}
		}
		if r, err := filepath.Rel(realRoot, target); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return &doc.Problem{Path: rel, Line: 1, Rule: "outside_repo", Severity: doc.Error, Msg: "symbolic link leads outside the repo: a map file must live in the repo"}
		}
		ti, err := os.Stat(target)
		if err != nil {
			return &doc.Problem{Path: rel, Line: 1, Rule: "unreadable", Severity: doc.Error, Msg: err.Error()}
		}
		mode = ti.Mode()
	}
	if !mode.IsRegular() {
		return &doc.Problem{Path: rel, Line: 1, Rule: "not_regular", Severity: doc.Warning, Msg: "not a regular file, so it is not read"}
	}
	return nil
}

// Docs returns every loaded document, each by id.
func (ix *Index) Docs() []*doc.Doc {
	var out []*doc.Doc
	for _, f := range ix.files {
		if f.doc != nil {
			out = append(out, f.doc)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Problems returns every problem in every file, plus the references that point at no entry, sorted by path and line.
func (ix *Index) Problems() []doc.Problem {
	out := append(append(append([]doc.Problem(nil), ix.settings...), ix.layout...), ix.mapProblems...)
	out = append(out, indexProblems(ix.Root)...)
	if !ix.only {
		out = append(out, ix.staleIndexProblems()...)
	}
	entries := map[string]bool{}
	for _, f := range ix.files {
		out = append(out, f.problems...)
		if f.doc != nil && f.doc.Dir == "entries" {
			entries[f.doc.ID] = true
		}
	}
	for _, f := range ix.files {
		d := f.doc
		if d == nil || d.Dir != "entries" {
			continue
		}
		for rel, ids := range d.Links {
			for _, id := range ids {
				if !entries[id] {
					out = append(out, doc.Problem{Path: d.Path, Line: d.LinkLine, Rule: "dangling_ref", Severity: doc.Error,
						Msg: fmt.Sprintf("%s link names %q, which is not an entry on this checkout", rel, id)})
				}
			}
		}
	}
	out = append(out, ix.crossProblems()...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// Resolve finds a document, and a section of it, by reference: the path of a plain file in a docs folder (`docs/context/core/drive.md`, with or without `./`, `.md` or the checkout's absolute prefix, and with or without `spec:`), an entry id (`id` or `entry:id`), or `plan:id`, `roadmap:id`, `decision:id`; each optionally followed by `#section`. A bare id is an entry, never a plan.
func (ix *Index) Resolve(ref string) (*doc.Doc, *doc.Section, error) {
	name, sec, hasSec := strings.Cut(ref, "#")
	kind := "entry"
	if k, rest, ok := strings.Cut(name, ":"); ok && (k == "plan" || k == "roadmap" || k == "decision" || k == "entry" || k == "spec") {
		kind, name = k, rest
	} else if filepath.IsAbs(name) {
		if rel, err := filepath.Rel(ix.Root, name); err == nil && !strings.HasPrefix(rel, "..") {
			name = filepath.ToSlash(rel)
		}
	}
	name = path.Clean(strings.TrimPrefix(name, "./"))
	v := ix.view()
	var found *doc.Doc
	switch kind {
	case "plan", "roadmap", "decision":
		found = v.byKey[kind+":"+name]
	default:
		if d := v.byKey["entry:"+name]; d != nil && d.Dir == "entries" && kind == "entry" {
			found = d
		}
		if found == nil && kind != "entry" || found == nil && strings.Contains(name, "/") {
			found = v.plain[name]
			if found == nil {
				found = v.plain[name+".md"]
			}
		}
	}
	if found == nil {
		return nil, nil, fmt.Errorf("no document %q on this checkout: `trails look` lists them, `trails search <words>` finds a section", ref)
	}
	if !hasSec {
		return found, nil, nil
	}
	s := found.Section(sec)
	if s == nil {
		return found, nil, fmt.Errorf("%s has no section %q: sections are %s", found.Ref(), sec, sectionIDs(found))
	}
	return found, s, nil
}

func sectionIDs(d *doc.Doc) string {
	var ids []string
	for _, s := range d.Sections {
		ids = append(ids, s.ID)
	}
	return strings.Join(ids, ", ")
}

// SectionHit is a section of a plain file that mentions a path.
type SectionHit struct {
	Doc     *doc.Doc
	Section *doc.Section
	Via     string // what the section names: the file itself, or its folder (with a trailing slash)
}

// Hits are the sections and entries that name a path.
type Hits struct {
	Sections  []SectionHit // sections that name the file first, then those that name only its folder
	Entries   []*doc.Doc
	Plans     []*doc.Doc // plans whose changes name the file or its folder: live, waiting, finished, replaced, each with State
	Decisions []*doc.Doc // decisions whose changes name it: live first
}

// LookPath returns the sections of the plain files that mention p, or the folder it is in, and the entries with a file, range or dir anchor on it. p is relative to the checkout root; a directory is looked up as itself. Only a mention counts, with a path boundary on both sides: `src/a.go` is not named by `src/a.gone`, `lib/src/a.go` or `src/a.go.bak`, and a folder is not named by a path inside it.
func (ix *Index) LookPath(p string) Hits {
	p = path.Clean(filepath.ToSlash(p))
	isDir := false
	if fi, err := os.Stat(filepath.Join(ix.Root, filepath.FromSlash(p))); err == nil && fi.IsDir() {
		isDir = true
	}
	parent := ""
	if !isDir {
		if parent = path.Dir(p); parent == "." {
			parent = ""
		}
	}
	var h Hits
	h.Plans, h.Decisions = ix.planHits(p)
	var folder []SectionHit
	for _, d := range ix.Docs() {
		if typed(d) {
			continue
		}
		if d.Dir == "docs" {
			for i := range d.Sections {
				s := &d.Sections[i]
				switch {
				case mentionsPath(s.Text, p, isDir):
					via := p
					if isDir {
						via += "/"
					}
					h.Sections = append(h.Sections, SectionHit{d, s, via})
				case parent != "" && mentionsPath(s.Text, parent, true):
					folder = append(folder, SectionHit{d, s, parent + "/"})
				}
			}
			continue
		}
		if AnchoredOn(d, p) {
			h.Entries = append(h.Entries, d)
		}
	}
	h.Sections = append(h.Sections, folder...)
	return h
}

// AnchoredOn reports whether d has a file or range anchor on p, or a dir anchor on p or a folder above it. p is clean and relative to the checkout root.
func AnchoredOn(d *doc.Doc, p string) bool {
	for _, a := range d.Anchors {
		switch a.Type {
		case "file", "range":
			if path.Clean(a.Path) == p {
				return true
			}
		case "dir":
			if p == path.Clean(a.Path) || strings.HasPrefix(p, path.Clean(a.Path)+"/") {
				return true
			}
		}
	}
	return false
}

func pathByte(c byte) bool {
	return c == '_' || c == '-' || c == '.' || c == '/' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func alnumByte(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// mentionsPath reports whether text names the file or directory p as a whole path. A directory counts when written with or without a trailing slash; a one-segment directory such as `src` only with the slash, since the bare word is not a path.
func mentionsPath(text, p string, dir bool) bool {
	if p == "" || p == "." {
		return false
	}
	multi := strings.Contains(p, "/")
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], p)
		if i < 0 {
			return false
		}
		i += from
		from = i + 1
		if i > 0 {
			b := text[i-1]
			if b == '/' && i >= 2 && text[i-2] == '.' && (i == 2 || !pathByte(text[i-3])) {
				// "./src/a.go": a relative path written out
			} else if pathByte(b) {
				continue
			}
		}
		end := i + len(p)
		if end == len(text) {
			if !dir || multi {
				return true
			}
			continue
		}
		c := text[end]
		after := byte(0)
		if end+1 < len(text) {
			after = text[end+1]
		}
		switch {
		case dir && c == '/':
			if after == 0 || !pathByte(after) || after == '/' {
				return true
			}
		case dir && !multi:
			continue // "src" written without its slash is a word
		case c == '.':
			if after == 0 || !alnumByte(after) {
				return true
			}
		case !pathByte(c):
			return true
		}
	}
	return false
}
