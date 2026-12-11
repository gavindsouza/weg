package run

import (
	"context"
	"testing"
)

func TestIsNotFound(t *testing.T) {
	for _, name := range []string{"weg-no-such-program", "/weg-no-such-dir/prog"} {
		_, err := Exec{}.Start(context.Background(), Cmd{Name: name})
		if !IsNotFound(err) {
			t.Errorf("Start %s: IsNotFound(%v) = false", name, err)
		}
	}
	if IsNotFound(nil) {
		t.Error("IsNotFound(nil) = true")
	}
}
