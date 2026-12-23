package speedtest

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

// newFakeCloudflare starts f in memory and returns a provider for it with
// short tests.
func newFakeCloudflare(t *testing.T, f *fakeCloudflare) *CloudflareProvider {
	t.Helper()
	ln := memListen(t)
	srv := &http.Server{Handler: f}
	go srv.Serve(ln)                  //nolint:errcheck // until closed
	t.Cleanup(func() { srv.Close() }) //nolint:errcheck
	p := NewCloudflare()
	p.dial = func(ctx context.Context, _, addr string) (net.Conn, error) { return memDial(ctx, addr) }
	p.Base, p.Streams, p.Duration, p.Pings = "http://"+ln.addr.String(), 3, 400*time.Millisecond, 3
	return p
}

func noReport(string, float64, Result) {}

func TestCloudflareMeasuresPingDownloadAndUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		if r.Ping != 4 || r.Jitter != 0.5 || !near(r.Down, 3*memBits) || !near(r.Up, 3*memBits) {
			t.Errorf("result = %+v", r)
		}
		if r.Server != "Paris (CDG)" || r.ISP != "Example ISP" || r.IP != "192.0.2.7" {
			t.Errorf("server, ISP, IP = %q %q %q", r.Server, r.ISP, r.IP)
		}
		if len(phases) != 3 || phases[0] != PhasePing || phases[1] != PhaseDownload || phases[2] != PhaseUpload {
			t.Errorf("phases = %v", phases)
		}
	})
}

func refuse(w http.ResponseWriter) bool {
	http.Error(w, "slow down", http.StatusTooManyRequests)
	return true
}

func wantHTTP429(t *testing.T, err error) {
	t.Helper()
	var he *httpError
	if !errors.As(err, &he) || he.status != http.StatusTooManyRequests || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("error = %v, want HTTP 429", err)
	}
}

func TestCloudflareFailsWhenEveryUploadIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFakeCloudflare(t, &fakeCloudflare{up: func(_ int, w http.ResponseWriter, _ *http.Request) bool { return refuse(w) }})
		p.Duration = 2 * time.Second
		r, err := p.Run(context.Background(), "", noReport)
		wantHTTP429(t, err)
		if r.Up != 0 || r.Down <= 0 {
			t.Errorf("down %v up %v, want the download only", r.Down, r.Up)
		}
	})
}

func TestCloudflareUploadsRefusedAfterTheirBodyFailToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFakeCloudflare(t, &fakeCloudflare{up: func(_ int, w http.ResponseWriter, r *http.Request) bool {
			io.Copy(io.Discard, r.Body) //nolint:errcheck
			return refuse(w)
		}})
		p.Duration = 30 * time.Second // ends at the third refusal
		c := p.client()
		defer c.CloseIdleConnections()
		bps, err := p.direction(context.Background(), c, p.upload, nil)
		wantHTTP429(t, err)
		if bps != 0 {
			t.Errorf("rate = %v", bps)
		}
	})
}

func TestCloudflareStopsADirectionAtTheThirdRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeCloudflare{}
		f.down = func(n int, w http.ResponseWriter, _ *http.Request) bool { return n > 3 && refuse(w) }
		p := newFakeCloudflare(t, f)
		p.Duration = time.Minute // the first three downloads take 25 s
		start := time.Now()
		r, err := p.Run(context.Background(), "", noReport)
		wantHTTP429(t, err)
		if d := time.Since(start); d > 30*time.Second {
			t.Errorf("stopped after %v", d)
		}
		if r.Down != 0 || f.ups.Load() != 0 {
			t.Errorf("down %v, %d uploads, want neither", r.Down, f.ups.Load())
		}
	})
}

func TestCloudflareKeepsATestWithTwoRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeCloudflare{}
		f.down = func(n int, w http.ResponseWriter, _ *http.Request) bool { return n <= 2 && refuse(w) }
		f.up = func(n int, w http.ResponseWriter, _ *http.Request) bool { return n <= 2 && refuse(w) }
		p := newFakeCloudflare(t, f)
		p.Duration = 20 * time.Second // an upload takes 8 s
		r, err := p.Run(context.Background(), "", noReport)
		if err != nil || !near(r.Down, 3*memBits) || !near(r.Up, 3*memBits) {
			t.Fatalf("result = %+v, %v", r, err)
		}
	})
}

// readUpload reads size bytes of an upload, slower than the line when pause is
// set, and tells whether it got them.
func readUpload(r *http.Request, size int64, pause time.Duration) bool {
	for size > 0 {
		n, err := io.CopyN(io.Discard, r.Body, min(size, 16<<10))
		if size -= n; err != nil {
			return false
		}
		time.Sleep(pause)
	}
	return true
}

func TestCloudflareFailsWhenRefusalsComeWithNoFinishedUpload(t *testing.T) {
	for refusals := 1; refusals < cfMaxRefused; refusals++ {
		t.Run(strconv.Itoa(refusals), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeCloudflare{}
				f.up = func(n int, w http.ResponseWriter, r *http.Request) bool {
					if n <= refusals {
						return refuse(w)
					}
					readUpload(r, cfUpBytes, 20*time.Millisecond)
					return true
				}
				p := newFakeCloudflare(t, f)
				p.Duration = 3 * time.Second
				r, err := p.Run(context.Background(), "", noReport)
				wantHTTP429(t, err)
				wantFailure(t, err, CodeHTTPRefused, PhaseUpload)
				if r.Up != 0 {
					t.Errorf("up = %v", r.Up)
				}
				if n := int(f.ups.Load()); n <= refusals {
					t.Errorf("%d uploads, want some after the refusals", n)
				}
			})
		})
	}
}

func TestCloudflareFailsWhenEveryUploadIsCutWithoutAnAnswer(t *testing.T) {
	for name, size := range map[string]int64{"after 1 MB": 1_000_000, "after the whole body": cfUpBytes} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var cuts atomic.Int64
				p := newFakeCloudflare(t, &fakeCloudflare{up: func(_ int, _ http.ResponseWriter, r *http.Request) bool {
					if readUpload(r, size, 0) {
						cuts.Add(1)
					}
					panic(http.ErrAbortHandler)
				}})
				p.Duration = 20 * time.Second
				r, err := p.Run(context.Background(), "", noReport)
				wantFailure(t, err, CodeNoNetwork, PhaseUpload)
				if r.Up != 0 || !near(r.Down, 3*memBits) {
					t.Errorf("down %v up %v, want the download only", r.Down, r.Up)
				}
				if cuts.Load() == 0 {
					t.Error("no upload was cut")
				}
			})
		})
	}
}

func TestCloudflareCountsUploadsThatDoNotFinishOnASlowLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeCloudflare{}
		var finished atomic.Int64
		f.up = func(_ int, _ http.ResponseWriter, r *http.Request) bool {
			buf := make([]byte, 16<<10)
			for {
				if _, err := r.Body.Read(buf); err == io.EOF {
					finished.Add(1)
					return true
				} else if err != nil {
					return true
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		r, err := newFakeCloudflare(t, f).Run(context.Background(), "", noReport)
		if err != nil || r.Up <= 0 {
			t.Fatalf("result = %+v, %v", r, err)
		}
		if finished.Load() != 0 {
			t.Fatalf("%d uploads finished, the line is not slow", finished.Load())
		}
	})
}

func TestCloudflareReportsWhyNothingWasTransferred(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFakeCloudflare(t, &fakeCloudflare{down: func(int, http.ResponseWriter, *http.Request) bool {
			panic(http.ErrAbortHandler) // cuts the connection
		}})
		_, err := p.Run(context.Background(), "", noReport)
		if err == nil || errors.Is(err, ErrNoData) {
			t.Fatalf("error = %v, want the network error", err)
		}
	})
}

func TestRefusedBytesAreTakenBackFromTheCount(t *testing.T) {
	var c counter
	c.n.Store(100)
	r := &countingReader{c: &c, left: 1000, buf: uploadBuf}
	io.ReadFull(r, make([]byte, 600)) //nolint:errcheck
	if got := c.n.Load(); got != 700 {
		t.Fatalf("while sending: %d, want 700", got)
	}
	r.takeBack()
	if n, err := r.Read(make([]byte, 10)); n != 0 || err != io.EOF {
		t.Fatalf("read after a refusal = %d, %v", n, err)
	}
	if got := c.n.Load(); got != 100 {
		t.Fatalf("after the refusal: %d, want 100", got)
	}
	if c.takeBack(500); c.n.Load() != 0 {
		t.Fatalf("count = %d, want 0 at least", c.n.Load())
	}
}

func TestTheRateLeavesOutBytesTakenBackAfterTheWarmPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c counter
		d := 1600 * time.Millisecond
		bps := measure(context.Background(), d, 250*time.Millisecond, &c, func(r float64) {
			if r < 0 {
				t.Errorf("live rate %v", r)
			}
		}, func(ctx context.Context) {
			c.n.Add(1_000_000) // refused later
			time.Sleep(700 * time.Millisecond)
			c.takeBack(1_000_000)
			c.n.Add(200_000)
			<-ctx.Done()
		})
		if want := 200_000 * 8 / d.Seconds(); bps != want {
			t.Fatalf("rate = %v, want %v", bps, want)
		}
	})
}

// stopIn runs p and cancels it at the first live rate (for a ping: at once)
// of the phase.
func stopIn(t *testing.T, p Provider, server, phase string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stopped time.Time
	_, err := p.Run(ctx, server, func(at string, rate float64, _ Result) {
		if at == phase && (rate > 0 || phase == PhasePing) && stopped.IsZero() {
			stopped = time.Now()
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped in %s: error = %v, want context.Canceled", phase, err)
	}
	if d := time.Since(stopped); d > time.Second {
		t.Errorf("stopped in %s: took %v", phase, d)
	}
}

func TestCloudflareStoppedInAnyPhaseIsCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, phase := range []string{PhasePing, PhaseDownload, PhaseUpload} {
			p := newFakeCloudflare(t, &fakeCloudflare{})
			p.Duration = time.Second
			stopIn(t, p, "", phase)
		}
	})
}
