package speedtest

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Metrics renders the Prometheus text format: the last result of each
// provider and the number of tests since the server started.
func (m *Manager) Metrics() string {
	var b strings.Builder
	type metric struct {
		name, help string
		value      func(Result) float64
	}
	gauges := []metric{
		{"speedtest_download_bits_per_second", "Download speed of the last successful test.", func(r Result) float64 { return r.Down }},
		{"speedtest_upload_bits_per_second", "Upload speed of the last successful test.", func(r Result) float64 { return r.Up }},
		{"speedtest_ping_seconds", "Latency of the last successful test.", func(r Result) float64 { return r.Ping / 1000 }},
		{"speedtest_jitter_seconds", "Jitter of the last successful test.", func(r Result) float64 { return r.Jitter / 1000 }},
	}
	providers := []string{Cloudflare, Iperf3}
	lastOK := map[string]Result{}
	last := map[string]Result{}
	for _, p := range providers {
		if r := m.store.Last(1, func(r Result) bool { return r.Provider == p && r.OK() }); len(r) == 1 {
			lastOK[p] = r[0]
		}
		if r := m.store.Last(1, func(r Result) bool { return r.Provider == p }); len(r) == 1 {
			last[p] = r[0]
		}
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	for _, g := range gauges {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", g.name, g.help, g.name)
		for _, p := range providers {
			if r, ok := lastOK[p]; ok {
				fmt.Fprintf(&b, "%s{provider=%q} %s\n", g.name, p, num(g.value(r)))
			}
		}
	}
	b.WriteString("# HELP speedtest_last_run_timestamp_seconds Time of the last test, successful or not.\n")
	b.WriteString("# TYPE speedtest_last_run_timestamp_seconds gauge\n")
	for _, p := range providers {
		if r, ok := last[p]; ok {
			fmt.Fprintf(&b, "speedtest_last_run_timestamp_seconds{provider=%q} %d\n", p, r.Time.Unix())
		}
	}
	b.WriteString("# HELP speedtest_up Whether the last test succeeded (1) or failed (0).\n")
	b.WriteString("# TYPE speedtest_up gauge\n")
	for _, p := range providers {
		if r, ok := last[p]; ok {
			up := 0
			if r.OK() {
				up = 1
			}
			fmt.Fprintf(&b, "speedtest_up{provider=%q} %d\n", p, up)
		}
	}
	b.WriteString("# HELP speedtest_runs_total Tests since the server started.\n")
	b.WriteString("# TYPE speedtest_runs_total counter\n")
	m.mu.Lock()
	keys := make([][2]string, 0, len(m.runs))
	for k := range m.runs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, k := range keys {
		fmt.Fprintf(&b, "speedtest_runs_total{provider=%q,result=%q} %d\n", k[0], k[1], m.runs[k])
	}
	m.mu.Unlock()
	return b.String()
}

// serveMetrics answers /metrics when it is on, checking the bearer token
// when one is set.
func (m *Manager) serveMetrics(w http.ResponseWriter, r *http.Request) {
	cfg := m.Config().Metrics
	if !cfg.On {
		http.NotFound(w, r)
		return
	}
	if cfg.Token != "" {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(cfg.Token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="speedtest"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	}
	from, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || from == "" || from == "@" {
		from = "local"
	}
	m.Scraped(from)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(m.Metrics())) //nolint:errcheck // the client may be gone
}
