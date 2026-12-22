package speedtest

import (
	"bufio"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// IperfPresets are public iperf3 servers offered in the UI (any host works).
var IperfPresets = []string{
	"ping.online.net:5200-5209",  // Scaleway, Paris
	"ping6.online.net:5200-5209", // same, IPv6
	"iperf.he.net",               // Hurricane Electric, Fremont
}

// Warnings shown in the UI, in View.Warnings.
const (
	WarnConfigReset  = "config_reset"  // unreadable settings, kept as BadConfigName
	WarnDataFallback = "data_fallback" // no shared folder, data in the app folder
)

// EnvDataFallback is set to 1 by package/cmd/main when the data folder is not
// the shared folder.
const EnvDataFallback = "SPEEDTEST_DATA_FALLBACK"

// View is everything the UI shows, from GET api/state.
type View struct {
	Live         Live              `json:"live"`
	Last         map[string]Result `json:"last"`   // newest result per provider
	Recent       []Result          `json:"recent"` // newest first, automatic and manual
	Config       Config            `json:"config"`
	NextRun      *time.Time        `json:"nextRun"`
	Scrape       *Scrape           `json:"scrape"`
	Port         int               `json:"port"`
	External     bool              `json:"external"`
	CanEdit      bool              `json:"canEdit"`
	Intervals    []int             `json:"intervals"`
	KeepOptions  []int             `json:"keepOptions"`
	IperfPresets []string          `json:"iperfPresets"`
	Warnings     []string          `json:"warnings,omitempty"`
}

// View returns the current state. The metrics token is only sent to clients
// that may change the settings.
func (m *Manager) View(canEdit bool, settingsPath string) View {
	v := View{
		Last: map[string]Result{}, CanEdit: canEdit,
		Intervals: Intervals, KeepOptions: KeepOptions, IperfPresets: IperfPresets,
	}
	m.mu.Lock()
	v.Live = m.live
	if m.live.Running {
		v.Live.Elapsed = m.opts.Now().Sub(m.phaseStart).Seconds()
	}
	v.Config = m.cfg
	v.Warnings = slices.Clone(m.warnings)
	if !m.nextRun.IsZero() {
		t := m.nextRun
		v.NextRun = &t
	}
	if m.scrape != nil {
		s := *m.scrape
		v.Scrape = &s
	}
	m.mu.Unlock()
	// After Live: a test shown as finished is in the history already.
	v.Recent = m.store.Last(8, func(Result) bool { return true })
	for _, p := range []string{Cloudflare, Iperf3} {
		if r := m.store.Last(1, func(r Result) bool { return r.Provider == p }); len(r) == 1 {
			v.Last[p] = r[0]
		}
	}
	if !canEdit && v.Config.Metrics.Token != "" {
		v.Config.Metrics.Token = "hidden"
	}
	v.Port, v.External = readSettings(settingsPath)
	return v
}

// readSettings reads port= and port_access= from the package settings.
func readSettings(path string) (port int, external bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "port":
			port, _ = strconv.Atoi(strings.TrimSpace(v))
		case "port_access":
			external = strings.TrimSpace(v) == "true"
		}
	}
	return port, external
}
