package services

import "errors"

// errUnsupported reports that this platform does not expose process start
// times, so no recorded group can be verified.
var errUnsupported = errors.New("process start times are not read on this platform")

// member is one process of a process group, by pid and kernel start time.
type member struct {
	Pid   int
	Start uint64
}
