package main

import (
	"io"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

// echoOn starts a server on addr that sends back what it reads, until the
// client stops sending.
func echoOn(t *testing.T, addr string) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", addr, err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	return l
}

func closeAll(t *testing.T, ls []net.Listener) {
	t.Cleanup(func() {
		for _, l := range ls {
			l.Close()
		}
	})
}

// shortDir is a directory with a short path: a Unix socket path is limited
// to about 100 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// The "host" of the test is 127.0.0.2, the "sandbox" 127.0.0.1: the same
// port number on both, as in a session.
func TestPortsForward(t *testing.T) {
	host := echoOn(t, "127.0.0.2:0")
	port := host.Addr().(*net.TCPAddr).Port
	dir := shortDir(t)
	out, used, err := portsOut(dir, []string{"127.0.0.2"}, []int{port})
	closeAll(t, out)
	if err != nil {
		t.Fatal(err)
	}
	in, skipped := portsIn(dir, []int{port})
	closeAll(t, in)
	if len(skipped) > 0 {
		t.Skipf("port %d is taken on localhost: %v", port, skipped)
	}
	c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	// "nothing more from here" must arrive at the host while its answer
	// still comes back: the echo ends only then
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "hello" {
		t.Errorf("through the forwarders: %q, %v (want hello)", got, err)
	}
	// what went through the port is counted on the host's side
	if line := totalLine(port, used[port]); line != "ports out: total "+strconv.Itoa(port)+" 1 5 5" {
		t.Errorf("total = %q, want 1 connection, 5 bytes each way", line)
	}
}

func TestPortsOutNothingBehindThePort(t *testing.T) {
	// a port nobody listens on: the connection ends, the forwarder stays
	free := echoOn(t, "127.0.0.2:0")
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	dir := shortDir(t)
	out, _, err := portsOut(dir, []string{"127.0.0.2"}, []int{port})
	closeAll(t, out)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		c, err := net.DialTimeout("unix", socketPath(dir, port), 2*time.Second)
		if err != nil {
			t.Fatalf("try %d: %v", i, err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if n, _ := c.Read(make([]byte, 1)); n != 0 {
			t.Errorf("try %d: got data from a port nobody listens on", i)
		}
		c.Close()
	}
}

func TestPortsInWithoutTheOtherSide(t *testing.T) {
	l := echoOn(t, "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	in, skipped := portsIn(shortDir(t), []int{port})
	closeAll(t, in)
	if len(skipped) > 0 {
		t.Skip(skipped)
	}
	c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if n, _ := c.Read(make([]byte, 1)); n != 0 {
		t.Error("got data although no socket of the other side exists")
	}
}

// A port that is taken in the sandbox is named and left out; the other
// ports are forwarded all the same.
func TestPortsInTakenPort(t *testing.T) {
	taken := echoOn(t, "127.0.0.1:0")
	free := echoOn(t, "127.0.0.1:0")
	freePort := free.Addr().(*net.TCPAddr).Port
	free.Close()
	takenPort := taken.Addr().(*net.TCPAddr).Port
	in, skipped := portsIn(shortDir(t), []int{takenPort, freePort})
	closeAll(t, in)
	if len(skipped) != 1 || skipped[0] != strconv.Itoa(takenPort)+": in use in the sandbox" {
		t.Errorf("skipped = %q, want the taken port", skipped)
	}
	if len(in) == 0 {
		t.Error("the free port is not forwarded because another one is taken")
	}
}

func TestDialFirstTakesTheNextHost(t *testing.T) {
	l := echoOn(t, "127.0.0.2:0")
	port := l.Addr().(*net.TCPAddr).Port
	// nothing listens on 127.0.0.3 on that port
	c, err := dialFirst([]string{"127.0.0.3", "127.0.0.2"}, port)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := dialFirst([]string{"127.0.0.3"}, port); err == nil {
		t.Error("connected to a host where nothing listens")
	}
}

func TestParsePorts(t *testing.T) {
	if got, err := parsePorts([]string{"3000", "8080", "3000"}); err != nil || len(got) != 2 || got[0] != 3000 || got[1] != 8080 {
		t.Errorf("parsePorts = %v, %v", got, err)
	}
	for _, bad := range [][]string{nil, {"0"}, {"65536"}, {"-1"}, {"80a"}, {"0x50"}, {"+80"}, {"080"}, {" 80"}, {"host:80"}} {
		if got, err := parsePorts(bad); err == nil {
			t.Errorf("parsePorts(%q) = %v, want an error", bad, got)
		}
	}
}

func TestRunPortsUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"in"}, {"in", "/d"}, {"out", "/d", "host"}, {"sideways", "/d", "1"}, {"in", "/d", "x"}} {
		if err := runPorts(args); err == nil {
			t.Errorf("runPorts(%q) returned without an error", args)
		}
	}
}
