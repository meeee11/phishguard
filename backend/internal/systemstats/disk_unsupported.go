//go:build !windows && !aix && !android && !darwin && !dragonfly && !freebsd && !linux

package systemstats

import "errors"

// DiskSpaceForPath reports that filesystem capacity is unavailable on an
// unsupported platform. The operations endpoint remains usable without it.
func DiskSpaceForPath(string) (DiskSpace, error) {
	return DiskSpace{}, errors.New("disk capacity is not supported on this platform")
}
