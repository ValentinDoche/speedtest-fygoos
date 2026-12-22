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
// midnight, outside the quiet hours. Zero when the schedule is off.
func NextRun(now time.Time, s Schedule) time.Time {
	if !s.On || s.Every <= 0 {
		return time.Time{}
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for d := 0; d < 3; d++ {
		midnight := day.AddDate(0, 0, d)
		for min := 0; min < 24*60; min += s.Every {
			t := midnight.Add(time.Duration(min) * time.Minute)
			if t.After(now) && !inQuiet(s, t.Hour()) {
				return t
			}
		}
	}
	return time.Time{} // every hour is quiet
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
	for {
		cfg := m.Config()
		next := NextRun(m.opts.Now(), cfg.Schedule)
		m.mu.Lock()
		m.nextRun = next
		m.mu.Unlock()
		var fire <-chan time.Time
		var timer *time.Timer
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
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
		tests = append(tests, test{provider: p, server: cfg.IperfServer})
	}
	return tests
}
