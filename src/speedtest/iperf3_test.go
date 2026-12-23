package speedtest

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fakeIperf is an iperf3 server in memory. Its fields make it misbehave.
type fakeIperf struct {
	denied  bool                       // answers ACCESS_DENIED, as when it serves someone else
	silent  bool                       // accepts and never answers
	repeat  byte                       // sends this state twice
	quitAt  byte                       // closes the connection instead of sending this state
	endTime func(real float64) float64 // end_time sent in the results
	sent    func(bytes int64)          // told the byte count sent in the results
	noBytes bool                       // says in the results that it received nothing

	addr     string
	received atomic.Int64 // upload bytes of the last test
	controls atomic.Int64 // control connections accepted

	mu       sync.Mutex
	conns    []net.Conn
	sessions map[string]chan net.Conn
}

func startFakeIperf(t *testing.T, f *fakeIperf) *fakeIperf {
	t.Helper()
	ln := memListen(t)
	f.addr = ln.addr.String()
	f.sessions = map[string]chan net.Conn{}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			wg.Add(1)
			go func() { defer wg.Done(); f.accept(c) }()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		f.mu.Lock()
		for _, c := range f.conns {
			c.Close()
		}
		f.mu.Unlock()
		wg.Wait()
	})
	return f
}

// accept tells control connections (new cookie) from data ones.
func (f *fakeIperf) accept(c net.Conn) {
	cookie := make([]byte, iperfCookieLen)
	if _, err := io.ReadFull(c, cookie); err != nil {
		return
	}
	f.mu.Lock()
	streams, known := f.sessions[string(cookie)]
	if !known {
		streams = make(chan net.Conn, 128)
		f.sessions[string(cookie)] = streams
	}
	f.mu.Unlock()
	if known {
		streams <- c
		return
	}
	f.controls.Add(1)
	defer c.Close()
	switch {
	case f.silent:
		io.Copy(io.Discard, c) //nolint:errcheck // until the client gives up
	case f.denied:
		c.Write([]byte{iperfAccessDenied}) //nolint:errcheck
	default:
		f.serve(c, streams)
	}
}

func (f *fakeIperf) serve(c net.Conn, streams chan net.Conn) {
	send := func(state byte) bool {
		if state == f.quitAt {
			return false
		}
		b := []byte{state}
		if state == f.repeat {
			b = []byte{state, state}
		}
		_, err := c.Write(b)
		return err == nil
	}
	var params struct {
		Parallel int  `json:"parallel"`
		Reverse  bool `json:"reverse"`
	}
	if !send(iperfParamExchange) || readJSONMsg(c, &params) != nil || !send(iperfCreateStreams) {
		return
	}
	var data []net.Conn
	for len(data) < params.Parallel {
		select {
		case s := <-streams:
			data = append(data, s)
		case <-time.After(5 * time.Second):
			return
		}
	}
	if !send(iperfTestStart) || !send(iperfTestRunning) {
		return
	}
	start := time.Now()
	f.received.Store(0)
	for _, s := range data {
		go func() {
			if params.Reverse {
				for {
					if _, err := s.Write(uploadBuf); err != nil {
						return
					}
				}
			}
			buf := make([]byte, iperfBlockLen)
			for {
				n, err := s.Read(buf)
				f.received.Add(int64(n))
				if err != nil {
					return
				}
			}
		}()
	}
	var b [1]byte
	if _, err := io.ReadFull(c, b[:]); err != nil || b[0] != iperfTestEnd {
		return
	}
	end := time.Since(start).Seconds()
	if f.endTime != nil {
		end = f.endTime(end)
	}
	var theirs iperfResults
	if !send(iperfExchangeResults) || readJSONMsg(c, &theirs) != nil {
		return
	}
	bytes := f.received.Load()
	if f.noBytes {
		bytes = 0
	}
	if f.sent != nil {
		f.sent(bytes)
	}
	ours := iperfResults{Streams: []iperfStream{{ID: 1, Bytes: bytes, EndTime: end}}}
	if writeJSONMsg(c, ours) != nil || !send(iperfDisplayResults) {
		return
	}
	io.ReadFull(c, b[:]) //nolint:errcheck // IPERF_DONE
}

// shortIperf is the provider with short tests. names maps the addresses it
// dials to fake servers; dialing any other name is a mistake of the test.
func shortIperf(t *testing.T, names map[string]func(ctx context.Context) (net.Conn, error)) *Iperf3Provider {
	t.Helper()
	p := NewIperf3()
	p.Streams, p.Duration = 2, 300*time.Millisecond
	p.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		if to, ok := names[addr]; ok {
			return to(ctx)
		}
		if host, _, _ := net.SplitHostPort(addr); host != memHost {
			t.Errorf("dialed %s", addr)
		}
		return memDial(ctx, addr)
	}
	return p
}

func to(f *fakeIperf) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) { return memDial(ctx, f.addr) }
}

type dials = map[string]func(context.Context) (net.Conn, error)

func TestIperf3MeasuresPingDownloadAndUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := startFakeIperf(t, &fakeIperf{})
		r, err := shortIperf(t, nil).Run(context.Background(), f.addr, noReport)
		if err != nil {
			t.Fatal(err)
		}
		if r.Server != f.addr || r.Ping != 5 || r.Jitter != 0 || !near(r.Down, 2*memBits) || !near(r.Up, 2*memBits) {
			t.Fatalf("result = %+v", r)
		}
	})
}

func TestIperf3TriesTheNextPortWhenTheServerIsBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		denied := startFakeIperf(t, &fakeIperf{denied: true})
		silent := startFakeIperf(t, &fakeIperf{silent: true})
		free := startFakeIperf(t, &fakeIperf{})
		p := shortIperf(t, dials{"iperf.test:5201": to(denied), "iperf.test:5202": to(silent), "iperf.test:5203": to(free)})
		r, err := p.Run(context.Background(), "iperf.test:5201-5203", noReport)
		if err != nil || r.Down <= 0 || r.Up <= 0 {
			t.Fatalf("result = %+v, %v", r, err)
		}
	})
}

func TestIperf3StoppedInAnyPhaseIsCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := startFakeIperf(t, &fakeIperf{})
		for _, phase := range []string{PhasePing, PhaseDownload, PhaseUpload} {
			p := shortIperf(t, nil)
			p.Duration = time.Second
			stopIn(t, p, f.addr, phase)
		}
	})
}

func TestIperf3StopsWhileTheServerIsSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := startFakeIperf(t, &fakeIperf{silent: true})
		p := shortIperf(t, nil)
		p.hello = 20 * time.Second
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := p.Run(ctx, f.addr, noReport); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v", err)
		}
		if d := time.Since(start); d != 200*time.Millisecond {
			t.Fatalf("stopped after %v", d)
		}
	})
}

func TestIperf3PingLeavesOutTheNameLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := startFakeIperf(t, &fakeIperf{})
		const lookup = 400 * time.Millisecond
		named := 0
		p := shortIperf(t, dials{"iperf.test:5201": func(ctx context.Context) (net.Conn, error) {
			named++
			time.Sleep(lookup)
			return to(f)(ctx)
		}})
		r, err := p.Run(context.Background(), "iperf.test", noReport)
		if err != nil {
			t.Fatal(err)
		}
		if r.Ping != 5 {
			t.Errorf("ping = %v ms with a lookup of %v, want 5", r.Ping, lookup)
		}
		if named != 2 {
			t.Errorf("%d connections by name, want one per direction", named)
		}
	})
}

func TestIperf3TriesTheNextPortWhenTheConnectionIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		free := startFakeIperf(t, &fakeIperf{})
		p := shortIperf(t, dials{"iperf.test:5201": refused, "iperf.test:5202": to(free)})
		r, err := p.Run(context.Background(), "iperf.test:5201-5202", noReport)
		if err != nil || r.Down <= 0 || r.Up <= 0 {
			t.Fatalf("result = %+v, %v", r, err)
		}
	})
}

func TestIperf3SaysRefusedOnlyWhenNoPortIsBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		denied := startFakeIperf(t, &fakeIperf{denied: true})
		p := shortIperf(t, dials{"iperf.test:5201": refused, "iperf.test:5202": refused})
		if _, err := p.Run(context.Background(), "iperf.test:5201-5202", noReport); !isRefused(err) {
			t.Errorf("all refused: %v", err)
		}
		for _, d := range []dials{
			{"iperf.test:5201": to(denied), "iperf.test:5202": refused},
			{"iperf.test:5201": refused, "iperf.test:5202": to(denied)},
		} {
			if _, err := shortIperf(t, d).Run(context.Background(), "iperf.test:5201-5202", noReport); !errors.Is(err, ErrServerBusy) {
				t.Errorf("one busy: %v", err)
			}
		}
	})
}

func TestIperf3DoesNotTryTheNextPortOnATimeoutOrAnUnknownName(t *testing.T) {
	for _, cause := range []error{os.ErrDeadlineExceeded, &net.DNSError{Err: "no such host", Name: "iperf.test", IsNotFound: true}} {
		tried := 0
		fail := func(context.Context) (net.Conn, error) {
			tried++
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: cause}
		}
		p := shortIperf(t, dials{"iperf.test:5201": fail, "iperf.test:5202": fail})
		if _, err := p.Run(context.Background(), "iperf.test:5201-5202", noReport); !errors.Is(err, cause) || tried != 1 {
			t.Errorf("%v: error = %v after %d ports", cause, err, tried)
		}
	}
}

func TestIperf3IgnoresAnAbsurdDurationFromTheServer(t *testing.T) {
	for name, end := range map[string]float64{"tiny": 1e-300, "zero": 0, "negative": -5, "huge": 1e300} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := startFakeIperf(t, &fakeIperf{endTime: func(float64) float64 { return end }})
				r, err := shortIperf(t, nil).Run(context.Background(), f.addr, noReport)
				if err != nil {
					t.Fatal(err)
				}
				if !near(r.Up, 2*memBits) {
					t.Errorf("up = %v, want about %v", r.Up, 2*memBits)
				}
			})
		})
	}
}

func TestIperf3UsesAPlausibleDurationFromTheServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var bits, end float64
		f := &fakeIperf{}
		f.endTime = func(real float64) float64 {
			end = real * 1.2
			return end
		}
		f.sent = func(bytes int64) { bits = float64(bytes) * 8 }
		startFakeIperf(t, f)
		r, err := shortIperf(t, nil).Run(context.Background(), f.addr, noReport)
		if err != nil {
			t.Fatal(err)
		}
		if want := bits / end; r.Up < want*0.999 || r.Up > want*1.001 {
			t.Fatalf("up = %v, want %v", r.Up, want)
		}
	})
}

func TestIperf3FailsWhenTheServerReceivedNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := startFakeIperf(t, &fakeIperf{noBytes: true})
		r, err := shortIperf(t, nil).Run(context.Background(), f.addr, noReport)
		wantFailure(t, err, CodeNoData, PhaseUpload)
		if !errors.Is(err, ErrNoData) || r.Up != 0 || !near(r.Down, 2*memBits) {
			t.Errorf("result = %+v, %v, want the download only", r, err)
		}
	})
}

func TestIperf3RefusesARepeatedState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for state, phase := range map[byte]string{
			iperfParamExchange: PhasePing, iperfCreateStreams: PhasePing, iperfTestRunning: PhaseDownload, iperfExchangeResults: PhaseDownload,
		} {
			f := startFakeIperf(t, &fakeIperf{repeat: state})
			_, err := shortIperf(t, nil).Run(context.Background(), f.addr, noReport)
			wantFailure(t, err, CodeBadServer, phase)
		}
	})
}
