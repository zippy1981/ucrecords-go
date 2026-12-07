//go:build unix

package cli

import (
	"strconv"
	"syscall"
)

// processUsage is the process's CPU time and peak resident memory so far.
func processUsage() *profileUsage {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return nil
	}
	return &profileUsage{
		UserSeconds:   float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6,
		SystemSeconds: float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6,
		MaxRSSKB:      int64(ru.Maxrss),
	}
}

// processLimits are the soft limits that decide whether ucr can start threads and map memory.
func processLimits() map[string]string {
	limits := map[string]string{}
	for name, resource := range map[string]int{
		"as":     syscall.RLIMIT_AS,
		"data":   syscall.RLIMIT_DATA,
		"stack":  syscall.RLIMIT_STACK,
		"nofile": syscall.RLIMIT_NOFILE,
		"cpu":    syscall.RLIMIT_CPU,
	} {
		var lim syscall.Rlimit
		if err := syscall.Getrlimit(resource, &lim); err != nil {
			continue
		}
		// RLIM_INFINITY is -1 on Linux and 1<<63-1 on macOS; either is far above any real limit.
		if cur := uint64(lim.Cur); cur >= 1<<62 {
			limits[name] = "unlimited"
		} else {
			limits[name] = strconv.FormatUint(cur, 10)
		}
	}
	return limits
}
