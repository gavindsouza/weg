package services

import (
	"context"
	"syscall"
	"testing"

	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

func TestInspectWithoutARecord(t *testing.T) {
	h, err := Inspect(context.Background(), &run.Fake{}, Bench{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if h.Recorded || h.Answers || h.Groups != 0 {
		t.Errorf("health = %+v, want the zero value", h)
	}
}

// A recorded group that still runs while nothing answers on the socket is
// reported alive and the socket as silent; nothing is signalled.
func TestInspectCountsLiveGroupsWithoutASocket(t *testing.T) {
	dir := t.TempDir()
	child, err := run.Exec{}.Start(context.Background(), run.Cmd{Name: "sleep", Args: []string{"60"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Signal(syscall.SIGKILL); _ = child.Wait() })
	err = procs.Update(dir, func(rec *procs.Record) error {
		rec.Socket = dir + "/none.sock"
		rec.Launcher = procs.Group{Pid: child.Pid()}
		rec.Children = []procs.Child{{Name: "web", Pid: 2147483000}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := Inspect(context.Background(), &run.Fake{}, Bench{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if !h.Recorded || h.Answers || h.Groups != 2 || h.Alive != 1 {
		t.Errorf("health = %+v, want 2 groups, 1 alive, no answer", h)
	}
	if err := syscall.Kill(child.Pid(), 0); err != nil {
		t.Errorf("Inspect disturbed the process: %v", err)
	}
}
