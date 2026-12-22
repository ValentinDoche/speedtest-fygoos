package speedtest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func openStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ids(s *Store) []int64 {
	var out []int64
	for _, r := range s.Since(time.Time{}) {
		out = append(out, r.ID)
	}
	return out
}

func line(id int64, at time.Time, server string) string {
	return `{"id":` + strconv.FormatInt(id, 10) + `,"time":"` + at.Format(time.RFC3339) +
		`","provider":"cloudflare","server":"` + server + `","down":1,"up":1,"ping":1,"jitter":1,"trigger":"auto"}`
}

func TestAResultAfterACutLineIsNotLost(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "results.jsonl")
	before := line(1, now, "a") + "\n" + line(2, now, "b")[:40]
	writeFile(t, path, before)

	s := openStore(t, path)
	if got := readFile(t, path); got != before {
		t.Fatalf("opening changed the file: %q", got)
	}
	for id := int64(3); id <= 4; id++ {
		if err := s.Add(Result{ID: id, Time: now}); err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(openStore(t, path)); !slices.Equal(got, []int64{1, 3, 4}) {
		t.Fatalf("ids after a restart = %v, want 1, 3 and 4", got)
	}
}

func TestALastLineWithoutNewlineIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.jsonl")
	writeFile(t, path, line(1, time.Now(), "a"))
	if err := openStore(t, path).Add(Result{ID: 2, Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := ids(openStore(t, path)); !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("ids = %v", got)
	}
}

func TestDamagedAndVeryLongLinesLoseNoOtherResult(t *testing.T) {
	now := time.Now()
	old := now.AddDate(0, 0, -100)
	path := filepath.Join(t.TempDir(), "results.jsonl")
	writeFile(t, path, strings.Join([]string{
		line(1, old, "a"),
		line(2, now, strings.Repeat("x", 3<<20)), // over the 1 MB limit of 1.0.0-2
		"not json", "", strings.Repeat("y", 2<<20), "null", "{}",
		line(8, now, "cut")[:50] + line(3, now, "glued by 1.0.0-2"),
		line(4, now, "windows") + "\r",
		line(5, now, "last"),
	}, "\n")+"\n")

	s := openStore(t, path)
	if got := ids(s); !slices.Equal(got, []int64{1, 2, 3, 4, 5}) {
		t.Fatalf("ids = %v", got)
	}
	if err := s.Prune(90, now); err != nil {
		t.Fatal(err)
	}
	if got := ids(openStore(t, path)); !slices.Equal(got, []int64{2, 3, 4, 5}) {
		t.Fatalf("ids after pruning = %v", got)
	}
}

// halfWriter fails in the middle of a line, like a full disk.
type halfWriter struct{ *os.File }

func (w halfWriter) Write(b []byte) (int, error) {
	n, _ := w.File.Write(b[:len(b)/2])
	return n, errors.New("no space left on device")
}

func TestAFailedWriteDoesNotSpoilTheNextResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.jsonl")
	s := openStore(t, path)
	good := s.open
	s.open = func() (io.WriteCloser, error) {
		f, err := good()
		if err != nil {
			return nil, err
		}
		return halfWriter{f.(*os.File)}, nil
	}
	if err := s.Add(Result{ID: 1, Time: time.Now()}); err == nil {
		t.Fatal("the failed write gave no error")
	}
	s.open = good
	if err := s.Add(Result{ID: 2, Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := ids(openStore(t, path)); !slices.Equal(got, []int64{2}) {
		t.Fatalf("ids = %v, want 2", got)
	}
}

func TestAHistoryThatCannotBeReadIsNeverRewritten(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "results.jsonl")
	if err := os.Mkdir(path, 0o755); err != nil { // unreadable on every system
		t.Fatal(err)
	}
	s, err := OpenStore(path)
	if err == nil {
		t.Fatal("no error")
	}
	// The file comes back, with results this server never saw.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, line(1, now, "unseen")+"\n")
	if err := s.Add(Result{ID: 2, Time: now.AddDate(0, 0, -200)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(90, now); err != nil {
		t.Fatal(err)
	}
	if got := ids(openStore(t, path)); !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("ids = %v", got)
	}
}
