package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A command that hands its work to systemd-run is a shell waiting on nothing: the program runs under systemd, outside the shell's process tree. The meter follows it there through the unit's control group.

// unitSuffixes are the endings a unit name may carry; a name with none is a service.
var unitSuffixes = []string{".service", ".scope", ".timer", ".socket", ".path", ".slice", ".mount", ".target"}

// startedUnit reads the arguments of one systemd-run call: the unit it names, or "" when it names none, and whether the call is one to follow. A --scope call is not: its program stays a child of the caller, where the meter already looks.
func startedUnit(args []string) (name string, follow bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return unitName(name), true
		case a == "--scope":
			return "", false
		case strings.HasPrefix(a, "--unit="):
			name = a[len("--unit="):]
		case (a == "--unit" || a == "-u") && i+1 < len(args):
			i++
			name = args[i]
		}
	}
	return unitName(name), true
}

// unitName is a unit name as systemd files it, or "" for one this reading cannot know: empty, or written with a variable.
func unitName(name string) string {
	name = strings.Trim(name, `'"`)
	if name == "" || strings.ContainsAny(name, "$`*?{}\\ \t'\"") {
		return ""
	}
	for _, s := range unitSuffixes {
		if strings.HasSuffix(name, s) {
			return name
		}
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
	dir    string
}

func (f *followed) matches(unit string) bool {
	if f.prefix {
		return strings.HasPrefix(unit, f.name) && strings.HasSuffix(unit, ".service")
	}
	return unit == f.name
}

// follow adds a unit to those the meter counts, once.
func (m *meter) follow(name string, prefix bool) {
	for _, f := range m.units {
		if f.name == name {
			return
		}
	}
	m.units = append(m.units, &followed{name: name, prefix: prefix})
}

// followRun has the meter count the unit a systemd-run process asked for.
func (m *meter) followRun(pid int) {
	if m.seenRuns[pid] {
		return
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(raw) == 0 {
		return
	}
	if m.seenRuns == nil {
		m.seenRuns = map[int]bool{}
	}
	m.seenRuns[pid] = true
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

// unitRoots finds the control group of each unit not yet found and returns the processes of all that are running, and whether a unit was found on this call.
func (m *meter) unitRoots() (pids []int, found bool) {
	roots := m.cgroups
	if roots == nil {
		roots = cgroupRoots()
	}
	for _, f := range m.units {
		if f.dir == "" {
			for _, root := range roots {
				if f.dir = findUnit(root, f.matches, 4); f.dir != "" {
					found = true
					break
				}
			}
		}
		if f.dir != "" {
			pids = append(pids, unitPids(f.dir)...)
		}
	}
	return pids, found
}

// unitNames lists the units the meter has found, for the status.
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
	pids, _ := m.unitRoots()
	return len(pids) > 0
}
