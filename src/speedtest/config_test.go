package speedtest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// oldResult is one result line, days old.
func oldResult(days int) string {
	at := time.Now().AddDate(0, 0, -days)
	return `{"id":` + strconv.FormatInt(at.UnixMilli(), 10) + `,"time":"` + at.Format(time.RFC3339) +
		`","provider":"cloudflare","server":"Paris (CDG)","down":9e8,"up":5e8,"ping":7,"jitter":1,"trigger":"auto"}` + "\n"
}

const fullConfig = `{
  "provider": "iperf3",
  "iperfServer": "192.168.1.20",
  "schedule": {"on": true, "every": 180, "provider": "both", "quietOn": true, "quietFrom": 22, "quietTo": 6},
  "metrics": {"on": true, "token": "s3cret"},
  "keepDays": 365
}`

func TestAnUnreadableConfigNeverPrunesTheHistory(t *testing.T) {
	for name, content := range map[string]string{
		"empty":     "",
		"zeros":     string(make([]byte, 200)),
		"truncated": fullConfig[:len(fullConfig)-10],
		// Valid JSON, but the default of 90 days is not the user's choice.
		"no settings":        "{}",
		"null":               "null",
		"a null keepDays":    strings.Replace(fullConfig, "365", "null", 1),
		"a damaged keepDays": strings.Replace(fullConfig, `"keepDays"`, `"keepDyas"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := filepath.Join(dir, "config.json")
			writeFile(t, cfg, content)
			writeFile(t, filepath.Join(dir, "results.jsonl"), oldResult(800)+oldResult(200)+oldResult(1))
			opts := Options{DataDir: dir, Providers: map[string]Provider{Cloudflare: fake{}, Iperf3: fake{}}}

			m, err := New(opts)
			if !errors.Is(err, ErrConfigReset) {
				t.Fatalf("err = %v, want ErrConfigReset", err)
			}
			if w := m.View(true, "").Warnings; !slices.Equal(w, []string{WarnConfigReset}) {
				t.Errorf("warnings = %v", w)
			}
			if got := readFile(t, filepath.Join(dir, BadConfigName)); got != content {
				t.Errorf("copy = %q, want the damaged file", got)
			}
			// Starting the server prunes, and so does a plain Start from the
			// window, which saves the choice of provider.
			m.prune()
			if err := (api{m: m}).run(nil, []byte(`{"provider":"cloudflare"}`)); err != nil {
				t.Fatal(err)
			}
			m.wait()
			if n := len(m.History(0)); n != 4 {
				t.Fatalf("results after a start = %d, want 4", n)
			}

			// Second start of the server, on the repaired file.
			m, err = New(opts)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			m.Run(ctx)
			if n, keep := len(m.History(0)), m.Config().KeepDays; n != 4 || keep != 0 {
				t.Fatalf("second start: %d results, keepDays %d, want 4 and 0", n, keep)
			}
			if w := m.View(true, "").Warnings; len(w) != 0 {
				t.Errorf("warnings at the second start = %v", w)
			}
			if got := readFile(t, filepath.Join(dir, BadConfigName)); got != content {
				t.Errorf("the copy changed at the second start: %q", got)
			}
		})
	}
}

func TestADamagedConfigKeepsItsValidFields(t *testing.T) {
	full := Config{Provider: Iperf3, IperfServer: "192.168.1.20", KeepDays: 365,
		Schedule: Schedule{On: true, Every: 180, Provider: Both, QuietOn: true, QuietFrom: 22, QuietTo: 6},
		Metrics:  Metrics{On: true, Token: "s3cret"}}
	with := func(fn func(*Config)) Config { c := full; fn(&c); return c }
	swap := func(s, old, new string) string { return strings.Replace(s, old, new, 1) }
	cut := func(after string) string { return fullConfig[:strings.Index(fullConfig, after)+len(after)] }

	for name, c := range map[string]struct {
		file string
		want Config
	}{
		"one bad value": {swap(fullConfig, `"iperf3"`, `"ookla"`), with(func(c *Config) { c.Provider = Cloudflare })},
		"one bad type":  {swap(fullConfig, `365`, `"365"`), with(func(c *Config) { c.KeepDays = 0 })},
		"an extra array": {swap(fullConfig, `"provider": "iperf3"`, `"x": [1, {"y": [2]}], "provider": 3`),
			with(func(c *Config) { c.Provider = Cloudflare })},
		"a bad scheduled server": {swap(fullConfig, `"quietTo": 6`, `"quietTo": 6, "iperfServer": "a b"`),
			with(func(c *Config) { c.Schedule.On = false })},
		"a scheduled server and a bad provider": {
			swap(swap(fullConfig, `"quietTo": 6`, `"quietTo": 6, "iperfServer": "iperf.he.net"`), `"iperf3"`, `"ookla"`),
			with(func(c *Config) { c.Provider, c.Schedule.IperfServer = Cloudflare, "iperf.he.net" })},
		"a damaged keepDays key": {swap(fullConfig, `"keepDays"`, `"keepDyas"`), with(func(c *Config) { c.KeepDays = 0 })},
		"a damaged token key":    {swap(fullConfig, `"token"`, `"tokem"`), with(func(c *Config) { c.Metrics = Metrics{} })},
		"a null token":           {swap(fullConfig, `"s3cret"`, `null`), with(func(c *Config) { c.Metrics = Metrics{} })},
		"no metrics":             {swap(fullConfig, `"metrics"`, `"metrlcs"`), with(func(c *Config) { c.Metrics = Metrics{} })},
		"cut before the end":     {cut(`"keepDays": 36`), with(func(c *Config) { c.KeepDays = 0 })},
		"cut in the quiet hours": {cut(`"quietFrom": 2`), with(func(c *Config) {
			c.Schedule.On, c.Schedule.QuietFrom, c.Schedule.QuietTo = false, 1, 7
			c.Metrics, c.KeepDays = Metrics{}, 0
		})},
		"cut before the token": {cut(`"metrics": {"on": true,`), with(func(c *Config) {
			c.Metrics, c.KeepDays = Metrics{}, 0
		})},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			writeFile(t, path, c.file)
			got, err := LoadConfig(path)
			if !errors.Is(err, ErrConfigReset) {
				t.Fatalf("err = %v", err)
			}
			if got != c.want {
				t.Errorf("recovered %+v\nwant      %+v", got, c.want)
			}
			if again, err := LoadConfig(path); err != nil || again != got {
				t.Errorf("saved %+v, %v", again, err)
			}
		})
	}
}

func TestAConfigThatCannotBeReadIsLeftAlone(t *testing.T) {
	// A folder in its place: reading fails, on every system and as root too.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := New(Options{DataDir: dir})
	if err == nil || errors.Is(err, ErrConfigReset) {
		t.Fatalf("err = %v", err)
	}
	if k := m.Config().KeepDays; k != 0 {
		t.Errorf("keepDays = %d, want 0", k)
	}
	if err := m.Update(func(c *Config) { c.KeepDays = 30 }); err == nil {
		t.Error("a change was saved over settings that could not be read")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("files = %v", entries)
	}

	// Readable again: the next change starts from the real settings.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, fullConfig)
	if err := m.Update(func(c *Config) { c.Provider = Cloudflare }); err != nil {
		t.Fatal(err)
	}
	if c := m.Config(); c.KeepDays != 365 || c.Metrics.Token != "s3cret" || c.Provider != Cloudflare {
		t.Errorf("config = %+v", c)
	}
}

func TestADamagedConfigIsNotReplacedWithoutACopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeFile(t, path, `{"keepDays": 365, `)
	// A folder named config.json.bad, not empty: the copy can't be made.
	if err := os.MkdirAll(filepath.Join(dir, BadConfigName, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err == nil || errors.Is(err, ErrConfigReset) || c.KeepDays != 365 {
		t.Fatalf("LoadConfig = %+v, %v", c, err)
	}
	if got := readFile(t, path); got != `{"keepDays": 365, ` {
		t.Errorf("config.json = %q", got)
	}
}

// config100 is config.json as 1.0.0-2 writes it.
func config100(keepDays int) string {
	return `{
  "provider": "iperf3",
  "iperfServer": "192.168.1.20:5201",
  "schedule": {
    "on": true,
    "every": 180,
    "provider": "both",
    "quietOn": true,
    "quietFrom": 22,
    "quietTo": 6
  },
  "metrics": {
    "on": true,
    "token": "s3cret"
  },
  "keepDays": ` + strconv.Itoa(keepDays) + `
}
`
}

func TestTheDataOf100LoadsWithoutLossAndIsNotRewritten(t *testing.T) {
	stamp := func(days int) (id, at string) {
		d := time.Now().AddDate(0, 0, -days)
		return strconv.FormatInt(d.UnixMilli(), 10), d.Format(time.RFC3339Nano)
	}
	for _, c := range []struct{ keepDays, kept int }{{0, 3}, {365, 2}} {
		t.Run(strconv.Itoa(c.keepDays)+" days", func(t *testing.T) {
			dir := t.TempDir()
			cfgPath, resPath := filepath.Join(dir, "config.json"), filepath.Join(dir, "results.jsonl")
			id1, at1 := stamp(400)
			id2, at2 := stamp(20)
			id3, at3 := stamp(1)
			veryOld := `{"id":` + id1 + `,"time":"` + at1 + `","provider":"cloudflare","server":"Paris (CDG)","isp":"Free","ip":"192.0.2.1","down":938204000,"up":510000000,"ping":7.1,"jitter":1.2,"trigger":"auto"}` + "\n"
			recent := `{"id":` + id2 + `,"time":"` + at2 + `","provider":"iperf3","server":"192.168.1.20:5201","down":2350000000,"up":2340000000,"ping":0.4,"jitter":0.1,"trigger":"manual"}` + "\n" +
				`{"id":` + id3 + `,"time":"` + at3 + `","provider":"iperf3","server":"192.168.1.20:5201","down":0,"up":0,"ping":0,"jitter":0,"trigger":"auto","error":"download: dial tcp 192.168.1.20:5201: connect: connection refused"}` + "\n"
			writeFile(t, cfgPath, config100(c.keepDays))
			writeFile(t, resPath, veryOld+recent)

			m, err := New(Options{DataDir: dir, Providers: map[string]Provider{Cloudflare: fake{}, Iperf3: fake{}}})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(m.History(0)); got != 3 {
				t.Fatalf("results = %d, want 3", got)
			}
			want := Config{Provider: Iperf3, IperfServer: "192.168.1.20:5201", KeepDays: c.keepDays,
				Schedule: Schedule{On: true, Every: 180, Provider: Both, QuietOn: true, QuietFrom: 22, QuietTo: 6, IperfServer: "192.168.1.20:5201"},
				Metrics:  Metrics{On: true, Token: "s3cret"}}
			if m.Config() != want {
				t.Errorf("config = %+v\nwant     %+v", m.Config(), want)
			}
			if v := m.View(true, ""); len(v.Warnings) != 0 || v.Last[Iperf3].Code != "" || !strings.HasPrefix(v.Last[Iperf3].Error, "download: dial") {
				t.Errorf("warnings %v, last iperf3 %+v", v.Warnings, v.Last[Iperf3])
			}

			m.prune() // as the start of the server does
			if got := readFile(t, cfgPath); got != config100(c.keepDays) {
				t.Errorf("config.json was rewritten:\n%s", got)
			}
			file := recent
			if c.keepDays == 0 {
				file = veryOld + recent
			}
			if got := readFile(t, resPath); got != file {
				t.Errorf("results.jsonl =\n%s\nwant\n%s", got, file)
			}

			// The first test on the LAN after the upgrade.
			if err := (api{m: m}).run(nil, []byte(`{"provider":"iperf3","server":"192.168.1.99"}`)); err != nil {
				t.Fatal(err)
			}
			m.wait()
			want.IperfServer = "192.168.1.99"
			if got, err := LoadConfig(cfgPath); err != nil || got != want {
				t.Errorf("saved = %+v, %v\nwant    %+v", got, err, want)
			}
			if got := readFile(t, resPath); !strings.HasPrefix(got, file) || len(m.History(0)) != c.kept+1 {
				t.Errorf("results.jsonl = %s", got)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 2 {
				t.Errorf("files = %v", entries)
			}
		})
	}
}

func TestADamagedTokenKeyNeverOpensTheMetrics(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config.json"), strings.Replace(fullConfig, `"token"`, `"tokem"`, 1))
	m, err := New(Options{DataDir: dir})
	if !errors.Is(err, ErrConfigReset) {
		t.Fatalf("err = %v, want ErrConfigReset", err)
	}
	w := httptest.NewRecorder()
	port(m).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("/metrics without a token = %d, want 404", w.Code)
	}
}

func TestTheDefaultSettingsOf100Load(t *testing.T) {
	// As written at the first saved setting: metrics off, an empty token.
	path := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, path, `{
  "provider": "cloudflare",
  "iperfServer": "ping.online.net:5200-5209",
  "schedule": {
    "on": false,
    "every": 360,
    "provider": "cloudflare",
    "quietOn": false,
    "quietFrom": 1,
    "quietTo": 7
  },
  "metrics": {
    "on": false,
    "token": ""
  },
  "keepDays": 90
}
`)
	if c, err := LoadConfig(path); err != nil || c != DefaultConfig() {
		t.Errorf("config = %+v, %v", c, err)
	}
}
