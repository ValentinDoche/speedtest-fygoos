package speedtest

import (
	"context"
	"io"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sampleEvery = 250 * time.Millisecond
	liveWindow  = time.Second
)

// counter counts bytes moved by the test streams.
type counter struct {
	n        atomic.Int64
	taken    atomic.Bool // some bytes were taken back
	accepted atomic.Bool // the server accepted a transfer (2xx)
}

func (c *counter) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// takeBack removes bytes that turned out not to be part of the test.
func (c *counter) takeBack(n int64) {
	if n <= 0 {
		return
	}
	c.taken.Store(true)
	for {
		old := c.n.Load()
		if c.n.CompareAndSwap(old, max(0, old-n)) {
			return
		}
	}
}

// countingReader counts what the HTTP client reads from it (upload bodies).
type countingReader struct {
	c    *counter
	buf  []byte
	mu   sync.Mutex // the client may still read after the answer
	left int64
	read int64
}

// takeBack uncounts everything read so far and ends the body.
func (r *countingReader) takeBack() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.c.takeBack(r.read)
	r.left, r.read = 0, 0
}

func (r *countingReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.left <= 0 {
		return 0, io.EOF
	}
	n := copy(p, r.buf)
	if int64(n) > r.left {
		n = int(r.left)
	}
	r.left -= int64(n)
	r.read += int64(n)
	r.c.n.Add(int64(n))
	return n, nil
}

// measure runs work for d while the streams add bytes to c. It reports the
// rate over the last second every 250 ms and returns the average rate in
// bits/s, leaving out the first warm period (TCP slow start) unless bytes were
// taken back: the count at the end of that period may include some of them.
func measure(ctx context.Context, d, warm time.Duration, c *counter, live func(float64), work func(context.Context)) float64 {
	wctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); work(wctx) }()

	type sample struct {
		t time.Time
		n int64
	}
	start := time.Now()
	samples := []sample{{start, c.n.Load()}}
	var base *sample
	tick := time.NewTicker(sampleEvery)
	defer tick.Stop()
loop:
	for {
		select {
		case <-wctx.Done():
			break loop
		case now := <-tick.C:
			s := sample{now, c.n.Load()}
			samples = append(samples, s)
			if base == nil && now.Sub(start) >= warm {
				b := s
				base = &b
			}
			// Live rate: over the last second.
			old := samples[0]
			for _, p := range samples {
				if now.Sub(p.t) <= liveWindow {
					old = p
					break
				}
			}
			if dt := now.Sub(old.t).Seconds(); dt > 0 && live != nil {
				live(float64(max(0, s.n-old.n)) * 8 / dt)
			}
		}
	}
	end := sample{time.Now(), c.n.Load()}
	cancel()
	wg.Wait()
	if base == nil || c.taken.Load() || end.t.Sub(base.t) < time.Second {
		base = &samples[0]
	}
	dt := end.t.Sub(base.t).Seconds()
	if dt <= 0 {
		return 0
	}
	return float64(end.n-base.n) * 8 / dt
}

// latency returns the median and the jitter (mean difference between
// consecutive samples) of round-trip times, in ms.
func latency(rtts []time.Duration) (ping, jitter float64) {
	if len(rtts) == 0 {
		return 0, 0
	}
	ms := make([]float64, len(rtts))
	for i, d := range rtts {
		ms[i] = float64(d.Microseconds()) / 1000
	}
	for i := 1; i < len(ms); i++ {
		d := ms[i] - ms[i-1]
		if d < 0 {
			d = -d
		}
		jitter += d
	}
	if len(ms) > 1 {
		jitter /= float64(len(ms) - 1)
	}
	sorted := append([]float64(nil), ms...)
	sort.Float64s(sorted)
	n := len(sorted)
	if n%2 == 1 {
		ping = sorted[n/2]
	} else {
		ping = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	return ping, jitter
}
