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

// Run starts the automatic runs and the daily history pruning, until ctx
// ends.
func (m *Manager) Run(ctx context.Context) {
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
			m.Stop()
			return
		case <-m.wake:
		case <-prune.C:
			m.prune()
		case <-fire:
			m.auto(ctx, cfg)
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

// auto runs the scheduled providers one after the other. A test already
// running (started by hand) makes it skip this slot.
func (m *Manager) auto(ctx context.Context, cfg Config) {
	m.runList(ctx, cfg, Auto)
}

// RunScheduleNow runs the scheduled providers now, in the background.
func (m *Manager) RunScheduleNow() error {
	m.mu.Lock()
	busy := m.live.Running
	m.mu.Unlock()
	if busy {
		return ErrBusy
	}
	go m.runList(context.Background(), m.Config(), Manual)
	return nil
}

func (m *Manager) runList(ctx context.Context, cfg Config, trigger string) {
	providers := []string{cfg.Schedule.Provider}
	if cfg.Schedule.Provider == Both {
		providers = []string{Cloudflare, Iperf3}
	}
	for _, p := range providers {
		if ctx.Err() != nil {
			return
		}
		if err := m.Start(p, cfg.IperfServer, trigger); err != nil {
			log.Printf("%s %s test skipped: %v", trigger, p, err)
			return
		}
		m.wait()
	}
}
