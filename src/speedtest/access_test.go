package speedtest

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// peer is the process at the other end of the socket; not known on the port.
type peer struct {
	uid   uint32
	known bool
}

func (p peer) UID(*http.Request) (uint32, bool) { return p.uid, p.known }

const listedUID = 990

func TestOnlyAnAdminBehindAnAllowedPeerMayChangeAnything(t *testing.T) {
	peers := []struct {
		name string
		peer
		allowed bool
	}{
		{"root", peer{0, true}, true},
		{"listed uid", peer{listedUID, true}, true},
		{"other uid", peer{1000, true}, false},
		{"unknown peer, uid 0", peer{0, false}, false},
		{"unknown peer, listed uid", peer{listedUID, false}, false},
	}
	headers := []struct {
		name   string
		values []string
		admin  bool
	}{
		{"absent", nil, false},
		{"true", []string{"true"}, true},
		{"1", []string{"1"}, true},
		{"false", []string{"false"}, false},
		{"FALSE", []string{"FALSE"}, false},
		{"0", []string{"0"}, false},
		{"no", []string{"no"}, false},
		{"No, with spaces", []string{" No "}, false},
		{"empty", []string{""}, false},
		{"blank", []string{" "}, false},
		{"twice", []string{"true", "true"}, false},
		{"true then false", []string{"true", "false"}, false},
		{"list", []string{"true,true"}, false},
		{"list with a no", []string{"false, true"}, false},
	}
	for _, p := range peers {
		for _, hd := range headers {
			t.Run(p.name+"/"+hd.name, func(t *testing.T) {
				m := newManager(t)
				if err := m.Update(func(c *Config) { c.Metrics = Metrics{On: true, Token: "s3cret"} }); err != nil {
					t.Fatal(err)
				}
				h := Handler(m, testPrefix, "", NewAccess(p.UID, []uint32{listedUID}))
				send := func(method, path, body string) *httptest.ResponseRecorder {
					r := httptest.NewRequest(method, testPrefix+path, strings.NewReader(body))
					r.Header.Set("X-Requested-With", "speedtest")
					for _, v := range hd.values {
						r.Header.Add(adminHeader, v)
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					return w
				}
				allowed := p.allowed && hd.admin

				body := send("GET", "/api/state", "").Body.String()
				if strings.Contains(body, `"token":"s3cret"`) != allowed || strings.Contains(body, `"token":"hidden"`) == allowed ||
					!strings.Contains(body, fmt.Sprintf(`"canEdit":%t`, allowed)) {
					t.Errorf("allowed = %t, state: %s", allowed, body)
				}
				want := http.StatusForbidden
				if allowed {
					want = http.StatusOK
				}
				before := m.Config()
				for _, g := range guarded {
					w := send(g.method, g.path, g.body)
					if w.Code != want || !allowed && strings.Contains(w.Body.String(), "s3cret") {
						t.Errorf("%s %s: %d %s, want %d", g.method, g.path, w.Code, w.Body, want)
					}
					m.wait()
				}
				if !allowed && (m.Config() != before || len(m.History(0)) != 0) {
					t.Error("a refused request had an effect")
				}
			})
		}
	}
}

func TestWithoutAListOnlyRootIsAllowed(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(adminHeader, "true")
	for uid, want := range map[uint32]bool{0: true, 1: false, listedUID: false, 65534: false} {
		if got := NewAccess(peer{uid, true}.UID, nil).canEdit(r); got != want {
			t.Errorf("uid %d: %t, want %t", uid, got, want)
		}
	}
}

func TestEachReasonOfARefusalIsLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)

	var p peer
	a := NewAccess(func(r *http.Request) (uint32, bool) { return p.UID(r) }, nil)
	try := func(from peer, values ...string) {
		p = from
		r := httptest.NewRequest("GET", "/", nil)
		for _, v := range values {
			r.Header.Add(adminHeader, v)
		}
		for range 3 {
			a.canEdit(r)
		}
	}
	try(peer{0, true}, "true") // allowed: nothing to log
	try(peer{})
	try(peer{1000, true}, "true")
	try(peer{0, true})
	try(peer{0, true}, "true", "false")
	for _, want := range []string{
		"unknown",
		`uid=1000 is not allowed, 1 X-Trim-Isadmin header(s) "true"`,
		`uid=0 is allowed, but not as an admin: 0 X-Trim-Isadmin header(s) ""`,
		`uid=0 is allowed, but not as an admin: 2 X-Trim-Isadmin header(s) "true|false"`,
	} {
		if n := strings.Count(out.String(), want); n != 1 {
			t.Errorf("%q logged %d times, want 1:\n%s", want, n, out.String())
		}
	}
	if n := strings.Count(out.String(), "\n"); n != 4 {
		t.Errorf("%d lines, want 4:\n%s", n, out.String())
	}
	for i := range 2 * maxRefusalLogs {
		try(peer{uint32(2000 + i), true}, "true\nforged line")
	}
	if n := strings.Count(out.String(), "\n"); n != maxRefusalLogs {
		t.Errorf("%d lines, want at most %d", n, maxRefusalLogs)
	}
}

func TestTheListOfUIDsIsReadOrRefused(t *testing.T) {
	for list, want := range map[string][]uint32{"": nil, " ": nil, "990": {990}, "990, 991": {990, 991}} {
		if got, err := ParseUIDs(list); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q = %v, %v, want %v", list, got, err, want)
		}
	}
	for _, list := range []string{"root", "-1", "990,", "4294967296"} {
		if got, err := ParseUIDs(list); err == nil {
			t.Errorf("%q accepted: %v", list, got)
		}
	}
}
