package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A command that hands its work to systemd-run is a shell waiting on nothing: the program runs under systemd, outside the shell's process tree. The meter follows it there through the unit's control group.

// runValueOptions are the systemd-run options whose value is the next argument when it is not joined on with "=".
var runValueOptions = map[string]bool{
	"--unit": true, "--property": true, "--description": true, "--slice": true, "--setenv": true, "--uid": true, "--gid": true, "--nice": true,
	"--working-directory": true, "--machine": true, "--host": true, "--service-type": true, "--timer-property": true, "--path-property": true,
	"--socket-property": true, "--background": true, "--json": true, "--capsule": true, "--job-mode": true,
	"--on-active": true, "--on-boot": true, "--on-startup": true, "--on-unit-active": true, "--on-unit-inactive": true, "--on-calendar": true,
}

// runValueLetters are its one-letter options that take a value: -u, -p, -E, -M, -H and -C.
const runValueLetters = "upEMHC"

// startedUnit reads the arguments of one systemd-run call, up to the program it runs: the unit it names, or "" when it names none, and whether the call is one to follow. A --scope call is not, because its program stays a child of the caller, where the meter already looks; nor is a timer, whose program starts later.
func startedUnit(args []string) (name string, follow bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--" || !strings.HasPrefix(a, "-") || a == "-":
			// The program and its own arguments begin here: a --unit past this point is the program's.
			return unitName(name), true
		case a == "--scope" || strings.HasPrefix(a, "--on-"):
			return "", false
		case strings.HasPrefix(a, "--unit="):
			name = a[len("--unit="):]
		case a == "--unit":
			if i+1 < len(args) {
				name = args[i+1]
			}
			i++
		case strings.HasPrefix(a, "--"):
			if !strings.Contains(a, "=") && runValueOptions[a] {
				i++
			}
		default:
			// One-letter options: the first value letter takes the rest of the word, or the next argument when it ends the word.
			at := strings.IndexAny(a[1:], runValueLetters) + 1
			if at == 0 {
				continue
			}
			value := a[at+1:]
			if value == "" {
				i++
				if i < len(args) {
					value = args[i]
				}
			}
			if a[at] == 'u' {
				name = value
			}
		}
	}
	return unitName(name), true
}

// unitName is a service's name as systemd files it, or "" for one this reading will not follow: empty, written with a variable, or not a service (a slice named here would bring every program in it).
func unitName(name string) string {
	name = strings.Trim(name, `'"`)
	if name == "" || strings.ContainsAny(name, "$`*?{}\\ \t'\"/") {
		return ""
	}
	if strings.HasSuffix(name, ".service") {
		return name
	}
	if strings.Contains(name, ".") {
		return ""
	}
	return name + ".service"
}

// unitsNamedIn returns the units a command text has systemd-run start by name. It reads the text as words and not as a shell would, so a name it cannot be sure of is left out.
func unitsNamedIn(command string) []string {
	var out []string
	words := strings.FieldsFunc(command, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == ';' || r == '|' || r == '&' || r == '(' || r == ')'
	})
	for i, w := range words {
		if filepath.Base(w) != "systemd-run" {
			continue
		}
		// The call's own options end well inside forty words; past them is the program it runs.
		end := min(len(words), i+40)
		for j := i + 1; j < end; j++ {
			if filepath.Base(words[j]) == "systemd-run" {
				end = j
			}
		}
		if name, follow := startedUnit(words[i+1 : end]); follow && name != "" {
			out = append(out, name)
		}
	}
	return out
}

// cgroupRoots are where a unit's control group is looked for: under the person's own systemd, then the machine's.
func cgroupRoots() []string {
	uid := os.Getuid()
	return []string{
		fmt.Sprintf("/sys/fs/cgroup/user.slice/user-%d.slice/user@%d.service", uid, uid),
		"/sys/fs/cgroup",
	}
}

// findUnit returns the control group directory under root of the first unit match accepts, "" when there is none. Units sit in slices, so only slices are gone into.
func findUnit(root string, match func(string) bool, depth int) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && match(e.Name()) {
			return filepath.Join(root, e.Name())
		}
	}
	if depth == 0 {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".slice") {
			if dir := findUnit(filepath.Join(root, e.Name()), match, depth-1); dir != "" {
				return dir
			}
		}
	}
	return ""
}

// unitPids returns the processes in a control group and the groups under it.
func unitPids(dir string) []int {
	var out []int
	raw, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	for _, f := range strings.Fields(string(raw)) {
		if pid, err := strconv.Atoi(f); err == nil {
			out = append(out, pid)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, unitPids(filepath.Join(dir, e.Name()))...)
		}
	}
	return out
}

// followed is one unit the meter counts with the command that started it.
type followed struct {
	// name is the unit's name, or for a unit systemd named itself the start of it, which holds the pid of the systemd-run that asked.
	name   string
	prefix bool
	// dir is the unit's control group while it runs, "" before it is found and after it ends.
	dir string
	// foreign says the unit was running before the command was: another program's, never counted.
	foreign bool
	added   time.Time
}

// maxFollowed bounds the units one command is followed into, and unfoundFor how long a unit systemd named itself is looked for: a job shorter than a reading is never found, and a script that loops such jobs must not leave the meter searching for them all.
const (
	maxFollowed = 64
	unfoundFor  = 10 * time.Second
)

func (f *followed) matches(unit string) bool {
	if f.prefix {
		return strings.HasPrefix(unit, f.name) && strings.HasSuffix(unit, ".service")
	}
	return unit == f.name
}

// follow adds a unit to those the meter counts, once.
func (m *meter) follow(name string, prefix bool) {
	if len(m.units) >= maxFollowed {
		return
	}
	for _, f := range m.units {
		if f.name == name {
			return
		}
	}
	m.units = append(m.units, &followed{name: name, prefix: prefix, added: time.Now()})
}

// followRun has the meter count the unit a systemd-run process asked for. born is when the process started, in the kernel's ticks, so a pid used again is read again.
func (m *meter) followRun(pid int, born int64) {
	key := [2]int64{int64(pid), born}
	if m.seenRuns[key] {
		return
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(raw) == 0 {
		return
	}
	if m.seenRuns == nil {
		m.seenRuns = map[[2]int64]bool{}
	}
	m.seenRuns[key] = true
	args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	name, follow := startedUnit(args[1:])
	switch {
	case !follow:
	case name != "":
		m.follow(name, false)
	default:
		m.follow("run-p"+strconv.Itoa(pid)+"-", true)
	}
}

// startedByCommand says every process in pids began no earlier than the command's shell: a unit with an older process was running before the command and is another program's.
func (m *meter) startedByCommand(pids []int) bool {
	for _, pid := range pids {
		if st, ok := m.stat(pid); ok && st.start < m.rootStart {
			return false
		}
	}
	return true
}

// unitRoots returns the processes of the followed units that are running, looking first for each unit not yet found. A unit found on this call sets m.joined.
func (m *meter) unitRoots() (pids []int) {
	// Without the shell's own start there is nothing to tell the command's units from older ones by.
	if m.rootStart == 0 {
		return nil
	}
	roots := m.cgroups
	if roots == nil {
		roots = cgroupRoots()
	}
	kept := m.units[:0]
	for _, f := range m.units {
		if f.foreign {
			kept = append(kept, f)
			continue
		}
		if f.dir != "" {
			in := unitPids(f.dir)
			if len(in) > 0 {
				pids = append(pids, in...)
				kept = append(kept, f)
				continue
			}
			// It ended. A name may be started again by the same command; a unit systemd named is gone for good.
			f.dir = ""
			if f.prefix {
				continue
			}
		}
		if f.prefix && time.Since(f.added) > unfoundFor {
			continue
		}
		kept = append(kept, f)
		for _, root := range roots {
			dir := findUnit(root, f.matches, 4)
			if dir == "" {
				continue
			}
			in := unitPids(dir)
			if len(in) == 0 {
				break
			}
			if !m.startedByCommand(in) {
				f.foreign = true
				break
			}
			f.dir, m.joined = dir, true
			pids = append(pids, in...)
			break
		}
	}
	for i := len(kept); i < len(m.units); i++ {
		m.units[i] = nil
	}
	m.units = kept
	return pids
}

// unitNames lists the units now counted with the command, for the status.
func (m *meter) unitNames() []string {
	var out []string
	for _, f := range m.units {
		if f.dir != "" {
			out = append(out, filepath.Base(f.dir))
		}
	}
	return out
}

// unitsRunning says a unit the command started still has processes: its work goes on though its shell has ended.
func (m *meter) unitsRunning() bool {
	if m == nil || len(m.units) == 0 {
		return false
	}
	return len(m.unitRoots()) > 0
}
