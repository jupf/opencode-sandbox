package main

import (
	"errors"
	"io"
	"net"
	"sync"
)

// The gateway reads the body of a request before it decides whether to
// forward it (body.go), in the memory of one container that serves the
// sessions of all projects. A session that fills this memory would end the
// gateway for all of them. So there are bounds that hold for all requests
// together, not only for each:
//   - the bodies in memory: maxHeld in all, maxHeldSession per session. A
//     request that does not fit gets a 429 at once, like one too many;
//   - one body at a time is taken apart (parsing): the values of a JSON text
//     need many times its size, and maxValues bounds them;
//   - the open connections (limitListener).
//
// What has gone to the LLM server is given back: an answer that streams for
// minutes holds no body.
var (
	maxHeld        int64 = 96 << 20
	maxHeldSession int64 = 48 << 20
)

// errNoRoom: the body would exceed maxHeld or maxHeldSession.
var errNoRoom = errors.New("too many large requests at a time")

// parsing is held while a body is taken apart.
var parsing sync.Mutex

// memory counts the bytes of the bodies in memory, by session (its token).
type memory struct {
	mu  sync.Mutex
	all int64
	per map[string]int64
}

func newMemory() *memory { return &memory{per: map[string]int64{}} }

func (m *memory) take(who string, n int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.all+n > maxHeld || m.per[who]+n > maxHeldSession {
		return false
	}
	m.all += n
	m.per[who] += n
	return true
}

func (m *memory) give(who string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all -= n
	if m.per[who] -= n; m.per[who] <= 0 {
		delete(m.per, who)
	}
}

// held is the body of one request in memory, in pieces: a buffer that grows
// by copying would need up to three times the size of the body. It counts
// what has arrived, not what the client announced.
type held struct {
	memory *memory
	who    string
	size   int64 // of the body

	mu     sync.Mutex
	pieces [][]byte
	taken  int64 // from memory
	at     int   // the piece Read is at
	off    int   // and the place in it
}

// hold reads a body to its end. The error is errNoRoom or the one of r.
func (m *memory) hold(who string, r io.Reader) (*held, error) {
	h := &held{memory: m, who: who}
	for n := 16 << 10; ; n = min(2*n, 1<<20) {
		if !m.take(who, int64(n)) {
			h.Close()
			return nil, errNoRoom
		}
		h.taken += int64(n)
		piece, used := make([]byte, n), 0
		for used < n {
			got, err := r.Read(piece[used:])
			used += got
			h.size += int64(got)
			if err == io.EOF {
				h.pieces = append(h.pieces, piece[:used])
				return h, nil
			} else if err != nil {
				h.Close()
				return nil, err
			}
		}
		h.pieces = append(h.pieces, piece)
	}
}

// reader reads the body from its beginning, without giving anything back.
func (h *held) reader() io.Reader {
	return &held{pieces: h.pieces}
}

// Read and Close make it the body of the request to the LLM server. A piece
// that is read is given back: nobody else closes the body before the answer
// is over (httputil.ReverseProxy keeps Close from the transport).
func (h *held) Read(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for h.at < len(h.pieces) {
		if n := copy(p, h.pieces[h.at][h.off:]); n > 0 || len(p) == 0 {
			h.off += n
			return n, nil
		}
		if h.memory != nil {
			n := int64(cap(h.pieces[h.at]))
			h.memory.give(h.who, n)
			h.taken -= n
			h.pieces[h.at] = nil
		}
		h.at, h.off = h.at+1, 0
	}
	return 0, io.EOF
}

// Close gives the memory back; it may be called more than once, also while
// something still reads.
func (h *held) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pieces = nil
	if h.memory != nil {
		h.memory.give(h.who, h.taken)
		h.taken = 0
	}
	return nil
}

// Connections: each costs memory too, also one that never sends a request.
// OpenCode uses one per request that runs.
var (
	maxConnsPerClient = 2 * maxPerClient
	maxConns          = 2 * maxInFlight
)

// limitListener closes a new connection at once when its client address or
// all together have too many.
type limitListener struct {
	net.Listener
	mu  sync.Mutex
	per map[string]int
	all int
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		client, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		l.mu.Lock()
		ok := l.per[client] < maxConnsPerClient && l.all < maxConns
		if ok {
			l.per[client]++
			l.all++
		}
		l.mu.Unlock()
		if ok {
			return &limitedConn{Conn: c, l: l, client: client}, nil
		}
		c.Close()
	}
}

type limitedConn struct {
	net.Conn
	l      *limitListener
	client string
	once   sync.Once
}

func (c *limitedConn) Close() error {
	c.once.Do(func() {
		c.l.mu.Lock()
		defer c.l.mu.Unlock()
		c.l.all--
		if c.l.per[c.client]--; c.l.per[c.client] <= 0 {
			delete(c.l.per, c.client)
		}
	})
	return c.Conn.Close()
}
