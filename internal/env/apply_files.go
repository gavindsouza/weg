package env

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/files/compose"
	"github.com/gavindsouza/weg/internal/files/siteconfig"
	"github.com/gavindsouza/weg/internal/fsutil"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/services"
)

// The steps that write the bench's files. Each writes the value Compute
// compares the disk with, so a probe after it finds nothing to do.

// layout creates the bench directories, .weg under the project root and
// its .gitignore.
func (a *applier) layout(Step) error {
	for _, d := range a.b.layoutDirs() {
		if err := fsutil.MkdirAll(d); err != nil {
			return errs.Failure(errs.CodeFailure, "create "+a.b.rel(d), err)
		}
	}
	return writeText(filepath.Join(a.b.Project.Root, gitignorePath), a.b.gitignore())
}

// devbox writes devbox.json and installs its packages when the file
// changed or nothing was installed yet.
func (a *applier) devbox(Step) error {
	f, err := desiredDevbox(a.b)
	if err != nil {
		return err
	}
	changed := !f.Exists()
	if !changed {
		on, rerr := readFile(a.b.devboxPath())
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return rerr
		}
		changed = !f.Equal(on)
	}
	if changed {
		if err = f.Save(a.b.devboxPath()); err != nil {
			return err
		}
	}
	if !changed && isDir(filepath.Join(a.b.Dir, ".devbox")) {
		return nil
	}
	if err = a.run(run.Cmd{Name: "devbox", Args: []string{"install"}, Dir: a.b.Dir}); err != nil {
		return errs.Failure(errs.CodeFailure, "devbox install", err)
	}
	return nil
}

// serviceConfig writes the socket-only MariaDB and Redis configurations
// and links my.cnf where mariadbd reads it.
func (a *applier) serviceConfig(Step) error {
	l := a.b.paths()
	if err := writeText(l.MariaDBConf, myCnf); err != nil {
		return err
	}
	if err := writeText(l.RedisConf, redisConf(l)); err != nil {
		return err
	}
	link := myCnfLink(l)
	if target, err := os.Readlink(link); err == nil && target == l.MariaDBConf {
		return nil
	}
	if err := fsutil.Symlink(l.MariaDBConf, link); err != nil {
		return errs.Failure(errs.CodeFailure, "link "+link, err)
	}
	return nil
}

// compose writes the process-compose file for the bench's services.
func (a *applier) compose(Step) error {
	return compose.Write(a.b.paths().Compose, services.Spec(a.b.Project.Root, a.b.Dir, a.b.Config))
}

// commonConfig merges the managed keys into common_site_config.json.
func (a *applier) commonConfig(Step) error {
	_, err := siteconfig.Merge(a.b.commonConfigPath(), commonConfig(a.b))
	return err
}

// appsTxt writes sites/apps.txt.
func (a *applier) appsTxt(Step) error {
	return writeText(a.b.appsTxtPath(), appsTxt(a.b))
}

// writeText writes body to path atomically with mode 0644.
func writeText(path, body string) error {
	if err := fsutil.AtomicWriteString(path, body, 0o644); err != nil {
		return errs.Failure(errs.CodeFailure, "write "+path, err)
	}
	return nil
}
