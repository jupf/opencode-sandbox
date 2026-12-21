package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func set[T any](t *testing.T, v *T, to T) {
	t.Helper()
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func TestHeldBody(t *testing.T) {
	m := newMemory()
	for _, n := range []int{0, 1, 16 << 10, 16<<10 + 1, 3<<20 + 7} {
		want := bytes.Repeat([]byte("abcdefg"), n/7+1)[:n]
		h, err := m.hold("a", iotest.HalfReader(bytes.NewReader(want)))
		if err != nil {
			t.Fatal(err)
		}
		if h.size != int64(n) || m.all < int64(n) || m.per["a"] != m.all {
			t.Errorf("%d bytes: size %d, in memory %d of %d", n, h.size, m.per["a"], m.all)
		}
		for range 2 { // checked first, then sent
			if got, err := io.ReadAll(h.reader()); err != nil || !bytes.Equal(got, want) {
				t.Errorf("%d bytes: reader gave %d, %v", n, len(got), err)
			}
		}
		if got, err := io.ReadAll(h); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%d bytes: read %d, %v", n, len(got), err)
		}
		h.Close()
		h.Close()
		if m.all != 0 || len(m.per) != 0 {
			t.Fatalf("%d bytes: %d still counted, %v", n, m.all, m.per)
		}
	}
	// a client that goes away
	if _, err := m.hold("a", iotest.TimeoutReader(strings.NewReader(strings.Repeat("x", 100<<10)))); !errors.Is(err, iotest.ErrTimeout) || m.all != 0 {
		t.Errorf("broken body: %v, %d still counted", err, m.all)
	}
}

func TestMemoryIsBounded(t *testing.T) {
	set(t, &maxHeldSession, 64<<10)
	set(t, &maxHeld, 100<<10)
	m := newMemory()
	body := func(n int) io.Reader { return strings.NewReader(strings.Repeat("x", n)) }
	if _, err := m.hold("a", body(200<<10)); err != errNoRoom || m.all != 0 {
		t.Errorf("more than a session may hold: %v, %d counted", err, m.all)
	}
	a, err := m.hold("a", body(40<<10)) // 16 + 32 KB
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.hold("a", body(40<<10)); err != errNoRoom {
		t.Errorf("a second one of the same session: %v", err)
	}
	b, err := m.hold("b", body(40<<10))
	if err != nil {
		t.Errorf("another session: %v", err)
	}
	if _, err := m.hold("c", body(40<<10)); err != errNoRoom {
		t.Errorf("more than all may hold: %v", err)
	}
	a.Close()
	if c, err := m.hold("c", body(40<<10)); err != nil {
		t.Errorf("after one ended: %v", err)
	} else {
		c.Close()
	}
	b.Close()
	if m.all != 0 {
		t.Errorf("%d still counted", m.all)
	}
}

// A large request that does not fit gets a 429, and one that the server
// has read holds nothing, however long its answer takes.
func TestLargeRequestsAtATime(t *testing.T) {
	set(t, &maxHeldSession, 64<<10)
	hang, read := make(chan struct{}), make(chan struct{}, 9)
	gw, _ := setup(t, "/v1", "k", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		read <- struct{}{}
		<-hang
	})
	defer close(hang)
	post := func(n int) *http.Response {
		req, _ := http.NewRequest("POST", gw.URL+"/v1/completions", strings.NewReader(`{"prompt":"`+strings.Repeat("x", n)+`"}`))
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	for i := range 4 {
		if resp := post(40 << 10); resp.StatusCode != 200 {
			t.Fatalf("request %d while the others wait for their answer: %d", i, resp.StatusCode)
		}
		<-read
	}
	resp := post(100 << 10)
	if resp.StatusCode != 429 || resp.Header.Get(reasonHeader) != "busy" || resp.Header.Get("Retry-After") == "" {
		t.Errorf("too large for the session: %d %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
}

// A session that used up its requests is told so before it sent the body.
func TestLimitBeforeTheBody(t *testing.T) {
	gw, dir, _, hits := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-app-1", "requests=1")
	if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
		t.Fatalf("first request: %d", s)
	}
	conn, err := net.Dial("tcp", gw.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: x\r\nX-Api-Key: %s\r\nContent-Length: 10000000\r\n\r\n{", testToken)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no answer before the body is there: %v", err)
	}
	if resp.StatusCode != 402 || hits.Load() != 1 {
		t.Errorf("status %d, %d requests at the server", resp.StatusCode, hits.Load())
	}
}

func TestConnectionsAreBounded(t *testing.T) {
	set(t, &maxConnsPerClient, 2)
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &limitListener{Listener: inner, per: map[string]int{}}
	defer l.Close()
	got := make(chan net.Conn, 9)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			got <- c
		}
	}()
	dial := func() net.Conn {
		c, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	dial()
	dial()
	first := <-got
	<-got
	c := dial()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a third connection stayed open: %v", err)
	}
	first.Close()
	first.Close()
	dial()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Error("no new connection after one ended")
	}
	if l.all != 2 || l.per["127.0.0.1"] != 2 {
		t.Errorf("%d connections counted, %v", l.all, l.per)
	}
}
