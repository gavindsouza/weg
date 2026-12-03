package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Manager handles service lifecycle
type Manager struct {
	BenchPath          string
	Verbose            bool
	ProcessComposePort int
	RunID              string // Run ID for identifying processes to kill
}

// NewManager creates a new service manager
func NewManager(benchPath string) *Manager {
	return &Manager{
		BenchPath: benchPath,
	}
}

// isDevboxProject checks if this is a devbox-managed project
func (m *Manager) isDevboxProject() bool {
	devboxJson := filepath.Join(m.BenchPath, "devbox.json")
	_, err := os.Stat(devboxJson)
	return err == nil
}

// Start starts all services using devbox services or process-compose
func (m *Manager) Start() error {
	if m.isDevboxProject() {
		return m.startWithDevbox()
	}
	return m.startWithProcessCompose()
}

// ensureDevboxServices starts mariadb and redis via devbox services
func (m *Manager) ensureDevboxServices() error {
	for _, svc := range []string{"mariadb", "redis"} {
		cmd := exec.Command("devbox", "services", "start", svc, "-c", m.BenchPath)
		cmd.Dir = m.BenchPath
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("failed to start %s: %w\n%s", svc, err, string(output))
		}
	}
	return nil
}

// startWithDevbox starts services using devbox services + process-compose
func (m *Manager) startWithDevbox() error {
	if err := m.ensureDevboxServices(); err != nil {
		return err
	}

	// Run process-compose via devbox for the Frappe services
	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")
	if _, err := os.Stat(composePath); os.IsNotExist(err) {
		return fmt.Errorf("process-compose.yaml not found. Run 'weg sync' first")
	}

	// Run process-compose via devbox
	args := []string{"run", "-c", m.BenchPath, "--", "process-compose", "up", "-f", composePath}
	if m.ProcessComposePort > 0 {
		args = append(args, "-p", fmt.Sprintf("%d", m.ProcessComposePort))
	}
	cmd := exec.Command("devbox", args...)
	cmd.Dir = m.BenchPath
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

// startWithProcessCompose starts services using process-compose directly
func (m *Manager) startWithProcessCompose() error {
	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	// Check if process-compose.yaml exists
	if _, err := os.Stat(composePath); os.IsNotExist(err) {
		return fmt.Errorf("process-compose.yaml not found. Run 'weg sync' first")
	}

	// Check if process-compose is installed
	pcPath, err := exec.LookPath("process-compose")
	if err != nil {
		return fmt.Errorf("process-compose not found. Install it with: devbox add process-compose")
	}

	// Start process-compose
	args := []string{"up", "-f", composePath}
	if m.ProcessComposePort > 0 {
		args = append(args, "-p", fmt.Sprintf("%d", m.ProcessComposePort))
	}
	cmd := exec.Command(pcPath, args...)
	cmd.Dir = m.BenchPath
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	return cmd.Run()
}

// StartDetached starts services in the background
func (m *Manager) StartDetached() error {
	if m.isDevboxProject() {
		if err := m.ensureDevboxServices(); err != nil {
			return err
		}

		// Start Frappe services via process-compose in background
		composePath := filepath.Join(m.BenchPath, "process-compose.yaml")
		args := []string{"run", "-c", m.BenchPath, "--", "process-compose", "up", "-f", composePath, "-D", "-t=false"}
		if m.ProcessComposePort > 0 {
			args = append(args, "-p", fmt.Sprintf("%d", m.ProcessComposePort))
		}
		cmd := exec.Command("devbox", args...)
		cmd.Dir = m.BenchPath
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed to start services: %w\n%s", err, string(output))
		}
		return nil
	}

	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	if _, err := os.Stat(composePath); os.IsNotExist(err) {
		return fmt.Errorf("process-compose.yaml not found. Run 'weg sync' first")
	}

	args := []string{"up", "-f", composePath, "-D", "-t=false"}
	if m.ProcessComposePort > 0 {
		args = append(args, "-p", fmt.Sprintf("%d", m.ProcessComposePort))
	}
	cmd := exec.Command("process-compose", args...)
	cmd.Dir = m.BenchPath

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to start services: %w\n%s", err, string(output))
	}

	return nil
}

// Stop stops all running services
func (m *Manager) Stop() error {
	return m.StopWithTimeout(0, false)
}

// StopFast stops all services with a short timeout and SIGKILL for unresponsive processes
func (m *Manager) StopFast() error {
	return m.StopWithTimeout(3, true)
}

// StopWithTimeout stops services with custom timeout and optional SIGKILL
func (m *Manager) StopWithTimeout(timeoutSecs int, forceKill bool) error {
	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	// Build process-compose down command with options
	pcArgs := []string{"down", "-f", composePath}
	if timeoutSecs > 0 {
		pcArgs = append(pcArgs, fmt.Sprintf("--timeout=%d", timeoutSecs))
	}
	if forceKill {
		pcArgs = append(pcArgs, "-k") // Send SIGKILL instead of SIGTERM
	}
	if m.ProcessComposePort > 0 {
		pcArgs = append(pcArgs, "-p", strconv.Itoa(m.ProcessComposePort))
	}

	if m.isDevboxProject() {
		// Stop process-compose first
		devboxArgs := append([]string{"run", "-c", m.BenchPath, "--", "process-compose"}, pcArgs...)
		pcCmd := exec.Command("devbox", devboxArgs...)
		pcCmd.Dir = m.BenchPath
		pcCmd.CombinedOutput() // Ignore errors, may not be running

		// Stop devbox services (MariaDB first: devbox kills it outright)
		ShutdownMariaDB(m.BenchPath)
		cmd := exec.Command("devbox", "services", "stop", "-c", m.BenchPath)
		cmd.Dir = m.BenchPath
		cmd.CombinedOutput() // Ignore errors

		// Kill any orphaned processes from this bench
		m.killOrphanedProcesses()

		return nil
	}

	cmd := exec.Command("process-compose", pcArgs...)
	cmd.Dir = m.BenchPath
	cmd.CombinedOutput() // Ignore errors

	// Kill any orphaned processes
	m.killOrphanedProcesses()

	return nil
}

// killOrphanedProcesses signals only the processes this run started
func (m *Manager) killOrphanedProcesses() {
	if m.RunID != "" {
		m.killByRunID()
	}
}

// procEntry is one row of the process table stopTargets reads.
type procEntry struct {
	PID, PPID int
	Environ   []byte // raw /proc/<pid>/environ, NUL-separated
}

// stopTargets returns the processes weg started for runID: every process
// tagged WEG_RUNNER=<runID> and everything descended from one. It never
// returns self, init, or a process with no tagged ancestor.
func stopTargets(procs []procEntry, runID string, self int) []int {
	if runID == "" {
		return nil
	}
	tag := "WEG_RUNNER=" + runID
	children := map[int][]int{}
	var queue []int
	for _, p := range procs {
		children[p.PPID] = append(children[p.PPID], p.PID)
		if containsNullDelimited(p.Environ, tag) {
			queue = append(queue, p.PID)
		}
	}
	seen := map[int]bool{}
	var out []int
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] || pid <= 1 || pid == self {
			continue
		}
		seen[pid] = true
		out = append(out, pid)
		queue = append(queue, children[pid]...)
	}
	return out
}

// readProcTable snapshots pid, parent pid and environment of every process.
func (m *Manager) readProcTable() []procEntry {
	var table []procEntry
	m.forEachProc(func(pid string) {
		stat, err := os.ReadFile("/proc/" + pid + "/stat")
		if err != nil {
			return
		}
		// comm may contain spaces and parens: parse after the last ')'
		s := string(stat)
		i := strings.LastIndexByte(s, ')')
		if i < 0 || i+2 > len(s) {
			return
		}
		fields := strings.Fields(s[i+2:])
		if len(fields) < 2 {
			return
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			return
		}
		env, _ := os.ReadFile("/proc/" + pid + "/environ") // unreadable: cannot be tagged
		table = append(table, procEntry{PID: atoiUnsafe(pid), PPID: ppid, Environ: env})
	})
	return table
}

// killByRunID signals the processes started for this run
func (m *Manager) killByRunID() {
	for _, pid := range stopTargets(m.readProcTable(), m.RunID, os.Getpid()) {
		syscall.Kill(pid, syscall.SIGTERM)
	}
}

// forEachProc iterates over numeric /proc entries (PIDs)
func (m *Manager) forEachProc(fn func(pid string)) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid := entry.Name()
		if len(pid) == 0 || pid[0] < '0' || pid[0] > '9' {
			continue
		}
		fn(pid)
	}
}

// containsNullDelimited checks if null-delimited data contains a matching entry
func containsNullDelimited(data []byte, pattern string) bool {
	for _, entry := range bytes.Split(data, []byte{0}) {
		if bytes.HasPrefix(entry, []byte(pattern)) {
			return true
		}
	}
	return false
}

// atoiUnsafe converts a string of digits to int (assumes valid PID)
func atoiUnsafe(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// Status shows the status of running services
func (m *Manager) Status() error {
	if m.isDevboxProject() {
		cmd := exec.Command("devbox", "services", "ls", "-c", m.BenchPath)
		cmd.Dir = m.BenchPath
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	cmd := exec.Command("process-compose", "ps", "-f", composePath)
	cmd.Dir = m.BenchPath
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

// Logs shows logs from services
func (m *Manager) Logs(service string, follow bool) error {
	// devbox services doesn't have a logs command, but uses process-compose under the hood
	// We can use process-compose directly since devbox services uses it
	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	args := []string{"logs", "-f", composePath}
	if follow {
		args = append(args, "--follow")
	}
	if service != "" {
		args = append(args, service)
	}

	var cmd *exec.Cmd
	if m.isDevboxProject() {
		// Run process-compose via devbox to get proper environment
		devboxArgs := append([]string{"run", "-c", m.BenchPath, "--", "process-compose"}, args...)
		cmd = exec.Command("devbox", devboxArgs...)
	} else {
		cmd = exec.Command("process-compose", args...)
	}
	cmd.Dir = m.BenchPath
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	return cmd.Run()
}

// Restart restarts a specific service or all services
func (m *Manager) Restart(service string) error {
	if m.isDevboxProject() {
		args := []string{"services", "restart", "-c", m.BenchPath}
		if service != "" {
			args = append(args, service)
		}
		cmd := exec.Command("devbox", args...)
		cmd.Dir = m.BenchPath
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed to restart: %w\n%s", err, string(output))
		}
		return nil
	}

	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	args := []string{"restart", "-f", composePath}
	if service != "" {
		args = append(args, service)
	}

	cmd := exec.Command("process-compose", args...)
	cmd.Dir = m.BenchPath

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to restart: %w\n%s", err, string(output))
	}

	return nil
}

// IsRunning checks if services are currently running
func (m *Manager) IsRunning() bool {
	if m.isDevboxProject() {
		cmd := exec.Command("devbox", "services", "ls", "-c", m.BenchPath)
		cmd.Dir = m.BenchPath
		output, err := cmd.Output()
		if err != nil {
			return false
		}
		// Check if output indicates running services
		return len(output) > 0
	}

	composePath := filepath.Join(m.BenchPath, "process-compose.yaml")

	cmd := exec.Command("process-compose", "ps", "-f", composePath, "-o", "json")
	cmd.Dir = m.BenchPath

	out, err := cmd.Output()
	if err != nil {
		return false
	}

	var processes []json.RawMessage
	if json.Unmarshal(out, &processes) != nil {
		return false
	}
	return len(processes) > 0
}
