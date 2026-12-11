package services

import (
	"context"
	"net"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/files/procs"
	"github.com/gavindsouza/weg/internal/run"
)

func TestAnswersOnlyForARecordedSocketThatAccepts(t *testing.T) {
	bench := filepath.Join(shortDir(t), "b")
	b := Bench{Dir: bench}
	if up, err := Answers(t.Context(), b); err != nil || up {
		t.Fatalf("no record: Answers = %v, %v; want false", up, err)
	}
	sock := filepath.Join(shortDir(t), "pc.sock")
	if err := procs.Update(bench, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	if up, err := Answers(t.Context(), b); err != nil || up {
		t.Fatalf("nothing listening: Answers = %v, %v; want false", up, err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if up, err := Answers(t.Context(), b); err != nil || !up {
		t.Errorf("a listener on the recorded socket: Answers = %v, %v; want true", up, err)
	}
}

// dyingRunner closes the daemon's listener when weg asks for the process
// list, as a daemon killed a moment before still accepts the probe and
// then exits.
type dyingRunner struct {
	*run.Fake
	ln net.Listener
}

func (d dyingRunner) Output(ctx context.Context, c run.Cmd) ([]byte, error) {
	_ = d.ln.Close()
	return d.Fake.Output(ctx, c)
}

func TestStatusOfADaemonThatDiesDuringTheListIsStopped(t *testing.T) {
	bench := filepath.Join(shortDir(t), "b")
	sock := filepath.Join(shortDir(t), "pc.sock")
	if err := procs.Update(bench, func(rec *procs.Record) error {
		rec.Socket = sock
		rec.Children = []procs.Child{{Name: "web"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	f := &run.Fake{}
	f.Register(`process-compose process list -o json -U -u \S+$`, "", 1)
	st, err := StatusOf(t.Context(), dyingRunner{Fake: f, ln: ln}, Bench{Dir: bench})
	if err != nil {
		t.Fatalf("StatusOf: %v; want the daemon reported stopped", err)
	}
	if st.Running || len(st.Processes) != 1 || st.Processes[0].Status != StateStopped {
		t.Errorf("StatusOf = %+v; want not running and web stopped", st)
	}
}

func TestStatusOfAnAnsweringDaemonWhoseListFailsIsAnError(t *testing.T) {
	bench := filepath.Join(shortDir(t), "b")
	sock := filepath.Join(shortDir(t), "pc.sock")
	if err := procs.Update(bench, func(rec *procs.Record) error { rec.Socket = sock; return nil }); err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	f := &run.Fake{}
	f.Register(`process-compose process list -o json -U -u \S+$`, "", 1)
	if st, err := StatusOf(t.Context(), f, Bench{Dir: bench}); err == nil {
		t.Errorf("StatusOf = %+v, nil; want the failed list reported", st)
	}
}
