package frappe

import (
	"encoding/json"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/run"
)

// siteCommands are bench_helper commands that act on one site, so a bare
// `weg bench migrate` runs on the chosen site.
var siteCommands = map[string]bool{
	"migrate": true, "console": true, "mariadb": true, "db-console": true,
	"backup": true, "restore": true, "set-config": true, "clear-cache": true,
	"scheduler": true, "execute": true, "install-app": true, "uninstall-app": true,
	"list-apps": true, "add-user": true, "disable-user": true, "set-password": true,
	"browse": true,
}

// wholeBenchCommands serve or inspect every site of the bench: serve routes
// each request by its Host header and doctor reports on all sites. A pinned
// FRAPPE_SITE would narrow them to one site.
var wholeBenchCommands = map[string]bool{"serve": true, "doctor": true}

// BenchEnv is the environment `weg bench` adds for args. FRAPPE_SITE names
// site, which bench_helper reads when no --site is given, so commands
// outside siteCommands act on it too; commands that act on the whole bench
// get none.
func BenchEnv(site string, args []string) []string {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd == "frappe" && len(args) > 1 {
		cmd = args[1]
	}
	if site == "" || wholeBenchCommands[cmd] {
		return nil
	}
	return []string{"FRAPPE_SITE=" + site}
}

// BenchArgs turns the arguments of `weg bench` into bench_helper arguments.
// A site command gets `frappe --site <site>` in front unless args already
// name a site or site is empty. Every other command gets bench_helper's
// `frappe` group in front, except `frappe` itself and the get-frappe-*
// helpers.
func BenchArgs(site string, args []string) []string {
	if len(args) == 0 {
		return args
	}
	cmd := args[0]
	switch {
	case siteCommands[cmd] && site != "" && !namesSite(args):
		return append([]string{"frappe", "--site", site}, args...)
	case cmd != "frappe" && !strings.HasPrefix(cmd, "get-frappe-"):
		return append([]string{"frappe"}, args...)
	default:
		return args
	}
}

// namesSite reports whether args carry a --site flag of their own.
func namesSite(args []string) bool {
	for _, a := range args {
		if a == "--site" || strings.HasPrefix(a, "--site=") {
			return true
		}
	}
	return false
}

// BenchCommand builds the process that runs Frappe's bench_helper with args
// in the bench at benchDir, from its sites directory. The arguments travel
// as JSON in WEG_FRAPPE_ARGV, so devbox cannot rewrite them. FRAPPE_BENCH_ROOT
// names the bench, which Frappe would otherwise take from where its package
// really lives: for a frappe linked by path, another bench. The caller sets
// the streams and Foreground.
func BenchCommand(cacheDir, benchDir string, args []string) (run.Cmd, error) {
	b := BenchAt(benchDir)
	launch, err := json.Marshal(append([]string{b.SitesDir()}, args...))
	if err != nil {
		return run.Cmd{}, errs.Failure(errs.CodeFailure, "encode the bench arguments", err)
	}
	helper, err := InstallHelper(cacheDir)
	if err != nil {
		return run.Cmd{}, err
	}
	cmd := argvCmd(b.helperArgv(helper))
	cmd.Dir = b.SitesDir()
	cmd.Env = helperEnv(frappeArgvEnv+"="+string(launch), "FRAPPE_BENCH_ROOT="+b.Dir)
	return cmd, nil
}

// execLaunch is the helper's WEG_EXEC_ARGV.
type execLaunch struct {
	Cwd  string   `json:"cwd"`
	Argv []string `json:"argv"`
}

// EnvCommand builds the process that runs argv in cwd inside the bench's
// environment, with extraEnv added to weg's. Behind a wrapper the helper
// starts argv itself, because devbox ignores the working directory and
// evaluates its arguments; without one argv runs directly. The caller sets
// the streams and Foreground.
func EnvCommand(cacheDir string, b Bench, argv []string, cwd string, extraEnv []string) (run.Cmd, error) {
	if len(argv) == 0 {
		return run.Cmd{}, errs.Usage(errs.CodeUsage, "no command to run")
	}
	if len(b.Wrapper) == 0 {
		cmd := argvCmd(argv)
		cmd.Dir = cwd
		cmd.Env = helperEnv(extraEnv...)
		return cmd, nil
	}
	launch, err := json.Marshal(execLaunch{Cwd: cwd, Argv: argv})
	if err != nil {
		return run.Cmd{}, errs.Failure(errs.CodeFailure, "encode the command to run", err)
	}
	helper, err := InstallHelper(cacheDir)
	if err != nil {
		return run.Cmd{}, err
	}
	cmd := argvCmd(b.helperArgv(helper))
	cmd.Dir = cwd
	cmd.Env = append(helperEnv(execArgvEnv+"="+string(launch)), extraEnv...)
	return cmd, nil
}
