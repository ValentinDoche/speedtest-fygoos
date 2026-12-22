package speedtest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// script is a provider driven by the test: it reports one value, tells it has
// started, then waits for the test to be stopped or released.
type script struct {
	started chan string   // receives the server at each start
	release chan struct{} // one message lets one test finish
	// onStop is what the provider answers once stopped.
	onStop func(ctx context.Context) (Result, error)
}

func newScript() *script {
	return &script{started: make(chan string, 10), release: make(chan struct{}, 10)}
}

func (s *script) Run(ctx context.Context, server string, report Report) (Result, error) {
	r := Result{Ping: 7, Jitter: 1, Down: 9e8}
	report(PhaseUpload, 5e8, r)
	s.started <- server
	select {
	case <-ctx.Done():
		if s.onStop != nil {
			return s.onStop(ctx)
		}
		return Result{}, ctx.Err()
	case <-s.release:
		r.Up = 5e8
		return r, nil
	}
}

func scripted(t *testing.T, cloudflare, iperf Provider) *Manager {
	t.Helper()
	m, err := New(Options{DataDir: t.TempDir(), Providers: map[string]Provider{Cloudflare: cloudflare, Iperf3: iperf}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m
}

func await(t *testing.T, started chan string) string {
	t.Helper()
	select {
	case s := <-started:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("the test did not start")
		return ""
	}
}

func TestAStoppedTestIsNeverAResultWhateverTheProviderAnswers(t *testing.T) {
	full := Result{Ping: 7, Jitter: 1, Down: 9e8, Up: 2e7}
	for name, onStop := range map[string]func(context.Context) (Result, error){
		"success with a partial speed": func(context.Context) (Result, error) { return full, nil },
		"canceled":                     func(ctx context.Context) (Result, error) { return Result{}, ctx.Err() },
		"an error of its own":          func(context.Context) (Result, error) { return full, errors.New("upload: closed connection") },
	} {
		t.Run(name, func(t *testing.T) {
			p := newScript()
			p.onStop = onStop
			m := scripted(t, p, p)
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			await(t, p.started)
			m.Stop()

			if h := m.History(0); len(h) != 0 {
				t.Errorf("history = %+v", h)
			}
			if out := m.Metrics(); strings.Contains(out, "provider=") {
				t.Errorf("metrics count a stopped test:\n%s", out)
			}
			live := m.View(true, "").Live
			if live.Running || !live.Stopped {
				t.Errorf("live = %+v, want stopped", live)
			}
			if r := live.Partial; r.Ping != 7 || r.Down != 9e8 || r.Error != "" || r.Phase != PhaseUpload {
				t.Errorf("partial = %+v, want the values measured so far", r)
			}

			// The next test clears the mark.
			if err := m.Start(Cloudflare, "", Manual); err != nil {
				t.Fatal(err)
			}
			await(t, p.started)
			if live := m.View(true, "").Live; live.Stopped || !live.Running {
				t.Errorf("live = %+v", live)
			}
			p.release <- struct{}{}
			m.wait()
			if h := m.History(0); len(h) != 1 {
				t.Errorf("history = %+v", h)
			}
		})
	}
}
