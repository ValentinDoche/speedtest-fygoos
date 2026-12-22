package speedtest

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata" // Europe/Paris on every machine
)

func paris(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// slots lists the runs from start (excluded) to end (excluded).
func slots(start, end time.Time, s Schedule) []string {
	var out []string
	for t := NextRun(start, s); !t.IsZero() && t.Before(end); t = NextRun(t, s) {
		out = append(out, t.Format("02 15:04 MST"))
	}
	return out
}

func wantSlots(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("slots = %q\nwant    %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("slots = %q\nwant    %q", got, want)
		}
	}
}

func TestADailyRunInTheQuietHoursWaitsForTheirEnd(t *testing.T) {
	s := Schedule{On: true, Every: 1440, QuietOn: true, QuietFrom: 22, QuietTo: 6}
	start := time.Date(2026, 12, 20, 13, 0, 0, 0, paris(t))
	wantSlots(t, slots(start, start.AddDate(0, 0, 3), s), "21 06:00 CET", "22 06:00 CET", "23 06:00 CET")

	s.QuietFrom, s.QuietTo = 23, 13 // 0:00 and 12:00 are both quiet
	s.Every = 720
	wantSlots(t, slots(start, start.AddDate(0, 0, 3), s), "21 13:00 CET", "22 13:00 CET")
}

func TestQuietHoursOnlySkipWhenAnotherSlotOfTheDayIsAllowed(t *testing.T) {
	s := Schedule{On: true, Every: 360, QuietOn: true, QuietFrom: 22, QuietTo: 7}
	start := time.Date(2026, 12, 20, 19, 0, 0, 0, paris(t))
	// Nothing at 07:00: 12:00 and 18:00 are allowed.
	wantSlots(t, slots(start, start.AddDate(0, 0, 1), s), "21 12:00 CET", "21 18:00 CET")
}

func TestSlotsStayOnTheClockWhenItGoesForward(t *testing.T) {
	loc := paris(t) // 29 March 2026: 02:00 becomes 03:00
	start := time.Date(2026, 3, 28, 23, 59, 0, 0, loc)
	end := time.Date(2026, 3, 30, 0, 0, 0, 0, loc)
	wantSlots(t, slots(start, end, Schedule{On: true, Every: 360}),
		"29 00:00 CET", "29 06:00 CEST", "29 12:00 CEST", "29 18:00 CEST")

	// 02:00 does not exist, its run is the one of 03:00.
	wantSlots(t, slots(start, start.Add(5*time.Hour), Schedule{On: true, Every: 60}),
		"29 00:00 CET", "29 01:00 CET", "29 03:00 CEST", "29 04:00 CEST", "29 05:00 CEST")

	daily := Schedule{On: true, Every: 1440, QuietOn: true, QuietFrom: 22, QuietTo: 6}
	wantSlots(t, slots(start, end, daily), "29 06:00 CEST")
}

func TestSlotsStayOnTheClockWhenItGoesBack(t *testing.T) {
	loc := paris(t) // 25 October 2026: 03:00 becomes 02:00
	start := time.Date(2026, 10, 24, 23, 59, 0, 0, loc)
	end := time.Date(2026, 10, 26, 0, 0, 0, 0, loc)
	wantSlots(t, slots(start, end, Schedule{On: true, Every: 360}),
		"25 00:00 CEST", "25 06:00 CET", "25 12:00 CET", "25 18:00 CET")

	// 02:00 comes twice, for one run.
	hourly := slots(start, end, Schedule{On: true, Every: 60})
	if len(hourly) != 24 {
		t.Errorf("hourly runs = %d, want 24: %q", len(hourly), hourly)
	}

	daily := Schedule{On: true, Every: 1440, QuietOn: true, QuietFrom: 22, QuietTo: 6}
	wantSlots(t, slots(start, end, daily), "25 06:00 CET")
}

func TestEveryScheduleHasANextRunOutsideTheQuietHours(t *testing.T) {
	loc := paris(t)
	hours := []int{0, 1, 2, 3, 4, 7, 12, 22, 23} // the clock changes between 1:00 and 3:00
	for _, day := range []time.Time{
		time.Date(2026, 3, 28, 12, 0, 0, 0, loc), time.Date(2026, 10, 24, 12, 0, 0, 0, loc), time.Date(2026, 12, 20, 12, 0, 0, 0, loc),
	} {
		for _, every := range Intervals {
			for _, from := range hours {
				for _, to := range hours {
					s := Schedule{On: true, Every: every, QuietOn: true, QuietFrom: from, QuietTo: to}
					now := day
					for range 4 {
						next := NextRun(now, s)
						if !next.After(now) || inQuiet(s, next.Hour()) || next.Sub(now) > 50*time.Hour {
							t.Fatalf("%+v: after %v comes %v", s, now, next)
						}
						now = next
					}
				}
			}
		}
	}
}

func TestASlotIsNotRunTwiceWhenTheClockIsSetBackALittle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The clock reads 50 ms before the slot, then stays there: the timer
		// fires, the test ends at once and the slot still looks ahead.
		slot := time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local)
		m, err := New(Options{DataDir: t.TempDir(), Now: func() time.Time { return slot.Add(-50 * time.Millisecond) },
			Providers: map[string]Provider{Cloudflare: fake{}, Iperf3: fake{}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Update(func(c *Config) { c.Schedule.On = true }); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go m.Run(ctx)
		for deadline := time.Now().Add(10 * time.Second); len(m.History(0)) == 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no automatic run")
			}
		}
		time.Sleep(300 * time.Millisecond)
		cancel()
		h := m.History(0)
		if len(h) != 1 || h[0].Trigger != Auto {
			t.Fatalf("history = %+v, want one automatic run", h)
		}
		if next := m.NextRunTime(); !next.Equal(slot.Add(6 * time.Hour)) {
			t.Errorf("next run = %v", next)
		}
	})
}
