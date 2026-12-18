//go:build !linux && !darwin && !windows

package auth

import (
	"errors"
	"runtime"
)

func readDiskSpace(string) (uint64, uint64, error) {
	return 0, 0, errors.New("disk space monitoring is not supported on " + runtime.GOOS)
}
