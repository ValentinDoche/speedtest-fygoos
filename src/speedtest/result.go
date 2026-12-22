package speedtest

import (
	"context"
	"errors"
	"time"
)

// Providers and triggers, as stored in results and sent by the UI.
const (
	Cloudflare = "cloudflare"
	Iperf3     = "iperf3"
	Both       = "both"

	Manual = "manual"
	Auto   = "auto"
)

// Phases of a test, in order.
const (
	PhasePing     = "ping"
	PhaseDownload = "download"
	PhaseUpload   = "upload"
	PhaseDone     = "done"
)

// Codes of a failed test, in Result.Code. The UI turns them into a sentence.
const (
	CodeNoNetwork    = "no_network"
	CodeHostNotFound = "host_not_found"
	CodeRefused      = "refused"
	CodeServerBusy   = "server_busy"
	CodeTimeout      = "timeout"
	CodeHTTPRefused  = "http_refused"
	CodeNoData       = "no_data"
	CodeBadServer    = "bad_server"
	CodeInternal     = "internal"
)

var (
	ErrBusy            = errors.New("a test is already running")
	ErrUnknownProvider = errors.New("unknown provider")
	ErrBadServer       = errors.New("invalid server")
	ErrServerBusy      = errors.New("the server is busy")
	ErrNoData          = errors.New("no data transferred")
)

// Result is one finished (or failed) test. Speeds in bits/s, times in ms.
type Result struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Provider string    `json:"provider"`
	Server   string    `json:"server"`
	ISP      string    `json:"isp,omitempty"`
	IP       string    `json:"ip,omitempty"`
	Down     float64   `json:"down"`
	Up       float64   `json:"up"`
	Ping     float64   `json:"ping"`
	Jitter   float64   `json:"jitter"`
	Trigger  string    `json:"trigger"`
	Error    string    `json:"error,omitempty"`
	Code     string    `json:"code,omitempty"`  // why it failed, one of the Code constants
	Phase    string    `json:"phase,omitempty"` // where it failed: ping, download or upload
}

// OK tells whether the test completed.
func (r Result) OK() bool { return r.Error == "" }

// Report receives progress: the current phase, the live rate (bits/s) in the
// download and upload phases, and the values measured so far.
type Report func(phase string, rate float64, partial Result)

// Provider runs a full test (ping, download, upload) against server ("" lets
// the provider choose).
type Provider interface {
	Run(ctx context.Context, server string, report Report) (Result, error)
}
