package speedtest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Iperf3Provider is an iperf3 client (TCP), speaking the iperf3 protocol
// itself: no iperf3 binary needed. It works with public iperf3 servers and
// with `iperf3 -s` on another machine of the LAN.
type Iperf3Provider struct {
	Streams  int
	Duration time.Duration // per direction

	hello time.Duration // longest wait for the server's first answer
	dial  func(ctx context.Context, addr string) (net.Conn, error)
}

// NewIperf3 returns the provider with its usual settings.
func NewIperf3() *Iperf3Provider {
	d := net.Dialer{Timeout: 10 * time.Second}
	return &Iperf3Provider{Streams: 4, Duration: 10 * time.Second, hello: iperfHello,
		dial: func(ctx context.Context, addr string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }}
}

// iperf3 control states (iperf_api.h).
const (
	iperfTestStart       = 1
	iperfTestRunning     = 2
	iperfTestEnd         = 4
	iperfParamExchange   = 9
	iperfCreateStreams   = 10
	iperfServerTerminate = 11
	iperfExchangeResults = 13
	iperfDisplayResults  = 14
	iperfDone            = 16
	iperfAccessDenied    = 0xFF // -1
	iperfServerError     = 0xFE // -2

	iperfCookieLen = 37
	iperfBlockLen  = 128 << 10
	iperfMaxJSON   = 1 << 20
	iperfHello     = 5 * time.Second
)

// ParseServer reads "host", "host:port" or "host:first-last" (servers that
// listen on a range of ports, one test per port).
func ParseServer(s string) (host string, ports []int, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil, ErrBadServer
	}
	host, spec := s, "5201"
	if h, p, err := net.SplitHostPort(s); err == nil {
		host, spec = h, p
	} else if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s[:i], ":") {
		host, spec = s[:i], s[i+1:]
	}
	if host == "" || strings.ContainsAny(host, " /?#@") {
		return "", nil, ErrBadServer
	}
	first, last := spec, spec
	if a, b, ok := strings.Cut(spec, "-"); ok {
		first, last = a, b
	}
	lo, err1 := strconv.Atoi(first)
	hi, err2 := strconv.Atoi(last)
	if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi || hi-lo > 64 {
		return "", nil, ErrBadServer
	}
	for p := lo; p <= hi; p++ {
		ports = append(ports, p)
	}
	return host, ports, nil
}

// Run implements Provider: download (reverse mode), then upload. Ping is the
// TCP connection time to the server, from the download test's data
// connections (no extra connections: public servers take one client at a time).
func (p *Iperf3Provider) Run(ctx context.Context, server string, report Report) (Result, error) {
	host, ports, err := ParseServer(server)
	if err != nil {
		return Result{Provider: Iperf3, Server: server}, failed(PhasePing, err)
	}
	res := Result{Provider: Iperf3, Server: strings.TrimSpace(server)}
	report(PhasePing, 0, res)
	var rtts []time.Duration
	phase := PhasePing // until the server starts the test: no connection, busy...
	started := func() {
		phase = PhaseDownload
		res.Ping, res.Jitter = latency(rtts)
		report(PhaseDownload, 0, res)
	}
	res.Down, err = p.test(ctx, host, ports, true, &rtts, started, func(r float64) { report(PhaseDownload, r, res) })
	if err != nil {
		return res, failed(phase, err)
	}
	report(PhaseUpload, 0, res)
	res.Up, err = p.test(ctx, host, ports, false, nil, nil, func(r float64) { report(PhaseUpload, r, res) })
	if err != nil {
		return res, failed(PhaseUpload, err)
	}
	return res, nil
}

// test runs one direction, trying the next port while a server is busy or
// nothing listens there. When every port fails so, busy wins over refused.
func (p *Iperf3Provider) test(ctx context.Context, host string, ports []int, reverse bool,
	rtts *[]time.Duration, started func(), live func(float64)) (float64, error) {
	var last error
	for _, port := range ports {
		bps, err := p.session(ctx, net.JoinHostPort(host, strconv.Itoa(port)), reverse, rtts, started, live)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		switch {
		case errors.Is(err, ErrServerBusy):
			last = err
		case isRefused(err):
			if last == nil {
				last = err
			}
		default:
			return bps, err
		}
	}
	return 0, last
}

type iperfStream struct {
	ID          int     `json:"id"`
	Bytes       int64   `json:"bytes"`
	Retransmits int     `json:"retransmits"`
	Jitter      float64 `json:"jitter"`
	Errors      int     `json:"errors"`
	Packets     int     `json:"packets"`
	StartTime   float64 `json:"start_time"`
	EndTime     float64 `json:"end_time"`
}

type iperfResults struct {
	CPUTotal   float64       `json:"cpu_util_total"`
	CPUUser    float64       `json:"cpu_util_user"`
	CPUSystem  float64       `json:"cpu_util_system"`
	SenderRetr int           `json:"sender_has_retransmits"`
	Streams    []iperfStream `json:"streams"`
}

// iperfStreamID: iperf3 numbers its streams 1, 3, 4, 5… (iperf_add_stream).
func iperfStreamID(i int) int {
	if i == 0 {
		return 1
	}
	return i + 2
}

func iperfCookie() []byte {
	const chars = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, iperfCookieLen)
	rand.Read(b) //nolint:errcheck // never fails
	for i := range b[:iperfCookieLen-1] {
		b[i] = chars[int(b[i])%len(chars)]
	}
	b[iperfCookieLen-1] = 0
	return b
}

func writeJSONMsg(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readJSONMsg(r io.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > iperfMaxJSON {
		return fmt.Errorf("iperf3 message too large (%d bytes)", size)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// session is one iperf3 test on one port. Returns bits/s: measured here when
// receiving (reverse), from the server's byte count when sending (the bytes
// still in our socket buffers never reached it).
func (p *Iperf3Provider) session(ctx context.Context, addr string, reverse bool,
	rtts *[]time.Duration, started func(), live func(float64)) (float64, error) {
	// Not timed: it includes the DNS lookup.
	ctrl, err := p.dial(ctx, addr)
	if err != nil {
		return 0, err
	}
	if rtts != nil {
		*rtts = nil // forget those of a port that was busy
	}
	defer ctrl.Close()
	// Closed, not given a deadline: the ones set below would replace it.
	stop := context.AfterFunc(ctx, func() { ctrl.Close() })
	defer stop()
	// A server busy with another client may not answer at all: give it a few
	// seconds, then try the next port.
	ctrl.SetDeadline(time.Now().Add(p.hello)) //nolint:errcheck
	first := true

	cookie := iperfCookie()
	if _, err := ctrl.Write(cookie); err != nil {
		return 0, badServer(err)
	}
	rd := bufio.NewReader(ctrl)
	var (
		data    []net.Conn
		got     counter
		bps     float64
		elapsed float64
		seen    [256]bool
	)
	defer func() {
		for _, c := range data {
			c.Close()
		}
	}()
	for {
		state, err := rd.ReadByte()
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if first && isTimeout(err) {
				return 0, ErrServerBusy
			}
			if isTimeout(err) {
				return 0, badServer(err)
			}
			return 0, badServer(fmt.Errorf("iperf3 server closed the connection: %w", err))
		}
		if first {
			first = false
			ctrl.SetDeadline(time.Now().Add(p.Duration + 60*time.Second)) //nolint:errcheck // fail rather than hang
		}
		if seen[state] { // a test goes through each state once
			return 0, badServer(fmt.Errorf("repeated iperf3 state %d", state))
		}
		seen[state] = true
		switch state {
		case iperfParamExchange:
			params := map[string]any{
				"tcp": true, "omit": 0, "time": int(p.Duration.Seconds()), "num": 0, "blockcount": 0,
				"parallel": p.Streams, "len": iperfBlockLen, "pacing_timer": 1000, "client_version": "3.17",
			}
			if reverse {
				params["reverse"] = true
			}
			if err := writeJSONMsg(ctrl, params); err != nil {
				return 0, badServer(err)
			}
		case iperfCreateStreams:
			for i := 0; i < p.Streams; i++ {
				t := time.Now()
				c, err := p.dial(ctx, ctrl.RemoteAddr().String()) // no lookup, same machine
				if err != nil {
					return 0, err
				}
				if rtts != nil {
					*rtts = append(*rtts, time.Since(t))
				}
				data = append(data, c)
				if _, err := c.Write(cookie); err != nil {
					return 0, badServer(err)
				}
			}
		case iperfTestStart:
			if started != nil {
				started()
			}
		case iperfTestRunning:
			start := time.Now()
			bps = measure(ctx, p.Duration, 2*time.Second, &got, live, func(wctx context.Context) {
				p.transfer(wctx, data, reverse, &got)
			})
			elapsed = time.Since(start).Seconds()
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if _, err := ctrl.Write([]byte{iperfTestEnd}); err != nil {
				return 0, badServer(err)
			}
		case iperfExchangeResults:
			ours := iperfResults{SenderRetr: -1, Streams: []iperfStream{}}
			for i := range data {
				ours.Streams = append(ours.Streams, iperfStream{ID: iperfStreamID(i), Retransmits: -1, EndTime: elapsed})
			}
			if len(ours.Streams) > 0 {
				ours.Streams[0].Bytes = got.n.Load()
			}
			if err := writeJSONMsg(ctrl, ours); err != nil {
				return 0, badServer(err)
			}
			var theirs iperfResults
			if err := readJSONMsg(rd, &theirs); err != nil {
				return 0, badServer(err)
			}
			if !reverse {
				var sum int64
				var end float64
				for _, s := range theirs.Streams {
					sum += s.Bytes
					end = max(end, s.EndTime-s.StartTime)
				}
				if end < elapsed/2 || end > elapsed*2 {
					end = elapsed // missing or absurd
				}
				bps = 0 // nothing received: ErrNoData, whatever we sent
				if sum > 0 && end > 0 {
					bps = float64(sum) * 8 / end
				}
			}
		case iperfDisplayResults:
			ctrl.Write([]byte{iperfDone}) //nolint:errcheck // the test is over
			if bps == 0 {
				return 0, ErrNoData
			}
			return bps, nil
		case iperfAccessDenied:
			return 0, ErrServerBusy
		case iperfServerError:
			var codes [8]byte
			io.ReadFull(rd, codes[:]) //nolint:errcheck // best effort
			return 0, badServer(fmt.Errorf("iperf3 server error %d", int32(binary.BigEndian.Uint32(codes[:4]))))
		case iperfServerTerminate:
			return 0, badServer(errors.New("the iperf3 server stopped the test"))
		default:
			return 0, badServer(fmt.Errorf("unexpected iperf3 state %d", state))
		}
	}
}

// transfer moves data on every stream until ctx ends. Receiving streams keep
// draining (uncounted) until closed, so the server never blocks.
func (p *Iperf3Provider) transfer(ctx context.Context, data []net.Conn, reverse bool, got *counter) {
	var wg sync.WaitGroup
	for _, c := range data {
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			if reverse {
				buf := make([]byte, iperfBlockLen)
				for ctx.Err() == nil {
					c.SetReadDeadline(time.Now().Add(time.Second)) //nolint:errcheck
					n, err := c.Read(buf)
					got.n.Add(int64(n))
					if err != nil && !isTimeout(err) {
						return
					}
				}
				c.SetReadDeadline(time.Time{}) //nolint:errcheck
				go io.Copy(io.Discard, c)      //nolint:errcheck // until closed
				return
			}
			for ctx.Err() == nil {
				c.SetWriteDeadline(time.Now().Add(time.Second)) //nolint:errcheck
				n, err := c.Write(uploadBuf)
				got.n.Add(int64(n))
				if err != nil && !isTimeout(err) {
					return
				}
			}
		}(c)
	}
	wg.Wait()
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
