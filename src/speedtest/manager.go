package speedtest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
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
	Index    int     `json:"index,omitempty"`   // test of the series, from 1 (absent for a single test)
	Total    int     `json:"total,omitempty"`   // tests in the series (absent for a single test)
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
	save      func(c Config, path string) error // Config.Save

	// cfgMu: one change of the settings at a time, the disk included. Taken
	// before mu, which is never held during a write: the tests need it.
	cfgMu sync.Mutex

	mu         sync.Mutex
	cfg        Config   // changes with cfgMu held too
	cfgUnread  bool     // config.json could not be read: never write over it
	warnings   []string // for the UI, Warn constants
	live       Live
	phaseStart time.Time
	cancel     context.CancelFunc // of the series in progress, nil when idle
	done       chan struct{}      // closed at the end of the series
	closed     bool               // the server stops: no new test
	runs       map[[2]string]int  // provider, ok|failed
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
		save:    Config.Save,
		runs:    map[[2]string]int{},
	}
	if os.Getenv(EnvDataFallback) == "1" {
		m.warnings = append(m.warnings, WarnDataFallback)
	}
	store, err := OpenStore(filepath.Join(opts.DataDir, "results.jsonl"))
	m.store = store
	cerr := m.loadConfig()
	return m, errors.Join(err, cerr)
}

// loadConfig reads the settings; the caller holds cfgMu, or is New.
func (m *Manager) loadConfig() error {
	cfg, err := LoadConfig(m.cfgPath)
	cfg.fill() // in memory: the file changes with the next saved setting
	m.mu.Lock()
	defer m.mu.Unlock()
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

// unread tells whether config.json could not be read.
func (m *Manager) unread() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfgUnread
}

// Update changes the settings with fn, validates and saves them.
func (m *Manager) Update(fn func(*Config)) error {
	m.cfgMu.Lock()
	defer m.cfgMu.Unlock()
	if m.unread() {
		if err := m.loadConfig(); m.unread() {
			return fmt.Errorf("read settings: %w", err)
		}
	}
	c := m.Config()
	fn(&c)
	c.fill()
	if err := c.Validate(); err != nil {
		return err
	}
	if err := m.save(c, m.cfgPath); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return m.store.Prune(c.KeepDays, m.opts.Now())
}

// test is one test of a series.
type test struct {
	provider, server string
	p                Provider
}

// Start runs one test in the background. server is used by iperf3.
func (m *Manager) Start(provider, server, trigger string) error {
	return m.startSeries(trigger, test{provider: provider, server: server})
}

// startSeries runs tests one after the other in the background. The Manager
// is busy from now to the end of the last one; Stop ends the whole series.
func (m *Manager) startSeries(trigger string, tests ...test) error {
	for i := range tests {
		t := &tests[i]
		p, ok := m.providers[t.provider]
		if !ok {
			return ErrUnknownProvider
		}
		t.p = p
		if t.provider != Iperf3 {
			t.server = ""
		} else if _, _, err := ParseServer(t.server); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil || m.closed {
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.done = cancel, make(chan struct{})
	m.show(tests, 0)
	go m.runSeries(ctx, trigger, tests, m.done)
	return nil
}

// show makes test i the one in progress; the caller holds mu.
func (m *Manager) show(tests []test, i int) {
	t := tests[i]
	m.live = Live{Running: true, Provider: t.provider, Server: t.server, Phase: PhasePing,
		Partial: Result{Provider: t.provider, Server: t.server}}
	if len(tests) > 1 {
		m.live.Index, m.live.Total = i+1, len(tests)
	}
	m.phaseStart = m.opts.Now()
}

func (m *Manager) runSeries(ctx context.Context, trigger string, tests []test, done chan struct{}) {
	defer close(done)
	for i, t := range tests {
		partial, stopped := m.run(ctx, t, trigger)
		m.mu.Lock()
		if !stopped && i+1 < len(tests) {
			m.show(tests, i+1)
			if ctx.Err() == nil {
				m.mu.Unlock()
				continue
			}
			partial, stopped = m.live.Partial, true // stopped between two tests
		}
		m.live = Live{Phase: PhaseDone, Provider: m.live.Provider, Partial: partial, Stopped: stopped,
			Index: m.live.Index, Total: m.live.Total}
		m.cancel()
		m.cancel = nil
		m.mu.Unlock()
		return
	}
}

// run does one test and saves its result. When it was stopped, nothing is
// saved: partial is what it had measured.
func (m *Manager) run(ctx context.Context, t test, trigger string) (partial Result, stopped bool) {
	provider, server := t.provider, t.server
	start := m.opts.Now()
	res, err := t.p.Run(ctx, server, func(phase string, rate float64, partial Result) {
		m.mu.Lock()
		defer m.mu.Unlock()
		dropBadValues(&partial)
		if !validValue(rate) {
			rate = 0
		}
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
	if bad := dropBadValues(&res); bad != "" && err == nil {
		err = fmt.Errorf("%s: impossible value measured", bad)
	}
	if ctx.Err() != nil {
		// Stopped: not a result, whatever the provider returned.
		log.Printf("%s test stopped", provider)
		m.mu.Lock()
		defer m.mu.Unlock()
		return stoppedResult(res, m.live.Partial, m.live.Phase), true
	}
	out := "ok"
	if err != nil {
		out = "failed"
		res.Error = err.Error()
		m.mu.Lock()
		res.Code, res.Phase = classify(err, m.live.Phase)
		m.mu.Unlock()
		log.Printf("%s test failed: %v", provider, err)
	}
	// Saved first: when the UI sees the end of the test, the result is there.
	if err := m.store.Add(res); err != nil {
		log.Printf("save result: %v", err)
	}
	m.mu.Lock()
	m.runs[[2]string{provider, out}]++
	m.mu.Unlock()
	return res, false
}

// codedError is an error of a provider that knows why (a Code constant) and
// where (a phase) the test failed.
type codedError interface {
	error
	ErrorCode() string
	ErrorPhase() string
}

// classify gives the code and the phase of a failed test. Without a
// codedError: CodeInternal, and the phase from the message ("download: ...")
// or else the one last reported.
func classify(err error, reported string) (code, phase string) {
	var c codedError
	if errors.As(err, &c) {
		code, phase = c.ErrorCode(), c.ErrorPhase()
	}
	if code == "" {
		code = CodeInternal
	}
	if phase == "" {
		phase = reported
		for _, p := range []string{PhasePing, PhaseDownload, PhaseUpload} {
			if strings.HasPrefix(err.Error(), p+": ") {
				phase = p
			}
		}
	}
	return code, phase
}

// validValue: a speed or a time that can be saved (JSON has no NaN or Inf).
func validValue(v float64) bool { return v >= 0 && !math.IsInf(v, 1) }

// dropBadValues sets impossible values to 0 and tells the phase of the first
// one ("" when all are good).
func dropBadValues(r *Result) (phase string) {
	for _, v := range []struct {
		value *float64
		phase string
	}{{&r.Ping, PhasePing}, {&r.Jitter, PhasePing}, {&r.Down, PhaseDownload}, {&r.Up, PhaseUpload}} {
		if !validValue(*v.value) {
			*v.value = 0
			if phase == "" {
				phase = v.phase
			}
		}
	}
	return phase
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

// Close stops the series in progress, waits for it and refuses new ones.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.Stop()
}

// Stop cancels the series in progress and waits for it.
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

// wait blocks until the series in progress (if any) ends.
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
