package run

import "golang.org/x/sys/unix"

// termiosRequest is the ioctl that reads a terminal's attributes; it fails
// on anything that is not a terminal.
const termiosRequest = unix.TIOCGETA
