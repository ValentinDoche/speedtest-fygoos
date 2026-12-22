package speedtest

import (
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed ui
var uiFiles embed.FS

const (
	maxBody         = 16 << 10
	requestedWith   = "speedtest" // X-Requested-With on changes: forces a CORS preflight cross-site
	contentSecurity = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'none'"
)

// Handler serves the UI, the API and /metrics, under prefix or not (the
// gateway may strip it; Prometheus scrapes /metrics at the root). fromSocket
// tells whether a request came through the FygoOS window: only those, from
// an admin, may run tests or change settings.
func Handler(m *Manager, prefix, settingsPath string, fromSocket func(*http.Request) bool) http.Handler {
	ui, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		panic(err) // the ui folder is embedded at build time
	}
	a := api{m: m, fromSocket: fromSocket, settings: settingsPath}
	mux := http.NewServeMux()
	mux.Handle("GET /", uiHandler(http.FileServerFS(ui)))
	mux.HandleFunc("GET /metrics", m.serveMetrics)
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("GET /api/history", a.history)
	mux.HandleFunc("GET /api/export.csv", a.export)
	mux.HandleFunc("GET /api/metrics-preview", func(w http.ResponseWriter, r *http.Request) {
		if !a.canEdit(r) {
			writeError(w, http.StatusForbidden, "Open Speedtest from the FygoOS desktop, as an admin.")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(m.Metrics())) //nolint:errcheck // the client may be gone
	})
	mux.HandleFunc("POST /api/run", a.change(a.run))
	mux.HandleFunc("POST /api/run-schedule", a.change(func(*http.Request, json.RawMessage) error { return m.RunScheduleNow() }))
	mux.HandleFunc("POST /api/stop", a.change(func(*http.Request, json.RawMessage) error { m.Stop(); return nil }))
	mux.HandleFunc("POST /api/settings", a.change(a.settingsChange))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusMovedPermanently)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
		if r2.URL.Path == "" {
			r2.URL.Path = "/"
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r2)
	})
}

func uiHandler(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Revalidate every time: a new package must not run with an old app.js.
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Security-Policy", contentSecurity)
		}
		files.ServeHTTP(w, r)
	})
}

type api struct {
	m          *Manager
	fromSocket func(*http.Request) bool
	settings   string
}

// canEdit: through the FygoOS window, and not from a user FygoOS reports as
// a non-admin.
func (a api) canEdit(r *http.Request) bool {
	if !a.fromSocket(r) {
		return false
	}
	switch strings.ToLower(r.Header.Get("X-Trim-Isadmin")) {
	case "0", "false", "no":
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v) // before the status: a failure must not look like an answer
	if err != nil {
		log.Printf("answer: %v", err)
		code, b = http.StatusInternalServerError, []byte(`{"error":"Something went wrong. See the log of the app."}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	w.Write(append(b, '\n')) //nolint:errcheck // the client may be gone
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (a api) state(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.m.View(a.canEdit(r), a.settings))
}

func days(r *http.Request) int {
	d, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || d < 0 {
		return 30
	}
	return d
}

func (a api) history(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.m.History(days(r)))
}

func (a api) export(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="speedtest-`+time.Now().Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	c := csv.NewWriter(w)
	c.Write([]string{"time", "provider", "server", "isp", "ip", "download_mbps", "upload_mbps", "ping_ms", "jitter_ms", "trigger", "error", "code", "phase"}) //nolint:errcheck
	mbps := func(v float64) string { return strconv.FormatFloat(v/1e6, 'f', 2, 64) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	for _, x := range a.m.History(days(r)) {
		c.Write([]string{x.Time.Format(time.RFC3339), x.Provider, csvSafe(x.Server), csvSafe(x.ISP), x.IP, //nolint:errcheck
			mbps(x.Down), mbps(x.Up), ms(x.Ping), ms(x.Jitter), x.Trigger, csvSafe(x.Error), x.Code, x.Phase})
	}
	c.Flush()
}

// csvSafe keeps spreadsheet apps from reading a value as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// change wraps the POST actions: FygoOS window and admin only, JSON body,
// answer with the new state.
func (a api) change(action func(*http.Request, json.RawMessage) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") != requestedWith {
			writeError(w, http.StatusForbidden, "Missing X-Requested-With header.")
			return
		}
		if !a.canEdit(r) {
			writeError(w, http.StatusForbidden, "Open Speedtest from the FygoOS desktop, as an admin.")
			return
		}
		var body json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "Bad request.")
			return
		}
		if err := action(r, body); err != nil {
			writeError(w, http.StatusBadRequest, actionMessage(err))
			return
		}
		writeJSON(w, http.StatusOK, a.m.View(true, a.settings))
	}
}

func actionMessage(err error) string {
	switch {
	case errors.Is(err, ErrBusy):
		return "A test is already running."
	case errors.Is(err, ErrBadServer):
		return "Invalid iperf3 server. Use host, host:port or host:first-last."
	case errors.Is(err, ErrUnknownProvider):
		return "Unknown provider."
	case errors.Is(err, ErrBadConfig):
		return "Invalid settings: " + strings.TrimPrefix(err.Error(), ErrBadConfig.Error()+": ") + "."
	default:
		return "Something went wrong: " + err.Error()
	}
}

type runRequest struct {
	Provider string `json:"provider"`
	Server   string `json:"server"`
}

// run starts a test and remembers the choice for the next time. The automatic
// runs keep their own server.
func (a api) run(_ *http.Request, body json.RawMessage) error {
	var req runRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	if err := a.m.Start(req.Provider, req.Server, Manual); err != nil {
		return err
	}
	err := a.m.Update(func(c *Config) {
		c.Provider = req.Provider
		if req.Provider == Iperf3 {
			c.IperfServer = strings.TrimSpace(req.Server)
		}
	})
	if err != nil {
		return fmt.Errorf("test started, settings not saved: %w", err)
	}
	return nil
}

// settingsRequest: only the fields present change.
type settingsRequest struct {
	Provider    *string   `json:"provider"`
	IperfServer *string   `json:"iperfServer"`
	Schedule    *Schedule `json:"schedule"`
	KeepDays    *int      `json:"keepDays"`
	MetricsOn   *bool     `json:"metricsOn"`
	MetricsAuth *string   `json:"metricsAuth"` // none | token
	NewToken    bool      `json:"newToken"`
}

func (a api) settingsChange(_ *http.Request, body json.RawMessage) error {
	var req settingsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	return a.m.Update(func(c *Config) {
		if req.Provider != nil {
			c.Provider = *req.Provider
		}
		if req.IperfServer != nil {
			c.IperfServer = strings.TrimSpace(*req.IperfServer)
		}
		if req.Schedule != nil {
			c.Schedule = *req.Schedule
			c.Schedule.IperfServer = strings.TrimSpace(c.Schedule.IperfServer)
		}
		if req.KeepDays != nil {
			c.KeepDays = *req.KeepDays
		}
		if req.MetricsOn != nil {
			c.Metrics.On = *req.MetricsOn
		}
		if req.MetricsAuth != nil {
			switch *req.MetricsAuth {
			case "none":
				c.Metrics.Token = ""
			case "token":
				if c.Metrics.Token == "" {
					c.Metrics.Token = NewToken()
				}
			}
		}
		if req.NewToken && c.Metrics.Token != "" {
			c.Metrics.Token = NewToken()
		}
	})
}
