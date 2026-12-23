package speedtest

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata" // the same zones on every machine
)

func paris(t *testing.T) *time.Location { return zone(t, "Europe/Paris") }

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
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

func TestASlotTheClockSkipsRunsAtTheChange(t *testing.T) {
	for _, c := range []struct {
		zone          string
		start         time.Time // the evening before, read in the zone
		every, length int       // minutes
		want          []string
	}{
		// 6 September 2026: 0:00 becomes 1:00.
		{"America/Santiago", time.Date(2026, 9, 5, 20, 0, 0, 0, time.UTC), 1440, 48 * 60, []string{"06 01:00 -03", "07 00:00 -03"}},
		{"America/Santiago", time.Date(2026, 9, 5, 22, 30, 0, 0, time.UTC), 60, 4 * 60, []string{"05 23:00 -04", "06 01:00 -03", "06 02:00 -03", "06 03:00 -03"}},
		// 8 March 2026: 2:00 becomes 3:00.
		{"America/New_York", time.Date(2026, 3, 8, 0, 45, 0, 0, time.UTC), 30, 150, []string{"08 01:00 EST", "08 01:30 EST", "08 03:00 EDT", "08 03:30 EDT", "08 04:00 EDT"}},
		// 4 October 2026: 2:00 becomes 2:30.
		{"Australia/Lord_Howe", time.Date(2026, 10, 4, 0, 30, 0, 0, time.UTC), 60, 3 * 60, []string{"04 01:00 +1030", "04 02:30 +11", "04 03:00 +11"}},
	} {
		loc := zone(t, c.zone)
		start := time.Date(c.start.Year(), c.start.Month(), c.start.Day(), c.start.Hour(), c.start.Minute(), 0, 0, loc)
		wantSlots(t, slots(start, start.Add(time.Duration(c.length)*time.Minute), Schedule{On: true, Every: c.every}), c.want...)
	}
}

func TestEveryScheduleRunsEveryDayOutsideTheQuietHours(t *testing.T) {
	hours := []int{0, 1, 2, 3, 4, 7, 12, 22, 23} // the clock changes between 23:00 and 3:00
	for name, days := range map[string][]string{ // the clock changes, and an ordinary day
		"Europe/Paris":        {"2026-03-29", "2026-10-25", "2026-12-20"},
		"America/New_York":    {"2026-03-08", "2026-11-01"},
		"America/Santiago":    {"2026-09-06", "2026-04-04", "2026-04-05"},
		"Australia/Lord_Howe": {"2026-10-04", "2026-04-05"}, // by 30 minutes
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			loc := zone(t, name)
			for _, date := range days {
				noon, err := time.ParseInLocation("2006-01-02 15:04", date+" 12:00", loc)
				if err != nil {
					t.Fatal(err)
				}
				onDay := func(at time.Time) bool { return at.Format(time.DateOnly) == date }
				before := noon.Add(-14 * time.Hour) // on the eve
				var clock []int                     // the hours this day has
				for at := before; at.Before(noon.AddDate(0, 0, 1)); at = at.Add(30 * time.Minute) {
					if onDay(at) {
						clock = append(clock, at.Hour())
					}
				}
				for _, every := range Intervals {
					for _, from := range hours {
						for _, to := range hours {
							s := Schedule{On: true, Every: every, QuietOn: true, QuietFrom: from, QuietTo: to}
							runs := 0
							for now := before; ; {
								next := NextRun(now, s)
								if !next.After(now) || inQuiet(s, next.Hour()) || next.Sub(now) > 50*time.Hour {
									t.Fatalf("%s, %+v: after %v comes %v", name, s, now, next)
								}
								if onDay(next) {
									runs++
								}
								if next.After(noon) || runs > 1 {
									break
								}
								now = next
							}
							// None only when the clock skips all the allowed hours.
							if runs == 0 && slices.ContainsFunc(clock, func(h int) bool { return !inQuiet(s, h) }) {
								t.Fatalf("%s, %+v: no run on %s", name, s, date)
							}
						}
					}
				}
			}
		})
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
