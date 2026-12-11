package services

import (
	"fmt"
	"io/fs"
	"testing"

	"github.com/gavindsouza/weg/internal/files/procs"
)

// fakeHost is an inspector over synthetic processes in boot "boot-1":
// leaders maps a live pid to its start time, groups maps a group to its
// members.
func fakeHost(leaders map[int]uint64, groups map[int][]member) inspector {
	return inspector{
		bootID: func() (string, error) { return "boot-1", nil },
		startTime: func(pid int) (uint64, error) {
			if start, ok := leaders[pid]; ok {
				return start, nil
			}
			return 0, fmt.Errorf("read status of process %d: %w", pid, fs.ErrNotExist)
		},
		groupMembers: func(pgid int) ([]member, error) { return groups[pgid], nil },
	}
}

func TestVerifyLiveLeader(t *testing.T) {
	t.Parallel()
	in := fakeHost(map[int]uint64{100: 5000}, map[int][]member{100: {{Pid: 100, Start: 5000}}})
	rec := procs.Group{Pid: 100, Start: 5000}
	if v := in.verify(rec, "boot-1"); v.kind != verdictOK {
		t.Errorf("matching leader: %+v, want ok", v)
	}
	for name, tc := range map[string]struct {
		rec  procs.Group
		boot string
	}{
		"boot mismatch":     {rec, "boot-0"},
		"start mismatch":    {procs.Group{Pid: 100, Start: 4999}, "boot-1"},
		"no recorded boot":  {rec, ""},
		"no recorded start": {procs.Group{Pid: 100}, "boot-1"},
		"special group":     {procs.Group{Pid: 1, Start: 5000}, "boot-1"},
	} {
		v := in.verify(tc.rec, tc.boot)
		if v.kind != verdictAmbiguous || v.reason == "" {
			t.Errorf("%s: %+v, want ambiguous with a reason", name, v)
		}
	}
	if v := in.verify(procs.Group{Pid: 100, Start: 4999}, "boot-1"); len(v.members) != 1 || v.members[0].Pid != 100 {
		t.Errorf("a reused number is reported without its members: %+v", v)
	}
}

func TestVerifyLeaderGone(t *testing.T) {
	t.Parallel()
	groups := map[int][]member{
		200: {{Pid: 201, Start: 6000}, {Pid: 202, Start: 7000}},
		300: {{Pid: 301, Start: 5999}, {Pid: 302, Start: 7000}},
	}
	in := fakeHost(nil, groups)
	if v := in.verify(procs.Group{Pid: 200, Start: 6000}, "boot-1"); v.kind != verdictOK {
		t.Errorf("leader gone, every member at or after the record: %+v, want ok", v)
	}
	if v := in.verify(procs.Group{Pid: 300, Start: 6000}, "boot-1"); v.kind != verdictAmbiguous || len(v.members) != 2 {
		t.Errorf("leader gone, a member older than the record: %+v, want ambiguous with both members", v)
	}
	if v := in.verify(procs.Group{Pid: 200, Start: 6000}, "boot-0"); v.kind != verdictAmbiguous {
		t.Errorf("leader gone, record from another boot: %+v, want ambiguous", v)
	}
	if v := in.verify(procs.Group{Pid: 400, Start: 6000}, "boot-1"); v.kind != verdictGone {
		t.Errorf("no members: %+v, want gone", v)
	}
}

func TestVerifyUnreadable(t *testing.T) {
	t.Parallel()
	in := fakeHost(nil, nil)
	in.bootID = func() (string, error) { return "", errUnsupported }
	if v := in.verify(procs.Group{Pid: 100, Start: 1}, "boot-1"); v.kind != verdictUnsupported {
		t.Errorf("no start times on this platform: %+v, want unsupported", v)
	}
	in = fakeHost(nil, nil)
	in.startTime = func(int) (uint64, error) { return 0, fs.ErrPermission }
	if v := in.verify(procs.Group{Pid: 100, Start: 1}, "boot-1"); v.kind != verdictAmbiguous {
		t.Errorf("unreadable leader: %+v, want ambiguous", v)
	}
}

func TestSignalGroupRefusesSpecialGroups(t *testing.T) {
	t.Parallel()
	for _, pgid := range []int{-1, 0, 1} {
		v, err := signalGroup(procs.Group{Pid: pgid, Start: 1}, "boot", 0)
		if err != nil || v.kind != verdictAmbiguous {
			t.Errorf("signalGroup(%d) = %+v, %v; want refused", pgid, v, err)
		}
	}
}
