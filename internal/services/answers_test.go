package services

import (
	"net"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/files/procs"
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
