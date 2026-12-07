package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"
)

// ProfileDirEnv names a directory for profiles of `ucr rpc`. When it names an existing
// directory, each run writes three files there, named ucr-rpc-<UTC time>-<pid>:
//
//	.cpu.pprof    CPU profile (go tool pprof)
//	.allocs.pprof heap profile with allocations and in-use memory (go tool pprof)
//	.json         summary: wall time, CPU time, Go memory, the process's virtual memory peak
//	              and threads from /proc, and the resource limits
//
// The directory is never created, and profiles never hold request text. Without the variable,
// or when the directory is missing, the command runs as usual. A profile error is a warning on
// stderr and never changes the command's result.
const ProfileDirEnv = "UCR_PROFILE_DIR"

// profileMemRate is the heap sampling interval while profiling: one sample per 64 KB allocated,
// finer than Go's default of 512 KB, because a single request allocates little.
const profileMemRate = 64 * 1024

// profile is a running profile. A nil *profile does nothing.
type profile struct {
	command string
	base    string
	cpuFile *os.File
	start   time.Time
	stderr  io.Writer
}

// ProfileSummary is the .json file written beside the profiles.
type ProfileSummary struct {
	Command      string            `json:"command"`
	Version      string            `json:"version"`
	GoVersion    string            `json:"go_version"`
	Start        time.Time         `json:"start"`
	WallSeconds  float64           `json:"wall_seconds"`
	ExitCode     int               `json:"exit_code"`
	NumCPU       int               `json:"num_cpu"`
	GOMAXPROCS   int               `json:"gomaxprocs"`
	Goroutines   int               `json:"goroutines"`
	Memory       profileMemory     `json:"go_memory"`
	ProcStatus   map[string]int64  `json:"proc_status_kb,omitempty"`
	Threads      int64             `json:"threads,omitempty"`
	Usage        *profileUsage     `json:"rusage,omitempty"`
	Limits       map[string]string `json:"rlimits,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	ProfileFiles []string          `json:"profile_files"`
}

type profileMemory struct {
	Sys        uint64 `json:"sys_bytes"`
	HeapSys    uint64 `json:"heap_sys_bytes"`
	HeapInuse  uint64 `json:"heap_inuse_bytes"`
	StackSys   uint64 `json:"stack_sys_bytes"`
	TotalAlloc uint64 `json:"total_alloc_bytes"`
	Mallocs    uint64 `json:"mallocs"`
	NumGC      uint32 `json:"num_gc"`
}

type profileUsage struct {
	UserSeconds   float64 `json:"user_seconds"`
	SystemSeconds float64 `json:"system_seconds"`
	MaxRSSKB      int64   `json:"max_rss_kb"`
}

// profileEnv are the environment variables that change how ucr uses memory and threads. Only
// these are recorded.
var profileEnv = []string{"GOMAXPROCS", "GOGC", "GOMEMLIMIT", "GODEBUG", "MALLOC_ARENA_MAX"}

// startProfile starts a CPU profile when UCR_PROFILE_DIR names a directory. It returns nil
// otherwise.
func startProfile(command string, stderr io.Writer) *profile {
	dir := os.Getenv(ProfileDirEnv)
	if dir == "" {
		return nil
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "warning: %s=%q is not a directory; not profiling\n", ProfileDirEnv, dir)
		return nil
	}
	start := time.Now()
	name := fmt.Sprintf("ucr-%s-%s-%d", command, start.UTC().Format("20060102T150405.000000000Z"), os.Getpid())
	p := &profile{command: command, base: filepath.Join(dir, name), start: start, stderr: stderr}
	runtime.MemProfileRate = profileMemRate
	f, err := os.Create(p.base + ".cpu.pprof")
	if err != nil {
		fmt.Fprintf(stderr, "warning: profile: %v\n", err)
		return p
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		fmt.Fprintf(stderr, "warning: profile: %v\n", err)
		_ = f.Close()
		_ = os.Remove(f.Name())
		return p
	}
	p.cpuFile = f
	return p
}

// stop ends the CPU profile and writes the heap profile and the summary.
func (p *profile) stop(exitCode int) {
	if p == nil {
		return
	}
	wall := time.Since(p.start)
	// Read /proc before the work below, which allocates, so the summary shows the request.
	status, threads := readProcStatus()
	var files []string
	if p.cpuFile != nil {
		pprof.StopCPUProfile()
		if err := p.cpuFile.Close(); err != nil {
			p.warn(err)
		} else {
			files = append(files, filepath.Base(p.cpuFile.Name()))
		}
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	if err := p.writeAllocs(); err != nil {
		p.warn(err)
	} else {
		files = append(files, filepath.Base(p.base+".allocs.pprof"))
	}

	summary := ProfileSummary{
		Command:     p.command,
		Version:     Version,
		GoVersion:   runtime.Version(),
		Start:       p.start.UTC(),
		WallSeconds: wall.Seconds(),
		ExitCode:    exitCode,
		NumCPU:      runtime.NumCPU(),
		GOMAXPROCS:  runtime.GOMAXPROCS(0),
		Goroutines:  runtime.NumGoroutine(),
		Memory: profileMemory{
			Sys: mem.Sys, HeapSys: mem.HeapSys, HeapInuse: mem.HeapInuse, StackSys: mem.StackSys,
			TotalAlloc: mem.TotalAlloc, Mallocs: mem.Mallocs, NumGC: mem.NumGC,
		},
		ProcStatus:   status,
		Threads:      threads,
		Usage:        processUsage(),
		Limits:       processLimits(),
		Env:          map[string]string{},
		ProfileFiles: files,
	}
	for _, key := range profileEnv {
		if v, ok := os.LookupEnv(key); ok {
			summary.Env[key] = v
		}
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err == nil {
		err = os.WriteFile(p.base+".json", append(data, '\n'), 0o644)
	}
	if err != nil {
		p.warn(err)
	}
}

func (p *profile) writeAllocs() error {
	f, err := os.Create(p.base + ".allocs.pprof")
	if err != nil {
		return err
	}
	if err := pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (p *profile) warn(err error) {
	fmt.Fprintf(p.stderr, "warning: profile: %v\n", err)
}

// readProcStatus returns the Vm* and Rss* fields of /proc/self/status in kB, and the thread
// count. It returns nothing where /proc does not exist.
func readProcStatus() (map[string]int64, int64) {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	fields := map[string]int64{}
	var threads int64
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), ":")
		if !ok {
			continue
		}
		parts := strings.Fields(value)
		if len(parts) == 0 {
			continue
		}
		n, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}
		switch {
		case key == "Threads":
			threads = n
		case strings.HasPrefix(key, "Vm"), strings.HasPrefix(key, "Rss"):
			fields[key] = n
		}
	}
	return fields, threads
}
