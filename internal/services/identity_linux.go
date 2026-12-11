package services

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// procRoot is where the kernel publishes process state.
const procRoot = "/proc"

// startTime returns the start time of process pid, in clock ticks since
// boot: field 22 of /proc/<pid>/stat.
func startTime(pid int) (uint64, error) {
	_, start, err := readStat(strconv.Itoa(pid))
	return start, err
}

// bootID returns the kernel's identifier of the current boot.
func bootID() (string, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, "sys", "kernel", "random", "boot_id"))
	if err != nil {
		return "", fmt.Errorf("read boot id: %w", err)
	}
	return string(bytes.TrimSpace(data)), nil
}

// groupMembers returns every process whose process group is pgid. It reads
// only the group and the start time of each process.
func groupMembers(pgid int) ([]member, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	var members []member
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		group, start, err := readStat(e.Name())
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // exited while the directory was read
		}
		if err != nil {
			return nil, err
		}
		if group == pgid {
			members = append(members, member{Pid: pid, Start: start})
		}
	}
	return members, nil
}

// readStat returns the process group (field 5) and the start time (field
// 22) of /proc/<pid>/stat. Field 2 is a name that may hold spaces and
// parentheses, so fields are counted from the last closing parenthesis.
func readStat(pid string) (pgrp int, start uint64, err error) {
	data, err := os.ReadFile(filepath.Clean(filepath.Join(procRoot, pid, "stat")))
	if err != nil {
		return 0, 0, fmt.Errorf("read status of process %s: %w", pid, err)
	}
	return parseStat(pid, data)
}

// parseStat reads fields 5 and 22 of the stat line data of process pid.
func parseStat(pid string, data []byte) (pgrp int, start uint64, err error) {
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return 0, 0, fmt.Errorf("status of process %s has no name field", pid)
	}
	// fields[0] is field 3.
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return 0, 0, fmt.Errorf("status of process %s has %d fields after the name", pid, len(fields))
	}
	pgrp, err = strconv.Atoi(fields[2])
	if err != nil {
		return 0, 0, fmt.Errorf("process group of process %s: %w", pid, err)
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("start time of process %s: %w", pid, err)
	}
	return pgrp, start, nil
}
