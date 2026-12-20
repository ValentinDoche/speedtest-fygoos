package speedtest

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CloudflareProvider measures against speed.cloudflare.com, the service
// behind Cloudflare's own speed test page: /meta (IP, ISP, nearest site),
// /__down?bytes=N and /__up.
type CloudflareProvider struct {
	Base     string        // https://speed.cloudflare.com
	Streams  int           // parallel connections
	Duration time.Duration // per direction
	Pings    int
}

// NewCloudflare returns the provider with its usual settings.
func NewCloudflare() *CloudflareProvider {
	return &CloudflareProvider{Base: "https://speed.cloudflare.com", Streams: 6, Duration: 10 * time.Second, Pings: 12}
}

const (
	cfDownBytes = 25_000_000
	cfUpBytes   = 8_000_000
	userAgent   = "speedtest-fygoos"
)

// client: one TCP connection per stream (HTTP/2 would share one).
func (p *CloudflareProvider) client() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: p.Streams,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSHandshakeTimeout: 10 * time.Second,
	}}
}

func (p *CloudflareProvider) request(ctx context.Context, method, path string, body io.Reader, size int64) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.Base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", "https://speed.cloudflare.com/")
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	return req, nil
}

type cfMeta struct {
	ClientIP string `json:"clientIp"`
	ASOrg    string `json:"asOrganization"`
	Colo     struct {
		IATA string `json:"iata"`
		City string `json:"city"`
	} `json:"colo"`
}

// Run implements Provider. The server can't be chosen: Cloudflare answers
// from its nearest site.
func (p *CloudflareProvider) Run(ctx context.Context, _ string, report Report) (Result, error) {
	c := p.client()
	defer c.CloseIdleConnections()
	res := Result{Provider: Cloudflare}

	if meta, err := p.meta(ctx, c); err == nil {
		res.IP, res.ISP = meta.ClientIP, meta.ASOrg
		res.Server = meta.Colo.IATA
		if meta.Colo.City != "" {
			res.Server = meta.Colo.City + " (" + meta.Colo.IATA + ")"
		}
	}
	report(PhasePing, 0, res)
	rtts, vars, err := p.pings(ctx, c)
	if err != nil {
		return res, fmt.Errorf("ping: %w", err)
	}
	res.Ping, res.Jitter = latency(rtts)
	if len(vars) > 0 {
		res.Jitter, _ = latency(vars) // median of Cloudflare's RTT variation
	}

	report(PhaseDownload, 0, res)
	var down counter
	res.Down = measure(ctx, p.Duration, 2*time.Second, &down, func(r float64) { report(PhaseDownload, r, res) },
		func(ctx context.Context) { p.streams(ctx, func() error { return p.download(ctx, c, &down) }) })
	if res.Down == 0 {
		return res, fmt.Errorf("download: %w", firstErr(ctx, ErrNoData))
	}

	report(PhaseUpload, 0, res)
	var up counter
	res.Up = measure(ctx, p.Duration, 2*time.Second, &up, func(r float64) { report(PhaseUpload, r, res) },
		func(ctx context.Context) { p.streams(ctx, func() error { return p.upload(ctx, c, &up) }) })
	if res.Up == 0 {
		return res, fmt.Errorf("upload: %w", firstErr(ctx, ErrNoData))
	}
	return res, nil
}

func firstErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (p *CloudflareProvider) meta(ctx context.Context, c *http.Client) (cfMeta, error) {
	var m cfMeta
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := p.request(ctx, http.MethodGet, "/meta", nil, 0)
	if err != nil {
		return m, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("meta: HTTP %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&m)
	return m, err
}

// cfL4RTT: Cloudflare reports the TCP round-trip time it measures on our
// connection (Server-Timing: cfL4;desc="?proto=TCP&rtt=4403&..." in µs).
var (
	cfL4RTT = regexp.MustCompile(`cfL4;[^,]*[?&]rtt=([0-9]+)`)
	cfL4Var = regexp.MustCompile(`cfL4;[^,]*[?&]rtt_var=([0-9]+)`)
)

// pings sends empty downloads on a warm connection and keeps the TCP
// round-trip time and its variation as Cloudflare measured them (the request
// time when the header is missing). The first one opens the connection and
// is left out.
func (p *CloudflareProvider) pings(ctx context.Context, c *http.Client) (rtts, vars []time.Duration, err error) {
	for i := 0; i <= p.Pings; i++ {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := p.request(rctx, http.MethodGet, "/__down?bytes=0", nil, 0)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		start := time.Now()
		resp, err := c.Do(req)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		rtt := time.Since(start)
		io.Copy(io.Discard, resp.Body) //nolint:errcheck // empty body
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		timing := strings.Join(resp.Header.Values("Server-Timing"), ",")
		if m := cfL4Var.FindStringSubmatch(timing); m != nil && i > 0 {
			if us, err := strconv.Atoi(m[1]); err == nil {
				vars = append(vars, time.Duration(us)*time.Microsecond)
			}
		}
		if m := cfL4RTT.FindStringSubmatch(timing); m != nil {
			if us, err := strconv.Atoi(m[1]); err == nil && us > 0 {
				rtt = time.Duration(us) * time.Microsecond
			}
		}
		if i > 0 {
			rtts = append(rtts, rtt)
		}
	}
	return rtts, vars, nil
}

// streams runs one loop per connection until ctx ends; each loop repeats
// transfer. A failing stream waits a bit before retrying.
func (p *CloudflareProvider) streams(ctx context.Context, transfer func() error) {
	var wg sync.WaitGroup
	for i := 0; i < p.Streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := transfer(); err != nil && ctx.Err() == nil {
					select {
					case <-ctx.Done():
					case <-time.After(500 * time.Millisecond):
					}
				}
			}
		}()
	}
	wg.Wait()
}

func (p *CloudflareProvider) download(ctx context.Context, c *http.Client, n *counter) error {
	req, err := p.request(ctx, http.MethodGet, "/__down?bytes="+strconv.Itoa(cfDownBytes), nil, 0)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(n, resp.Body)
	return err
}

var uploadBuf = func() []byte {
	b := make([]byte, 64<<10)
	rand.Read(b) //nolint:errcheck // never fails
	return b
}()

func (p *CloudflareProvider) upload(ctx context.Context, c *http.Client, n *counter) error {
	body := &countingReader{c: n, left: cfUpBytes, buf: uploadBuf}
	req, err := p.request(ctx, http.MethodPost, "/__up", body, cfUpBytes)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)) //nolint:errcheck // small answer
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
