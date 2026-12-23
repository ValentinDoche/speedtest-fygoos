package speedtest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestServerAcceptsHostPortAndPortRanges(t *testing.T) {
	cases := map[string]struct {
		host  string
		ports []int
	}{
		"iperf.example.org":         {"iperf.example.org", []int{5201}},
		" 192.168.1.20:5202 ":       {"192.168.1.20", []int{5202}},
		"ping.online.net:5200-5202": {"ping.online.net", []int{5200, 5201, 5202}},
		"[2001:db8::1]:5201":        {"2001:db8::1", []int{5201}},
		"2001:db8::1":               {"2001:db8::1", []int{5201}},
	}
	for in, want := range cases {
		host, ports, err := ParseServer(in)
		if err != nil || host != want.host || !slices.Equal(ports, want.ports) {
			t.Errorf("ParseServer(%q) = %q %v %v, want %q %v", in, host, ports, err, want.host, want.ports)
		}
	}
}

func TestServerRejectsBadValues(t *testing.T) {
	for _, in := range []string{"", "host:0", "host:70000", "host:5209-5200", "host:1-200", "http://x/", "a b"} {
		if _, _, err := ParseServer(in); !errors.Is(err, ErrBadServer) {
			t.Errorf("ParseServer(%q) error = %v, want ErrBadServer", in, err)
		}
	}
}

func TestIperfStreamIDsSkipTwo(t *testing.T) {
	got := []int{iperfStreamID(0), iperfStreamID(1), iperfStreamID(2), iperfStreamID(3)}
	if !slices.Equal(got, []int{1, 3, 4, 5}) {
		t.Fatalf("ids = %v", got)
	}
}

func TestLatencyIsTheMedianAndJitterTheMeanStep(t *testing.T) {
	ping, jitter := latency([]time.Duration{10 * time.Millisecond, 14 * time.Millisecond, 12 * time.Millisecond})
	if ping != 12 || jitter != 3 {
		t.Fatalf("ping %v jitter %v, want 12 and 3", ping, jitter)
	}
}

func TestNextRunFollowsTheIntervalFromMidnight(t *testing.T) {
	now := time.Date(2026, 12, 20, 13, 5, 0, 0, time.Local)
	s := Schedule{On: true, Every: 360}
	if got := NextRun(now, s); !got.Equal(time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
	s.Every = 30
	if got := NextRun(now, s); !got.Equal(time.Date(2026, 12, 20, 13, 30, 0, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
}

func TestNextRunSkipsQuietHoursAcrossMidnight(t *testing.T) {
	now := time.Date(2026, 12, 20, 23, 30, 0, 0, time.Local)
	s := Schedule{On: true, Every: 60, QuietOn: true, QuietFrom: 1, QuietTo: 7}
	if got := NextRun(now, s); !got.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
	now = time.Date(2026, 12, 21, 0, 30, 0, 0, time.Local)
	if got := NextRun(now, s); !got.Equal(time.Date(2026, 12, 21, 7, 0, 0, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
	s.QuietFrom, s.QuietTo = 22, 6
	now = time.Date(2026, 12, 20, 21, 30, 0, 0, time.Local)
	if got := NextRun(now, s); !got.Equal(time.Date(2026, 12, 21, 6, 0, 0, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
}

func TestNextRunIsZeroWhenOff(t *testing.T) {
	if got := NextRun(time.Now(), Schedule{Every: 60}); !got.IsZero() {
		t.Fatalf("next = %v", got)
	}
}

func TestStoreKeepsResultsAcrossRestartsAndPrunes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.jsonl")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for _, age := range []int{100, 40, 1} {
		at := now.AddDate(0, 0, -age)
		if err := s.Add(Result{ID: at.UnixMilli(), Time: at, Provider: Cloudflare, Down: 1e9}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Prune(90, now); err != nil {
		t.Fatal(err)
	}
	s2, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s2.Since(time.Time{})); got != 2 {
		t.Fatalf("results after prune and reload = %d, want 2", got)
	}
	if got := len(s2.Since(now.AddDate(0, 0, -30))); got != 1 {
		t.Fatalf("results of the last 30 days = %d, want 1", got)
	}
}

func TestConfigRejectsUnknownValuesAndFallsBackToDefaults(t *testing.T) {
	c := DefaultConfig()
	c.Schedule.Every = 7
	if err := c.Validate(); !errors.Is(err, ErrBadConfig) {
		t.Fatalf("err = %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"provider":"ookla"}`), 0o600) //nolint:errcheck
	got, err := LoadConfig(path)
	if err == nil || got.Provider != Cloudflare {
		t.Fatalf("LoadConfig = %+v, %v", got, err)
	}
}

// fake is a provider returning fixed values.
type fake struct{ err error }

func (f fake) Run(_ context.Context, server string, report Report) (Result, error) {
	r := Result{Provider: "fake", Server: "Paris (CDG)", Ping: 7, Jitter: 1.2, Down: 9.4e8, Up: 5.1e8}
	report(PhaseDownload, 5e8, r)
	return r, f.err
}

func newManager(t *testing.T) *Manager {
	t.Helper()
	m, err := New(Options{DataDir: t.TempDir(), Providers: map[string]Provider{
		Cloudflare: fake{}, Iperf3: fake{err: errors.New("connection refused")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestATestIsSavedAndShownInMetrics(t *testing.T) {
	m := newManager(t)
	if err := m.Start(Cloudflare, "", Manual); err != nil {
		t.Fatal(err)
	}
	m.wait()
	if err := m.Start(Iperf3, "lan-pc", Auto); err != nil {
		t.Fatal(err)
	}
	m.wait()
	h := m.History(0)
	if len(h) != 2 || !h[0].OK() || h[1].OK() || h[1].Trigger != Auto || h[0].ID == h[1].ID {
		t.Fatalf("history = %+v", h)
	}
	out := m.Metrics()
	for _, want := range []string{
		`speedtest_download_bits_per_second{provider="cloudflare"} 9.4e+08`,
		`speedtest_ping_seconds{provider="cloudflare"} 0.007`,
		`speedtest_up{provider="iperf3"} 0`,
		`speedtest_runs_total{provider="iperf3",result="failed"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics lack %q:\n%s", want, out)
		}
	}
}

func TestMetricsNeedTheTokenWhenOneIsSet(t *testing.T) {
	m := newManager(t)
	h := Handler(m, "/app/speedtest", "", NewAccess(peer{}.UID, nil))
	get := func(path, token string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := get("/metrics", ""); c != http.StatusNotFound {
		t.Fatalf("metrics off: %d", c)
	}
	m.Update(func(c *Config) { c.Metrics = Metrics{On: true, Token: "s3cret"} }) //nolint:errcheck
	if c := get("/metrics", ""); c != http.StatusUnauthorized {
		t.Fatalf("no token: %d", c)
	}
	if c := get("/app/speedtest/metrics", "s3cret"); c != http.StatusOK {
		t.Fatalf("token: %d", c)
	}
}

func TestChangesNeedTheFygoOSWindow(t *testing.T) {
	m := newManager(t)
	socket := false
	h := Handler(m, "/app/speedtest", "", NewAccess(func(*http.Request) (uint32, bool) { return 0, socket }, nil))
	post := func() int {
		r := httptest.NewRequest(http.MethodPost, "/app/speedtest/api/run", strings.NewReader(`{"provider":"cloudflare"}`))
		r.Header.Set("X-Requested-With", "speedtest")
		r.Header.Set("X-Trim-Isadmin", "true")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post(); c != http.StatusForbidden {
		t.Fatalf("from the port: %d", c)
	}
	socket = true
	if c := post(); c != http.StatusOK {
		t.Fatalf("from the window: %d", c)
	}
	m.wait()
}

// Live tests against the real services: SPEEDTEST_LIVE=1 go test -run Live -v
func TestLiveCloudflare(t *testing.T) {
	if os.Getenv("SPEEDTEST_LIVE") == "" {
		t.Skip("set SPEEDTEST_LIVE=1")
	}
	p := NewCloudflare()
	p.Duration = 5 * time.Second
	r, err := p.Run(context.Background(), "", func(string, float64, Result) {})
	t.Logf("%+v", r)
	if err != nil {
		t.Fatal(err)
	}
}

func TestLiveIperf3(t *testing.T) {
	server := os.Getenv("SPEEDTEST_IPERF")
	if os.Getenv("SPEEDTEST_LIVE") == "" || server == "" {
		t.Skip("set SPEEDTEST_LIVE=1 SPEEDTEST_IPERF=host[:ports]")
	}
	p := NewIperf3()
	p.Duration = 5 * time.Second
	r, err := p.Run(context.Background(), server, func(string, float64, Result) {})
	t.Logf("%+v", r)
	if err != nil {
		t.Fatal(err)
	}
}
