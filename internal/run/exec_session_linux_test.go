package run

import (
	"os"
	"strings"
	"testing"
)

// A Session child whose standard input is a terminal gets that terminal as
// its controlling terminal; one reading the null device has none. Field 7
// of /proc/<pid>/stat is the controlling terminal's device number.
func TestSessionControllingTerminal(t *testing.T) {
	t.Parallel()
	_, slave := openPty(t)
	for name, stdin := range map[string]*os.File{"pty": slave, "null": nil} {
		c := sh("cat /proc/$$/stat")
		c.Session = true
		if stdin != nil {
			c.Stdin = stdin
		}
		out, err := Exec{}.Output(t.Context(), c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		stat := strings.TrimSpace(string(out))
		tty := statField(t, stat, 7)
		if sid, pid := statField(t, stat, 6), strings.Fields(stat)[0]; sid != pid {
			t.Errorf("%s: session %s, want the child's pid %s", name, sid, pid)
		}
		if got := tty != "0"; got != (stdin != nil) {
			t.Errorf("%s: controlling terminal %s", name, tty)
		}
	}
}
