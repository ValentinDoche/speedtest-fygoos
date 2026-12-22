package speedtest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"
)

// Live is the test in progress, for the UI.
type Live struct {
	Running  bool    `json:"running"`
	Provider string  `json:"provider"`
	Server   string  `json:"server"`
	Phase    string  `json:"phase"`
	Rate     float64 `json:"rate"`
	Elapsed  float64 `json:"elapsed"` // seconds in this phase
	Partial  Result  `json:"partial"`
	Stopped  bool    `json:"stopped,omitempty"` // the last test was stopped by the user
	Index    int     `json:"index,omitempty"`   // test of the series, from 1
	Total    int     `json:"total,omitempty"`   // tests in the series
}

// Scrape is the last /metrics request.
type Scrape struct {
	Time time.Time `json:"time"`
	From string    `json:"from"`
}

// Options of a Manager.
type Options struct {
	DataDir   string
	Providers map[string]Provider // by name; nil = Cloudflare and iperf3
	Now       func() time.Time
}

// Manager runs tests (one at a time), keeps the history and the settings,
// and starts the automatic runs.
type Manager struct {
	opts      Options
	providers map[string]Provider
	store     *Store
	cfgPath   string
	wake      chan struct{}

	mu         sync.Mutex
	cfg        Config
	cfgUnread  bool     // config.json could not be read: never write over it
	warnings   []string // for the UI, Warn constants
	live       Live
	phaseStart time.Time
	cancel     context.CancelFunc
	done       chan struct{}
	runs       map[[2]string]int // provider, ok|failed
	scrape     *Scrape
	nextRun    time.Time
}

// New loads the settings and the history from the data folder. On a bad file
// it starts with what it could read and returns the error too.
func New(opts Options) (*Manager, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	providers := opts.Providers
	if providers == nil {
		providers = map[string]Provider{Cloudflare: NewCloudflare(), Iperf3: NewIperf3()}
	}
	m := &Manager{
		opts: opts, providers: providers,
		cfgPath: filepath.Join(opts.DataDir, "config.json"),
		wake:    make(chan struct{}, 1),
		runs:    map[[2]string]int{},
	}
	store, err := OpenStore(filepath.Join(opts.DataDir, "results.jsonl"))
	m.store = store
	cerr := m.loadConfig()
	return m, errors.Join(err, cerr)
}

// loadConfig reads the settings; the caller holds mu, or is New.
func (m *Manager) loadConfig() error {
	cfg, err := LoadConfig(m.cfgPath)
	m.cfg = cfg
	reset := errors.Is(err, ErrConfigReset)
	m.cfgUnread = err != nil && !reset
	if reset {
		m.warnings = append(m.warnings, WarnConfigReset)
	}
	return err
}

// Config returns a copy of the settings.
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Update changes the settings with fn, validates and saves them.
func (m *Manager) Update(fn func(*Config)) error {
	m.mu.Lock()
	if m.cfgUnread {
		if err := m.loadConfig(); m.cfgUnread {
			m.mu.Unlock()
			return fmt.Errorf("read settings: %w", err)
		}
	}
	c := m.cfg
	fn(&c)
	if err := c.Validate(); err != nil {
		m.mu.Unlock()
		return err
	}
	if err := c.Save(m.cfgPath); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("save settings: %w", err)
	}
	m.cfg = c
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return m.store.Prune(c.KeepDays, m.opts.Now())
}

// Start runs one test in the background. server is used by iperf3.
func (m *Manager) Start(provider, server, trigger string) error {
	p, ok := m.providers[provider]
	if !ok {
		return ErrUnknownProvider
	}
	if provider == Iperf3 {
		if _, _, err := ParseServer(server); err != nil {
			return err
		}
	} else {
		server = ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live.Running {
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.done = make(chan struct{})
	m.live = Live{Running: true, Provider: provider, Server: server, Phase: PhasePing,
		Partial: Result{Provider: provider, Server: server}}
	m.phaseStart = m.opts.Now()
	go m.run(ctx, p, provider, server, trigger, m.done)
	return nil
}

func (m *Manager) run(ctx context.Context, p Provider, provider, server, trigger string, done chan struct{}) {
	defer close(done)
	start := m.opts.Now()
	res, err := p.Run(ctx, server, func(phase string, rate float64, partial Result) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if phase != m.live.Phase {
			m.phaseStart = m.opts.Now()
		}
		m.live.Phase, m.live.Rate, m.live.Partial = phase, rate, partial
		if partial.Server != "" {
			m.live.Server = partial.Server
		}
	})
	res.ID, res.Time, res.Provider, res.Trigger = start.UnixMilli(), start, provider, trigger
	if res.Server == "" {
		res.Server = server
	}
	if ctx.Err() != nil {
		// Stopped: not a result, whatever the provider returned.
		log.Printf("%s test stopped", provider)
		m.mu.Lock()
		m.live = Live{Phase: PhaseDone, Provider: provider, Stopped: true,
			Partial: stoppedResult(res, m.live.Partial, m.live.Phase)}
		m.cancel = nil
		m.mu.Unlock()
		return
	}
	out := "ok"
	if err != nil {
		out = "failed"
		res.Error = err.Error()
		log.Printf("%s test failed: %v", provider, err)
	}
	// Saved first: when the UI sees the end of the test, the result is there.
	if err := m.store.Add(res); err != nil {
		log.Printf("save result: %v", err)
	}
	m.mu.Lock()
	m.live = Live{Phase: PhaseDone, Provider: provider, Partial: res}
	m.cancel = nil
	m.runs[[2]string{provider, out}]++
	m.mu.Unlock()
}

// stoppedResult is what a stopped test had measured, from the provider's
// answer or else from its last report, and the phase it was in.
func stoppedResult(res, reported Result, phase string) Result {
	for _, v := range []struct {
		to   *float64
		from float64
	}{{&res.Ping, reported.Ping}, {&res.Jitter, reported.Jitter}, {&res.Down, reported.Down}, {&res.Up, reported.Up}} {
		if *v.to == 0 {
			*v.to = v.from
		}
	}
	res.Error, res.Code, res.Phase = "", "", phase
	return res
}

// Stop cancels the test in progress and waits for it.
func (m *Manager) Stop() {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

// wait blocks until the test in progress (if any) ends.
func (m *Manager) wait() {
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

// History returns the results of the last days (0: all), oldest first.
func (m *Manager) History(days int) []Result {
	if days <= 0 {
		return m.store.Since(time.Time{})
	}
	return m.store.Since(m.opts.Now().AddDate(0, 0, -days))
}

// Scraped records a /metrics request.
func (m *Manager) Scraped(from string) {
	m.mu.Lock()
	m.scrape = &Scrape{Time: m.opts.Now(), From: from}
	m.mu.Unlock()
}
