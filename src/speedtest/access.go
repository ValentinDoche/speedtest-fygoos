package speedtest

import (
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	adminHeader    = "X-Trim-Isadmin"
	maxRefusalLogs = 20 // distinct refusals logged, so a local process can't fill the log
)

// Access decides who may run tests and change settings. The socket is open to
// every local user, so what a request says about itself (X-Trim-Isadmin) only
// counts when the process that sent it is the FygoOS gateway, known by its UID.
type Access struct {
	peerUID func(*http.Request) (uid uint32, ok bool)
	uids    []uint32

	mu     sync.Mutex
	logged map[string]bool
}

// NewAccess allows root and the users in uids. peerUID returns the UID of the
// process connected to the socket, ok only when it is known
// (gateway.PeerUID): never on the port.
func NewAccess(peerUID func(*http.Request) (uint32, bool), uids []uint32) *Access {
	return &Access{peerUID: peerUID, uids: append([]uint32{0}, uids...), logged: map[string]bool{}}
}

// ParseUIDs reads a comma-separated list of UIDs; empty means none.
func ParseUIDs(list string) ([]uint32, error) {
	if strings.TrimSpace(list) == "" {
		return nil, nil
	}
	var uids []uint32
	for s := range strings.SplitSeq(list, ",") {
		uid, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
		if err != nil {
			return nil, fmt.Errorf("bad UID %q in %q", s, list)
		}
		uids = append(uids, uint32(uid))
	}
	return uids, nil
}

// canEdit reports whether r comes from the FygoOS window of an admin. The
// reason of a refusal goes to the log.
func (a *Access) canEdit(r *http.Request) bool {
	uid, ok := a.peerUID(r)
	if !ok {
		a.logOnce("view only: request from the port, or from a socket peer that is unknown")
		return false
	}
	values := r.Header.Values(adminHeader)
	if !slices.Contains(a.uids, uid) {
		a.logOnce(fmt.Sprintf("view only: socket peer uid=%d is not allowed, %s", uid, describe(values)))
		return false
	}
	if !isAdmin(values) {
		a.logOnce(fmt.Sprintf("view only: socket peer uid=%d is allowed, but not as an admin: %s", uid, describe(values)))
		return false
	}
	return true
}

func describe(values []string) string {
	return fmt.Sprintf("%d %s header(s) %.60q", len(values), adminHeader, strings.Join(values, "|"))
}

// isAdmin wants exactly one value that does not say no. Several values, or a
// list in one, mean that someone added theirs to the one of FygoOS.
func isAdmin(values []string) bool {
	if len(values) != 1 || strings.Contains(values[0], ",") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(values[0])) {
	case "", "0", "false", "no":
		return false
	}
	return true
}

// logOnce logs each distinct message once, up to maxRefusalLogs of them.
func (a *Access) logOnce(msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.logged[msg] || len(a.logged) >= maxRefusalLogs {
		return
	}
	a.logged[msg] = true
	log.Print(msg)
}
