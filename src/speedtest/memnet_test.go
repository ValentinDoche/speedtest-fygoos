package speedtest

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A network in memory for the fake servers. In a testing/synctest bubble its
// delays use the fake clock, which only moves when every goroutine waits: the
// speeds are exact and a loaded machine changes nothing.
const (
	memConnect = 5 * time.Millisecond // to open a connection
	memSpeed   = 1_000_000            // bytes/s, per connection and direction
	memBits    = 8 * memSpeed
	memHost    = "127.0.0.1" // never behind a proxy

	memChunk = 4 << 10
)

var memNet = struct {
	sync.Mutex
	last      int
	listeners map[string]*memListener
}{listeners: map[string]*memListener{}}

type memListener struct {
	addr  *net.TCPAddr
	conns chan net.Conn
	done  chan struct{}
	close func()
}

// memListen listens on a port of memHost until the end of the test.
func memListen(t *testing.T) *memListener {
	t.Helper()
	memNet.Lock()
	defer memNet.Unlock()
	memNet.last++
	l := &memListener{addr: &net.TCPAddr{IP: net.ParseIP(memHost), Port: memNet.last},
		conns: make(chan net.Conn), done: make(chan struct{})}
	l.close = sync.OnceFunc(func() {
		memNet.Lock()
		delete(memNet.listeners, l.addr.String())
		memNet.Unlock()
		close(l.done)
	})
	memNet.listeners[l.addr.String()] = l
	t.Cleanup(func() {
		l.close()
		// A bubble ends when all its goroutines have: time for the writes in
		// progress, and for the HTTP server (500 ms after a refused body).
		time.Sleep(time.Second)
	})
	return l
}

func (l *memListener) Addr() net.Addr { return l.addr }
func (l *memListener) Close() error   { l.close(); return nil }

func (l *memListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// memDial connects to a memListener, or is refused.
func memDial(ctx context.Context, addr string) (net.Conn, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(memConnect):
	}
	memNet.Lock()
	l := memNet.listeners[addr]
	memNet.Unlock()
	if l == nil {
		return refused(ctx)
	}
	client, server := net.Pipe()
	select {
	case l.conns <- memConn{server, l.addr}:
		return memConn{client, l.addr}, nil
	case <-l.done:
		return refused(ctx)
	}
}

func refused(context.Context) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", refusedErrnos[0])}
}

type memConn struct {
	net.Conn
	addr net.Addr
}

func (c memConn) RemoteAddr() net.Addr { return c.addr }

func (c memConn) Write(b []byte) (n int, err error) {
	for len(b) > 0 && err == nil {
		part := b[:min(len(b), memChunk)]
		time.Sleep(time.Duration(len(part)) * time.Second / memSpeed)
		var m int
		m, err = c.Conn.Write(part)
		n, b = n+m, b[len(part):]
	}
	if errors.Is(err, io.ErrClosedPipe) { // as a socket says it
		err = &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.ECONNRESET)}
	}
	return n, err
}

// near tells whether got is want, give or take 10 %.
func near(got, want float64) bool { return got > want*0.9 && got < want*1.1 }
