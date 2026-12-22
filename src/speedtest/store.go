package speedtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// Store keeps the results in memory and in a JSON Lines file (one result per
// line, oldest first). New results are appended; pruning rewrites the file.
type Store struct {
	path string
	open func() (io.WriteCloser, error) // the file, to append

	mu     sync.Mutex
	all    []Result
	cut    bool // the file may end in the middle of a line
	unread bool // the file could not be read: never rewrite it
}

// OpenStore loads path (missing file: empty history). Unreadable lines are
// skipped. Nothing is written.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	s.open = func() (io.WriteCloser, error) {
		return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		s.unread = true
		return s, err
	}
	s.cut = len(b) > 0 && b[len(b)-1] != '\n'
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		if r, ok := parseResult(line); ok {
			s.all = append(s.all, r)
		}
	}
	return s, nil
}

// parseResult reads one line. 1.0.0-2 could glue a result to a line cut by a
// power failure: the result at the end is still good.
func parseResult(line []byte) (Result, bool) {
	var r Result
	if json.Unmarshal(line, &r) == nil {
		return r, r.ID != 0
	}
	if i := bytes.LastIndex(line, []byte(`{"id":`)); i > 0 {
		r = Result{}
		err := json.Unmarshal(line[i:], &r)
		return r, err == nil && r.ID != 0
	}
	return r, false
}

// Add appends r.
func (s *Store) Add(r Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.all); n > 0 && r.ID <= s.all[n-1].ID {
		r.ID = s.all[n-1].ID + 1 // IDs stay unique
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if s.cut {
		b = append([]byte{'\n'}, b...) // leave the cut line behind
	}
	f, err := s.open()
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	s.cut = err != nil
	if err == nil {
		s.all = append(s.all, r)
	}
	return err
}

// Since returns the results from t on, oldest first.
func (s *Store) Since(t time.Time) []Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Result{}
	for _, r := range s.all {
		if !r.Time.Before(t) {
			out = append(out, r)
		}
	}
	return out
}

// Last returns the newest results matching keep, newest first, at most n.
func (s *Store) Last(n int, keep func(Result) bool) []Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Result{}
	for i := len(s.all) - 1; i >= 0 && len(out) < n; i-- {
		if keep(s.all[i]) {
			out = append(out, s.all[i])
		}
	}
	return out
}

// Prune drops results older than days (0: keep everything).
func (s *Store) Prune(days int, now time.Time) error {
	if days <= 0 {
		return nil
	}
	cut := now.AddDate(0, 0, -days)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unread {
		return nil
	}
	i := 0
	for i < len(s.all) && s.all[i].Time.Before(cut) {
		i++
	}
	if i == 0 {
		return nil
	}
	keep := append([]Result(nil), s.all[i:]...)
	var buf bytes.Buffer
	for _, r := range keep {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		buf.Write(append(b, '\n'))
	}
	if err := writeFileAtomic(s.path, buf.Bytes(), 0o644); err != nil {
		return err
	}
	s.all, s.cut = keep, false
	return nil
}
