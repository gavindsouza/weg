package toolchain

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrependPathOnlyWhenBinDirExists(t *testing.T) {
	sb := newSandbox(t)
	calls := 0
	setenv := func(k, v string) error {
		calls++
		return sb.setenv(k, v)
	}

	if err := PrependPath(sb.env(nil).Getenv, setenv); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || sb.vars["PATH"] != "/usr/bin:/bin" {
		t.Errorf("PATH = %q after %d setenv calls, want it unchanged with no BinDir", sb.vars["PATH"], calls)
	}
}

func TestPrependPathAddsBinDirOnceAndNoNixDir(t *testing.T) {
	sb := newSandbox(t)
	bin := filepath.Join(sb.home, ".local", "share", "weg", "tools", "bin")
	writeExec(t, filepath.Join(bin, "devbox"))
	writeExec(t, filepath.Join(sb.home, ".nix-profile", "bin", "nix"))
	getenv := sb.env(nil).Getenv

	for range 2 {
		if err := PrependPath(getenv, sb.setenv); err != nil {
			t.Fatal(err)
		}
	}

	if got, want := sb.vars["PATH"], bin+string(os.PathListSeparator)+"/usr/bin:/bin"; got != want {
		t.Errorf("PATH = %q, want %q", got, want)
	}
	for _, dir := range filepath.SplitList(sb.vars["PATH"]) {
		if strings.Contains(dir, ".nix-profile") || strings.HasPrefix(dir, "/nix/") {
			t.Errorf("PATH holds the Nix directory %s", dir)
		}
	}
}

func TestPrependPathKeepsAnEqualEntry(t *testing.T) {
	sb := newSandbox(t)
	bin := filepath.Join(sb.home, ".local", "share", "weg", "tools", "bin")
	writeExec(t, filepath.Join(bin, "uv"))
	sb.vars["PATH"] = "/usr/bin:" + bin + "/"
	if err := PrependPath(sb.env(nil).Getenv, sb.setenv); err != nil {
		t.Fatal(err)
	}
	if got := sb.vars["PATH"]; got != "/usr/bin:"+bin+"/" {
		t.Errorf("PATH = %q, want it unchanged when it already holds BinDir", got)
	}
}

func TestPrependPathEmptyPathAndErrors(t *testing.T) {
	sb := newSandbox(t)
	bin := filepath.Join(sb.home, ".local", "share", "weg", "tools", "bin")
	writeExec(t, filepath.Join(bin, "uv"))
	sb.vars["PATH"] = ""
	if err := PrependPath(sb.env(nil).Getenv, sb.setenv); err != nil {
		t.Fatal(err)
	}
	if sb.vars["PATH"] != bin {
		t.Errorf("PATH = %q, want only BinDir", sb.vars["PATH"])
	}

	sb.vars["PATH"] = "/usr/bin"
	boom := errors.New("boom")
	err := PrependPath(sb.env(nil).Getenv, func(string, string) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("PrependPath error = %v, want the setenv error", err)
	}

	if err := PrependPath(func(string) string { return "" }, sb.setenv); err == nil {
		t.Error("PrependPath without HOME succeeded")
	}
}
