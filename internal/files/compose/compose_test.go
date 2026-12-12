package compose

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sample() Config {
	return Config{
		Version: "0.5",
		Processes: map[string]Process{
			"redis": {Command: "redis-server", WorkingDir: "/b", Environment: []string{"A=1", "B=2"}},
			"web": {
				Command:     "bench serve",
				LogLocation: "/b/logs/web.log",
				LogConfig:   &LogConfig{FlushEachLine: true},
				DependsOn:   map[string]DependsOn{"redis": {Condition: "process_healthy"}},
				ReadinessProbe: &Probe{
					Exec: &ExecProbe{Command: "true"}, InitialDelay: 1, Period: 2, Timeout: 3,
				},
				Availability: &Availability{Restart: "on_failure", MaxRestarts: 5},
				Shutdown:     &Shutdown{Signal: 15, TimeoutSeconds: 10},
			},
		},
	}
}

func TestEncodeDeterministic(t *testing.T) {
	a, err := Encode(sample())
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		b, err := Encode(sample())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("encodes differ:\n%s\n%s", a, b)
		}
	}
}

func TestNoTTYFields(t *testing.T) {
	data, err := Encode(sample())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"is_tty", "is_interactive"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("encoded YAML contains %s", bad)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	data, err := Encode(sample())
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, sample()) {
		t.Errorf("round trip = %+v", got)
	}
}

func TestDecodeRejectsUnknown(t *testing.T) {
	if _, err := Decode([]byte("version: '0.5'\nprocesses:\n  a:\n    command: x\n    is_tty: true\n")); err == nil {
		t.Error("is_tty accepted")
	}
	if _, err := Decode([]byte("processes: [")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestWriteRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "process-compose.yaml")
	if err := Write(path, sample()); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, sample()) {
		t.Errorf("Read = %+v", got)
	}
	if _, err := Read(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Error("missing file read without error")
	}
}

// The disabling file names each process with disabled: true and nothing
// else, so merged over the full file it changes no other field.
func TestWriteDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-watch.yaml")
	if err := WriteDisabled(path, "watch"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const want = "processes:\n  watch:\n    disabled: true\n"
	if string(data) != want {
		t.Errorf("WriteDisabled wrote\n%s\nwant\n%s", data, want)
	}
}
