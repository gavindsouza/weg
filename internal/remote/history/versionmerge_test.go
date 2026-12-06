package history

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

func TestMergeVersions_GlobalOrder(t *testing.T) {
	// Two already-sorted streams; merge must interleave by creation, then name.
	a := strings.NewReader(
		`{"name":"a1","creation":"2024-01-01 00:00:00"}` + "\n" +
			`{"name":"a2","creation":"2024-01-03 00:00:00"}` + "\n")
	b := strings.NewReader(
		`{"name":"b1","creation":"2024-01-02 00:00:00"}` + "\n" +
			`{"name":"b2","creation":"2024-01-03 00:00:00"}` + "\n")

	var got []string
	err := mergeVersions([]io.Reader{a, b}, func(v site.VersionRecord) error {
		got = append(got, v.Name)
		return nil
	})
	if err != nil {
		t.Fatalf("merge error: %v", err)
	}
	// 2024-01-03 tie broken by name: a2 before b2.
	want := []string{"a1", "b1", "a2", "b2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestMergeVersions_EmptyAndSingle(t *testing.T) {
	var got []string
	err := mergeVersions(
		[]io.Reader{strings.NewReader(""), strings.NewReader(`{"name":"x","creation":"2024-01-01 00:00:00"}` + "\n")},
		func(v site.VersionRecord) error { got = append(got, v.Name); return nil },
	)
	if err != nil {
		t.Fatalf("merge error: %v", err)
	}
	if len(got) != 1 || got[0] != "x" {
		t.Fatalf("got %v", got)
	}
}

// A truncated trailing line drains the other stream fully, then surfaces the error.
func TestMergeVersions_TruncatedStream(t *testing.T) {
	good := strings.NewReader(`{"name":"g1","creation":"2024-01-01 00:00:00"}` + "\n")
	bad := strings.NewReader(`{"name":"b1","creation":"2024-01-02 00:00:00"}` + "\n" + `{"name":"b2","creat`)

	var got []string
	err := mergeVersions([]io.Reader{good, bad}, func(v site.VersionRecord) error {
		got = append(got, v.Name)
		return nil
	})
	if err == nil {
		t.Fatal("expected decode error from truncated stream")
	}
	// Both complete records still delivered before the error surfaced.
	if strings.Join(got, ",") != "g1,b1" {
		t.Fatalf("got %v, want [g1 b1]", got)
	}
}

// A Version staged twice in a row in one stream, as a page served again
// across a keyset boundary leaves it, is emitted once; records weg derives
// carry no name and all pass.
func TestMergeVersions_DropsRepeatInStream(t *testing.T) {
	a := strings.NewReader(
		`{"name":"a1","creation":"2024-01-01 00:00:00"}` + "\n" +
			`{"name":"a1","creation":"2024-01-01 00:00:00"}` + "\n" +
			`{"name":"","creation":"2024-01-02 00:00:00"}` + "\n" +
			`{"name":"","creation":"2024-01-02 00:00:00"}` + "\n" +
			`{"name":"a2","creation":"2024-01-03 00:00:00"}` + "\n")
	b := strings.NewReader(`{"name":"a2","creation":"2024-01-03 00:00:00"}` + "\n")

	var got []string
	err := mergeVersions([]io.Reader{a, b}, func(v site.VersionRecord) error {
		got = append(got, v.Name)
		return nil
	})
	if err != nil {
		t.Fatalf("merge error: %v", err)
	}
	// Only repeats within one stream are dropped: b's a2 is another stream's.
	if want := "a1,,,a2,a2"; strings.Join(got, ",") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, ","), want)
	}
}

// The keyset takes each row once, skips rows older than its creation and
// names the rows taken at it, which the next page leaves out.
func TestKeysetTake(t *testing.T) {
	var k keyset
	if f := k.page("Version", []any{"base"}); len(f) != 1 {
		t.Fatalf("first page = %v; want the base filters", f)
	}
	for _, row := range []struct {
		name, creation string
		want           bool
	}{
		{"v1", "2024-01-01 00:00:00", true},
		{"v2", "2024-01-02 00:00:00", true},
		{"v3", "2024-01-02 00:00:00", true},
		{"v2", "2024-01-02 00:00:00", false}, // served again
		{"v0", "2024-01-01 00:00:00", false}, // before the keyset
	} {
		if got := k.take(row.name, row.creation); got != row.want {
			t.Errorf("take(%s, %s) = %v, want %v", row.name, row.creation, got, row.want)
		}
	}
	f := k.page("Version", []any{"base"})
	want := []any{
		"base",
		[]any{"Version", "creation", ">=", "2024-01-02 00:00:00"},
		[]any{"Version", "name", "not in", []any{"v2", "v3"}},
	}
	if fmt.Sprint(f) != fmt.Sprint(want) || k.atCreation != 2 {
		t.Errorf("next page = %v with %d taken; want %v, 2", f, k.atCreation, want)
	}
}
