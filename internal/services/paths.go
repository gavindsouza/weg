package services

import "path/filepath"

// Layout names the files of a bench's running services. Every path is
// absolute when the project root and the bench directory are.
type Layout struct {
	// Run holds the generated compose file, the launcher's output and
	// process-compose's own log.
	Run string
	// Logs holds one log file per process.
	Logs string
	// Compose is the generated process-compose.yaml.
	Compose string
	// Override is the bench's own process-compose.override.yaml, merged
	// over Compose when it exists.
	Override string
	// NoWatch disables the asset watcher, merged last for start --no-watch.
	NoWatch string
	// Output receives the launcher's standard output and error.
	Output string
	// PCLog is process-compose's own log, passed as PC_LOG_FILE.
	PCLog string
	// RedisSocket and MariaDBSocket are where the socket-only servers
	// listen; RedisConf and MariaDBConf configure them.
	RedisSocket   string
	RedisConf     string
	MariaDBSocket string
	MariaDBConf   string
	// MariaDBLog is the server's error log.
	MariaDBLog string
}

// Paths returns the layout of the bench at benchDir in the project at root.
// The run files weg writes live under root/.weg/run; the override file and
// the database paths stay in the bench, where devbox lives, and are the
// ones devbox's redis and mariadb plugins use.
func Paths(root, benchDir string) Layout {
	run := filepath.Join(root, ".weg", "run")
	mariadbRun := filepath.Join(benchDir, ".devbox", "virtenv", "mariadb", "run")
	return Layout{
		Run:           run,
		Logs:          filepath.Join(run, "logs"),
		Compose:       filepath.Join(run, "process-compose.yaml"),
		Override:      filepath.Join(benchDir, "process-compose.override.yaml"),
		NoWatch:       filepath.Join(run, "no-watch.yaml"),
		Output:        filepath.Join(run, "process-compose.out"),
		PCLog:         filepath.Join(run, "process-compose.log"),
		RedisSocket:   filepath.Join(benchDir, ".devbox", "virtenv", "redis", "redis.sock"),
		RedisConf:     filepath.Join(benchDir, "devbox.d", "redis", "redis.conf"),
		MariaDBSocket: filepath.Join(mariadbRun, "mysql.sock"),
		MariaDBConf:   filepath.Join(benchDir, "devbox.d", "mariadb", "my.cnf"),
		MariaDBLog:    filepath.Join(mariadbRun, "mysql.log"),
	}
}

// logFile is where process name writes its log.
func (l Layout) logFile(name string) string {
	return filepath.Join(l.Logs, name+".log")
}
