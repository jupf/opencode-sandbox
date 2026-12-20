package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testToken is the token of the session the tests come from (loopback).
const testToken = "ocbox-0123456789abcdef0123456789abcdef"

// fixed knows that one session.
type fixed struct{}

func (fixed) find(token string, from net.IP) *session {
	if token != testToken || !from.IsLoopback() {
		return nil
	}
	_, lo, _ := net.ParseCIDR("127.0.0.0/8")
	return &session{name: "test", token: token, subnet: lo}
}

func TestSessionDir(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, b := "ocbox-"+strings.Repeat("a", 64), "ocbox-"+strings.Repeat("b", 64)
	write("ocbox-app-1.txt", a+" 172.20.0.0/16\n")
	write("ocbox-app-2.txt", b+" 172.21.0.0/16\n")
	write("short.txt", "abc 172.22.0.0/16\n")
	write("nonet.txt", "ocbox-"+strings.Repeat("c", 64)+"\n")
	write("badnet.txt", "ocbox-"+strings.Repeat("d", 64)+" everywhere\n")
	write("other.env", "ocbox-"+strings.Repeat("e", 64)+" 172.23.0.0/16\n")
	write("empty.txt", "")
	known := sessionDir(dir)
	for _, c := range []struct {
		token, from string
		want        bool
	}{
		{a, "172.20.0.5", true},
		{b, "172.21.0.5", true},
		// the token of one session is worth nothing in another, in a
		// container next to the gateway or on the host
		{a, "172.21.0.5", false},
		{b, "172.20.0.5", false},
		{a, "172.19.0.3", false},
		{a, "127.0.0.1", false},
		{"abc", "172.22.0.5", false},
		{"", "172.20.0.5", false},
		{"ocbox-" + strings.Repeat("c", 64), "172.20.0.5", false},
		{"ocbox-" + strings.Repeat("d", 64), "172.20.0.5", false},
		{"ocbox-" + strings.Repeat("e", 64), "172.23.0.5", false},
		{a + "x", "172.20.0.5", false},
	} {
		if got := known.find(c.token, net.ParseIP(c.from)) != nil; got != c.want {
			t.Errorf("accepts(%.12s…, %s) = %v", c.token, c.from, got)
		}
	}
	if known.find(a, nil) != nil {
		t.Error("accepted without an address")
	}
	// the session ends: its file goes, and with it the token
	os.Remove(filepath.Join(dir, "ocbox-app-1.txt"))
	if known.find(a, net.ParseIP("172.20.0.5")) != nil {
		t.Error("the token outlived its session")
	}
	if sessionDir(filepath.Join(dir, "missing")).find(a, net.ParseIP("172.20.0.5")) != nil {
		t.Error("accepted without a directory")
	}
}

// Through the gateway, with files: the token counts from the network of
// its session only, and from the moment the file is there.
func TestTokenOfTheSession(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(up.Close)
	dir := t.TempDir()
	gw, err := newGateway(up.URL+"/v1", "real-key", sessionDir(dir), nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gw)
	t.Cleanup(srv.Close)
	status := func() int {
		return do(t, "GET", srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken}).StatusCode
	}
	if s := status(); s != 401 {
		t.Errorf("before the session: %d", s)
	}
	file := filepath.Join(dir, "ocbox-app-1.txt")
	os.WriteFile(file, []byte(testToken+" 10.9.0.0/16\n"), 0o600)
	if s := status(); s != 401 {
		t.Errorf("from another network: %d", s)
	}
	os.WriteFile(file, []byte(testToken+" 127.0.0.0/8\n"), 0o600)
	if s := status(); s != 200 {
		t.Errorf("from the network of the session: %d", s)
	}
	os.Remove(file)
	if s := status(); s != 401 {
		t.Errorf("after the session: %d", s)
	}
}
