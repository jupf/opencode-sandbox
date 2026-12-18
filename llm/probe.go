package main

import (
	"fmt"
	"io"
	"net"
	"time"
)

// The mode "probe": the stand-in for a service of the host in `ocbox doctor`.
//
// A session must not reach what listens on the computer docker runs on.
// doctor tests that with a listener there and a container that tries to
// connect. "There" is where the bridges of the docker networks are: the
// computer itself with docker on Linux, but the virtual machine of Docker
// Desktop, Colima and the like, or another computer with a remote docker.
// A container with the host's network (--network host) is at that place
// in every case, the process `ocbox` is not.
//
// It listens on a free port on all addresses, prints "listening <port>",
// and one line "hit" per connection. doctor reads both from `docker logs`.
func runProbe(out io.Writer) error {
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return err
	}
	// a doctor that was killed leaves nothing listening for long
	time.AfterFunc(probeLifetime, func() { ln.Close() })
	fmt.Fprintf(out, "listening %d\n", ln.Addr().(*net.TCPAddr).Port)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "hit")
		c.Close()
	}
}

// probeLifetime: how long the listener stays without doctor removing it.
var probeLifetime = 5 * time.Minute
