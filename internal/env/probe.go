package env

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/files/state"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

// prober builds one plan. Probes run in plan order, and later probes read
// what earlier ones found.
type prober struct {
	ctx  context.Context
	r    run.Runner
	b    Bench
	st   *state.State
	plan Plan
	// commits maps each included app to its fingerprint: the HEAD commit,
	// or "link:<dir>" for a path app outside git. It is empty for an app
	// this plan fetches or switches.
	commits map[string]string
	// moved names the apps this plan fetches or switches.
	moved map[string]bool
	// newEnv is set when the plan rebuilds the virtual environment.
	newEnv bool
	// update makes the plan fetch each cloned app's branch and move the
	// app to what the fetch brought.
	update bool
}

// Compute probes the bench b, whose recorded state is st, and returns the
// plan that brings it to what its weg.toml describes. Each step is left out
// when its probe shows it satisfied. Only read-only git commands run, through
// r. When st records another Frappe major, the plan holds the version change
// and no ordinary steps. A version change st records that stopped part way
// refuses every plan but its own; see checkUnfinished.
func Compute(ctx context.Context, r run.Runner, b Bench, st *state.State) (Plan, error) {
	return computePlan(ctx, r, b, st, false)
}

// ComputeUpdate is Compute for sync --update: it also fetches the branch
// of every cloned app and plans update-app for each one whose fetch brought
// a commit HEAD is not on, then the reinstalls and build that follow and a
// migrate of every existing site. The fetches are the only git commands it
// runs that write, and they write only FETCH_HEAD and the objects fetched.
func ComputeUpdate(ctx context.Context, r run.Runner, b Bench, st *state.State) (Plan, error) {
	return computePlan(ctx, r, b, st, true)
}

func computePlan(ctx context.Context, r run.Runner, b Bench, st *state.State, update bool) (Plan, error) {
	if st == nil {
		st = &state.State{}
	}
	if err := checkSiteConfigs(b); err != nil {
		return Plan{}, err
	}
	p := &prober{ctx: ctx, r: r, b: b, st: st, commits: map[string]string{}, moved: map[string]bool{}, update: update}
	p.plan = Plan{Bench: b.Dir, Frappe: strconv.Itoa(b.Profile.Major), Steps: []Step{}, Kept: kept(b, st)}
	if err := checkUnfinished(b, st, p.plan.Frappe); err != nil {
		return Plan{}, err
	}
	if st.Frappe != "" && st.Frappe != p.plan.Frappe || backFromStopped(b, st, p.plan.Frappe) {
		p.plan.VersionChange = versionChange(b, st, p.plan.Frappe)
		return p.plan, nil
	}
	probes := []func() error{
		p.layout, p.devbox, p.serviceConfig, p.compose, p.commonConfig,
		p.apps, p.appsTxt, p.pythonEnv, p.pythonInstall, p.nodeInstall, p.build, p.sites,
	}
	for _, probe := range probes {
		if err := probe(); err != nil {
			return Plan{}, err
		}
	}
	return p.plan, nil
}

func (p *prober) add(kind Kind, target, reason string) {
	p.addRef(kind, target, "", reason)
}

func (p *prober) addRef(kind Kind, target, ref, reason string) {
	id := string(kind)
	if target != "" {
		id += ":" + target
	}
	p.plan.Steps = append(p.plan.Steps, Step{ID: id, Kind: kind, Target: target, Ref: ref, Reason: reason})
}

// layout: the bench directories, .weg under the project root and its
// .gitignore.
func (p *prober) layout() error {
	var missing []string
	for _, d := range p.b.layoutDirs() {
		if !isDir(d) {
			missing = append(missing, p.b.rel(d)+"/")
		}
	}
	var reasons []string
	if len(missing) > 0 {
		reasons = append(reasons, strings.Join(missing, ", ")+" missing")
	}
	ignore := p.b.gitignore()
	same, err := sameFile(filepath.Join(p.b.Project.Root, gitignorePath), []byte(ignore))
	if err != nil {
		return err
	}
	if !same {
		reasons = append(reasons, gitignorePath+" does not hold exactly "+strings.Join(strings.Fields(ignore), ", "))
	}
	if len(reasons) > 0 {
		p.add(KindLayout, "", strings.Join(reasons, "; "))
	}
	return nil
}

// devbox: devbox.json holds the profile's packages and weg's env keys.
func (p *prober) devbox() error {
	f, err := desiredDevbox(p.b)
	if err != nil {
		return err
	}
	if !f.Exists() {
		p.add(KindDevbox, "", "devbox.json is missing")
		return nil
	}
	on, err := readFile(p.b.devboxPath())
	if err != nil {
		return err
	}
	if !f.Equal(on) {
		p.add(KindDevbox, "", fmt.Sprintf("devbox.json differs from the Frappe v%d toolchain", p.b.Profile.Major))
	}
	return nil
}

// serviceConfig: the socket-only MariaDB and Redis configurations, and
// the link mariadbd reads its configuration through.
func (p *prober) serviceConfig() error {
	l := p.b.paths()
	var stale []string
	for path, want := range map[string]string{l.MariaDBConf: myCnf, l.RedisConf: redisConf(l)} {
		same, err := sameFile(path, []byte(want))
		if err != nil {
			return err
		}
		if !same {
			stale = append(stale, p.rel(path))
		}
	}
	if target, err := os.Readlink(myCnfLink(l)); err != nil || target != l.MariaDBConf {
		stale = append(stale, p.rel(myCnfLink(l)))
	}
	if len(stale) > 0 {
		slices.Sort(stale)
		p.add(KindServiceConfig, "", strings.Join(stale, ", ")+" missing or out of date")
	}
	return nil
}

// compose: the process-compose file matches the bench's services.
func (p *prober) compose() error {
	want, err := compose.Encode(services.Spec(p.b.Project.Root, p.b.Dir, p.b.Config))
	if err != nil {
		return err
	}
	path := p.b.paths().Compose
	same, err := sameFile(path, want)
	if err != nil {
		return err
	}
	if !same {
		p.add(KindCompose, "", p.rel(path)+" missing or out of date")
	}
	return nil
}

// commonConfig: the keys sync manages in common_site_config.json.
func (p *prober) commonConfig() error {
	path := p.b.commonConfigPath()
	have, err := siteconfig.Read(path)
	if err != nil {
		return err
	}
	if differ := differingKeys(have, commonConfig(p.b)); len(differ) > 0 {
		p.add(KindCommonConfig, "", p.rel(path)+": "+strings.Join(differ, ", ")+" differ")
	}
	return nil
}

// appsTxt: sites/apps.txt lists the included apps in order.
func (p *prober) appsTxt() error {
	same, err := sameFile(p.b.appsTxtPath(), []byte(appsTxt(p.b)))
	if err != nil {
		return err
	}
	if !same {
		p.add(KindAppsTxt, "", "sites/apps.txt does not list "+strings.Join(p.b.included(), ", ")+" in order")
	}
	return nil
}

// differingKeys returns the keys of want whose value in have differs,
// sorted. Values compare by their JSON form, so 8000 equals json.Number
// "8000".
func differingKeys(have, want map[string]any) []string {
	var out []string
	for k, w := range want {
		h, ok := have[k]
		if !ok || !sameJSON(h, w) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func sameJSON(a, b any) bool {
	ja, err := json.Marshal(a)
	if err != nil {
		return false
	}
	jb, err := json.Marshal(b)
	return err == nil && bytes.Equal(ja, jb)
}

// rel returns path relative to the bench, for reasons.
func (p *prober) rel(path string) string {
	if r, err := filepath.Rel(p.b.Dir, path); err == nil {
		return r
	}
	return path
}

// sameFile reports whether the file at path holds exactly want. A missing
// file is not the same.
func sameFile(path string, want []byte) (bool, error) {
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bytes.Equal(data, want), nil
}

func readFile(path string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, errs.Failure(errs.CodeFailure, "read "+path, err)
	}
	return data, nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
