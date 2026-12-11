package services

import (
	"context"

	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/frappe/compat"
	"github.com/gavindsouza/weg/internal/run"
)

// Health is what doctor learns about a bench's services. It reads the
// record and the socket and signals nothing.
type Health struct {
	// Recorded is set when weg recorded a start of this bench.
	Recorded bool
	Socket   string
	// Answers is set when something accepts connections on Socket.
	Answers bool
	// Groups counts the recorded process groups, the launcher's included;
	// Alive counts those that still have members.
	Groups int
	Alive  int
	// Version is the running process-compose's version, empty unless the
	// socket answers and it reported one; Pin is the version weg requires
	// and TooOld is set when Version is older.
	Version string
	Pin     string
	TooOld  bool
}

// Inspect reports the health of the bench's services.
func Inspect(ctx context.Context, r run.Runner, b Bench) (Health, error) {
	root, dir, err := b.abs()
	if err != nil {
		return Health{}, err
	}
	rec, found, err := procs.Load(root)
	if err != nil || !found {
		return Health{}, err
	}
	h := Health{Recorded: true, Socket: rec.Socket, Pin: compat.ProcessComposePin()}
	pids := []int{rec.Launcher.Pid}
	for _, ch := range rec.Children {
		if ch.Pid > 0 {
			pids = append(pids, ch.Pid)
		}
	}
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		h.Groups++
		if groupAlive(pid) {
			h.Alive++
		}
	}
	if rec.Socket == "" || !answers(ctx, rec.Socket) {
		return h, nil
	}
	h.Answers = true
	if v, verr := newClient(r, root, dir, rec.Socket).version(ctx); verr == nil {
		h.Version, h.TooOld = v, versionLess(v, h.Pin)
	}
	return h, nil
}
