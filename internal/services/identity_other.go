//go:build !linux

package services

func startTime(int) (uint64, error) { return 0, errUnsupported }

func bootID() (string, error) { return "", errUnsupported }

func groupMembers(int) ([]member, error) { return nil, errUnsupported }
