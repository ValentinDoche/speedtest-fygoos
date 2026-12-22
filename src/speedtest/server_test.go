package speedtest

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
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

// window sends requests as the FygoOS window does; port as a browser on the
// port does.
func window(m *Manager) http.Handler {
	return Handler(m, testPrefix, "", func(*http.Request) bool { return true })
}

func port(m *Manager) http.Handler {
	return Handler(m, testPrefix, "", func(*http.Request) bool { return false })
}

// call sends one request with the headers of the page; more headers come in
// pairs, an empty value removes one.
func call(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("X-Requested-With", "speedtest")
	}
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
