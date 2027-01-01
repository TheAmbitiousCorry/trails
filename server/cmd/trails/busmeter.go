package main

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/bus"
)

// userHZ is the unit of the CPU times in /proc, which Linux fixes at a hundredth of a second for every reader.
const userHZ = 100

// meterEvery is the shortest interval CPU use is averaged over; shorter ones would report a burst as a need.
const meterEvery = time.Second

// busyBelow is the share of the machine's CPU time left idle over a run under which the run counts as held back by the machine.
const busyBelow = 0.10

// meter measures what a process and everything under it use, by reading /proc. Where /proc has no answer it measures nothing and reports no sample.
type meter struct {
	root      int
	started   time.Time
	last      time.Time
	baseTicks int64 // the tree's CPU time at the first reading
	lastTicks int64
	peakCores float64
	peakKB    int64
	intervals int
	// The machine's idle and total CPU time at the first and the latest reading.
	idle0, all0, idle, all int64
	// nowCores and nowKB are what the tree used at the latest reading.
	nowCores float64
	nowKB    int64
	// units are the systemd units the command started, counted with it; seenRuns the systemd-run processes already read; cgroups where units are looked for, the machine's own when nil.
	units    []*followed
	seenRuns map[[2]int64]bool
	cgroups  []string
	// rootStart is when the root process began, in the kernel's ticks since boot: what tells it from a later process with its pid, and a unit the command started from one that was already running. 0 where it could not be read.
	rootStart int64
	// lost is the CPU time of processes that left the tree without a parent in it to wait for them, as a unit's do when it ends.
	lost int64
	// joined says a unit was found since the last reading.
	joined bool
	// stat reads one process; readProcStat but in tests.
	stat func(pid int) (procStat, bool)
}

func newMeter(root int, now time.Time) *meter {
	m := &meter{root: root, started: now, stat: readProcStat}
	if st, ok := readProcStat(root); ok {
		m.rootStart = st.start
	}
	return m
}

// procStat is the part of /proc/<pid>/stat the meter reads.
type procStat struct {
	name string
	ppid int
	// ticks is the CPU time of the process and of every child it has waited for, so a compiler that came and went between two readings is counted through its parent.
	ticks int64
	pages int64
	// start is when the process began, in ticks since boot.
	start int64
}

func readProcStat(pid int) (procStat, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return procStat{}, false
	}
	// The name in field 2 may hold spaces and parentheses: fields count from after the last ")".
	s := string(raw)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return procStat{}, false
	}
	f := strings.Fields(s[i+1:])
	open := strings.Index(s, "(")
	if open < 0 || open > i {
		return procStat{}, false
	}
	if len(f) < 22 { // ppid is field 4 overall, utime 14, stime 15, cutime 16, cstime 17, rss 24
		return procStat{}, false
	}
	st := procStat{name: s[open+1 : i]}
	var err1, err2 error
	st.ppid, err1 = strconv.Atoi(f[1])
	for _, at := range []int{11, 12, 13, 14} {
		n, err := strconv.ParseInt(f[at], 10, 64)
		if err != nil {
			return procStat{}, false
		}
		st.ticks += n
	}
	st.pages, err2 = strconv.ParseInt(f[21], 10, 64)
	if st.start, err = strconv.ParseInt(f[19], 10, 64); err != nil {
		return procStat{}, false
	}
	if err1 != nil || err2 != nil {
		return procStat{}, false
	}
	return st, true
}

// memoryKB is the memory a process holds: its proportional share where the kernel gives one, so pages shared by a pool of workers are counted once between them, else its resident pages.
func memoryKB(pid int, pages int64) int64 {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
	if err == nil {
		for _, l := range strings.Split(string(raw), "\n") {
			if v, found := strings.CutPrefix(l, "Pss:"); found {
				if kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64); err == nil {
					return kb
				}
			}
		}
	}
	return pages * int64(os.Getpagesize()) >> 10
}

// machineTicks is the machine's idle and total CPU time since boot.
func machineTicks() (idle, all int64, ok bool) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return 0, 0, false
	}
	for i, v := range f[1:] {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		all += n
		if i == 3 || i == 4 { // idle and iowait
			idle += n
		}
	}
	return idle, all, true
}

func newLoadGauge() *loadGauge { return &loadGauge{cores: runtime.NumCPU()} }

// loadGauge keeps how many of the machine's cores were idle over the last few seconds, for the bus to look at before a grant.
type loadGauge struct {
	mu    sync.Mutex
	seen  [][2]int64 // idle and total CPU time at each of the last readings, oldest first
	cores int
}

// loadSpan is how many readings the idle figure is taken over: one second would let a pause between two compiler steps read as a free machine.
const loadSpan = 4

// read takes one reading.
func (g *loadGauge) read(idle, all int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seen = append(g.seen, [2]int64{idle, all})
	if len(g.seen) > loadSpan {
		g.seen = g.seen[1:]
	}
}

// idle is the cores left idle between the oldest and the newest reading kept; ok is false until there are two.
func (g *loadGauge) idle() (float64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.seen) < 2 {
		return 0, false
	}
	first, last := g.seen[0], g.seen[len(g.seen)-1]
	if last[1] <= first[1] {
		return 0, false
	}
	return float64(last[0]-first[0]) / float64(last[1]-first[1]) * float64(g.cores), true
}

// watch reads the machine every second until ctx ends.
func (g *loadGauge) watch(ctx context.Context) {
	for {
		if idle, all, ok := machineTicks(); ok {
			g.read(idle, all)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// tick reads the tree once, when at least meterEvery has passed since the last read.
func (m *meter) tick(now time.Time) {
	if !m.last.IsZero() && now.Sub(m.last) < meterEvery {
		return
	}
	dir, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	stats, children := map[int]procStat{}, map[int][]int{}
	for _, d := range dir {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if st, ok := readProcStat(pid); ok {
			stats[pid] = st
			children[st.ppid] = append(children[st.ppid], pid)
		}
	}
	unitPids := m.unitRoots()
	joined := m.joined
	m.joined = false
	// The shell is the process with this pid that began when the meter's did: a later one with its pid is another program.
	todo := unitPids
	if st, ok := stats[m.root]; ok && (m.rootStart == 0 || st.start == m.rootStart) {
		todo = append([]int{m.root}, unitPids...)
	}
	// The shell may be gone while a unit it started still runs.
	if len(todo) == 0 {
		return
	}
	var ticks, kb int64
	seen := map[int]bool{}
	for len(todo) > 0 {
		pid := todo[0]
		todo = todo[1:]
		st, ok := stats[pid]
		if !ok || seen[pid] {
			continue
		}
		seen[pid] = true
		todo = append(todo, children[pid]...)
		ticks += st.ticks
		kb += memoryKB(pid, st.pages)
		if st.name == "systemd-run" {
			m.followRun(pid, st.start)
		}
	}
	ticks += m.lost
	idle, all, ok := machineTicks()
	if m.last.IsZero() {
		m.baseTicks, m.lastTicks = ticks, ticks
		if ok {
			m.idle0, m.all0 = idle, all
		}
	} else {
		// A process that left the tree without being waited for takes its time with it. That time is kept as lost, so the total never goes back and what the rest does next still shows.
		if ticks < m.lastTicks {
			m.lost += m.lastTicks - ticks
			ticks = m.lastTicks
		}
		// A unit found on this reading brings the time it has used since it started, which is no burst of this second.
		if !joined {
			m.nowCores = float64(ticks-m.lastTicks) / userHZ / now.Sub(m.last).Seconds()
			m.peakCores = max(m.peakCores, m.nowCores)
		}
		m.lastTicks = ticks
		m.intervals++
	}
	if ok {
		m.idle, m.all = idle, all
	}
	m.nowKB = kb
	m.peakKB = max(m.peakKB, kb)
	m.last = now
}

// sample is what the tree used, or nil when it ended before one whole interval was measured: a single reading, taken as the run starts, says nothing about it.
func (m *meter) sample(now time.Time) *bus.Sample {
	if m.intervals == 0 {
		return nil
	}
	s := &bus.Sample{
		At:        now,
		WallMS:    now.Sub(m.started).Milliseconds(),
		CPUMS:     (m.lastTicks - m.baseTicks) * 1000 / userHZ,
		PeakCores: m.peakCores,
		PeakRSSMB: int(m.peakKB >> 10),
	}
	if spent := m.all - m.all0; spent > 0 {
		s.Busy = float64(m.idle-m.idle0)/float64(spent) < busyBelow
	}
	return s
}

// usageSample is what a finished child and the children it waited for used, by the kernel's own account: the figure for a run too short for the meter. Its cores are the average over the run, and its memory the most any one process held.
func usageSample(state *os.ProcessState, started, now time.Time) *bus.Sample {
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok || usage == nil {
		return nil
	}
	wall := max(now.Sub(started), time.Millisecond)
	cpu := state.UserTime() + state.SystemTime()
	return &bus.Sample{
		At:        now,
		WallMS:    wall.Milliseconds(),
		CPUMS:     cpu.Milliseconds(),
		PeakCores: cpu.Seconds() / wall.Seconds(),
		PeakRSSMB: int(usage.Maxrss >> 10),
	}
}

// freeMemoryMB is MemAvailable from /proc/meminfo: what a new program can take without the machine swapping.
func freeMemoryMB() (int, bool) {
	return meminfoMB("MemAvailable:")
}

func meminfoMB(field string) (int, bool) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if v, found := strings.CutPrefix(l, field); found {
			kb, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")))
			if err != nil {
				return 0, false
			}
			return kb >> 10, true
		}
	}
	return 0, false
}

// claimOf names one run of a process: its pid and, where /proc gives it, when it started, so a reused pid is another claim.
func claimOf(pid int) string {
	if born, ok := processStart(pid); ok {
		return strconv.Itoa(pid) + "@" + strconv.FormatInt(born.UnixNano(), 10)
	}
	return strconv.Itoa(pid)
}

// claimsAbove returns the claims of the processes pid runs inside, nearest first, at most 64 of them.
func claimsAbove(pid int) []string {
	var out []string
	for range 64 {
		st, ok := readProcStat(pid)
		if !ok || st.ppid <= 1 {
			break
		}
		pid = st.ppid
		out = append(out, claimOf(pid))
	}
	return out
}
