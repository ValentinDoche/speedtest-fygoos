package speedtest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// Store keeps the results in memory and in a JSON Lines file (one result per
// line, oldest first). New results are appended; pruning rewrites the file.
type Store struct {
	path string
	mu   sync.Mutex
	all  []Result
}

// OpenStore loads path (missing file: empty history). Unreadable lines are
// skipped.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r Result
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.ID != 0 {
			s.all = append(s.all, r)
		}
	}
	return s, sc.Err()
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
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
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
	s.all = keep
	return nil
}
