//go:build windows

package auth

import (
	"errors"
	"syscall"
	"unsafe"
)

var getDiskFreeSpaceExW = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func readDiskSpace(path string) (uint64, uint64, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var available, total uint64
	result, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&available)),
		uintptr(unsafe.Pointer(&total)),
		0,
	)
	if result == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return 0, 0, callErr
		}
		return 0, 0, errors.New("GetDiskFreeSpaceExW failed")
	}
	if total == 0 {
		return 0, 0, errors.New("filesystem reports zero capacity")
	}
	if available > total {
		available = total
	}
	return available, total, nil
}
