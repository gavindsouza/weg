package env

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
	"github.com/gavindsouza/weg/internal/toolchain"
)

// lookFunc finds a program on the PATH.
type lookFunc func(string) (string, error)

// Check is the outcome of one doctor check.
type Check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// DoctorResult is what doctor prints; its JSON form is the --json output.
type DoctorResult struct {
	Checks []Check `json:"checks"`
	// Issues counts the checks that failed.
	Issues int `json:"issues"`
}

// RenderText prints one line per check: a mark, the name and the message.
func (r DoctorResult) RenderText(w io.Writer, _ bool) error {
	for _, c := range r.Checks {
		mark := "✓"
		if !c.OK {
			mark = "✗"
		}
		line := mark + " " + c.Name
		if c.Message != "" {
			line += ": " + c.Message
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return errs.Failure(errs.CodeFailure, "write the checks", err)
		}
	}
	return nil
}

// Doctor checks the bench at or above start and reports every check, the
// failed ones too. It changes nothing and signals nothing. tools is what the
// toolchain checks read from the machine; nil means toolchain.DefaultEnv.
// Only a start that is no bench layout project is an error.
func Doctor(ctx context.Context, r run.Runner, start string, tools *toolchain.Env) (DoctorResult, error) {
	te := toolchain.DefaultEnv()
	if tools != nil {
		te = *tools
	}
	p, err := Find(start)
	var ee *errs.Error
	if errors.As(err, &ee) && ee.Code == errs.CodeNoProject {
		return doctorToolchain(ctx, r, start, te), nil
	}
	if err != nil {
		return DoctorResult{}, err
	}
	lookPath := lookFunc(te.LookPath)
	var res DoctorResult
	add := func(name string, err error, okMsg string) {
		c := Check{Name: name, OK: err == nil, Message: okMsg}
		if err != nil {
			c.Message = err.Error()
		}
		res.Checks = append(res.Checks, c)
	}
	b, cerr := Open(start)
	add("Config", cerr, "weg.toml is valid")
	add("Devbox", checkDevbox(p.BenchDir, lookPath), "devbox.json is present and devbox is installed")
	res.Checks = append(res.Checks, toolchainChecks(ctx, r, te)...)
	if cerr == nil {
		for _, c := range []struct {
			name  string
			check func(Bench) (string, error)
		}{
			{"Environment", checkEnvironment},
			{"Apps", func(b Bench) (string, error) { return checkApps(ctx, r, b) }},
			{"Sites", checkSites},
		} {
			msg, err := c.check(b)
			add(c.name, err, msg)
		}
	}
	h, herr := services.Inspect(ctx, r, services.Bench{Root: p.Root, Dir: p.BenchDir})
	msg, serr := checkServices(h, herr)
	add("Services", serr, msg)
	msg, serr = checkProcessCompose(h)
	add("process-compose", serr, msg)
	msg, serr = checkState(p.Root)
	add("State", serr, msg)
	res.Checks = append(res.Checks, Check{Name: "Backups", OK: true, Message: backupsSize(p.Root)})
	for _, c := range res.Checks {
		if !c.OK {
			res.Issues++
		}
	}
	return res, nil
}

// doctorToolchain is the report outside a project: a Project row that
// passes and the toolchain rows. It fails only when a tool is missing.
func doctorToolchain(ctx context.Context, r run.Runner, start string, te toolchain.Env) DoctorResult {
	res := DoctorResult{Checks: []Check{{
		Name:    "Project",
		OK:      true,
		Message: "no weg project at or above " + start + "; only the toolchain was checked",
	}}}
	res.Checks = append(res.Checks, toolchainChecks(ctx, r, te)...)
	for _, c := range res.Checks {
		if !c.OK {
			res.Issues++
		}
	}
	return res
}

// toolchainChecks is the toolchain's rows, with a Toolchain row when the
// check itself fails.
func toolchainChecks(ctx context.Context, r run.Runner, te toolchain.Env) []Check {
	statuses, err := toolchain.Check(ctx, r, te)
	var rows []Check
	if err != nil {
		rows = append(rows, Check{Name: "Toolchain", Message: err.Error()})
	}
	for _, st := range statuses {
		rows = append(rows, toolCheck(st))
	}
	return rows
}

// toolCheck turns what toolchain found into a doctor row. A missing tool
// carries its hint as the message.
func toolCheck(st toolchain.Status) Check {
	c := Check{Name: string(st.Tool), OK: st.Found}
	if !st.Found {
		c.Message = st.Hint
		return c
	}
	c.Message = st.Path
	if st.Version != "" {
		c.Message += " (" + st.Version + ")"
	}
	return c
}

func checkDevbox(dir string, lookPath lookFunc) error {
	if !fsutil.FileExists(filepath.Join(dir, "devbox.json")) {
		return fmt.Errorf("devbox.json is missing; run weg sync")
	}
	if _, err := lookPath("devbox"); err != nil {
		return fmt.Errorf("devbox is not installed; see https://www.jetify.com/devbox/docs/installing_devbox/")
	}
	return nil
}

// checkEnvironment compares the virtual environment's Python with the
// profile's.
func checkEnvironment(b Bench) (string, error) {
	if !fsutil.FileExists(filepath.Join(b.Dir, "env", "bin", "python")) {
		return "", fmt.Errorf("env/bin/python is missing; run weg sync")
	}
	have, err := venvPython(filepath.Join(b.Dir, "env", "pyvenv.cfg"))
	if err != nil {
		return "", err
	}
	if have != b.Profile.Python {
		return "", fmt.Errorf("env holds Python %s and Frappe v%d needs %s; run weg sync",
			orUnknown(have), b.Profile.Major, b.Profile.Python)
	}
	return "Python " + have, nil
}

func orUnknown(s string) string {
	if s == "" {
		return "an unknown version"
	}
	return s
}

// checkApps checks that each app weg.toml lists is a checkout on its
// branch, or detached at it when it is a tag; an app that links to a
// directory only has to exist.
func checkApps(ctx context.Context, r run.Runner, b Bench) (string, error) {
	var problems []string
	n := 0
	for _, name := range b.included() {
		n++
		dir := b.appDir(name)
		if !fsutil.DirExists(dir) {
			problems = append(problems, "apps/"+name+" is missing")
			continue
		}
		if b.linkTarget(name) != "" {
			continue
		}
		want := b.branch(name)
		have, err := headBranch(dir)
		if err == nil && have == "" && want != "" {
			var tag bool
			if tag, err = atTag(ctx, r, b, name, want); tag {
				have = want
			}
		}
		switch {
		case err != nil:
			problems = append(problems, "apps/"+name+" is not a git checkout")
		case want != "" && have != want:
			problems = append(problems, fmt.Sprintf("apps/%s is on %s, not %s", name, orUnknown(have), want))
		}
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("%s; run weg sync", strings.Join(problems, "; "))
	}
	return fmt.Sprintf("%d apps checked out", n), nil
}

// headBranch returns the branch dir's HEAD names, empty when detached.
func headBranch(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, ".git", "HEAD")))
	if err != nil {
		return "", fmt.Errorf("read HEAD: %w", err)
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: refs/heads/")
	if !ok {
		return "", nil
	}
	return ref, nil
}

func checkSites(b Bench) (string, error) {
	var missing []string
	for _, s := range b.Config.Sites {
		if !fsutil.FileExists(b.siteConfigPath(s.Name)) {
			missing = append(missing, s.Name)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("no site_config.json for %s; run weg sync", strings.Join(missing, ", "))
	}
	return fmt.Sprintf("%d sites", len(b.Config.Sites)), nil
}

// checkServices fails when processes of this bench run without a daemon
// answering for them; a bench that is not running is healthy.
func checkServices(h services.Health, err error) (string, error) {
	switch {
	case err != nil:
		return "", err
	case h.Answers:
		return fmt.Sprintf("running on %s, %d of %d recorded groups alive", h.Socket, h.Alive, h.Groups), nil
	case h.Alive > 0:
		return "", fmt.Errorf("%d recorded groups still run but the socket %s does not answer; run weg stop",
			h.Alive, h.Socket)
	}
	return "not running", nil
}

func checkProcessCompose(h services.Health) (string, error) {
	switch {
	case !h.Answers:
		return "not checked, the services are not running", nil
	case h.Version == "":
		return "", fmt.Errorf("the running process-compose reported no version")
	case h.TooOld:
		return "", fmt.Errorf("process-compose %s is older than %s; run weg sync, then weg restart", h.Version, h.Pin)
	}
	return h.Version, nil
}

func checkState(dir string) (string, error) {
	st, err := state.Load(dir)
	if err != nil {
		return "", err
	}
	vc := st.VersionChange
	if vc == nil || vc.Completed {
		return "state.json is readable", nil
	}
	return "", fmt.Errorf("a version change from v%s to v%s is in progress after %d steps; "+
		"run weg sync --allow-version-change to continue",
		vc.From, vc.To, len(vc.Done))
}

// backupsSize describes the size of .weg/backups.
func backupsSize(dir string) string {
	root := filepath.Join(dir, ".weg", "backups")
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return fmt.Sprintf("%.1f MiB in .weg/backups", float64(total)/(1<<20))
}
