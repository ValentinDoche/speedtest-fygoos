package speedtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"syscall"
)

// TestError is the error of a failed test: why (one of the Code constants)
// and in which phase. Providers return it from Run.
type TestError struct {
	Code  string
	Phase string // empty until the provider says it
	Err   error
}

func (e *TestError) Error() string {
	if e.Phase == "" {
		return e.Err.Error()
	}
	return e.Phase + ": " + e.Err.Error()
}

func (e *TestError) Unwrap() error { return e.Err }

// ErrorCode returns the value for Result.Code.
func (e *TestError) ErrorCode() string { return e.Code }

// ErrorPhase returns the value for Result.Phase.
func (e *TestError) ErrorPhase() string { return e.Phase }

// failed returns err as the failure of a phase, with its code.
func failed(phase string, err error) error {
	code, _ := Classify(err)
	return &TestError{Code: code, Phase: phase, Err: err}
}

// badServer is an answer (or a hang-up) an iperf3 server should not give. A
// server that stopped answering is a timeout.
func badServer(err error) error {
	if isTimeout(err) {
		return fmt.Errorf("the iperf3 server stopped answering: %w", err)
	}
	return &TestError{Code: CodeBadServer, Err: err}
}

// Classify returns the code of any error (CodeInternal when unknown) and the
// phase it carries ("" when it carries none).
func Classify(err error) (code, phase string) {
	var (
		te  *TestError
		he  *httpError
		dns *net.DNSError
		op  *net.OpError
	)
	switch {
	case errors.As(err, &te):
		return te.Code, te.Phase
	case errors.Is(err, context.Canceled):
		return CodeInternal, "" // stopped by the user: not a result
	case errors.As(err, &he):
		return CodeHTTPRefused, ""
	case errors.Is(err, ErrServerBusy):
		return CodeServerBusy, ""
	case errors.Is(err, ErrNoData):
		return CodeNoData, ""
	case errors.Is(err, ErrBadServer):
		return CodeBadServer, ""
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return CodeHostNotFound, ""
		}
		return CodeNoNetwork, "" // no DNS server answers
	case isRefused(err):
		return CodeRefused, ""
	case hasErrno(err, unreachableErrnos):
		return CodeNoNetwork, ""
	case isTimeout(err):
		return CodeTimeout, ""
	case errors.As(err, &op), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return CodeNoNetwork, "" // connection lost
	}
	return CodeInternal, ""
}

// Socket errors, by their number: on Windows the syscall package has its own
// values for the Unix names, and the system returns the WSA ones.
var (
	refusedErrnos     = []syscall.Errno{syscall.ECONNREFUSED, 10061} // WSAECONNREFUSED
	unreachableErrnos = []syscall.Errno{
		syscall.ENETDOWN, syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.EADDRNOTAVAIL,
		10050, 10051, 10065, 10049, // the same, WSAE...
	}
)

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
