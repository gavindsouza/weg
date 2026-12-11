package cmdutil

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/errs"
)

func TestParseKeyValues(t *testing.T) {
	got, err := ParseKeyValues([]string{"n=3", "name=Administrator", "items=[1,2]", `q={"a":true}`, "empty=", "eq=a=b"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"n": 3.0, "name": "Administrator", "items": []any{1.0, 2.0},
		"q": map[string]any{"a": true}, "empty": "", "eq": "a=b",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestParseKeyValuesUsage(t *testing.T) {
	for _, pair := range []string{"novalue", "=x"} {
		_, err := ParseKeyValues([]string{pair})
		if got := errs.ExitCode(err); got != errs.ExitUsage {
			t.Errorf("%q: exit code = %d, want %d", pair, got, errs.ExitUsage)
		}
	}
}

func TestReadJSONObject(t *testing.T) {
	got, err := ReadJSONObject(`{"a":1}`, nil)
	if err != nil || got["a"] != 1.0 {
		t.Fatalf("inline: %v, %v", got, err)
	}
	got, err = ReadJSONObject("-", strings.NewReader(`{"b":"x"}`))
	if err != nil || got["b"] != "x" {
		t.Fatalf("stdin: %v, %v", got, err)
	}
}

func TestReadJSONObjectInvalid(t *testing.T) {
	for _, arg := range []string{"{", "[1]", "null", `"s"`} {
		_, err := ReadJSONObject(arg, nil)
		if got := errs.ExitCode(err); got != errs.ExitUsage {
			t.Errorf("%q: exit code = %d, want %d", arg, got, errs.ExitUsage)
		}
	}
}
