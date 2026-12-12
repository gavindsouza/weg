// Package compose reads and writes the process-compose.yaml weg generates.
//
// It is the only package that touches YAML. The types carry no is_tty or
// is_interactive field on purpose: process-compose skips process-group
// creation for such processes, and weg stops a bench by its groups.
package compose

import (
	"bytes"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/fsutil"
)

// Config is a process-compose.yaml.
type Config struct {
	Version   string             `yaml:"version"`
	Processes map[string]Process `yaml:"processes"`
}

// Process is one entry of Config.Processes.
type Process struct {
	Command        string               `yaml:"command"`
	WorkingDir     string               `yaml:"working_dir,omitempty"`
	Environment    []string             `yaml:"environment,omitempty"`
	LogLocation    string               `yaml:"log_location,omitempty"`
	LogConfig      *LogConfig           `yaml:"log_configuration,omitempty"`
	DependsOn      map[string]DependsOn `yaml:"depends_on,omitempty"`
	ReadinessProbe *Probe               `yaml:"readiness_probe,omitempty"`
	Availability   *Availability        `yaml:"availability,omitempty"`
	Shutdown       *Shutdown            `yaml:"shutdown,omitempty"`
}

// LogConfig sets how a process writes its log_location file.
type LogConfig struct {
	// FlushEachLine writes each line as it comes; without it nothing
	// reaches the file until shutdown.
	FlushEachLine bool `yaml:"flush_each_line,omitempty"`
}

// DependsOn is the condition a process waits for in another.
type DependsOn struct {
	Condition string `yaml:"condition"`
}

// Probe decides when a process counts as ready.
type Probe struct {
	Exec         *ExecProbe `yaml:"exec,omitempty"`
	InitialDelay int        `yaml:"initial_delay_seconds,omitempty"`
	Period       int        `yaml:"period_seconds,omitempty"`
	Timeout      int        `yaml:"timeout_seconds,omitempty"`
}

// ExecProbe runs Command; exit 0 means ready.
type ExecProbe struct {
	Command string `yaml:"command"`
}

// Availability sets the restart policy.
type Availability struct {
	Restart     string `yaml:"restart,omitempty"`
	MaxRestarts int    `yaml:"max_restarts,omitempty"`
}

// Shutdown sets how a process is asked to stop.
type Shutdown struct {
	Signal         int `yaml:"signal,omitempty"`
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty"`
}

// Encode renders c as YAML. The output is deterministic: map keys are sorted.
func Encode(c Config) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, errs.Failure(errs.CodeFailure, "encode process-compose.yaml", err)
	}
	if err := enc.Close(); err != nil {
		return nil, errs.Failure(errs.CodeFailure, "encode process-compose.yaml", err)
	}
	return buf.Bytes(), nil
}

// Decode parses a process-compose.yaml. Unknown keys are an error.
func Decode(data []byte) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, errs.Failure(errs.CodeConfig, "parse process-compose.yaml", err)
	}
	return c, nil
}

// Write encodes c and writes it to path atomically with mode 0644.
func Write(path string, c Config) error {
	data, err := Encode(c)
	if err != nil {
		return err
	}
	if err := fsutil.AtomicWrite(path, data, 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf("write %s", path), err)
	}
	return nil
}

// disabledFile is a partial process-compose.yaml that only switches
// processes off. Passed after the full file with a second -f, it is merged
// over it field by field, so each named process keeps its command.
type disabledFile struct {
	Processes map[string]disabledProcess `yaml:"processes"`
}

type disabledProcess struct {
	Disabled bool `yaml:"disabled"`
}

// WriteDisabled writes to path, atomically with mode 0644, a partial file
// that disables the named processes.
func WriteDisabled(path string, names ...string) error {
	f := disabledFile{Processes: map[string]disabledProcess{}}
	for _, n := range names {
		f.Processes[n] = disabledProcess{Disabled: true}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return errs.Failure(errs.CodeFailure, "encode "+path, err)
	}
	if err := enc.Close(); err != nil {
		return errs.Failure(errs.CodeFailure, "encode "+path, err)
	}
	if err := fsutil.AtomicWrite(path, buf.Bytes(), 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, fmt.Sprintf("write %s", path), err)
	}
	return nil
}

// Read decodes the file at path.
func Read(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, errs.Failure(errs.CodeConfig, "read "+path, err)
	}
	return Decode(data)
}
