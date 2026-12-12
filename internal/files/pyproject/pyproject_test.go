package pyproject

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestDecodeReadsRequiresPythonAndFrappeDependencies(t *testing.T) {
	src := `[project]
name = "erpnext"
requires-python = ">=3.14"
dependencies = ["frappe"]

[tool.bench.frappe-dependencies]
frappe = ">=16.60.0,<17.0.0"

[tool.ruff]
line-length = 110
`
	got, err := Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got.RequiresPython != ">=3.14" {
		t.Errorf("requires-python = %q", got.RequiresPython)
	}
	want := map[string]string{"frappe": ">=16.60.0,<17.0.0"}
	if !maps.Equal(got.FrappeDependencies, want) {
		t.Errorf("frappe-dependencies = %v, want %v", got.FrappeDependencies, want)
	}
}

func TestDecodeWithoutTheTablesIsEmpty(t *testing.T) {
	got, err := Decode([]byte("[build-system]\nrequires = [\"flit_core\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.RequiresPython != "" || got.FrappeDependencies != nil || got.DevDependencies != nil {
		t.Errorf("Decode = %+v, want nothing set", got)
	}
}

func TestDecodeReadsDevDependencies(t *testing.T) {
	src := `[project]
name = "frappe"

[tool.bench.dev-dependencies]
coverage = "~=6.5.0"
Faker = "~=18.10.1"
`
	got, err := Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"coverage": "~=6.5.0", "Faker": "~=18.10.1"}
	if !maps.Equal(got.DevDependencies, want) {
		t.Errorf("dev-dependencies = %v, want %v", got.DevDependencies, want)
	}
}

func TestDecodeReadsFrappesBranches(t *testing.T) {
	for branch, want := range map[string]string{
		"version-15": ">=3.11,<3.15",
		"version-16": ">=3.14,<3.15",
	} {
		path := filepath.Join("..", "..", "frappe", "compat", "testdata", "frappe", branch, "pyproject.toml")
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(src)
		if err != nil {
			t.Fatal(err)
		}
		if got.RequiresPython != want {
			t.Errorf("%s: requires-python = %q, want %q", branch, got.RequiresPython, want)
		}
		if got.FrappeDependencies != nil {
			t.Errorf("%s: frappe-dependencies = %v, want none", branch, got.FrappeDependencies)
		}
	}
}

func TestDecodeRefusesBadFiles(t *testing.T) {
	for name, src := range map[string]string{
		"not toml":          "[project\n",
		"python not string": "[project]\nrequires-python = 3\n",
		"dependency table":  "[tool.bench]\nfrappe-dependencies = \"frappe\"\n",
		"dependency range":  "[tool.bench.frappe-dependencies]\nfrappe = 16\n",
		"dev table":         "[tool.bench]\ndev-dependencies = \"coverage\"\n",
		"dev specifier":     "[tool.bench.dev-dependencies]\ncoverage = 6\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode([]byte(src))
			if code := errs.ToPayload(err).Code; err == nil || code != errs.CodeConfig {
				t.Errorf("Decode = %v (code %q), want a config error", err, code)
			}
		})
	}
}
