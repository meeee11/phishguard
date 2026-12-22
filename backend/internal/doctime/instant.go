// Package doctime defines UTC Unix-millisecond instants and deployment-local calendar buckets.
package doctime

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	DateLayout     = "2006-01-02"
	maxEpochMillis = int64(253402300799999) // 9999-12-31T23:59:59.999Z
)

var dateLocation atomic.Pointer[time.Location]

// SetLocation configures the calendar timezone used by Instant.Date() so
// stored YYYY-MM-DD buckets match the application's configured timezone even
// when the host OS runs in UTC.
func SetLocation(loc *time.Location) { dateLocation.Store(loc) }

// Location returns the configured calendar timezone, falling back to time.Local.
func Location() *time.Location {
	if loc := dateLocation.Load(); loc != nil {
		return loc
	}
	return time.Local
}

type Instant struct{ time.Time }

func New(t time.Time) Instant { return Instant{Time: t} }
func Now() Instant            { return Instant{Time: time.Now()} }

func FromMillis(ms int64) (Instant, bool) {
	if ms <= 0 || ms > maxEpochMillis {
		return Instant{}, false
	}
	return Instant{Time: time.UnixMilli(ms)}, true
}

func (i Instant) Valid() bool {
	if i.IsZero() {
		return false
	}
	ms := i.UnixMilli()
	return ms > 0 && ms <= maxEpochMillis
}

func (i Instant) Encode() (int64, bool) {
	if !i.Valid() {
		return 0, false
	}
	return i.UnixMilli(), true
}

func (i Instant) Date() string {
	if !i.Valid() {
		return ""
	}
	return i.In(Location()).Format(DateLayout)
}

func (i Instant) SQLiteDate() string {
	if !i.Valid() {
		return ""
	}
	return i.UTC().Format(DateLayout)
}

func (i *Instant) setMillis(ms int64, allowZero bool) error {
	if allowZero && ms == 0 {
		*i = Instant{}
		return nil
	}
	v, ok := FromMillis(ms)
	if !ok {
		return fmt.Errorf("doctime: instant %d out of range", ms)
	}
	*i = v
	return nil
}

func (i *Instant) parseMillis(s string, allowZero bool) error {
	ms, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("doctime: parse instant %q: %w", s, err)
	}
	return i.setMillis(ms, allowZero)
}

func (i Instant) MarshalText() ([]byte, error) {
	ms, ok := i.Encode()
	if !ok {
		return nil, fmt.Errorf("doctime: cannot encode unset Instant")
	}
	return strconv.AppendInt(nil, ms, 10), nil
}

func (i *Instant) UnmarshalText(text []byte) error {
	if i == nil {
		return errors.New("doctime: UnmarshalText on nil Instant")
	}
	if len(text) == 0 {
		return errors.New("doctime: empty instant")
	}
	return i.parseMillis(string(text), false)
}

func (i Instant) MarshalJSON() ([]byte, error) {
	ms, ok := i.Encode()
	if !ok {
		return []byte("null"), nil
	}
	return strconv.AppendInt(nil, ms, 10), nil
}

func (i *Instant) UnmarshalJSON(data []byte) error {
	if i == nil {
		return errors.New("doctime: UnmarshalJSON on nil Instant")
	}
	if len(data) == 0 || string(data) == "null" {
		*i = Instant{}
		return nil
	}
	return i.parseMillis(string(data), true)
}

func (i *Instant) Scan(src any) error {
	if i == nil {
		return errors.New("doctime: Scan on nil Instant")
	}
	switch v := src.(type) {
	case nil:
		*i = Instant{}
		return nil
	case int64:
		return i.setMillis(v, true)
	case int:
		return i.setMillis(int64(v), true)
	case []byte:
		if len(v) == 0 {
			*i = Instant{}
			return nil
		}
		return i.parseMillis(string(v), true)
	case string:
		if v == "" {
			*i = Instant{}
			return nil
		}
		return i.parseMillis(v, true)
	default:
		return fmt.Errorf("doctime: cannot scan %T into Instant", src)
	}
}

func (i Instant) Value() (driver.Value, error) {
	if ms, ok := i.Encode(); ok {
		return ms, nil
	}
	return nil, nil
}

func instantOrdinal(i Instant) int64 {
	if ms, ok := i.Encode(); ok {
		return ms
	}
	return math.MinInt64
}

func (i Instant) After(other Instant) bool  { return instantOrdinal(i) > instantOrdinal(other) }
func (i Instant) Before(other Instant) bool { return instantOrdinal(i) < instantOrdinal(other) }
func (i Instant) Equal(other Instant) bool  { return instantOrdinal(i) == instantOrdinal(other) }

func (i Instant) String() string {
	if !i.Valid() {
		return "unset"
	}
	return i.UTC().Format("2006-01-02T15:04:05.000Z")
}

func (i Instant) Text() string {
	if !i.Valid() {
		return ""
	}
	return i.Format(time.RFC3339)
}
