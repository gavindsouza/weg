package wegtoml

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const wegBlock = `[tool.weg.frappe]
version = "16"
database = "mariadb"

[tool.weg.apps.shop]
path = "."

[[tool.weg.sites]]
name = "shop.localhost"
default = true
apps = ["frappe", "shop"]
`

func TestReplaceToolWegGolden(t *testing.T) {
	in := read(t, filepath.Join("edit", "replace-tool-weg.pyproject.in"))
	out, err := ReplaceToolWeg(in, []byte(wegBlock))
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "edit", "replace-tool-weg.pyproject.golden")
	if *update {
		if werr := os.WriteFile(golden, out, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("output differs from %s:\n--- got\n%s--- want\n%s", golden, out, want)
	}
	for _, keep := range []string{
		"# pyproject.toml for the shop app.", "# Lint settings sit between weg's tables.",
		"[tool.ruff]", "[tool.bench.frappe-dependencies]", "# Trailing note about the file.",
	} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("lost %q", keep)
		}
	}
	for _, gone := range []string{"compatibility", "[tool.weg.dev]", "the old spelling", "Which Frappe versions"} {
		if strings.Contains(string(out), gone) {
			t.Errorf("kept %q", gone)
		}
	}
	if cfg, derr := Decode(pyprojectFile, out); derr != nil || cfg.Frappe.Version != "16" {
		t.Errorf("result does not read back: %+v, %v", cfg, derr)
	}
	again, err := ReplaceToolWeg(out, []byte(wegBlock))
	if err != nil || !bytes.Equal(again, out) {
		t.Errorf("replacing twice is not stable: %v\n%s", err, again)
	}
}

func TestReplaceToolWegAppends(t *testing.T) {
	cases := map[string]string{
		"no tool table":     "[project]\nname = \"shop\"\n",
		"no trailing break": "[project]\nname = \"shop\"",
		"empty file":        "",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := ReplaceToolWeg([]byte(in), []byte(wegBlock))
			if err != nil {
				t.Fatal(err)
			}
			if in == "" {
				if string(out) != wegBlock {
					t.Errorf("empty file:\n%s", out)
				}
				return
			}
			if !strings.HasSuffix(string(out), "\n"+wegBlock) {
				t.Errorf("block not appended:\n%s", out)
			}
			if !strings.Contains(string(out), "\n\n[tool.weg.frappe]") {
				t.Errorf("no blank line before the block:\n%s", out)
			}
		})
	}
}

func TestReplaceToolWegRefusesDottedKeys(t *testing.T) {
	cases := map[string]string{
		"inside [tool]": "[tool]\nweg.frappe.version = \"15\"\n",
		"at the top":    "tool.weg.frappe.version = \"15\"\n",
		"inline":        "[tool]\nweg = { frappe = { version = \"15\" } }\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if out, err := ReplaceToolWeg([]byte(in), []byte(wegBlock)); err == nil {
				t.Errorf("replaced a dotted block:\n%s", out)
			} else if !strings.Contains(err.Error(), "by hand") {
				t.Errorf("error does not say what to do: %v", err)
			}
		})
	}
}

func TestReplaceToolWegRefusesBadInput(t *testing.T) {
	if _, err := ReplaceToolWeg([]byte("[project\n"), []byte(wegBlock)); err == nil {
		t.Error("accepted a pyproject that does not parse")
	}
	const project = "[project]\nname = \"a\"\n"
	if _, err := ReplaceToolWeg([]byte(project), []byte("[tool.weg.frappe]\nbogus = 1\n")); err == nil {
		t.Error("accepted a block with an unknown key")
	}
}

func TestQuote(t *testing.T) {
	got, err := Quote("a \"b\"\n\\")
	if err != nil || got != `"a \"b\"\n\\"` {
		t.Errorf("Quote = %q, %v", got, err)
	}
}
