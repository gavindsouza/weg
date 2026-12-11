package creds

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSecretNeverPrints(t *testing.T) {
	const value = "hunter2"
	s := Secret(value)
	c := Credential{Key: "key", Secret: s, Source: SourceFile}
	var out []string
	for _, verb := range []string{"%s", "%v", "%+v", "%#v", "%q", "%x", "%X", "%d", "%10s", "%-8v", "%T"} {
		out = append(out, fmt.Sprintf(verb, s), fmt.Sprintf(verb, c), fmt.Sprintf(verb, &c))
	}
	out = append(out, s.String(), s.GoString(), fmt.Sprint(s, c), fmt.Sprintln(c))
	// Through any, as --json output reaches it.
	js, err := json.Marshal([]any{c, s})
	if err != nil {
		t.Fatal(err)
	}
	text, err := s.MarshalText()
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, string(js), string(text))
	for _, o := range out {
		if strings.Contains(o, value) {
			t.Errorf("secret printed: %q", o)
		}
	}
	if string(js) != `[{"Key":"key","Secret":"[redacted]","Source":"file"},"[redacted]"]` {
		t.Errorf("JSON = %s", js)
	}
	if fmt.Sprintf("%s|%#v|%d", s, s, s) != "[redacted]|[redacted]|[redacted]" {
		t.Errorf("formats = %s|%#v|%d", s, s, s)
	}
	if s.Reveal() != value {
		t.Errorf("Reveal = %q", s.Reveal())
	}
}
