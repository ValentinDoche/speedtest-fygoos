package speedtest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	// IperfServer of the automatic runs. Empty (settings of 1.0.0, or a page
	// of 1.0.0 still open): copied from Config.IperfServer.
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
	if c.Schedule.IperfServer != "" {
		if _, _, err := ParseServer(c.Schedule.IperfServer); err != nil {
			return fmt.Errorf("%w: iperf3 server of the automatic runs", ErrBadConfig)
		}
	}
	return nil
}

// fill sets the scheduled iperf3 server when it has none of its own.
func (c *Config) fill() {
	if c.Schedule.IperfServer == "" {
		c.Schedule.IperfServer = c.IperfServer
	}
}

// ErrConfigReset: config.json was unreadable. A copy is in BadConfigName, and
// what could be recovered is the new config.json.
var ErrConfigReset = errors.New("settings reset")

// LoadConfig reads path; a missing file gives the defaults. An invalid one is
// copied to BadConfigName, then replaced by the fields still readable
// (ErrConfigReset). With any other error the file is left untouched: the
// returned settings are for memory only and never prune the history.
func LoadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		c := DefaultConfig()
		c.KeepDays = 0
		return c, err
	}
	c := DefaultConfig()
	bad := json.Unmarshal(b, &c)
	if bad == nil {
		bad = c.Validate()
	}
	if bad == nil {
		bad = missingKeys(b)
	}
	if bad == nil {
		return c, nil
	}
	c = recoverConfig(b)
	if err := writeFileAtomic(filepath.Join(filepath.Dir(path), BadConfigName), b, 0o600); err != nil {
		return c, fmt.Errorf("%w; copy to %s: %w", bad, BadConfigName, err)
	}
	if err := c.Save(path); err != nil {
		return c, fmt.Errorf("%w: %w; save: %w", ErrConfigReset, bad, err)
	}
	return c, fmt.Errorf("%w: %w", ErrConfigReset, bad)
}

// missingKeys fails when a key whose default could do harm is not in the file:
// the history would be pruned at 90 days, or /metrics open without its token.
// Every version writes them all: without them the file is damaged.
func missingKeys(b []byte) error {
	var has struct {
		KeepDays *int `json:"keepDays"`
		Metrics  struct {
			Token *string `json:"token"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(b, &has); err != nil {
		return err
	}
	if has.KeepDays == nil {
		return fmt.Errorf("%w: keepDays is missing", ErrBadConfig)
	}
	if has.Metrics.Token == nil {
		return fmt.Errorf("%w: metrics.token is missing", ErrBadConfig)
	}
	return nil
}

// recoverConfig takes the valid fields of a damaged file, one by one. What is
// lost gets the safe value: history kept forever, no automatic run with a
// half-known schedule, no /metrics without the token it had.
func recoverConfig(b []byte) Config {
	found := scalars(b)
	c := DefaultConfig()
	// set applies one field and tells whether it was there and valid.
	set := func(key string, apply func(c *Config, v any) bool) bool {
		v, ok := found[key]
		if !ok {
			return false
		}
		next := c
		if !apply(&next, v) || next.Validate() != nil {
			return false
		}
		c = next
		return true
	}
	text := func(field func(*Config) *string) func(*Config, any) bool {
		return func(c *Config, v any) (ok bool) { *field(c), ok = v.(string); return ok }
	}
	flag := func(field func(*Config) *bool) func(*Config, any) bool {
		return func(c *Config, v any) (ok bool) { *field(c), ok = v.(bool); return ok }
	}
	number := func(field func(*Config) *int) func(*Config, any) bool {
		return func(c *Config, v any) bool {
			n, ok := v.(json.Number)
			if !ok {
				return false
			}
			i, err := strconv.Atoi(n.String())
			*field(c) = i
			return err == nil
		}
	}

	set("provider", text(func(c *Config) *string { return &c.Provider }))
	set("iperfServer", text(func(c *Config) *string { return &c.IperfServer }))
	if !set("keepDays", number(func(c *Config) *int { return &c.KeepDays })) {
		c.KeepDays = 0
	}

	whole := true
	for _, ok := range []bool{
		set("schedule.on", flag(func(c *Config) *bool { return &c.Schedule.On })),
		set("schedule.every", number(func(c *Config) *int { return &c.Schedule.Every })),
		set("schedule.provider", text(func(c *Config) *string { return &c.Schedule.Provider })),
		set("schedule.quietOn", flag(func(c *Config) *bool { return &c.Schedule.QuietOn })),
		set("schedule.quietFrom", number(func(c *Config) *int { return &c.Schedule.QuietFrom })),
		set("schedule.quietTo", number(func(c *Config) *int { return &c.Schedule.QuietTo })),
	} {
		whole = whole && ok
	}
	if _, there := found["schedule.iperfServer"]; there {
		whole = set("schedule.iperfServer", text(func(c *Config) *string { return &c.Schedule.IperfServer })) && whole
	}
	c.Schedule.On = c.Schedule.On && whole

	set("metrics.on", flag(func(c *Config) *bool { return &c.Metrics.On }))
	if !set("metrics.token", text(func(c *Config) *string { return &c.Metrics.Token })) {
		c.Metrics.On = false
	}
	return c
}

// scalars lists the values of a JSON object by path ("schedule.every"), up to
// the first syntax error. Arrays are left out.
func scalars(b []byte) map[string]any {
	out := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var object func(prefix string) bool
	object = func(prefix string) bool {
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return false
			}
			name, ok := key.(string)
			if !ok {
				return false
			}
			v, err := dec.Token()
			if err != nil {
				return false
			}
			switch v {
			case json.Delim('{'):
				if !object(prefix + name + ".") {
					return false
				}
			case json.Delim('['):
				for dec.More() {
					var skip json.RawMessage
					if dec.Decode(&skip) != nil {
						return false
					}
				}
				if _, err := dec.Token(); err != nil {
					return false
				}
			default:
				if _, isNumber := v.(json.Number); isNumber && dec.InputOffset() == int64(len(b)) {
					return false // the file ends here: digits may be missing
				}
				out[prefix+name] = v
			}
		}
		_, err := dec.Token() // the closing brace
		return err == nil
	}
	if t, err := dec.Token(); err == nil && t == json.Delim('{') {
		object("")
	}
	return out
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
	// config.json.bad uses config.json.<digits> too: uninstalling removes those.
	tmp, err := os.CreateTemp(filepath.Dir(path), strings.TrimSuffix(filepath.Base(path), ".bad")+".*")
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
	// On disk before the rename: a power cut must not leave an empty file.
	if err := tmp.Sync(); err != nil {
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
