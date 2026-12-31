package bus

import (
	"regexp"
	"strings"
)

// DefaultLight is also the fixed list Key drops from a command, apart from the configured one, so that a person editing theirs never moves a kept run.

// keptInKey are the light programs a key keeps: where a command runs is part of what it is.
var keptInKey = map[string]bool{"cd": true, "pushd": true, "popd": true}

// outRedirect is a field that sends output somewhere: >f, >>f, 2>f, 2>&1, &>f, >|f. Its file is group 1, empty when the file is the next field.
var outRedirect = regexp.MustCompile(`^(?:\d*|&)>(?:>|\|)?(.*)$`)

var defaultLight = func() map[string]bool {
	m := make(map[string]bool, len(DefaultLight))
	for _, name := range DefaultLight {
		m[name] = true
	}
	return m
}()

// Key is the text a command's measured runs are kept under: the command with its output redirections and its light parts taken out, so the same build sent to another log file, or followed by another `tail`, is one command. The body of a here-document goes too, so every script fed to `python3 - <<'EOF'` is one command. A `cd` stays, and a command with nothing else in it is kept whole.
func Key(command string) string {
	command = withoutHereDocs(command)
	var kept []string
	for _, seg := range segments(command) {
		// Redirections go first: one in front of a program would otherwise be read as the program.
		f := fields(seg.text)
		words := make([]string, 0, len(f))
		for i := 0; i < len(f); i++ {
			if m := outRedirect.FindStringSubmatch(f[i]); m != nil {
				if m[1] == "" {
					i++
				}
				continue
			}
			if f[i] == "<" {
				i++
				continue
			}
			if strings.HasPrefix(f[i], "</") {
				continue
			}
			words = append(words, f[i])
		}
		name := program(words)
		if name == "" || shellWords[name] || (defaultLight[name] && !keptInKey[name]) {
			continue
		}
		kept = append(kept, strings.Join(words, " "))
	}
	// A line of nothing but cd and light commands has no part to be known by.
	onlyCd := true
	for _, k := range kept {
		if !keptInKey[program(fields(k))] {
			onlyCd = false
		}
	}
	if onlyCd {
		text, _ := uncommented(command)
		return strings.Join(strings.Fields(text), " ")
	}
	return strings.Join(kept, " ; ")
}

// SplitCd takes a leading `cd <dir> &&` (or ;, or a newline) off a command: dir as written with its quotes removed, and the command that follows. ok is false when the command does not start that way or the directory is not plain text the caller can resolve.
func SplitCd(command string) (dir, rest string, ok bool) {
	segs := segments(command)
	if len(segs) < 2 {
		return "", "", false
	}
	first := segs[0]
	if first.op != "&&" && first.op != ";" && first.op != "\n" {
		return "", "", false
	}
	f := fields(first.text)
	if len(f) != 2 || f[0] != "cd" || f[1] == "-" || strings.ContainsAny(f[1], "$`*?[{\\") {
		return "", "", false
	}
	dir = f[1]
	if n := len(dir); n >= 2 && (dir[0] == '\'' || dir[0] == '"') && dir[n-1] == dir[0] {
		dir = dir[1 : n-1]
	}
	if dir == "" || strings.ContainsAny(dir, `'"`) {
		return "", "", false
	}
	rest = strings.TrimSpace(command[first.end:])
	return dir, rest, rest != ""
}
