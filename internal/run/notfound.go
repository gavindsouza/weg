package run

import (
	"errors"
	"io/fs"
	"os/exec"
)

// IsNotFound reports whether err says the program to start does not exist:
// it is not on PATH, or the path given does not name a file.
func IsNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}
