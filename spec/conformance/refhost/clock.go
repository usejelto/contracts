package main

import (
	"math/big"
	"os"
	"sync"
	"time"
	_ "time/tzdata" // C3c names its zone; a Windows runner has no zone files to read it from
)

// millisPerDay is the UTC day the daily heartbeat (C3) is
// keyed on. A day index is floor(ms / 86_400_000), which is the UTC calendar
// day for every value including negative ones (math/big's Div is Euclidean, so
// it floors for a positive divisor) -- and a pre-epoch clock is exactly what
// C15b sends.
var millisPerDay = big.NewInt(86_400_000)

// Clock is the SDK's clock abstraction (spec/sdk-conformance.md §3). It is
// arbitrary precision because C15 forbids correcting the host clock
// and C15b sends one past int64: saturating into an int64 would be a
// correction.
type Clock struct {
	mu     sync.Mutex
	pinned bool
	now    *big.Int // virtual milliseconds, when pinned

	zone       *time.Location
	zoneName   string
	zoneReadAt time.Time
}

// zoneMaxAge bounds how long a running process keeps a device time zone the
// user has since changed (C3c). Go itself reads the zone once per process.
const zoneMaxAge = time.Minute

// NewClock returns the real wall clock, or a pinned one at unixMS.
func NewClock() *Clock { return &Clock{} }

// Pin fixes the clock at a decimal millisecond literal. It is the JELTO_NOW
// frame: from here the clock moves only when Advance is called.
func (c *Clock) Pin(millis *big.Int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pinned, c.now = true, new(big.Int).Set(millis)
}

func (c *Clock) Pinned() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pinned
}

// Now is the client wall clock in milliseconds (spec/wire-v1.md §3 `t`).
func (c *Clock) Now() *big.Int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pinned {
		return big.NewInt(time.Now().UnixMilli())
	}
	return new(big.Int).Set(c.now)
}

// Advance moves a pinned clock forward. It is what `sleep <ms>` does under
// JELTO_NOW; on the real clock it does nothing and the caller really sleeps.
func (c *Clock) Advance(millis int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pinned {
		return
	}
	c.now.Add(c.now, big.NewInt(millis))
}

// DayIndex is the UTC day the clock is in, as a decimal string. A string
// rather than a formatted date because a clock past int64 has no
// representation as a time.Time, and the heartbeat rule only needs the days to
// be DISTINCT, not printable.
func (c *Clock) DayIndex() string {
	return dayIndex(c.Now())
}

func dayIndex(now *big.Int) string {
	return new(big.Int).Div(now, millisPerDay).String()
}

// LocalDayIndex is the device's local calendar day at `now`, as a decimal
// string: floor((ms + the zone's UTC offset at that instant) / 86 400 000).
func (c *Clock) LocalDayIndex(now *big.Int) string {
	return localDay(now, c.offset(now)).String()
}

// NextLocalMidnight is when that day ends if the offset does not change first;
// the pump re-reads the clock long before a wrong guess could matter.
func (c *Clock) NextLocalMidnight(now *big.Int) *big.Int {
	offset := c.offset(now)
	next := new(big.Int).Add(localDay(now, offset), big.NewInt(1))
	return next.Mul(next, millisPerDay).Sub(next, big.NewInt(offset))
}

func localDay(now *big.Int, offset int64) *big.Int {
	return new(big.Int).Div(after(now, offset), millisPerDay)
}

// maxZonedMS is the last instant every platform's calendar can hold. Past it
// (C15b) there is no local calendar day to speak of and the offset is zero.
const maxZonedMS = 8_640_000_000_000_000

// offset is the device zone's UTC offset at `now`, in milliseconds.
func (c *Clock) offset(now *big.Int) int64 {
	if !now.IsInt64() || now.Int64() > maxZonedMS || now.Int64() < -maxZonedMS {
		return 0
	}
	_, seconds := time.UnixMilli(now.Int64()).In(c.location()).Zone()
	return int64(seconds) * 1000
}

func (c *Clock) location() *time.Location {
	c.mu.Lock()
	defer c.mu.Unlock()
	name, named := os.LookupEnv("TZ")
	if c.zone != nil && name == c.zoneName && time.Since(c.zoneReadAt) < zoneMaxAge {
		return c.zone
	}
	c.zone, c.zoneName, c.zoneReadAt = readZone(name, named), name, time.Now()
	return c.zone
}

func readZone(name string, named bool) *time.Location {
	if named {
		if zone, err := time.LoadLocation(name); err == nil {
			return zone
		}
		return time.Local
	}
	if raw, err := os.ReadFile("/etc/localtime"); err == nil {
		if zone, err := time.LoadLocationFromTZData("Local", raw); err == nil {
			return zone
		}
	}
	return time.Local
}

// after returns now + millis.
func after(now *big.Int, millis int64) *big.Int {
	return new(big.Int).Add(now, big.NewInt(millis))
}

// due reports whether now has reached at (a nil `at` is never due).
func due(now, at *big.Int) bool {
	return at != nil && now.Cmp(at) >= 0
}

// untilMillis returns at - now clamped to [0, ...] as an int64 of
// milliseconds, saturating rather than wrapping. It is only ever used to size a
// REAL timer, so saturating at a value far beyond any test's patience is
// harmless; the authoritative comparison is always `due` on the big values.
func untilMillis(now, at *big.Int) int64 {
	if at == nil {
		return -1
	}
	delta := new(big.Int).Sub(at, now)
	if delta.Sign() <= 0 {
		return 0
	}
	if !delta.IsInt64() {
		return int64(1) << 40
	}
	return delta.Int64()
}
