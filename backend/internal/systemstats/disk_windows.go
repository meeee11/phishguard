//go:build windows

package systemstats

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// DiskSpaceForPath reports the capacity of the volume that contains path.
func DiskSpaceForPath(path string) (DiskSpace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return DiskSpace{}, err
	}
	pathPtr, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return DiskSpace{}, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &available, &total, &free); err != nil {
		return DiskSpace{}, err
	}
	return DiskSpace{TotalBytes: total, FreeBytes: free, AvailableBytes: available}, nil
}
