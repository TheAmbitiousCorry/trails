package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// startSlack is how far a process start time, read from ticks and the boot time, may differ from the clock that stamped the file.
const startSlack = 2 * time.Second

// processStart returns when pid started, read from /proc; ok is false where /proc has no answer, and then the caller trusts the pid.
func processStart(pid int) (time.Time, bool) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, false
	}
	// The name in field 2 may hold spaces and parentheses: fields count from after the last ")".
	s := string(stat)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return time.Time{}, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 { // starttime is field 22 overall, 20th after the name
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	up, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, l := range strings.Split(string(up), "\n") {
		if v, found := strings.CutPrefix(l, "btime "); found {
			boot, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, false
			}
			const hz = 100 // USER_HZ, fixed at 100 on Linux
			return time.Unix(boot+ticks/hz, 0), true
		}
	}
	return time.Time{}, false
}
