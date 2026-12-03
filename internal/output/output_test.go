package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseFormat(t *testing.T) {
	tests := []struct {
		input   string
		want    Format
		wantErr bool
	}{
		{"auto", FormatAuto, false},
		{"", FormatAuto, false},
		{"json", FormatJSON, false},
		{"table", FormatTable, false},
		{"plain", FormatPlain, false},
		{"quiet", FormatQuiet, false},
		{"invalid", FormatAuto, true},
		{"JSON", FormatAuto, true}, // Case sensitive
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := ParseFormat(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseFormat(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("ParseFormat(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseVerbosity(t *testing.T) {
	tests := []struct {
		input   string
		want    Verbosity
		wantErr bool
	}{
		{"quiet", VerbosityQuiet, false},
		{"normal", VerbosityNormal, false},
		{"", VerbosityNormal, false},
		{"verbose", VerbosityVerbose, false},
		{"debug", VerbosityDebug, false},
		{"trace", VerbosityTrace, false},
		{"invalid", VerbosityNormal, true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := ParseVerbosity(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseVerbosity(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("ParseVerbosity(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseDebugCategories(t *testing.T) {
	SaveForTest(t)
	DebugCategories = nil

	ParseDebugCategories("config,net,state")

	if !DebugCategories[DebugConfig] {
		t.Error("expected config category to be enabled")
	}
	if !DebugCategories[DebugNet] {
		t.Error("expected net category to be enabled")
	}
	if !DebugCategories[DebugState] {
		t.Error("expected state category to be enabled")
	}
	if DebugCategories[DebugGit] {
		t.Error("expected git category to be disabled")
	}
}

func TestTable(t *testing.T) {
	var buf bytes.Buffer
	table := NewTableWriter(&buf, "Name", "Status")

	table.Row("site1", "running")
	table.Row("site2", "stopped")
	table.Flush()

	output := buf.String()

	if !strings.Contains(output, "NAME") {
		t.Error("expected uppercase headers")
	}
	if !strings.Contains(output, "STATUS") {
		t.Error("expected uppercase headers")
	}
	if !strings.Contains(output, "site1") {
		t.Error("expected site1 in output")
	}
	if !strings.Contains(output, "running") {
		t.Error("expected running in output")
	}
}

func TestList_JSON(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatJSON

	type Item struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}

	items := []Item{
		{Name: "site1", Status: "running"},
		{Name: "site2", Status: "stopped"},
	}

	err := List(items)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, `"name"`) {
		t.Error("expected JSON output with name field")
	}
	if !strings.Contains(output, `"site1"`) {
		t.Error("expected site1 in JSON output")
	}
}

func TestList_Table(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatTable

	type Item struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}

	items := []Item{
		{Name: "site1", Status: "running"},
		{Name: "site2", Status: "stopped"},
	}

	err := List(items)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "NAME") {
		t.Error("expected table headers")
	}
	if !strings.Contains(output, "site1") {
		t.Error("expected site1 in table output")
	}
}

func TestList_Quiet(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatQuiet

	type Item struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}

	items := []Item{
		{Name: "site1", Status: "running"},
		{Name: "site2", Status: "stopped"},
	}

	err := List(items)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	output := buf.String()
	lines := strings.Split(strings.TrimSpace(output), "\n")

	if len(lines) != 2 {
		t.Errorf("expected 2 lines, got %d", len(lines))
	}
	if lines[0] != "site1" {
		t.Errorf("expected 'site1', got %q", lines[0])
	}
	if lines[1] != "site2" {
		t.Errorf("expected 'site2', got %q", lines[1])
	}
}

func TestDebugEnabled(t *testing.T) {
	SaveForTest(t)

	// Test: debug disabled at normal level
	Level = VerbosityNormal
	DebugCategories = nil
	if DebugEnabled(DebugConfig) {
		t.Error("expected debug disabled at normal level")
	}

	// Test: debug enabled at debug level (no categories = all enabled)
	Level = VerbosityDebug
	DebugCategories = nil
	if !DebugEnabled(DebugConfig) {
		t.Error("expected debug enabled at debug level")
	}

	// Test: specific category enabled
	Level = VerbosityDebug
	DebugCategories = map[DebugCategory]bool{DebugConfig: true}
	if !DebugEnabled(DebugConfig) {
		t.Error("expected config category enabled")
	}
	if DebugEnabled(DebugNet) {
		t.Error("expected net category disabled")
	}

	// Test: "all" enables everything
	DebugCategories = map[DebugCategory]bool{DebugAll: true}
	if !DebugEnabled(DebugConfig) {
		t.Error("expected all categories enabled with 'all'")
	}
	if !DebugEnabled(DebugNet) {
		t.Error("expected all categories enabled with 'all'")
	}
}

func TestSymbols(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Success("test message")

	output := buf.String()
	if !strings.Contains(output, SymbolSuccess) {
		t.Errorf("expected success symbol in output, got %q", output)
	}
	if !strings.Contains(output, "test message") {
		t.Errorf("expected message in output, got %q", output)
	}
}

func TestSymbols_QuietMode(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityQuiet

	Success("test message")

	output := buf.String()
	if output != "" {
		t.Errorf("expected no output in quiet mode, got %q", output)
	}
}

func TestSymbols_JSONMode(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatJSON

	Success("test message")

	output := buf.String()
	if output != "" {
		t.Errorf("expected no status output in JSON mode, got %q", output)
	}
}

func TestDebugOutput(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityDebug
	DebugCategories = nil
	ShowTimestamps = false

	Debugf(DebugConfig, "test message")

	output := buf.String()
	if !strings.Contains(output, "[DEBUG]") {
		t.Errorf("expected [DEBUG] prefix, got %q", output)
	}
	if !strings.Contains(output, "config:") {
		t.Errorf("expected category in output, got %q", output)
	}
	if !strings.Contains(output, "test message") {
		t.Errorf("expected message in output, got %q", output)
	}
}

func TestDebugf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityDebug
	DebugCategories = nil
	ShowTimestamps = false

	Debugf(DebugNet, "request to %s", "example.com")

	output := buf.String()
	if !strings.Contains(output, "request to example.com") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestDebugWithTimestamps(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityDebug
	DebugCategories = nil
	ShowTimestamps = true

	Debugf(DebugConfig, "test")

	output := buf.String()
	// Timestamp format: [DEBUG 14:23:01.123]
	if !strings.Contains(output, "[DEBUG ") {
		t.Errorf("expected timestamp in output, got %q", output)
	}
}

func TestDebugDisabled(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityNormal

	Debugf(DebugConfig, "should not appear")

	if buf.Len() > 0 {
		t.Errorf("expected no output at normal level, got %q", buf.String())
	}
}

func TestList_Plain(t *testing.T) {
	SaveForTest(t)

	type Item struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatPlain

	items := []Item{
		{Name: "site1", Status: "running"},
		{Name: "site2", Status: "stopped"},
	}

	err := List(items)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "site1") {
		t.Error("expected site1 in plain output")
	}
	if !strings.Contains(output, "status=running") {
		t.Error("expected status=running in plain output")
	}
}

func TestList_Empty(t *testing.T) {
	SaveForTest(t)

	type Item struct {
		Name string `json:"name"`
	}

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatTable

	err := List([]Item{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if buf.Len() > 0 {
		t.Errorf("expected no output for empty list, got %q", buf.String())
	}
}

func TestList_InvalidType(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatTable

	err := List("not a slice")
	if err == nil {
		t.Error("expected error for non-slice input")
	}
}

func TestPrint(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal

	Print("hello world")

	output := strings.TrimSpace(buf.String())
	if output != "hello world" {
		t.Errorf("Print() = %q, want %q", output, "hello world")
	}
}

func TestPrint_Quiet(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityQuiet

	Print("should not appear")

	if buf.Len() > 0 {
		t.Errorf("expected no output in quiet mode, got %q", buf.String())
	}
}

func TestPrintf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal

	Printf("hello %s", "world")

	output := strings.TrimSpace(buf.String())
	if output != "hello world" {
		t.Errorf("Printf() = %q, want %q", output, "hello world")
	}
}

func TestVerbosef(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityVerbose

	Verbosef("count: %d", 42)

	if !strings.Contains(buf.String(), "count: 42") {
		t.Errorf("expected formatted message, got %q", buf.String())
	}
}

func TestEffectiveFormat(t *testing.T) {
	SaveForTest(t)

	// Non-auto formats return themselves
	CurrentFormat = FormatJSON
	if EffectiveFormat() != FormatJSON {
		t.Error("expected JSON format")
	}

	CurrentFormat = FormatTable
	if EffectiveFormat() != FormatTable {
		t.Error("expected table format")
	}

	// Auto format with non-TTY returns JSON
	var buf bytes.Buffer
	Writer = &buf
	CurrentFormat = FormatAuto
	// buf is not a TTY, so should return JSON
	if EffectiveFormat() != FormatJSON {
		t.Errorf("expected JSON for non-TTY, got %v", EffectiveFormat())
	}
}

func TestWarning(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Warning("caution needed")

	output := buf.String()
	if !strings.Contains(output, SymbolWarning) {
		t.Errorf("expected warning symbol, got %q", output)
	}
	if !strings.Contains(output, "caution needed") {
		t.Errorf("expected message, got %q", output)
	}
}

func TestInfo(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Info("informational message")

	output := buf.String()
	if !strings.Contains(output, SymbolInfo) {
		t.Errorf("expected info symbol, got %q", output)
	}
	if !strings.Contains(output, "informational message") {
		t.Errorf("expected message, got %q", output)
	}
}

func TestSuccessf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Successf("completed %d items", 5)

	output := buf.String()
	if !strings.Contains(output, SymbolSuccess) {
		t.Errorf("expected success symbol, got %q", output)
	}
	if !strings.Contains(output, "completed 5 items") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestErrorf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf

	Errorf("failed with code %d", 500)

	output := buf.String()
	if !strings.Contains(output, SymbolError) {
		t.Errorf("expected error symbol, got %q", output)
	}
	if !strings.Contains(output, "failed with code 500") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestWarningf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	ErrWriter = &buf
	Level = VerbosityNormal

	Warningf("retrying in %d seconds", 30)

	output := buf.String()
	if !strings.Contains(output, SymbolWarning) {
		t.Errorf("expected warning symbol, got %q", output)
	}
	if !strings.Contains(output, "retrying in 30 seconds") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestInfof(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Infof("using config from %s", "/home/user/.weg")

	output := buf.String()
	if !strings.Contains(output, SymbolInfo) {
		t.Errorf("expected info symbol, got %q", output)
	}
	if !strings.Contains(output, "using config from /home/user/.weg") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestStatusf(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatTable

	Statusf(SymbolActive, "processing %d of %d", 3, 10)

	output := buf.String()
	if !strings.Contains(output, SymbolActive) {
		t.Errorf("expected active symbol, got %q", output)
	}
	if !strings.Contains(output, "processing 3 of 10") {
		t.Errorf("expected formatted message, got %q", output)
	}
}

func TestWithTiming(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityDebug

	done := WithTiming(DebugNet, "test operation")
	done()
}

func TestStatus_QuietMode(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityQuiet

	Status(SymbolSuccess, "test message")

	if buf.String() != "" {
		t.Errorf("expected no output in quiet mode, got %q", buf.String())
	}
}

func TestStatus_JSONMode(t *testing.T) {
	SaveForTest(t)

	var buf bytes.Buffer
	Writer = &buf
	Level = VerbosityNormal
	CurrentFormat = FormatJSON

	Status(SymbolSuccess, "test message")

	if buf.String() != "" {
		t.Errorf("expected no output in JSON mode, got %q", buf.String())
	}
}
