package speedtest

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
)

// refusedDial connects to a port nothing listens on.
func refusedDial(t *testing.T) error {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	c, err := net.Dial("tcp", addr)
	if err == nil {
		c.Close()
		t.Fatal("connected to a closed port")
	}
	return err
}

func TestARefusedConnectionIsRecognizedOnThisSystem(t *testing.T) {
	if err := refusedDial(t); !isRefused(err) {
		t.Fatalf("%v (%T) not seen as refused", err, errors.Unwrap(err))
	}
}

func TestARefusedDNSLookupIsNotARefusedConnection(t *testing.T) {
	err := &net.OpError{Op: "dial", Err: &net.DNSError{Err: "refused", UnwrapErr: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}
	if isRefused(err) {
		t.Fatal("seen as a refused connection")
	}
}
