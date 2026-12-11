package services

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gavindsouza/weg/internal/run"
)

// procStart reads field 22 of /proc/<pid>/stat on its own, so tests do not
// check startTime against itself.
func procStart(t *testing.T, pid int) uint64 {
	t.Helper()
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	v, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// startGroup starts script under sh in a group of its own and kills the
// group when the test ends.
func startGroup(t *testing.T, script string) run.Process {
	t.Helper()
	p, err := run.Exec{}.Start(t.Context(), run.Cmd{Name: "sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.Signal(syscall.SIGKILL)
		_ = p.Wait()
	})
	return p
}

func TestStartTime(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300")
	got, err := startTime(p.Pid())
	if err != nil {
		t.Fatal(err)
	}
	if want := procStart(t, p.Pid()); got != want {
		t.Errorf("startTime = %d, want %d", got, want)
	}
	if _, err := startTime(1 << 30); err == nil {
		t.Error("startTime of a pid no process can have succeeded")
	}
}

func TestBootID(t *testing.T) {
	t.Parallel()
	got, err := bootID()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(string(data)); got != want || got == "" {
		t.Errorf("bootID = %q, want %q", got, want)
	}
}

func TestGroupMembers(t *testing.T) {
	t.Parallel()
	p := startGroup(t, "sleep 300 & sleep 300 & wait")
	leader := p.Pid()
	leaderStart := procStart(t, leader)
	members := waitMembers(t, leader, 3)
	if !slices.ContainsFunc(members, func(m member) bool { return m.Pid == leader }) {
		t.Errorf("members %+v lack the leader %d", members, leader)
	}
	for _, m := range members {
		if m.Start < leaderStart || m.Start != procStart(t, m.Pid) {
			t.Errorf("member %+v: start time wrong (leader started at %d)", m, leaderStart)
		}
	}
	if !groupAlive(leader) {
		t.Error("groupAlive is false for a live group")
	}
	if err := p.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()
	for deadline := time.Now().Add(10 * time.Second); groupAlive(leader) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if groupAlive(leader) {
		t.Error("groupAlive is true after the group was killed")
	}
	if m, err := groupMembers(leader); err != nil || len(m) != 0 {
		t.Errorf("groupMembers of a gone group = %+v, %v", m, err)
	}
}

// waitMembers waits until group pgid has n members and returns them.
func waitMembers(t *testing.T, pgid, n int) []member {
	t.Helper()
	var members []member
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var err error
		if members, err = groupMembers(pgid); err != nil {
			t.Fatal(err)
		}
		if len(members) == n {
			return members
		}
	}
	t.Fatalf("group %d has members %+v, want %d", pgid, members, n)
	return nil
}

func TestGroupAliveRefusesSpecialGroups(t *testing.T) {
	t.Parallel()
	for _, pgid := range []int{-1, 0, 1} {
		if groupAlive(pgid) {
			t.Errorf("groupAlive(%d) = true", pgid)
		}
	}
}

func TestParseStat(t *testing.T) {
	t.Parallel()
	tail := " S 1 4242 4242 0 -1 4194304 0 0 0 0 0 0 0 0 20 0 1 0 98765 0 0"
	pgrp, start, err := parseStat("7", []byte("7 (a) b (c)"+tail))
	if err != nil || pgrp != 4242 || start != 98765 {
		t.Errorf("parseStat = %d, %d, %v; want 4242, 98765", pgrp, start, err)
	}
	badGroup := "7 (x)" + strings.Replace(tail, "4242 4242", "g 4242", 1)
	for _, bad := range []string{"7 no parenthesis", "7 (x) S 1 2", badGroup} {
		if _, _, err := parseStat("7", []byte(bad)); err == nil {
			t.Errorf("parseStat(%q) succeeded", bad)
		}
	}
}
