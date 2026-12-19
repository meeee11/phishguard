// Package systemstats contains small, read-only operating-system probes used
// by the authenticated operations dashboard.
package systemstats

// DiskSpace is filesystem capacity for the volume containing a path.
type DiskSpace struct {
	TotalBytes     uint64
	FreeBytes      uint64
	AvailableBytes uint64
}
