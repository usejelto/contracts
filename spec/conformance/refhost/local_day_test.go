package main

import (
	"math/big"
	"testing"
)

func heartbeatsSent(h *sleepHarness) int {
	count := 0
	for _, batch := range h.sent() {
		for _, event := range batch {
			if event.N == "heartbeat" {
				count++
			}
		}
	}
	return count
}

func TestLocalDayIndexUsesTheOffsetInForceAtTheInstant(t *testing.T) {
	clock := NewClock()
	for _, tc := range []struct {
		zone string
		at   int64
		want string
	}{
		{"UTC", 1793671200000, "20760"},
		{"America/Los_Angeles", 1793671200000, "20759"}, // Monday 18:00, already Tuesday in UTC
		{"America/Los_Angeles", 1793518200000, "20758"}, // Sunday 00:30 daylight time
		{"America/Los_Angeles", 1793604600000, "20758"}, // Sunday 23:30 standard time, 24 h later
		{"Asia/Kolkata", 1793644200000, "20760"},        // 18:30Z is midnight in India
		{"Asia/Kolkata", 1793644199999, "20759"},
		{"America/Los_Angeles", -1, "-1"},
	} {
		t.Setenv("TZ", tc.zone)
		if got := clock.LocalDayIndex(big.NewInt(tc.at)); got != tc.want {
			t.Errorf("%s at %d: day %s, want %s", tc.zone, tc.at, got, tc.want)
		}
	}
	far, _ := new(big.Int).SetString("99999999999999999999", 10)
	if got, want := clock.LocalDayIndex(far), dayIndex(far); got != want {
		t.Errorf("past every calendar: %s, want the UTC day %s", got, want)
	}
}

// A state written before the local day existed must not make an SDK update send
// a heartbeat of its own.
func TestStateWithoutALocalDaySendsNoExtraHeartbeat(t *testing.T) {
	h := newSleepHarness(t)
	t.Setenv("TZ", "America/Los_Angeles")
	h.store.Load()
	h.store.Update(func(state *State) { state.LastHeartbeatDay = h.sdk.clock.DayIndex() })
	h.sdk.Init("prd_conform001", "")
	h.host.sleep(3000)
	if got := heartbeatsSent(h); got != 0 {
		t.Fatalf("%d heartbeat(s) after an SDK update on the same UTC day, want none", got)
	}
	if got, want := h.store.Get().LastHeartbeatLocalDay, h.sdk.clock.LocalDayIndex(h.sdk.clock.Now()); got != want {
		t.Fatalf("local day %q was not filled in, want %s", got, want)
	}
}

func TestRunningProcessSeesAChangedTimeZone(t *testing.T) {
	h := newSleepHarness(t)
	h.sdk.Init("prd_conform001", "")
	h.host.sleep(3000)
	before := heartbeatsSent(h)
	// The pin is an exact UTC midnight, so any zone behind UTC is a day earlier.
	t.Setenv("TZ", "America/Los_Angeles")
	h.host.sleep(1000)
	if got := heartbeatsSent(h); got != before+1 {
		t.Fatalf("%d heartbeats after the zone changed, want %d", got, before+1)
	}
	h.host.sleep(1000)
	if got := heartbeatsSent(h); got != before+1 {
		t.Fatalf("the changed zone kept sending: %d heartbeats, want %d", got, before+1)
	}
}
