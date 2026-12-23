package speedtest

import (
	"encoding/csv"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestAnAnswerThatCannotBeWrittenIsAnError(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusOK, math.Inf(1))
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusInternalServerError || got["error"] == "" {
		t.Fatalf("code %d, body %q", w.Code, w.Body)
	}
}

const testPrefix = "/app/speedtest"

// window is reached as the FygoOS window does, through the gateway (root); port
// as a browser on the port does.
func window(m *Manager) http.Handler {
	return Handler(m, testPrefix, "", NewAccess(peer{0, true}.UID, nil))
}

func port(m *Manager) http.Handler {
	return Handler(m, testPrefix, "", NewAccess(peer{}.UID, nil))
}

// call sends one request with the headers of the page and of an admin; more
// headers come in pairs, an empty value removes one.
func call(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("X-Requested-With", "speedtest")
	}
	r.Header.Set(adminHeader, "true")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Del(headers[i])
		if headers[i+1] != "" {
			r.Header.Set(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAManualTestDoesNotChangeTheServerOfTheAutomaticRuns(t *testing.T) {
	iperf := newScript()
	m := scripted(t, fake{}, iperf)
	h := window(m)
	if w := call(h, "POST", testPrefix+"/api/settings", `{"schedule":{"every":60,"provider":"iperf3","iperfServer":" iperf.he.net "}}`); w.Code != 200 {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", testPrefix+"/api/run", `{"provider":"iperf3","server":"192.168.1.20"}`); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	if got := await(t, iperf.started); got != "192.168.1.20" {
		t.Errorf("manual test on %q", got)
	}
	iperf.release <- struct{}{}
	m.wait()
	c := m.Config()
	if c.IperfServer != "192.168.1.20" || c.Schedule.IperfServer != "iperf.he.net" {
		t.Errorf("servers = %q and %q", c.IperfServer, c.Schedule.IperfServer)
	}
	if w := call(h, "POST", testPrefix+"/api/run-schedule", `{}`); w.Code != 200 {
		t.Fatalf("run-schedule: %d %s", w.Code, w.Body)
	}
	if got := await(t, iperf.started); got != "iperf.he.net" {
		t.Errorf("scheduled test on %q", got)
	}
}

func TestAPageOf100StillSavesItsSchedule(t *testing.T) {
	m := newManager(t)
	if err := m.Update(func(c *Config) { c.IperfServer = "192.168.1.20" }); err != nil {
		t.Fatal(err)
	}
	w := call(window(m), "POST", testPrefix+"/api/settings",
		`{"schedule":{"on":true,"every":60,"provider":"iperf3","quietOn":false,"quietFrom":1,"quietTo":7}}`)
	if w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body)
	}
	if got := m.Config().Schedule.IperfServer; got != "192.168.1.20" {
		t.Errorf("scheduled server = %q, want the manual one", got)
	}
	if c, err := LoadConfig(filepath.Join(m.opts.DataDir, "config.json")); err != nil || c.Schedule.IperfServer != "192.168.1.20" {
		t.Errorf("saved = %+v, %v", c.Schedule, err)
	}
}

func TestABadScheduledServerIsRefused(t *testing.T) {
	m := newManager(t)
	w := call(window(m), "POST", testPrefix+"/api/settings", `{"schedule":{"every":60,"provider":"iperf3","iperfServer":"http://x/"}}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "iperf3 server of the automatic runs") {
		t.Fatalf("code %d: %s", w.Code, w.Body)
	}
	if got := m.Config().Schedule; got.Every != 360 || got.IperfServer != DefaultIperfServer {
		t.Errorf("schedule = %+v", got)
	}
}

func TestTheExportHasOneLinePerTestSafeForASpreadsheet(t *testing.T) {
	m := newManager(t)
	at := time.Now().Add(-time.Hour)
	for _, r := range []Result{
		{ID: 1, Time: at.AddDate(0, 0, -40), Provider: Cloudflare},
		{ID: 2, Time: at, Provider: Cloudflare, Server: "Paris (CDG)", ISP: "=cmd()", IP: "192.0.2.1", Down: 938_204_000, Up: 5e8, Ping: 7.123, Jitter: 1, Trigger: Auto},
		{ID: 3, Time: at, Provider: Iperf3, Server: "@lan, \"pc\"", Trigger: Manual, Error: "-refused", Code: CodeRefused, Phase: PhasePing},
	} {
		if err := m.store.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	w := call(port(m), "GET", testPrefix+"/api/export.csv?days=30", "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(w.Header().Get("Content-Disposition"), ".csv") {
		t.Fatalf("code %d, headers %v", w.Code, w.Header())
	}
	rows, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	when := at.Format(time.RFC3339)
	want := [][]string{
		// New columns go at the end: spreadsheets made with 1.0.0 still work.
		{"time", "provider", "server", "isp", "ip", "download_mbps", "upload_mbps", "ping_ms", "jitter_ms", "trigger", "error", "code", "phase"},
		{when, "cloudflare", "Paris (CDG)", "'=cmd()", "192.0.2.1", "938.20", "500.00", "7.12", "1.00", "auto", "", "", ""},
		{when, "iperf3", "'@lan, \"pc\"", "", "", "0.00", "0.00", "0.00", "0.00", "manual", "'-refused", "refused", "ping"},
	}
	if !slices.EqualFunc(rows, want, slices.Equal[[]string]) {
		t.Fatalf("rows = %q\nwant   %q", rows, want)
	}
}

func TestEveryResponseHasTheSecurityHeaders(t *testing.T) {
	h := port(newManager(t))
	for _, c := range []struct {
		method, path string
		code         int
	}{
		{"GET", testPrefix, 301},
		{"GET", testPrefix + "/", 200},
		{"GET", testPrefix + "/app.js", 200},
		{"GET", testPrefix + "/none", 404},
		{"GET", testPrefix + "/api/state", 200},
		{"GET", testPrefix + "/api/export.csv", 200},
		{"POST", testPrefix + "/api/run", 403},
		{"DELETE", testPrefix + "/api/run", 405},
		{"GET", "/metrics", 404},
	} {
		w := call(h, c.method, c.path, "{}")
		if w.Code != c.code {
			t.Errorf("%s %s: code %d, want %d", c.method, c.path, w.Code, c.code)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'self'") {
			t.Errorf("%s %s: CSP %q", c.method, c.path, csp)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s %s: headers %v", c.method, c.path, w.Header())
		}
	}
}

func TestTheStateWarnsWhenTheSharedFolderIsMissing(t *testing.T) {
	for env, want := range map[string]string{"1": `"warnings":["data_fallback"]`, "": "", "0": ""} {
		t.Setenv(EnvDataFallback, env)
		body := call(port(newManager(t)), "GET", testPrefix+"/api/state", "").Body.String()
		if want == "" && strings.Contains(body, "warnings") || !strings.Contains(body, want) {
			t.Errorf("%s=%q: %s", EnvDataFallback, env, body)
		}
	}
}

func TestTheLastRunsAreAutomaticAndManualNewestFirst(t *testing.T) {
	m := newManager(t)
	for i := range 10 {
		trigger := Auto
		if i%2 == 1 {
			trigger = Manual
		}
		if err := m.store.Add(Result{ID: int64(i + 1), Time: time.Now(), Provider: Cloudflare, Trigger: trigger}); err != nil {
			t.Fatal(err)
		}
	}
	var v View
	if err := json.Unmarshal(call(port(m), "GET", testPrefix+"/api/state", "").Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Recent) != 8 || v.Recent[0].ID != 10 || v.Recent[0].Trigger != Manual || v.Recent[1].Trigger != Auto {
		t.Fatalf("recent = %+v", v.Recent)
	}
}

// guarded lists the requests only the FygoOS window may send.
var guarded = []struct{ method, path, body string }{
	{"POST", "/api/run", `{"provider":"cloudflare"}`},
	{"POST", "/api/run-schedule", `{}`},
	{"POST", "/api/stop", `{}`},
	{"POST", "/api/settings", `{"keepDays":30,"metricsOn":true,"metricsAuth":"none"}`},
	{"GET", "/api/metrics-preview", ""},
}

func TestNothingChangesThroughThePortOrForANonAdmin(t *testing.T) {
	p := newScript()
	m := scripted(t, p, p)
	if err := m.Update(func(c *Config) { c.Metrics.Token = "s3cret" }); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(Cloudflare, "", Manual); err != nil { // so that a stop would show
		t.Fatal(err)
	}
	await(t, p.started)
	before := m.Config()

	refused := func(name string, h http.Handler, headers ...string) {
		t.Helper()
		for _, prefix := range []string{testPrefix, ""} {
			for _, g := range guarded {
				if w := call(h, g.method, prefix+g.path, g.body, headers...); w.Code != 403 || strings.Contains(w.Body.String(), "s3cret") {
					t.Errorf("%s, %s %s: %d %s", name, g.method, prefix+g.path, w.Code, w.Body)
				}
			}
		}
	}
	refused("port", port(m), "X-Trim-Isadmin", "")
	refused("port, with the header of an admin", port(m), "X-Trim-Isadmin", "true")
	refused("window, without X-Trim-Isadmin", window(m), "X-Trim-Isadmin", "")
	for _, v := range []string{"false", "False", "0", "no"} {
		refused("window, X-Trim-Isadmin: "+v, window(m), "X-Trim-Isadmin", v)
	}
	if m.Config() != before {
		t.Errorf("settings changed: %+v", m.Config())
	}
	if !m.View(true, "").Live.Running {
		t.Error("the test was stopped")
	}
}

func TestChangesNeedTheHeaderOfThePage(t *testing.T) {
	m := newManager(t)
	for _, g := range guarded {
		if g.method != "POST" {
			continue
		}
		for _, v := range []string{"", "XMLHttpRequest"} {
			if w := call(window(m), "POST", testPrefix+g.path, g.body, "X-Requested-With", v); w.Code != 403 {
				t.Errorf("%s with X-Requested-With %q: %d", g.path, v, w.Code)
			}
		}
	}
	if len(m.History(0)) != 0 || m.Config().KeepDays != 90 {
		t.Error("a refused request had an effect")
	}
}

func TestTheWindowMayUseEveryRoute(t *testing.T) {
	m := newManager(t)
	for _, admin := range []string{"1", "true"} {
		for _, g := range guarded {
			if w := call(window(m), g.method, testPrefix+g.path, g.body, "X-Trim-Isadmin", admin); w.Code != 200 {
				t.Errorf("X-Trim-Isadmin %q, %s: %d %s", admin, g.path, w.Code, w.Body)
			}
			m.wait()
		}
	}
}

func TestTheMetricsTokenIsHiddenFromWhoCannotChangeIt(t *testing.T) {
	m := newManager(t)
	if err := m.Update(func(c *Config) { c.Metrics = Metrics{On: true, Token: "s3cret"} }); err != nil {
		t.Fatal(err)
	}
	const path = testPrefix + "/api/state"
	for name, w := range map[string]*httptest.ResponseRecorder{
		"port":      call(port(m), "GET", path, ""),
		"non-admin": call(window(m), "GET", path, "", "X-Trim-Isadmin", "false"),
		"no header": call(window(m), "GET", path, "", "X-Trim-Isadmin", ""),
	} {
		if body := w.Body.String(); w.Code != 200 || strings.Contains(body, "s3cret") ||
			!strings.Contains(body, `"token":"hidden"`) || !strings.Contains(body, `"canEdit":false`) {
			t.Errorf("%s: %d %s", name, w.Code, body)
		}
	}
	if body := call(window(m), "GET", path, "").Body.String(); !strings.Contains(body, `"token":"s3cret"`) {
		t.Errorf("window: %s", body)
	}
}

func TestTheReasonOfAFailureGoesFromTheProviderToThePage(t *testing.T) {
	no := func(_ int, w http.ResponseWriter, _ *http.Request) bool { return refuse(w) }
	for name, c := range map[string]struct {
		provider, want string
		iperf          *fakeIperf
	}{
		"busy iperf3 server": {Iperf3, `"error":"ping: the server is busy","code":"server_busy","phase":"ping"`, &fakeIperf{denied: true}},
		"iperf3 hang-up":     {Iperf3, `"code":"bad_server","phase":"download"`, &fakeIperf{quitAt: iperfExchangeResults}},
		"refused uploads":    {Cloudflare, `"error":"upload: HTTP 429","code":"http_refused","phase":"upload"`, &fakeIperf{}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cf := newFakeCloudflare(t, &fakeCloudflare{up: no})
				cf.Duration = 2 * time.Second // a refused connection waits 500 ms
				f := startFakeIperf(t, c.iperf)
				m := scripted(t, cf, shortIperf(t, nil))
				if w := call(window(m), "POST", testPrefix+"/api/run", `{"provider":"`+c.provider+`","server":"`+f.addr+`"}`); w.Code != 200 {
					t.Fatalf("run: %d %s", w.Code, w.Body)
				}
				m.wait()
				if n := strings.Count(call(port(m), "GET", testPrefix+"/api/state", "").Body.String(), c.want); n != 3 {
					t.Errorf("%s is %d times in the state, want 3 (live, last, recent)", c.want, n)
				}
			})
		})
	}
}

func TestStoppingARealProviderSavesNothing(t *testing.T) {
	for _, provider := range []string{Cloudflare, Iperf3} {
		t.Run(provider, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := startFakeIperf(t, &fakeIperf{})
				m := scripted(t, newFakeCloudflare(t, &fakeCloudflare{}), shortIperf(t, nil))
				if err := m.Start(provider, f.addr, Manual); err != nil {
					t.Fatal(err)
				}
				time.Sleep(200 * time.Millisecond) // in the download
				m.Stop()
				if l := m.View(true, "").Live; !l.Stopped || l.Partial.Phase != PhaseDownload || l.Partial.Error != "" || l.Partial.Ping == 0 {
					t.Errorf("live = %+v", l)
				}
				if h := m.History(0); len(h) != 0 {
					t.Errorf("history = %+v", h)
				}
			})
		})
	}
}
