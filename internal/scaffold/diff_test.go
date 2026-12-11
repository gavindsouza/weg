package scaffold

import (
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	lines := func(n int, edit map[int]string) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			if s, ok := edit[i]; ok {
				b.WriteString(s)
			} else {
				b.WriteString("line" + string(rune('0'+i%10)) + "-" + string(rune('a'+i)))
			}
			b.WriteString("\n")
		}
		return b.String()
	}
	cases := []struct {
		name, old, new, want string
	}{
		{"equal", "a\nb\n", "a\nb\n", ""},
		{"both empty", "", "", ""},
		{"add to empty", "", "a\n", "@@ -0,0 +1 @@\n+a\n"},
		{"remove all", "a\n", "", "@@ -1 +0,0 @@\n-a\n"},
		{"change one line", "a\nb\nc\n", "a\nB\nc\n", "@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"},
		{"append", "a\n", "a\nb\n", "@@ -1 +1,2 @@\n a\n+b\n"},
		{"missing final newline", "a", "a\n", "@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+a\n"},
		{
			"far apart changes make two hunks",
			lines(20, nil), lines(20, map[int]string{2: "X\n"[:1], 19: "Y"}),
			"@@ -1,5 +1,5 @@\n line1-b\n-line2-c\n+X\n line3-d\n line4-e\n line5-f\n" +
				"@@ -16,5 +16,5 @@\n line6-q\n line7-r\n line8-s\n-line9-t\n+Y\n line0-u\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Diff([]byte(c.old), []byte(c.new)); got != c.want {
				t.Errorf("Diff:\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

func TestDiffMergesNearbyChanges(t *testing.T) {
	old := "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	got := Diff([]byte(old), []byte("1\nx\n3\n4\n5\n6\n7\ny\n9\n"))
	if strings.Count(got, "@@ -") != 1 {
		t.Errorf("changes six lines apart should share a hunk:\n%s", got)
	}
}

func TestDiffAppliesBack(t *testing.T) {
	old, new := "a\nb\nc\nd\ne\n", "b\nc\nX\nd\ne\nf\n"
	got := Diff([]byte(old), []byte(new))
	var rebuilt []string
	for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if strings.HasPrefix(l, "@@") {
			continue
		}
		if l[0] == ' ' || l[0] == '+' {
			rebuilt = append(rebuilt, l[1:])
		}
	}
	if strings.Join(rebuilt, "\n")+"\n" != new {
		t.Errorf("the + and context lines do not rebuild new:\n%s", got)
	}
}
