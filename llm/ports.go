package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Port forwarding from the host into a sandbox (`ocbox forward`).
//
// The same binary runs in two more containers per session, without the
// gateway's env file and sessions:
//
//	ports in  <dir> <port>...           in the network namespace of the sandbox:
//	                                    listens on localhost:<port> there and
//	                                    passes each connection to <dir>/<port>.sock
//	ports out <dir> <hosts> <port>...   where the host is reachable: listens on
//	                                    <dir>/<port>.sock and connects to
//	                                    <port> of the first of <hosts>
//	                                    (comma-separated) that answers
//
// <dir> is a volume only these two containers mount. Between the sandbox
// and the host there is nothing but these sockets: the network of the
// session stays without a route, and a port that was not named is not
// reachable. Bytes are passed on as they come (TCP only).

// maxForwarded bounds the connections of one port that are open at a time.
const maxForwarded = 256

// dialTimeout is how long the other side may take to accept.
const dialTimeout = 5 * time.Second

// parsePorts reads port numbers (1–65535, each once).
func parsePorts(args []string) ([]int, error) {
	if len(args) == 0 {
		return nil, errors.New("no port")
	}
	seen := map[int]bool{}
	var ports []int
	for _, a := range args {
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != a {
			return nil, fmt.Errorf("%q is not a port (1-65535)", a)
		}
		if !seen[n] {
			seen[n] = true
			ports = append(ports, n)
		}
	}
	return ports, nil
}

func socketPath(dir string, port int) string {
	return filepath.Join(dir, strconv.Itoa(port)+".sock")
}

// halfCloser is a connection whose sending side can be closed alone (TCP
// and Unix sockets): "no more data from here" must reach the other end
// while its answer still comes back.
type halfCloser interface {
	net.Conn
	CloseWrite() error
}

// pipe copies both directions until both are done.
func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	one := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if h, ok := dst.(halfCloser); ok {
			_ = h.CloseWrite()
		} else {
			_ = dst.Close()
		}
		done <- struct{}{}
	}
	go one(a, b)
	go one(b, a)
	<-done
	<-done
	_ = a.Close()
	_ = b.Close()
}

// serve accepts on l and connects each connection with what dial returns.
func serve(l net.Listener, dial func() (net.Conn, error)) {
	slots := make(chan struct{}, maxForwarded)
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = c.Close() // too many at once
			continue
		}
		go func() {
			defer func() { <-slots }()
			up, err := dial()
			if err != nil {
				_ = c.Close()
				return
			}
			pipe(c, up)
		}()
	}
}

// dialFirst connects to port on the first host that accepts.
func dialFirst(hosts []string, port int) (net.Conn, error) {
	var last error
	for _, h := range hosts {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(h, strconv.Itoa(port)), dialTimeout)
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

// portsIn listens on localhost:<port> (IPv4, and IPv6 where the namespace
// has it) and returns the listeners. A port that is taken in the sandbox is
// left out and named in skipped; the others are forwarded all the same.
func portsIn(dir string, ports []int) (ls []net.Listener, skipped []string) {
	for _, p := range ports {
		sock := socketPath(dir, p)
		dial := func() (net.Conn, error) { return net.DialTimeout("unix", sock, dialTimeout) }
		l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%d: %s", p, listenProblem(err)))
			continue
		}
		ls = append(ls, l)
		go serve(l, dial)
		// "localhost" is ::1 first for many programs. A namespace without
		// IPv6 is no problem; something else on ::1:<port> is: "localhost"
		// would be that, not the host
		l6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(p)))
		if err == nil {
			ls = append(ls, l6)
			go serve(l6, dial)
		} else if errors.Is(err, syscall.EADDRINUSE) {
			skipped = append(skipped, fmt.Sprintf("%d on ::1: %s", p, listenProblem(err)))
		}
	}
	return ls, skipped
}

// listenProblem says in a few words why a port could not be listened on.
func listenProblem(err error) string {
	if errors.Is(err, syscall.EADDRINUSE) {
		return "in use in the sandbox"
	}
	return err.Error()
}

// portsOut listens on <dir>/<port>.sock and connects to the host.
func portsOut(dir string, hosts []string, ports []int) ([]net.Listener, error) {
	var ls []net.Listener
	for _, p := range ports {
		sock := socketPath(dir, p)
		_ = os.Remove(sock) // left by a run before
		l, err := net.Listen("unix", sock)
		if err != nil {
			return ls, err
		}
		ls = append(ls, l)
		go serve(l, func() (net.Conn, error) { return dialFirst(hosts, p) })
	}
	return ls, nil
}

// runPorts is `ocbox-llm ports ...`; it only returns with an error.
func runPorts(args []string) error {
	usage := errors.New("usage: ports in <dir> <port>... | ports out <dir> <host>[,<host>] <port>...")
	if len(args) < 3 {
		return usage
	}
	switch args[0] {
	case "in":
		ports, err := parsePorts(args[2:])
		if err != nil {
			return err
		}
		ls, skipped := portsIn(args[1], ports)
		// ocbox reads these lines (forward.go) and shows them after the session
		for _, s := range skipped {
			log.Printf("ports in: skipped %s", s)
		}
		if len(ls) == 0 {
			return errors.New("ports in: no port could be listened on")
		}
		log.Printf("ports in: localhost %v", ports)
	case "out":
		if len(args) < 4 {
			return usage
		}
		hosts := strings.Split(args[2], ",")
		ports, err := parsePorts(args[3:])
		if err != nil {
			return err
		}
		if _, err := portsOut(args[1], hosts, ports); err != nil {
			return err
		}
		log.Printf("ports out: %v on %s", ports, args[2])
	default:
		return usage
	}
	select {}
}
