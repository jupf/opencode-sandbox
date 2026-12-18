package main

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// The mode "probe" names its port and writes one line per connection that
// got through; `ocbox doctor` reads both from the log of the container.
func TestProbe(t *testing.T) {
	old := probeLifetime
	probeLifetime = 2 * time.Second
	defer func() { probeLifetime = old }()
	r, w := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- runProbe(w) }()
	lines := bufio.NewReader(r)
	first, err := lines.ReadString('\n')
	port, ok := strings.CutPrefix(strings.TrimSpace(first), "listening ")
	if err != nil || !ok || port == "" || port == "0" {
		t.Fatalf("first line %q, %v", first, err)
	}
	for i := 0; i < 2; i++ {
		c, err := net.DialTimeout("tcp4", "127.0.0.1:"+port, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if l, err := lines.ReadString('\n'); err != nil || l != "hit\n" {
			t.Fatalf("connection %d: line %q, %v", i+1, l, err)
		}
	}
	// it does not stay forever
	select {
	case err := <-ended:
		if err == nil {
			t.Error("ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Error("the listener is still there after its lifetime")
	}
	if c, err := net.DialTimeout("tcp4", "127.0.0.1:"+port, time.Second); err == nil {
		c.Close()
		t.Error("the port still answers")
	}
}
