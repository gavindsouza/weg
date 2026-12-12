//go:build !linux

package services

import "errors"

// errUnsupported reports that this platform does not expose process start
// times, so no recorded group can be verified.
var errUnsupported = errors.New("process start times are not read on this platform")

func startTime(int) (uint64, error) { return 0, errUnsupported }

func bootID() (string, error) { return "", errUnsupported }

func groupMembers(int) ([]member, error) { return nil, errUnsupported }
