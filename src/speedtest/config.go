package speedtest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Intervals offered for automatic runs, in minutes.
var Intervals = []int{30, 60, 180, 360, 720, 1440}

// KeepOptions: how long results are kept, in days (0 = forever).
var KeepOptions = []int{30, 90, 365, 0}

// BadConfigName is the copy kept, in the data folder, of an unreadable config.json.
const BadConfigName = "config.json.bad"

// Schedule of the automatic runs. Quiet hours skip runs from QuietFrom to
// QuietTo (hours 0-23, local time, may wrap past midnight).
type Schedule struct {
	On        bool   `json:"on"`
	Every     int    `json:"every"`
	Provider  string `json:"provider"`
	QuietOn   bool   `json:"quietOn"`
	QuietFrom int    `json:"quietFrom"`
	QuietTo   int    `json:"quietTo"`
	// IperfServer of the automatic runs; empty = Config.IperfServer.
	IperfServer string `json:"iperfServer,omitempty"`
}

// Metrics settings of the /metrics endpoint. An empty Token means no auth.
type Metrics struct {
	On    bool   `json:"on"`
	Token string `json:"token"`
}

// Config is config.json in the data folder.
type Config struct {
	Provider    string   `json:"provider"`
	IperfServer string   `json:"iperfServer"`
	Schedule    Schedule `json:"schedule"`
	Metrics     Metrics  `json:"metrics"`
	KeepDays    int      `json:"keepDays"`
}

// DefaultIperfServer is a public iperf3 server in France (ports 5200-5209).
const DefaultIperfServer = "ping.online.net:5200-5209"

// DefaultConfig: manual tests only, metrics off.
func DefaultConfig() Config {
	return Config{
		Provider:    Cloudflare,
		IperfServer: DefaultIperfServer,
		Schedule:    Schedule{Every: 360, Provider: Cloudflare, QuietFrom: 1, QuietTo: 7},
		KeepDays:    90,
	}
}

var ErrBadConfig = errors.New("invalid settings")

// Validate checks values coming from the UI or the file.
func (c Config) Validate() error {
	switch {
	case c.Provider != Cloudflare && c.Provider != Iperf3:
		return fmt.Errorf("%w: provider", ErrBadConfig)
	case !slices.Contains(Intervals, c.Schedule.Every):
		return fmt.Errorf("%w: interval", ErrBadConfig)
	case c.Schedule.Provider != Cloudflare && c.Schedule.Provider != Iperf3 && c.Schedule.Provider != Both:
		return fmt.Errorf("%w: schedule provider", ErrBadConfig)
	case c.Schedule.QuietFrom < 0 || c.Schedule.QuietFrom > 23 || c.Schedule.QuietTo < 0 || c.Schedule.QuietTo > 23:
		return fmt.Errorf("%w: quiet hours", ErrBadConfig)
	case !slices.Contains(KeepOptions, c.KeepDays):
		return fmt.Errorf("%w: history", ErrBadConfig)
	}
	if _, _, err := ParseServer(c.IperfServer); err != nil {
		return fmt.Errorf("%w: iperf3 server", ErrBadConfig)
	}
	return nil
}

// LoadConfig reads path; a missing or invalid file gives the defaults (and
// the error, for the log).
func LoadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return DefaultConfig(), err
	}
	c := DefaultConfig()
	if err := json.Unmarshal(b, &c); err != nil {
		return DefaultConfig(), err
	}
	if err := c.Validate(); err != nil {
		return DefaultConfig(), err
	}
	return c, nil
}

// Save writes path atomically, readable by its owner only (it may hold the
// metrics token).
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'), 0o600)
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// NewToken returns a random metrics token.
func NewToken() string {
	b := make([]byte, 24)
	rand.Read(b) //nolint:errcheck // never fails
	return hex.EncodeToString(b)
}
