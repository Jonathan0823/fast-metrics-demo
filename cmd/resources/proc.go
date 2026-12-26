package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// processCPU is the user and system CPU time of all of a process's threads,
// including ones that have ended.
func processCPU(pid int) (time.Duration, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	return parseStat(string(data))
}

// parseStat reads utime and stime, the 14th and 15th fields of /proc/PID/stat.
// They count ticks of 10 ms: Linux reports 100 a second to programs. The second
// field is the program's name, which may hold spaces, so count from its ")".
func parseStat(text string) (time.Duration, error) {
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0, errors.New("unexpected /proc/PID/stat")
	}
	fields := strings.Fields(text[end+1:]) // the first one is field 3
	if len(fields) < 13 {
		return 0, errors.New("unexpected /proc/PID/stat")
	}
	var ticks int64
	for _, field := range fields[11:13] {
		n, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("unexpected /proc/PID/stat: %w", err)
		}
		ticks += n
	}
	return time.Duration(ticks) * 10 * time.Millisecond, nil
}

// readStatus is a memory size in kB from /proc/PID/status.
func readStatus(pid int, name string) (int, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, err
	}
	return parseValue(string(data), name+":")
}

// containerCPU is the CPU time used so far by everything in the container.
func containerCPU(ctx context.Context, cfg config) (time.Duration, error) {
	out, err := exec.CommandContext(ctx, cfg.containerCLI, "exec", cfg.container, "cat", "/sys/fs/cgroup/cpu.stat").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, exit.Stderr)
		}
		return 0, fmt.Errorf("read the CPU time of container %s: %w", cfg.container, err)
	}
	usec, err := parseValue(string(out), "usage_usec")
	return time.Duration(usec) * time.Microsecond, err
}

// parseValue finds the line that starts with name and returns the number after it.
func parseValue(text, name string) (int, error) {
	for line := range strings.Lines(text) {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == name {
			return strconv.Atoi(fields[1])
		}
	}
	return 0, fmt.Errorf("no %s found", name)
}
