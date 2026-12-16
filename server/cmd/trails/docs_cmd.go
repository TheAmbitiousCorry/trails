package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// findRepo returns the checkout top level: --repo, else the nearest parent of the working directory holding .trail/id.
func findRepo(repo string) (string, error) {
	if repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		repo = wd
		for {
			// a directory with .trail/ but no id is not a repo: the user's home holds one of its own
			if fi, err := os.Stat(filepath.Join(repo, ".trail", "id")); err == nil && fi.Mode().IsRegular() {
				break
			}
			parent := filepath.Dir(repo)
			if parent == repo {
				return "", fmt.Errorf("no .trail/id in %s or any parent: run from inside a Trails repo or pass --repo", wd)
			}
			repo = parent
		}
	}
	return filepath.Abs(repo)
}

// openIndex finds the checkout and loads its files. It never contacts a server.
func openIndex(repo string, stderr io.Writer) (*index.Index, error) {
	repo, err := findRepo(repo)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(filepath.Join(repo, ".trail")); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("no .trail/ directory in %s", repo)
	}
	ix := index.New(repo)
	if _, err := ix.Refresh(); err != nil {
		return nil, err
	}
	return ix, nil
}

// docFlags parses --repo and any extra flags registered by setup, wherever they stand among the arguments, and returns the repo and the positional arguments. Go's flag package stops at the first positional, so the rest is parsed again.
func docFlags(name string, args []string, stderr io.Writer, setup func(*flag.FlagSet)) (string, []string, bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "checkout top level (default: the nearest parent holding .trail/id)")
	if setup != nil {
		setup(fs)
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return "", nil, false
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return *repo, pos, true
}

// writePaged prints text, one page of it when it is long, and ends a page with how many parts there are and the command for the next. cmd is the command that prints part n, given n.
func writePaged(stdout io.Writer, text string, part int, cmd func(n int) string) error {
	pages := doc.Pages(text, doc.PageBytes)
	if len(pages) == 1 && part <= 1 {
		_, err := io.WriteString(stdout, text)
		return err
	}
	if part < 1 || part > len(pages) {
		if len(pages) == 1 {
			return fmt.Errorf("this is 1 part, not part %d", part)
		}
		return fmt.Errorf("there are %d parts, not part %d", len(pages), part)
	}
	body := pages[part-1]
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	foot := fmt.Sprintf("--- part %d of %d (last part)\n", part, len(pages))
	if part < len(pages) {
		foot = fmt.Sprintf("--- part %d of %d. next: %s\n", part, len(pages), cmd(part+1))
	}
	_, err := io.WriteString(stdout, body+foot)
	return err
}

// repoArg is the --repo flag as the user gave it, to repeat in a command printed for the next step.
func repoArg(repo string) string {
	if repo == "" {
		return ""
	}
	return " --repo " + doc.ShellQuote(repo)
}

// runCheck prints every problem in .trail/ and exits 1 when any is an error.
func runCheck(args []string, stdout, stderr io.Writer) int {
	repo, _, ok := docFlags("check", args, stderr, nil)
	if !ok {
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails check:", err)
		return 2
	}
	errs, warns := 0, 0
	ps := ix.Problems()
	r := filesview.New(ix, anchor.Checker{Repo: ix.Root}, "")
	for _, d := range ix.Docs() {
		if found := r.Drift(context.Background(), d); len(found) > 0 {
			why := make([]string, len(found))
			for i, f := range found {
				why[i] = f.Why
			}
			ps = append(ps, doc.Problem{Path: d.Path, Line: 1, Rule: "drift", Severity: doc.Warning, Msg: strings.Join(why, "; ")})
		}
	}
	for _, p := range ps {
		fmt.Fprintln(stdout, p)
		if p.Severity == doc.Error {
			errs++
		} else {
			warns++
		}
	}
	fmt.Fprintf(stdout, "%d files, %d errors, %d warnings\n", len(ix.Docs()), errs, warns)
	entries, verified := 0, 0
	for _, d := range ix.Docs() {
		if d.Dir == "entries" {
			entries++
			if ix.Trust(d).Verified {
				verified++
			}
		}
	}
	if entries > 0 {
		fmt.Fprintf(stdout, "%d of %d entries verified by their confirmation lines\n", verified, entries)
	}
	if errs > 0 {
		return 1
	}
	return 0
}

func ref(d *doc.Doc) string { return d.Ref() }

// outlineBudget is the most bytes the default outline of one spec prints.
const outlineBudget = 4000

// clip shortens s to about n bytes at a word edge, marking the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	if i := strings.LastIndex(s, " "); i > n/2 {
		s = s[:i]
	}
	return strings.TrimRight(s, " ,;:.") + "..."
}

// group is a `##` section and the `###` sections that follow it.
type group struct {
	top  int
	kids []int
}

func groupSections(secs []doc.Section) []group {
	var gs []group
	for i, s := range secs {
		if s.Level == 3 && len(gs) > 0 && secs[gs[len(gs)-1].top].Level == 2 {
			gs[len(gs)-1].kids = append(gs[len(gs)-1].kids, i)
			continue
		}
		gs = append(gs, group{top: i})
	}
	return gs
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

// outlineLine is one line for a section: its ref, heading, words, and how to open its subsections when it has some.
func outlineLine(d *doc.Doc, secs []doc.Section, g group, full bool) string {
	s := secs[g.top]
	ref := d.Ref() + "#" + s.ID
	more := ""
	if len(g.kids) > 0 {
		w := 0
		for _, k := range g.kids {
			w += secs[k].Words
		}
		more = fmt.Sprintf(", +%d subsections, %s", len(g.kids), plural(w, "word"))
		if full {
			more += ": trails outline " + doc.ShellQuote(ref)
		}
	}
	// the heading is the id, spelled out: only a heading that does not slug to its id (a repeat, a symbol) is printed
	heading := ""
	if doc.Slug(s.Heading) != s.ID {
		heading = "  " + s.Heading
	}
	return fmt.Sprintf("  #%s%s  (%s%s)\n", s.ID, heading, plural(s.Words, "word"), more)
}

// fitOutline prints head, then one line per group; the exact command to open a group's subsections is on each parent line when that fits under outlineBudget, else one sentence in the head says how a +N line opens; when even the bare lines are too many it cuts the list and says how to see the rest.
func fitOutline(stdout io.Writer, head string, groups []group, line func(g group, full bool) string, allCmd string) {
	hasKids := false
	for _, g := range groups {
		hasKids = hasKids || len(g.kids) > 0
	}
	for _, full := range []bool{true, false} {
		h := head
		if !full && hasKids {
			h += "  +N subsections: open them with trails outline <ref of the line>\n"
		}
		var b strings.Builder
		b.WriteString(h)
		for _, g := range groups {
			b.WriteString(line(g, full))
		}
		if b.Len() <= outlineBudget {
			io.WriteString(stdout, b.String())
			return
		}
	}
	var b strings.Builder
	b.WriteString(head)
	if hasKids {
		b.WriteString("  +N subsections: open them with trails outline <ref of the line>\n")
	}
	for i, g := range groups {
		l := line(g, false)
		if b.Len()+len(l)+len(allCmd)+40 > outlineBudget {
			fmt.Fprintf(&b, "  ... %d more sections: %s\n", len(groups)-i, allCmd)
			break
		}
		b.WriteString(l)
	}
	io.WriteString(stdout, b.String())
}

// runOutline prints a document's sections, one line each and at most about 4 KB, with `###` sections folded under their `##` parent. A ref with #section lists that section's own subsections; --all prints every section in full, in parts.
func runOutline(args []string, stdout, stderr io.Writer) int {
	var all *bool
	var part *int
	repo, rest, ok := docFlags("outline", args, stderr, func(fs *flag.FlagSet) {
		all = fs.Bool("all", false, "print every section with its read_when and covers, in parts, with nothing folded")
		part = fs.Int("part", 1, "with --all, which part to print")
	})
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: trails outline [--repo R] <file | entry-id | file#heading> [--all [--part N]]")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails outline:", err)
		return 2
	}
	d, sec, err := ix.Resolve(rest[0])
	if err != nil {
		fmt.Fprintln(stderr, "trails outline:", err)
		return 1
	}
	head := fmt.Sprintf("%s: %s\n", ref(d), d.Title)
	if len(d.Sections) > 0 {
		head += fmt.Sprintf("  a section is %s#<id>, open it with trails read\n", ref(d))
	}
	if d.ReadWhen != "" {
		head += fmt.Sprintf("  read_when: %s\n", clip(d.ReadWhen, 300))
	}
	if typedDoc(d) {
		head += typedHead(ix, d)
	} else if d.Dir == "docs" {
		for _, l := range relLines(ix, d, false) {
			head += "  " + l + "\n"
		}
	}
	if d.Broken {
		head += "  (this file does not parse now; this is its last good version, see trails check)\n"
	}
	if sec != nil {
		return outlineSection(stdout, d, sec, head)
	}
	if *all {
		var b strings.Builder
		b.WriteString(head)
		for _, s := range d.Sections {
			fmt.Fprintf(&b, "  %s#%s  %s  (line %d, %s)\n", d.Ref(), s.ID, s.Heading, s.Line, plural(s.Words, "word"))
		}
		if err := writePaged(stdout, b.String(), *part, func(n int) string {
			return fmt.Sprintf("trails outline%s %s --all --part %d", repoArg(repo), doc.ShellQuote(rest[0]), n)
		}); err != nil {
			fmt.Fprintln(stderr, "trails outline:", err)
			return 1
		}
		return 0
	}
	gs := groupSections(d.Sections)
	if len(gs) < len(d.Sections) {
		head += fmt.Sprintf("  %d sections, %d of them subsections folded under the others\n", len(d.Sections), len(d.Sections)-len(gs))
	}
	fitOutline(stdout, head, gs, func(g group, full bool) string { return outlineLine(d, d.Sections, g, full) },
		fmt.Sprintf("trails outline%s %s --all", repoArg(repo), doc.ShellQuote(rest[0])))
	return 0
}

// outlineSection prints one section in full, how many parts it has, and its subsections one line each.
func outlineSection(stdout io.Writer, d *doc.Doc, sec *doc.Section, head string) int {
	var b strings.Builder
	b.WriteString(head)
	ref := d.Ref() + "#" + sec.ID
	parts := len(doc.Pages(sec.Full, doc.PageBytes))
	fmt.Fprintf(&b, "  %s  %s  (line %d, %s, %s): trails read %s\n", ref, sec.Heading, sec.Line, plural(sec.Words, "word"), plural(parts, "part"), doc.ShellQuote(ref))
	var kids []group
	if sec.Level == 2 {
		in := false
		for i, s := range d.Sections {
			if s.ID == sec.ID {
				in = true
				continue
			}
			if in && s.Level == 3 {
				kids = append(kids, group{top: i})
			} else if in {
				break
			}
		}
	}
	if len(kids) == 0 {
		io.WriteString(stdout, b.String())
		return 0
	}
	fmt.Fprintf(&b, "  %d subsections:\n", len(kids))
	fitOutline(stdout, b.String(), kids, func(g group, full bool) string { return outlineLine(d, d.Sections, g, full) }, "trails outline "+doc.ShellQuote(d.Ref())+" --all")
	return 0
}

// runRead prints one section, or one whole file, in parts of at most doc.PageBytes.
func runRead(args []string, stdout, stderr io.Writer) int {
	var part *int
	var session *string
	repo, rest, ok := docFlags("read", args, stderr, func(fs *flag.FlagSet) {
		part = fs.Int("part", 1, "which part of a long section or file to print")
		session = fs.String("session", "", "the runtime_session_id the session-start hook printed, so the server counts this read for that session (default: $TRAILS_RUNTIME_SESSION_ID)")
	})
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: trails read [--repo R] <file | entry-id | file#heading> [--part N] [--session ID]")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 2
	}
	d, s, err := ix.Resolve(rest[0])
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 1
	}
	text := ""
	if v := ix.Vouch(d); v != "" {
		text = "--- " + d.Ref() + ": " + v + "\n"
	}
	if s != nil {
		text += s.Full + "\n"
		if s.Cut > 0 {
			text += fmt.Sprintf("\n--- %s are not included because the section is long: trails outline %s\n", plural(s.Cut, "subsection"), doc.ShellQuote(d.Ref()+"#"+s.ID))
		}
	} else {
		b, err := os.ReadFile(filepath.Join(ix.Root, filepath.FromSlash(d.Path)))
		if err != nil {
			fmt.Fprintln(stderr, "trails read:", err)
			return 1
		}
		text += string(b)
		if typedDoc(d) {
			if ls := relLines(ix, d, true); len(ls) > 0 {
				if !strings.HasSuffix(text, "\n") {
					text += "\n"
				}
				text += "\n--- links from other files, not written here:\n" + strings.Join(ls, "\n") + "\n"
			}
		}
	}
	err = writePaged(stdout, text, *part, func(n int) string {
		return fmt.Sprintf("trails read%s %s --part %d", repoArg(repo), doc.ShellQuote(rest[0]), n)
	})
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 1
	}
	if len(doc.Pages(text, doc.PageBytes)) == 1 {
		reportRead(ix.Root, d.Ref(), *session, stderr)
	}
	return 0
}

// reportRead tells the server this read happened, so a read at the shell clears the read gate of the session it names (`--session`, else $TRAILS_RUNTIME_SESSION_ID); with no session named nothing is sent. A server that is down gets the event through the pending file. Nothing here changes the read's result.
func reportRead(root, ref, session string, stderr io.Writer) {
	if session == "" {
		session = os.Getenv("TRAILS_RUNTIME_SESSION_ID")
	}
	home := trailsHome()
	if session == "" || home == "" {
		return
	}
	id, err := projectID(root)
	if err != nil {
		return
	}
	ev := hookevent.New(id, root, session, hookevent.Read, ref)
	ev.Depth = "full"
	if _, _, err := hookevent.Deliver(context.Background(), defaultAddr(), home, ev); err != nil {
		fmt.Fprintln(stderr, "trails read: the server did not take the read:", err)
	}
}

// searchBudget is the most bytes one `trails search` or `trails look` answer prints.
const searchBudget = 4000

// runSearch prints the good matches across every file, best first, each with its ref, heading, size and the two or three lines that match. When nothing matches well it prints one line that says so and names the two nearest headings, so an agent stops there.
func runSearch(args []string, stdout, stderr io.Writer) int {
	var in *string
	repo, rest, ok := docFlags("search", args, stderr, func(fs *flag.FlagSet) {
		in = fs.String("in", "", "search only this file or entry")
	})
	if !ok {
		return 2
	}
	if len(rest) == 0 {
		fmt.Fprintln(stderr, `usage: trails search [--repo R] <words> [--in <file>]   (a quoted phrase: trails search '"detached timestamp"')`)
		return 2
	}
	words := make([]string, len(rest))
	for i, a := range rest {
		words[i] = a
		if len(rest) > 1 && strings.ContainsAny(a, " \t") && !strings.Contains(a, `"`) {
			words[i] = `"` + a + `"`
		}
	}
	query := strings.Join(words, " ")
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails search:", err)
		return 2
	}
	all, err := ix.Search(query, *in)
	if err != nil {
		fmt.Fprintln(stderr, "trails search:", err)
		return 1
	}
	var hits []index.SearchHit
	for _, h := range all {
		if h.Good {
			hits = append(hits, h)
		}
	}
	if len(hits) == 0 {
		var near []string
		for _, h := range ix.Nearest(query, 2) {
			near = append(near, h.Ref()+" ("+hitTitle(h)+")")
		}
		if len(near) == 0 {
			fmt.Fprintf(stdout, "no match for %s: nothing in the written rules is near it, so they do not cover it\n", query)
			return 0
		}
		fmt.Fprintf(stdout, "no good match for %s; nearest: %s; if neither answers it, the written rules do not cover it\n", query, strings.Join(near, ", "))
		return 0
	}
	var b strings.Builder
	shown := 0
	for _, h := range hits {
		var e strings.Builder
		size := "entry"
		if h.Section != nil {
			size = plural(h.Section.Words, "word")
		} else if typedDoc(h.Doc) {
			size = typeLabel(ix, h.Doc)
		}
		fmt.Fprintf(&e, "%s  %s  (%s", h.Ref(), hitTitle(h), size)
		if h.Parts > 1 {
			fmt.Fprintf(&e, ", %d parts", h.Parts)
		}
		e.WriteString(")\n")
		part := 0
		for _, l := range h.Lines {
			if part == 0 {
				part = l.Part
			}
			at := ""
			if l.Part > 0 {
				at = fmt.Sprintf(" part %d", l.Part)
			}
			fmt.Fprintf(&e, "   line %d%s: %s\n", l.Line, at, l.Text)
		}
		if part > 0 {
			fmt.Fprintf(&e, "   open: trails read%s %s --part %d\n", repoArg(repo), doc.ShellQuote(h.Ref()), part)
		}
		if shown > 0 && b.Len()+e.Len() > searchBudget-200 {
			break
		}
		b.WriteString(e.String())
		shown++
	}
	fmt.Fprintf(stdout, "%d of %d matches for %s, best first; trails read <ref> opens one\n", shown, len(hits), query)
	io.WriteString(stdout, b.String())
	if shown < len(hits) {
		fmt.Fprintf(stdout, "%d more not shown: add words, or narrow with --in <file>\n", len(hits)-shown)
	}
	return 0
}

func hitTitle(h index.SearchHit) string {
	if h.Section != nil {
		return h.Section.Heading
	}
	return h.Doc.Title
}

// runLook lists every document, or with --path the sections that mention that file or its folder and the entries anchored to it, within searchBudget.
func runLook(args []string, stdout, stderr io.Writer) int {
	var p *string
	repo, rest, ok := docFlags("look", args, stderr, func(fs *flag.FlagSet) {
		p = fs.String("path", "", "a file or directory in the checkout: print what names it")
	})
	if !ok {
		return 2
	}
	if len(rest) > 1 || (len(rest) == 1 && (*p != "" || !oneOf(rest[0], "plans", "roadmap", "decisions"))) {
		fmt.Fprintln(stderr, "usage: trails look [--repo R] [plans | roadmap | decisions | --path <file>]")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails look:", err)
		return 2
	}
	if len(rest) == 1 {
		lookList(ix, rest[0], stdout)
		return 0
	}
	var lines []string
	more := ""
	if *p == "" {
		docs := ix.Docs()
		rank := map[string]int{"plans": 0, "roadmap": 1, "decisions": 2, "entries": 3}
		sort.SliceStable(docs, func(i, j int) bool {
			ri, oi := rank[docs[i].Dir]
			rj, oj := rank[docs[j].Dir]
			if !(oi || docs[i].Dir == "entries") {
				ri = 4
			}
			if !(oj || docs[j].Dir == "entries") {
				rj = 4
			}
			return ri < rj
		})
		for _, d := range docs {
			switch {
			case typedDoc(d):
				lines = append(lines, fmt.Sprintf("%s  %s  %s  read_when: %s\n", ref(d), d.Title, stateTag(ix, d), clip(firstOf(d.ReadWhen, d.Outcome), 160)))
			case d.Dir == "entries":
				lines = append(lines, fmt.Sprintf("%s  %s  read_when: %s\n", ref(d), d.Title, d.ReadWhen))
			default:
				lines = append(lines, fmt.Sprintf("%s  %s  (%s)\n", ref(d), d.Title, plural(len(d.Sections), "section")))
			}
		}
		more = "trails look plans|roadmap|decisions lists one kind, trails search <words> finds a section, trails look --path <file> names the ones about a file"
	} else {
		target := *p
		if filepath.IsAbs(target) {
			if rel, err := filepath.Rel(ix.Root, target); err == nil {
				target = rel
			}
		} else if repo == "" {
			// Found from the working directory, a path typed under server/ is relative to there when it exists there and not at the checkout's top.
			wd, err := os.Getwd()
			if rel, relErr := filepath.Rel(ix.Root, filepath.Join(wd, target)); err == nil && relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				_, here := os.Stat(filepath.Join(wd, target))
				_, top := os.Stat(filepath.Join(ix.Root, target))
				if here == nil && top != nil {
					target = rel
				}
			}
		}
		target = filepath.ToSlash(filepath.Clean(target))
		h := ix.LookPath(target)
		if len(h.Sections)+len(h.Entries)+len(h.Plans)+len(h.Decisions) == 0 {
			fmt.Fprintf(stdout, "nothing names %s\n", target)
			return 0
		}
		for _, group := range [][]*doc.Doc{h.Plans, h.Decisions} {
			for _, d := range group {
				line := fmt.Sprintf("%s  %s  %s  (names %s)\n", ref(d), d.Title, stateTag(ix, d), ix.NamesPath(d, target))
				if d.Dir == "decisions" {
					line += fmt.Sprintf("  decided by %s on %s: %s\n", d.DecidedBy, d.DecidedAt, clip(strings.Join(strings.Fields(d.Words), " "), 200))
				} else {
					line += fmt.Sprintf("  read_when: %s\n", clip(d.ReadWhen, 160))
					if ix.State(d) == "live" || ix.State(d) == "waiting" {
						line += "  " + stepsLine(d) + "\n"
					}
				}
				lines = append(lines, line+fmt.Sprintf("  trails read %s\n", doc.ShellQuote(ref(d))))
			}
		}
		for _, d := range h.Entries {
			lines = append(lines, fmt.Sprintf("%s  %s  read_when: %s\n  trails read %s\n", d.ID, d.Title, d.ReadWhen, doc.ShellQuote(d.ID)))
		}
		for _, sh := range h.Sections {
			names := "names " + sh.Via
			if sh.Via != target && sh.Via != target+"/" {
				names = "names the folder " + sh.Via
			}
			lines = append(lines, fmt.Sprintf("%s#%s  %s  (%s)\n  trails read %s\n", sh.Doc.ID, sh.Section.ID, sh.Section.Heading, names, doc.ShellQuote(sh.Doc.ID+"#"+sh.Section.ID)))
		}
		more = "trails search <words> finds others"
	}
	size := 0
	for i, l := range lines {
		if i > 0 && size+len(l) > searchBudget-150 {
			fmt.Fprintf(stdout, "... %d more not shown: %s\n", len(lines)-i, more)
			return 0
		}
		io.WriteString(stdout, l)
		size += len(l)
	}
	return 0
}

func oneOf(s string, set ...string) bool {
	for _, v := range set {
		if s == v {
			return true
		}
	}
	return false
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
