package util

import (
	"fmt"
	"sync/atomic"
	"time"
)

var (
	ChinaLoc = time.FixedZone("CST", 8*3600)
	location atomic.Pointer[time.Location]
)

func init() { location.Store(ChinaLoc) }

func SetTimeLocation(name string) error {
	if name == "" {
		location.Store(ChinaLoc)
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return fmt.Errorf("load timezone %q: %w", name, err)
	}
	location.Store(loc)
	return nil
}

func Location() *time.Location { return location.Load() }
func Now() time.Time           { return time.Now().In(Location()) }
