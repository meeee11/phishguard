//go:build aix || android || darwin || dragonfly || freebsd || linux

package systemstats

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// DiskSpaceForPath reports the capacity of the filesystem that contains path.
func DiskSpaceForPath(path string) (DiskSpace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return DiskSpace{}, err
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(abs, &stat); err != nil {
		return DiskSpace{}, err
	}
	blockSize := uint64(stat.Bsize)
	return DiskSpace{
		TotalBytes:     uint64(stat.Blocks) * blockSize,
		FreeBytes:      uint64(stat.Bfree) * blockSize,
		AvailableBytes: uint64(stat.Bavail) * blockSize,
	}, nil
}
