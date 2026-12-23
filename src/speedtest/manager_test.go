package speedtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

// script is a provider driven by the test: it reports one value, tells it has
// started, then waits for the test to be stopped or released.
type script struct {
	started chan string   // receives the server at each start
	release chan struct{} // one message lets one test finish
	// onStop is what the provider answers once stopped.
	onStop func(ctx context.Context) (Result, error)
}

func newScript() *script {
	return &script{started: make(chan string, 10), release: make(chan struct{}, 10)}
}

func (s *script) Run(ctx context.Context, server string, report Report) (Result, error) {
	r := Result{Ping: 7, Jitter: 1, Down: 9e8}
	report(PhaseUpload, 5e8, r)
	s.started <- server
	select {
	case <-ctx.Done():
		if s.onStop != nil {
			return s.onStop(ctx)
		}
		return Result{}, ctx.Err()
	case <-s.release:
		r.Up = 5e8
		return r, nil
	}
}

func scripted(t *testing.T, cloudflare, iperf Provider) *Manager {
	t.Helper()
	m, err := New(Options{DataDir: t.TempDir(), Providers: map[string]Provider{Cloudflare: cloudflare, Iperf3: iperf}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m
}

func await(t *testing.T, started chan string) string {
	t.Helper()
	select {
	case s := <-started:
		return s
	case <-time.After(time.Minute):
		t.Fatal("the test did not start")
		return ""
	}
}

func TestAStoppedTestIsNeverAResultWhateverTheProviderAnswers(t *testing.T) {
	full := Result{Ping: 7, Jitter: 1, Down: 9e8, Up: 2e7}
	for name, onStop := range map[string]func(context.Context) (Result, error){
		"success with a partial speed": func(context.Context) (Result, error) { return full, nil },
		"canceled":                     func(ctx context.Context) (Result, error) { return Result{}, ctx.Err() },
		"an error of its own":          func(context.Context) (Result, error) { return full, errors.New("upload: closed connection") },
	} {
		t.Run(name, func(t *testing.T) {
			p := newScript()
			p.onStop = onStop
			m := scripted(t, p, p)
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			await(t, p.started)
			m.Stop()

			if h := m.History(0); len(h) != 0 {
				t.Errorf("history = %+v", h)
			}
			if out := m.Metrics(); strings.Contains(out, "provider=") {
				t.Errorf("metrics count a stopped test:\n%s", out)
			}
			live := m.View(true, "").Live
			if live.Running || !live.Stopped {
				t.Errorf("live = %+v, want stopped", live)
			}
			if r := live.Partial; r.Ping != 7 || r.Down != 9e8 || r.Error != "" || r.Phase != PhaseUpload {
				t.Errorf("partial = %+v, want the values measured so far", r)
			}

			// The next test clears the mark.
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			await(t, p.started)
			if live := m.View(true, "").Live; live.Stopped || !live.Running {
				t.Errorf("live = %+v", live)
			}
			p.release <- struct{}{}
			m.wait()
			if h := m.History(0); len(h) != 1 {
				t.Errorf("history = %+v", h)
			}
		})
	}
}

// bothManager has a schedule of both providers, not on.
func bothManager(t *testing.T) (m *Manager, cloudflare, iperf *script) {
	t.Helper()
	cloudflare, iperf = newScript(), newScript()
	m = scripted(t, cloudflare, iperf)
	if err := m.Update(func(c *Config) { c.Schedule.Provider = Both }); err != nil {
		t.Fatal(err)
	}
	return m, cloudflare, iperf
}

func TestStopEndsTheWholeSeries(t *testing.T) {
	m, cloudflare, iperf := bothManager(t)
	if err := m.RunScheduleNow(); err != nil {
		t.Fatal(err)
	}
	await(t, cloudflare.started)
	m.Stop()
	m.wait()
	if len(iperf.started) != 0 {
		t.Error("the second test started after Stop")
	}
	live := m.View(true, "").Live
	if live.Running || !live.Stopped || live.Index != 1 || live.Total != 2 {
		t.Errorf("live = %+v", live)
	}
	if h := m.History(0); len(h) != 0 {
		t.Errorf("history = %+v", h)
	}
}

func TestStopBetweenTwoTestsKeepsTheFirstAndCancelsTheSecond(t *testing.T) {
	m, cloudflare, iperf := bothManager(t)
	// Stop comes while the first result is being written to the history.
	write := m.store.open
	m.store.open = func() (io.WriteCloser, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel() // what Stop does, then it waits
		return write()
	}
	if err := m.RunScheduleNow(); err != nil {
		t.Fatal(err)
	}
	await(t, cloudflare.started)
	cloudflare.release <- struct{}{}
	m.wait()

	if len(iperf.started) != 0 {
		t.Error("the second test started after Stop")
	}
	if h := m.History(0); len(h) != 1 || !h[0].OK() {
		t.Errorf("history = %+v, want the first test", h)
	}
	live := m.View(true, "").Live
	if live.Running || !live.Stopped || live.Index != 2 || live.Provider != Iperf3 || live.Partial.Down != 0 {
		t.Errorf("live = %+v", live)
	}
	if err := m.Start(Iperf3, "lan-pc", Manual); err != nil {
		t.Errorf("start after a stopped series: %v", err)
	}
}

func TestASeriesIsBusyUntilItsLastTestAndTellsWhereItIs(t *testing.T) {
	m, cloudflare, iperf := bothManager(t)
	if err := m.RunScheduleNow(); err != nil {
		t.Fatal(err)
	}
	busy := func() {
		t.Helper()
		if err := m.Start(Cloudflare, "", Manual); !errors.Is(err, ErrBusy) {
			t.Errorf("Start = %v, want ErrBusy", err)
		}
		if err := m.RunScheduleNow(); !errors.Is(err, ErrBusy) {
			t.Errorf("RunScheduleNow = %v, want ErrBusy", err)
		}
	}
	for i, s := range []*script{cloudflare, iperf} {
		await(t, s.started)
		if live := m.View(true, "").Live; !live.Running || live.Index != i+1 || live.Total != 2 {
			t.Errorf("live of test %d = %+v", i+1, live)
		}
		busy()
		s.release <- struct{}{}
	}
	m.wait()
	if h := m.History(0); len(h) != 2 {
		t.Errorf("history = %+v", h)
	}
	if live := m.View(true, "").Live; live.Running || live.Stopped || live.Phase != PhaseDone {
		t.Errorf("live = %+v", live)
	}
}

func TestAFailedTestDoesNotEndTheSeries(t *testing.T) {
	iperf := newScript()
	iperf.release <- struct{}{}
	m := scripted(t, fake{err: errors.New("ping: no route")}, iperf)
	if err := m.Update(func(c *Config) { c.Schedule.Provider = Both }); err != nil {
		t.Fatal(err)
	}
	if err := m.RunScheduleNow(); err != nil {
		t.Fatal(err)
	}
	m.wait()
	if h := m.History(0); len(h) != 2 || h[0].OK() || !h[1].OK() {
		t.Errorf("history = %+v", h)
	}
}

func TestASingleTestHasNoSeriesPosition(t *testing.T) {
	p := newScript()
	m := scripted(t, p, p)
	if err := m.Start(Iperf3, "lan-pc", Manual); err != nil {
		t.Fatal(err)
	}
	await(t, p.started)
	if live := m.View(true, "").Live; live.Index != 0 || live.Total != 0 {
		t.Errorf("live = %+v", live)
	}
}

func TestStoppingTheServerEndsTheSeriesAndRefusesNewTests(t *testing.T) {
	m, cloudflare, iperf := bothManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { m.Run(ctx); close(ended) }()
	if err := m.RunScheduleNow(); err != nil {
		t.Fatal(err)
	}
	await(t, cloudflare.started)
	cancel()
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Fatal("Run did not end")
	}
	if len(iperf.started) != 0 {
		t.Error("the second test started")
	}
	if err := m.Start(Cloudflare, "", Manual); !errors.Is(err, ErrBusy) {
		t.Errorf("Start while the server stops = %v", err)
	}
}

// fixed is a provider answering r after reporting it.
type fixed struct {
	r    Result
	rate float64
	err  error
}

func (f fixed) Run(_ context.Context, _ string, report Report) (Result, error) {
	report(PhaseUpload, f.rate, f.r)
	return f.r, f.err
}

func TestImpossibleValuesMakeAFailedTest(t *testing.T) {
	for name, c := range map[string]struct {
		r    Result
		want string
	}{
		"infinite upload":   {Result{Ping: 7, Down: 9e8, Up: math.Inf(1)}, "upload: "},
		"NaN download":      {Result{Ping: 7, Down: math.NaN(), Up: 5e8}, "download: "},
		"negative download": {Result{Ping: 7, Down: -1, Up: 5e8}, "download: "},
		"NaN ping":          {Result{Ping: math.NaN(), Down: 9e8, Up: 5e8}, "ping: "},
	} {
		t.Run(name, func(t *testing.T) {
			m := scripted(t, fixed{r: c.r, rate: math.Inf(1)}, fake{})
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			m.wait()
			h := m.History(0)
			if len(h) != 1 || !strings.HasPrefix(h[0].Error, c.want) {
				t.Fatalf("history = %+v, want a failed test", h)
			}
			if _, err := json.Marshal(m.View(true, "")); err != nil {
				t.Errorf("api/state: %v", err)
			}
			if out := m.Metrics(); !strings.Contains(out, `speedtest_up{provider="cloudflare"} 0`) || strings.Contains(out, "speedtest_ping_seconds{") {
				t.Errorf("metrics:\n%s", out)
			}
			if again := openStore(t, m.store.path).Since(time.Time{}); len(again) != 1 {
				t.Errorf("after a restart: %+v", again)
			}
		})
	}
}

// coded is an error that knows its code and phase.
type coded struct{ code, phase string }

func (c coded) Error() string      { return "dial tcp 192.0.2.1:5201: refused" }
func (c coded) ErrorCode() string  { return c.code }
func (c coded) ErrorPhase() string { return c.phase }

func TestAFailedTestTellsWhyAndWhere(t *testing.T) {
	for name, c := range map[string]struct {
		err         error
		code, phase string
	}{
		"coded":                     {coded{CodeRefused, PhasePing}, CodeRefused, PhasePing},
		"coded, wrapped":            {fmt.Errorf("download: %w", coded{CodeRefused, PhasePing}), CodeRefused, PhasePing},
		"coded, no phase":           {fmt.Errorf("download: %w", coded{CodeTimeout, ""}), CodeTimeout, PhaseDownload},
		"phase in the message":      {errors.New("download: boom"), CodeInternal, PhaseDownload},
		"no phase in the message":   {errors.New("boom"), CodeInternal, PhaseUpload}, // the last reported
		"a phase later in the text": {errors.New("boom in ping: x"), CodeInternal, PhaseUpload},
	} {
		t.Run(name, func(t *testing.T) {
			m := scripted(t, fixed{r: Result{Ping: 7}, err: c.err}, fake{})
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			m.wait()
			h := openStore(t, m.store.path).Since(time.Time{})
			if len(h) != 1 || h[0].Code != c.code || h[0].Phase != c.phase || h[0].Error != c.err.Error() {
				t.Fatalf("saved = %+v, want code %s, phase %s and the raw error", h, c.code, c.phase)
			}
			if r := m.View(true, "").Live.Partial; r.Code != c.code || r.Phase != c.phase {
				t.Errorf("live.partial = %+v", r)
			}
		})
	}
}

func TestASlowDiskHoldsNeitherTheTestNorTheUI(t *testing.T) {
	p := newScript()
	m := scripted(t, p, p)
	saving, disk := make(chan Config, 2), make(chan struct{})
	m.save = func(c Config, path string) error {
		saving <- c
		<-disk
		return c.Save(path)
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- m.Update(func(c *Config) { c.KeepDays = 30 }) }()
	<-saving

	// While the disk is busy: the page, a whole test and its result.
	free := make(chan error, 1)
	go func() {
		err := m.Start(Cloudflare, "", Manual)
		p.release <- struct{}{}
		m.wait()
		if v := m.View(true, ""); err == nil && (v.Live.Phase != PhaseDone || v.Config.KeepDays != 90) {
			err = fmt.Errorf("live %+v, keepDays %d", v.Live, v.Config.KeepDays)
		}
		free <- err
	}()
	select {
	case err := <-free:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("everything waits for the disk")
	}

	// A second change waits for the first and keeps it.
	go func() { second <- m.Update(func(c *Config) { c.IperfServer = "192.168.1.20" }) }()
	select {
	case c := <-saving:
		t.Errorf("two writes at once: %+v", c)
	case <-time.After(50 * time.Millisecond):
	}
	close(disk)
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(m.cfgPath)
	if err != nil || got != m.Config() || got.KeepDays != 30 || got.IperfServer != "192.168.1.20" {
		t.Errorf("saved %+v, %v\nin memory %+v", got, err, m.Config())
	}
}
