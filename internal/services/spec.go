package services

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/wegtoml"
)

// Default ports, as weg has always used them.
const (
	defaultWebPort    = 8000
	defaultSocketPort = 9000
)

// allQueues is the [services.workers] key whose workers consume every
// standard queue.
const allQueues = "all"

// The database processes every bench runs, and the asset watcher.
const (
	procMariaDB = "mariadb"
	procRedis   = "redis"
	procWatch   = "watch"
)

// Spec returns the process-compose configuration of the bench at benchDir
// in the project at root, both absolute, as cfg describes it: MariaDB and Redis on unix
// sockets only, then web, socketio, the workers of [services.workers], the
// scheduler and the asset watcher, which start --no-watch disables. The
// app services depend on the databases, so with
// --ordered-shutdown they stop first. Every command line is built from an
// argv; none carries Python source.
func Spec(root, benchDir string, cfg wegtoml.Config) compose.Config {
	l := Paths(root, benchDir)
	procs := map[string]compose.Process{
		procMariaDB: mariadb(l),
		procRedis:   redis(l),
	}
	web, socketPort := Ports(cfg)
	procs["web"] = benchProcess(benchDir, nil, "serve", "--port", strconv.Itoa(web))
	procs["socketio"] = compose.Process{
		Command:    shellCommand("node", "apps/frappe/socketio.js"),
		WorkingDir: benchDir,
		// frappe's node client takes everything after unix:// as the socket
		// path, so redis_queue's "?db=1" would break it. Pub/sub ignores the
		// db; FRAPPE_REDIS_QUEUE overrides the setting for node only.
		Environment: []string{
			"PORT=" + strconv.Itoa(socketPort), "FRAPPE_REDIS_QUEUE=unix://" + l.RedisSocket,
			benchRootEnv(benchDir),
		},
		DependsOn: appDeps(true),
	}
	for name, queues := range workers(cfg) {
		procs[name] = benchProcess(benchDir, appDeps(true), "worker", "--queue", queues)
	}
	procs["scheduler"] = benchProcess(benchDir, appDeps(true), "schedule")
	procs[procWatch] = benchProcess(benchDir, appDeps(true), "watch")
	for name, p := range procs {
		// frappe's dev-server detection.
		p.Environment = append(p.Environment, "DEV_SERVER=1")
		p.LogLocation = l.logFile(name)
		p.LogConfig = &compose.LogConfig{FlushEachLine: true}
		procs[name] = p
	}
	return compose.Config{Version: "0.5", Processes: procs}
}

// AppServices returns the names of the processes that run Frappe code: web,
// socketio, the workers, the scheduler and the asset watcher. A Frappe
// version change stops these and leaves the databases running.
func AppServices(cfg wegtoml.Config) []string {
	names := []string{"web", "socketio"}
	names = append(names, slices.Sorted(maps.Keys(workers(cfg)))...)
	return append(names, "scheduler", procWatch)
}

// DatabaseServices returns the names of the database processes, MariaDB
// and Redis. Sync starts only these.
func DatabaseServices() []string {
	return []string{procMariaDB, procRedis}
}

// Ports returns the web and socketio ports cfg sets, or weg's defaults.
func Ports(cfg wegtoml.Config) (web, socket int) {
	web, socket = cfg.Services.Web.Port, cfg.Services.Web.SocketPort
	if web == 0 {
		web = defaultWebPort
	}
	if socket == 0 {
		socket = defaultSocketPort
	}
	return web, socket
}

// workers maps each worker process name to the queues it consumes. A
// queue with n > 1 workers gets numbered names; no workers configured
// means one worker on every standard queue.
func workers(cfg wegtoml.Config) map[string]string {
	counts := cfg.Services.Workers
	if len(counts) == 0 {
		counts = map[string]int{allQueues: 1}
	}
	out := map[string]string{}
	for queue, n := range counts {
		base, queues := "worker_"+queue, queue
		if queue == allQueues {
			base, queues = "worker", "short,default,long"
		}
		for i := range n {
			name := base
			if n > 1 {
				name = fmt.Sprintf("%s_%d", base, i+1)
			}
			out[name] = queues
		}
	}
	return out
}

// benchProcess runs a frappe command through the bench's own Python from
// the sites directory, as bench does.
func benchProcess(benchDir string, deps map[string]compose.DependsOn, args ...string) compose.Process {
	if deps == nil {
		deps = appDeps(false)
	}
	python := filepath.Join(benchDir, "env", "bin", "python")
	argv := append([]string{python, "-m", "frappe.utils.bench_helper", "frappe"}, args...)
	return compose.Process{
		Command:     shellCommand(argv...),
		WorkingDir:  filepath.Join(benchDir, "sites"),
		Environment: []string{benchRootEnv(benchDir)},
		DependsOn:   deps,
	}
}

// benchRootEnv tells Frappe which bench it runs in. Without it Frappe takes
// the bench from where its own package really lives, which for a frappe
// linked by path is another bench: its config, its scheduler lock, its
// sites/assets.
func benchRootEnv(benchDir string) string {
	return "FRAPPE_BENCH_ROOT=" + benchDir
}

// appDeps makes an app service wait for healthy databases and, when
// afterWeb is set, for web to start.
func appDeps(afterWeb bool) map[string]compose.DependsOn {
	deps := map[string]compose.DependsOn{
		procMariaDB: {Condition: "process_healthy"},
		procRedis:   {Condition: "process_healthy"},
	}
	if afterWeb {
		deps["web"] = compose.DependsOn{Condition: "process_started"}
	}
	return deps
}

// mariadb is the socket-only server devbox's mariadb plugin configures. A
// SIGTERM is mariadbd's clean shutdown. The probe passes --no-defaults so a
// client socket in /etc/mysql or ~/.my.cnf cannot win; ping exits 0 even
// when access is denied.
func mariadb(l Layout) compose.Process {
	ping := shellCommand("mariadb-admin", "--no-defaults", "-S", l.MariaDBSocket, "ping")
	return compose.Process{
		Command:        shellCommand("mariadbd", "--log-error="+l.MariaDBLog),
		ReadinessProbe: &compose.Probe{Exec: &compose.ExecProbe{Command: ping}, InitialDelay: 2},
		Availability:   &compose.Availability{Restart: "on_failure", MaxRestarts: 5},
		Shutdown:       &compose.Shutdown{Signal: 15, TimeoutSeconds: 30},
	}
}

// redis is the socket-only server: its config sets the socket, and port 0
// turns TCP off.
func redis(l Layout) compose.Process {
	return compose.Process{
		Command: shellCommand("redis-server", l.RedisConf, "--port", "0"),
		ReadinessProbe: &compose.Probe{
			Exec: &compose.ExecProbe{Command: shellCommand("redis-cli", "-s", l.RedisSocket, "ping")},
		},
		Availability: &compose.Availability{Restart: "on_failure", MaxRestarts: 5},
	}
}

// plainWord matches an argument the shell reads as itself.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellCommand renders argv as the command line process-compose hands to
// its shell. exec replaces the shell, so the recorded pid is the program's
// own. Each argument is single-quoted unless it is a plain word.
func shellCommand(argv ...string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		if plainWord.MatchString(a) {
			quoted[i] = a
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return "exec " + strings.Join(quoted, " ")
}
