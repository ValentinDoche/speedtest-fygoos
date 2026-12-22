package speedtest

import (
	"errors"
	"net"
	"slices"
	"syscall"
)

// Socket errors, by their number: on Windows the syscall package has its own
// values for the Unix names, and the system returns the WSA ones.
var refusedErrnos = []syscall.Errno{syscall.ECONNREFUSED, 10061} // WSAECONNREFUSED

func hasErrno(err error, list []syscall.Errno) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && slices.Contains(list, errno)
}

// isRefused tells whether nothing listens at the address we connected to. A
// DNS server refusing our lookup is something else.
func isRefused(err error) bool {
	var dns *net.DNSError
	return !errors.As(err, &dns) && hasErrno(err, refusedErrnos)
}
