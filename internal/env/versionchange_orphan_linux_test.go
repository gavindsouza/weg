//go:build linux

package env

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

// procStart returns the start time of process pid, field 22 of its stat
// line, the value the pid-reuse guard compares.
func procStart(t *testing.T, pid int) uint64 {
	t.Helper()
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return start
}

// A bench whose process-compose no longer answers but whose recorded child
// still runs is not safe to move: the change stops with a message to run
// weg stop and applies no step, so nothing is half moved.
func TestVersionChangeRefusesOrphanedServices(t *testing.T) {
	b, st, _ := vcBench(t)
	child, err := run.Exec{}.Start(t.Context(), run.Cmd{Name: "sleep", Args: []string{"30"}, Session: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Signal(syscall.SIGKILL)
		_ = child.Wait()
	})
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	start := procStart(t, child.Pid())
	err = procs.Update(b.Project.Root, func(rec *procs.Record) error {
		rec.Version = procs.Version
		rec.Socket = filepath.Join(shortTmp(t), "none.sock") // nothing listens here
		rec.BootID = string(bytes.TrimSpace(boot))
		rec.Launcher = procs.Group{Pid: 1 << 30}
		rec.Children = []procs.Child{{Name: "web", Pid: child.Pid(), Start: start}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v := newVCRunner(b)
	var progress bytes.Buffer
	err = ApplyVersionChange(context.Background(), v, b, st, vcOpts(t, &progress))
	if err == nil || !strings.Contains(err.Error(), "run weg stop") {
		t.Fatalf("ApplyVersionChange = %v, want an error naming weg stop\n%s", err, progress.String())
	}
	steps := []string{
		"git fetch", "git checkout", "backup",
		"process-compose down", "process-compose up", "process-compose process",
	}
	for _, l := range v.lines() {
		for _, bad := range steps {
			if strings.Contains(l, bad) {
				t.Errorf("ran %q after the refusal", l)
			}
		}
	}
	if vc := loadState(t, b.Dir).VersionChange; vc != nil && (vc.Completed || len(vc.Done) > 0) {
		t.Errorf("state records version change progress %+v after the refusal", vc)
	}
}
