package util

import (
	"fmt"
	"time"

	"phishguard/internal/doctime"
)

var ChinaLoc = time.FixedZone("CST", 8*3600)

func init() {
	doctime.SetLocation(ChinaLoc)
}

func SetTimeLocation(name string) error {
	if name == "" {
		doctime.SetLocation(ChinaLoc)
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return fmt.Errorf("load timezone %q: %w", name, err)
	}
	doctime.SetLocation(loc)
	return nil
}

func Location() *time.Location { return doctime.Location() }
func Now() time.Time           { return time.Now().In(Location()) }
