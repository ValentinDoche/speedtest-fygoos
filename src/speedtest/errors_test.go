package speedtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// refusedDial connects to a port nothing listens on.
func refusedDial(t *testing.T) error {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	c, err := net.Dial("tcp", addr)
	if err == nil {
		c.Close()
		t.Fatal("connected to a closed port")
	}
	return err
}

func TestARefusedConnectionIsRecognizedOnThisSystem(t *testing.T) {
	if err := refusedDial(t); !isRefused(err) {
		t.Fatalf("%v (%T) not seen as refused", err, errors.Unwrap(err))
	}
}

func TestARefusedDNSLookupIsNotARefusedConnection(t *testing.T) {
	err := &net.OpError{Op: "dial", Err: &net.DNSError{Err: "refused", UnwrapErr: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}
	if isRefused(err) {
		t.Fatal("seen as a refused connection")
	}
}

func TestErrorsAreClassified(t *testing.T) {
	dial := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	errno := func(e syscall.Errno) error { return dial(os.NewSyscallError("connect", e)) }
	for _, c := range []struct {
		err  error
		want string
	}{
		{ErrBadServer, CodeBadServer},
		{ErrServerBusy, CodeServerBusy},
		{ErrNoData, CodeNoData},
		{&httpError{503}, CodeHTTPRefused},
		{dial(&net.DNSError{Err: "no such host", IsNotFound: true}), CodeHostNotFound},
		{dial(&net.DNSError{Err: "server misbehaving", IsTemporary: true}), CodeNoNetwork},
		{dial(&net.DNSError{Err: "i/o timeout", IsTimeout: true}), CodeNoNetwork},
		{errno(syscall.ECONNREFUSED), CodeRefused},
		{errno(10061), CodeRefused},
		{errno(syscall.ENETUNREACH), CodeNoNetwork},
		{errno(syscall.EHOSTUNREACH), CodeNoNetwork},
		{errno(10051), CodeNoNetwork},
		{errno(syscall.ECONNRESET), CodeNoNetwork},
		{dial(os.ErrDeadlineExceeded), CodeTimeout},
		{context.DeadlineExceeded, CodeTimeout},
		{&url.Error{Op: "Get", URL: "https://example.org", Err: io.EOF}, CodeNoNetwork},
		{errors.New("something else"), CodeInternal},
	} {
		if code, phase := Classify(fmt.Errorf("wrapped: %w", c.err)); code != c.want || phase != "" {
			t.Errorf("Classify(%v) = %q %q, want %q", c.err, code, phase, c.want)
		}
	}
}

// wantFailure checks what the Manager reads from the error of Run.
func wantFailure(t *testing.T, err error, code, phase string) {
	t.Helper()
	var e interface {
		error
		ErrorCode() string
		ErrorPhase() string
	}
	if !errors.As(err, &e) {
		t.Fatalf("%v (%T) has no code", err, err)
	}
	if e.ErrorCode() != code || e.ErrorPhase() != phase {
		t.Errorf("%v: %q in %q, want %q in %q", err, e.ErrorCode(), e.ErrorPhase(), code, phase)
	}
	if c, p := Classify(err); c != code || p != phase {
		t.Errorf("Classify = %q %q, want %q %q", c, p, code, phase)
	}
}

func TestCloudflareFailuresSayWhyAndWhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		no := func(_ int, w http.ResponseWriter, _ *http.Request) bool { return refuse(w) }
		for _, c := range []struct {
			f     *fakeCloudflare
			phase string
		}{
			{&fakeCloudflare{pingStatus: http.StatusTooManyRequests}, PhasePing},
			{&fakeCloudflare{down: no}, PhaseDownload},
			{&fakeCloudflare{up: no}, PhaseUpload},
		} {
			p := newFakeCloudflare(t, c.f)
			p.Duration = 2 * time.Second // a refused connection waits 500 ms
			_, err := p.Run(context.Background(), "", noReport)
			wantFailure(t, err, CodeHTTPRefused, c.phase)
			if want := c.phase + ": HTTP 429"; err.Error() != want {
				t.Errorf("error = %q, want %q", err, want)
			}
		}
	})
}

func TestCloudflareOutOfReachIsANetworkProblem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFakeCloudflare(t, &fakeCloudflare{})
		p.Base = "http://" + memHost + ":65000" // nothing listens there
		_, err := p.Run(context.Background(), "", noReport)
		wantFailure(t, err, CodeNoNetwork, PhasePing)
	})
}

func TestIperf3FailuresSayWhyAndWhere(t *testing.T) {
	fail := func(err error) func(context.Context) (net.Conn, error) {
		return func(context.Context) (net.Conn, error) { return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	}
	for name, c := range map[string]struct {
		dial        func(context.Context) (net.Conn, error)
		fake        *fakeIperf // instead of dial
		code, phase string
	}{
		"refused":           {refused, nil, CodeRefused, PhasePing},
		"unknown name":      {fail(&net.DNSError{Err: "no such host", IsNotFound: true}), nil, CodeHostNotFound, PhasePing},
		"no route":          {fail(os.NewSyscallError("connect", syscall.ENETUNREACH)), nil, CodeNoNetwork, PhasePing},
		"no answer":         {fail(os.ErrDeadlineExceeded), nil, CodeTimeout, PhasePing},
		"busy":              {nil, &fakeIperf{denied: true}, CodeServerBusy, PhasePing},
		"hangs up at first": {nil, &fakeIperf{quitAt: iperfParamExchange}, CodeBadServer, PhasePing},
		"hangs up later":    {nil, &fakeIperf{quitAt: iperfExchangeResults}, CodeBadServer, PhaseDownload},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dial := c.dial
				if c.fake != nil {
					dial = to(startFakeIperf(t, c.fake))
				}
				_, err := shortIperf(t, dials{"iperf.test:5201": dial}).Run(context.Background(), "iperf.test", noReport)
				wantFailure(t, err, c.code, c.phase)
			})
		})
	}
	_, err := NewIperf3().Run(context.Background(), "a b", noReport)
	wantFailure(t, err, CodeBadServer, PhasePing)
}

func TestIperf3FailureOfTheSecondTestIsInTheUploadPhase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, n := startFakeIperf(t, &fakeIperf{}), 0
		p := shortIperf(t, dials{"iperf.test:5201": func(ctx context.Context) (net.Conn, error) {
			if n++; n > 1 {
				return refused(ctx)
			}
			return to(f)(ctx)
		}})
		r, err := p.Run(context.Background(), "iperf.test", noReport)
		wantFailure(t, err, CodeRefused, PhaseUpload)
		if r.Ping <= 0 || r.Down <= 0 {
			t.Errorf("ping %v down %v, want them kept", r.Ping, r.Down)
		}
	})
}
