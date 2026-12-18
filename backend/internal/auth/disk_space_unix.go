//go:build linux || darwin

package auth

import (
	"errors"
	"fmt"
	"math"
	"syscall"
)

// readDiskSpace reports capacity visible to the service account on the
// filesystem that contains path. Bavail is used rather than Bfree because
// blocks reserved for root are not available to the application user.
func readDiskSpace(path string) (uint64, uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	if stat.Bsize <= 0 {
		return 0, 0, errors.New("filesystem block size is not positive")
	}
	if stat.Bavail > stat.Blocks {
		return 0, 0, fmt.Errorf("filesystem reports invalid free blocks: available=%d total=%d", stat.Bavail, stat.Blocks)
	}
	blockSize := uint64(stat.Bsize)
	if stat.Blocks > math.MaxUint64/blockSize {
		return 0, 0, errors.New("filesystem capacity overflows byte count")
	}
	total := stat.Blocks * blockSize
	if total == 0 {
		return 0, 0, errors.New("filesystem reports zero capacity")
	}
	return stat.Bavail * blockSize, total, nil
}
