package speedtest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// fakeCloudflare answers like speed.cloudflare.com. down and up, when set,
// take over the nth transfer (from 1) and return true if they answered it.
type fakeCloudflare struct {
	down, up       func(n int, w http.ResponseWriter, r *http.Request) bool
	pingStatus     int // 0 = 200
	downs, ups     atomic.Int64
	uploadReceived atomic.Int64
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/meta":
		io.WriteString(w, `{"clientIp":"192.0.2.7","asOrganization":"Example ISP","colo":{"iata":"CDG","city":"Paris"}}`) //nolint:errcheck
	case "/__down":
		size, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		if size == 0 {
			w.Header().Set("Server-Timing", `cfL4;desc="?proto=TCP&rtt=4000&min_rtt=3900&rtt_var=500"`)
			if f.pingStatus != 0 {
				w.WriteHeader(f.pingStatus)
			}
			return
		}
		if n := int(f.downs.Add(1)); f.down != nil && f.down(n, w, r) {
			return
		}
		for size > 0 {
			n, err := w.Write(uploadBuf[:min(size, len(uploadBuf))])
			if err != nil {
				return
			}
			size -= n
		}
	case "/__up":
		if n := int(f.ups.Add(1)); f.up != nil && f.up(n, w, r) {
			return
		}
		n, _ := io.Copy(io.Discard, r.Body)
		f.uploadReceived.Add(n)
	default:
		http.NotFound(w, r)
	}
}

// newFakeCloudflare starts f and returns a provider for it with short tests.
func newFakeCloudflare(t *testing.T, f *fakeCloudflare) *CloudflareProvider {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	p := NewCloudflare()
	p.Base, p.Streams, p.Duration, p.Pings = srv.URL, 3, 400*time.Millisecond, 3
	return p
}

func noReport(string, float64, Result) {}

func TestCloudflareMeasuresPingDownloadAndUpload(t *testing.T) {
	p := newFakeCloudflare(t, &fakeCloudflare{})
	var phases []string
	r, err := p.Run(context.Background(), "", func(phase string, _ float64, _ Result) {
		if len(phases) == 0 || phases[len(phases)-1] != phase {
			phases = append(phases, phase)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Ping != 4 || r.Jitter != 0.5 || r.Down <= 0 || r.Up <= 0 {
		t.Errorf("result = %+v", r)
	}
	if r.Server != "Paris (CDG)" || r.ISP != "Example ISP" || r.IP != "192.0.2.7" {
		t.Errorf("server, ISP, IP = %q %q %q", r.Server, r.ISP, r.IP)
	}
	if len(phases) != 3 || phases[0] != PhasePing || phases[1] != PhaseDownload || phases[2] != PhaseUpload {
		t.Errorf("phases = %v", phases)
	}
}
