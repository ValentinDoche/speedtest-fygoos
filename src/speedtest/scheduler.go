package speedtest

import (
	"context"
	"log"
	"time"
)

// inQuiet tells whether hour h falls in the quiet hours [from, to).
func inQuiet(s Schedule, h int) bool {
	if !s.QuietOn || s.QuietFrom == s.QuietTo {
		return false
	}
	if s.QuietFrom < s.QuietTo {
		return h >= s.QuietFrom && h < s.QuietTo
	}
	return h >= s.QuietFrom || h < s.QuietTo
}

// NextRun is the first slot after now: every s.Every minutes from local
// midnight, outside the quiet hours. A day whose slots are all quiet gets one
// run at the end of the quiet hours. Zero when the schedule is off.
func NextRun(now time.Time, s Schedule) time.Time {
	if !s.On || s.Every <= 0 {
		return time.Time{}
	}
	var next time.Time
	// add keeps the earliest slot after now. On a clock change two slots can
	// be the same instant, or not in order.
	add := func(t time.Time) {
		if t.After(now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	for d := 0; d < 3; d++ {
		// at is a time of that day on the clock, whatever the clock changes.
		at := func(min int) time.Time { return onClock(now, d, min) }
		allowed := false
		for min := 0; min < 24*60; min += s.Every {
			if t := at(min); !inQuiet(s, t.Hour()) {
				allowed = true
				add(t)
			}
		}
		if t := at(s.QuietTo * 60); !allowed && !inQuiet(s, t.Hour()) {
			add(t)
		}
	}
	return next
}

// onClock is the time min minutes after 0:00 on the clock, d days after now's
// day. When the clock skips that time (it goes forward), it is the moment of
// the change, the first one after it: time.Date alone may give an earlier
// time, even on the day before.
func onClock(now time.Time, d, min int) time.Time {
	date := func(loc *time.Location) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+d, 0, min, 0, 0, loc)
	}
	t := date(now.Location())
	want := date(time.UTC)
	got := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
	from, to := t.ZoneBounds()
	switch {
	case got.Before(want) && !to.IsZero():
		return to
	case got.After(want) && !from.IsZero():
		return from
	}
	return t
}

// NextRunTime is the time of the next automatic run (zero if none).
func (m *Manager) NextRunTime() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nextRun
}

// Run starts the automatic runs and the history pruning, until ctx ends. The
// Manager is closed then.
func (m *Manager) Run(ctx context.Context) {
	// At once, even while this loop waits for an automatic run.
	context.AfterFunc(ctx, m.Close)
	prune := time.NewTicker(6 * time.Hour)
	defer prune.Stop()
	m.prune()
	var fired time.Time // the last slot
	for {
		cfg := m.Config()
		now := m.opts.Now()
		after := now
		if early := fired.Sub(now); early > 0 && early < time.Minute {
			after = fired // the clock was set back a little: not the same slot twice
		}
		next := NextRun(after, cfg.Schedule)
		m.mu.Lock()
		m.nextRun = next
		m.mu.Unlock()
		var fire <-chan time.Time
		var timer *time.Timer
		if !next.IsZero() {
			timer = time.NewTimer(next.Sub(now))
			fire = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			m.Close()
			return
		case <-m.wake:
		case <-prune.C:
			m.prune()
		case <-fire:
			fired = next
			m.auto(cfg)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (m *Manager) prune() {
	if err := m.store.Prune(m.Config().KeepDays, m.opts.Now()); err != nil {
		log.Printf("prune history: %v", err)
	}
}

// auto runs the scheduled providers and waits for them. Tests already running
// (started by hand) make it skip this slot.
func (m *Manager) auto(cfg Config) {
	if err := m.startSeries(Auto, scheduled(cfg)...); err != nil {
		log.Printf("automatic run skipped: %v", err)
		return
	}
	m.wait()
}

// RunScheduleNow runs the scheduled providers now, in the background.
func (m *Manager) RunScheduleNow() error {
	return m.startSeries(Manual, scheduled(m.Config())...)
}

// scheduled lists the tests of one automatic run.
func scheduled(cfg Config) []test {
	providers := []string{cfg.Schedule.Provider}
	if cfg.Schedule.Provider == Both {
		providers = []string{Cloudflare, Iperf3}
	}
	var tests []test
	for _, p := range providers {
		tests = append(tests, test{provider: p, server: cfg.Schedule.IperfServer})
	}
	return tests
}
