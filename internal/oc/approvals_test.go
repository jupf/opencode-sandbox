package oc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestServeApprovals(t *testing.T) {
	in := strings.Join([]string{
		`{"id":1,"url":"https://docs.example.com/a","host":"docs.example.com"}`,
		`garbage`,
		`{"id":2,"url":"https://evil.example/?d=secret","host":"evil.example"}`,
		`{"url":"no id"}`,
	}, "\n") + "\n"
	var asked []string
	answered := make(chan struct{}, 2)
	ask := func(_ context.Context, r ApprovalRequest) bool {
		asked = append(asked, r.Host)
		defer func() { answered <- struct{}{} }()
		return r.Host == "docs.example.com"
	}
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var mu sync.Mutex
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &mu}, ask, nil) }()
	fmt.Fprint(pw, in)
	<-answered
	<-answered
	time.Sleep(10 * time.Millisecond) // second answer written
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "docs.example.com,evil.example" {
		t.Errorf("asked = %v", asked)
	}
	want := "{\"id\":1,\"allow\":true}\n{\"id\":2,\"allow\":false}\n"
	if out.String() != want {
		t.Errorf("answers = %q, want %q", out.String(), want)
	}
}

func TestTerminalAsk(t *testing.T) {
	req := ApprovalRequest{ID: 1, URL: "https://docs.example.com/", Host: "docs.example.com"}
	for _, tc := range []struct {
		answer string
		want   bool
	}{{"y", true}, {"ja", true}, {" Yes ", true}, {"", false}, {"n", false}, {"yy", false}} {
		lines := make(chan string, 1)
		var out bytes.Buffer
		ask := TerminalAsk(&out, lines)
		done := make(chan bool)
		go func() { done <- ask(context.Background(), req) }()
		time.Sleep(10 * time.Millisecond) // prompt shown, buffer drained
		lines <- tc.answer
		if got := <-done; got != tc.want {
			t.Errorf("answer %q: got %v, want %v", tc.answer, got, tc.want)
		}
		if !strings.Contains(out.String(), "docs.example.com") {
			t.Errorf("prompt does not show the URL: %q", out.String())
		}
	}
}

func TestTerminalAskDropsStaleInputAndWithdraw(t *testing.T) {
	lines := make(chan string, 1)
	lines <- "y" // typed before the question
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if TerminalAsk(&out, lines)(ctx, ApprovalRequest{ID: 1, URL: "u", Host: "h"}) {
		t.Fatal("stale 'y' approved a request")
	}
	if !strings.Contains(out.String(), "withdrawn") {
		t.Errorf("want withdrawn message, got %q", out.String())
	}
}

func TestContainerForIP(t *testing.T) {
	out := "oc-proxy 172.18.0.2/16 \noc-fetch 172.18.0.3/16 \noc-myapp-4242 172.18.0.12/16 fd00::c/64\n\n"
	for ip, want := range map[string]string{
		"172.18.0.12": "oc-myapp-4242", "fd00::c": "oc-myapp-4242", "172.18.0.1": "", "172.18.0.1/16": "",
	} {
		if got := ContainerForIP(out, ip); got != want {
			t.Errorf("ContainerForIP(%q) = %q, want %q", ip, got, want)
		}
	}
}

func TestZenityArgs(t *testing.T) {
	req := ApprovalRequest{ID: 1, URL: "https://x.example/<b>&amp;", Host: "x.example", Project: "/home/u/my-app"}
	args := ZenityArgs(req)
	joined := strings.Join(args, "\x00")
	if strings.Contains(joined, "--timeout") {
		t.Error("the dialog must wait until answered")
	}
	for _, want := range []string{"--question", "--default-cancel", "Read a web page?"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, args)
		}
	}
	var dialog string
	for i, a := range args {
		if a == "--text" {
			dialog = args[i+1]
		}
	}
	if !strings.Contains(strings.ReplaceAll(strings.ReplaceAll(dialog, "\n", ""), "    ", ""), pangoEscape(req.URL)) ||
		!strings.Contains(dialog, "Project:</b>\n    /home/u/my-app") {
		t.Errorf("URL or project not shown: %q", dialog)
	}
}

func TestServeApprovalsCancel(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var outMu sync.Mutex
	asked := make(chan string, 4)
	ask := func(ctx context.Context, r ApprovalRequest) bool {
		asked <- r.Host
		if r.Host == "slow.example" {
			<-ctx.Done() // a dialog nobody answers
			return true  // must not be sent: the question was withdrawn
		}
		return true
	}
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &outMu}, ask, nil) }()
	fmt.Fprintln(pw, `{"id":1,"url":"u","host":"slow.example"}`)
	if h := <-asked; h != "slow.example" {
		t.Fatal(h)
	}
	fmt.Fprintln(pw, `{"id":1,"cancel":true}`)
	fmt.Fprintln(pw, `{"id":2,"url":"u","host":"fast.example"}`)
	if h := <-asked; h != "fast.example" {
		t.Fatal(h)
	}
	time.Sleep(20 * time.Millisecond)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "{\"id\":2,\"allow\":true}\n" {
		t.Errorf("answers = %q (withdrawn question must get no answer)", got)
	}
}

func TestServeApprovalsCancelBeforeAsked(t *testing.T) {
	in := `{"id":1,"url":"u","host":"a"}` + "\n" + `{"id":2,"url":"u","host":"b"}` + "\n" + `{"id":2,"cancel":true}` + "\n"
	var hosts []string
	var mu sync.Mutex
	release := make(chan struct{})
	ask := func(_ context.Context, r ApprovalRequest) bool {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		if r.Host == "a" {
			<-release // b and its cancel arrive while a is still open
		}
		return true
	}
	go func() { time.Sleep(30 * time.Millisecond); close(release) }()
	var out bytes.Buffer
	if err := ServeApprovals(context.Background(), strings.NewReader(in), &out, ask, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(hosts, ",") != "a" {
		t.Errorf("asked %v, want only a (b was withdrawn before its turn)", hosts)
	}
}

type lockedWriter struct {
	b  *bytes.Buffer
	mu *sync.Mutex
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func TestServeApprovalsAuto(t *testing.T) {
	in := `{"id":1,"kind":"fetch","url":"https://docs.example.com/","host":"docs.example.com"}` + "\n" +
		`{"id":2,"kind":"search","query":"q","host":"docs.example.com"}` + "\n"
	var asked []string
	ask := func(_ context.Context, r ApprovalRequest) bool { asked = append(asked, r.Kind); return false }
	auto := func(r ApprovalRequest) bool { return !r.IsSearch() && r.Host == "docs.example.com" }
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var mu sync.Mutex
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &mu}, ask, auto) }()
	fmt.Fprint(pw, in)
	time.Sleep(30 * time.Millisecond)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := "{\"id\":1,\"allow\":true,\"auto\":true}\n{\"id\":2,\"allow\":false}\n"
	if out.String() != want || strings.Join(asked, ",") != "search" {
		t.Errorf("answers %q asked %v", out.String(), asked)
	}
}

func TestAllowlistMatch(t *testing.T) {
	domains := []string{"registry.npmjs.org", ".maven.apache.org", "react.dev"}
	ips := []string{"10.1.2.3", "192.168.0.0/16", "192.0.2.255/32"}
	for host, want := range map[string]bool{
		"registry.npmjs.org": true, "REGISTRY.npmjs.org.": true, "evil.registry.npmjs.org": false,
		"maven.apache.org": true, "repo.maven.apache.org": true, "evilmaven.apache.org": false,
		"react.dev": true, "react.dev.evil.example": false, "example.com": false, "": false,
		"10.1.2.3": true, "10.1.2.4": false, "192.168.5.5": true, "[::1]": false,
	} {
		if got := AllowlistMatch(host, domains, ips); got != want {
			t.Errorf("AllowlistMatch(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestDescribeSearch(t *testing.T) {
	d := Describe(ApprovalRequest{Kind: "search", Query: "golang context", Host: "api.tavily.com", Project: "/p"})
	for _, want := range []string{"SEARCH THE WEB", "Search:   golang context", "api.tavily.com", "/p"} {
		if !strings.Contains(d, want) {
			t.Errorf("missing %q in %q", want, d)
		}
	}
}

func TestHardWrap(t *testing.T) {
	long := "https://evil.example/c?d=" + strings.Repeat("A", 200)
	lines := hardWrap(long, 72)
	if strings.Join(lines, "") != long {
		t.Errorf("content changed: %q", lines)
	}
	for _, l := range lines {
		if len([]rune(l)) > 72 {
			t.Errorf("line too long: %d", len(l))
		}
	}
	words := hardWrap("spring boot configuration properties relaxed binding environment variables spring boot", 30)
	for _, l := range words {
		if len(l) > 30 || strings.HasPrefix(l, " ") || strings.HasSuffix(l, " ") {
			t.Errorf("bad line %q", l)
		}
	}
	if got := strings.Join(words, " "); got != "spring boot configuration properties relaxed binding environment variables spring boot" {
		t.Errorf("words changed: %q", got)
	}
	path := hardWrap("/home/julian/projekte/kunde/monorepo/services/backend-api-gateway", 40)
	if path[0] != "/home/julian/projekte/kunde/monorepo/" {
		t.Errorf("path not broken after a slash: %q", path)
	}
	if got := hardWrap("", 10); len(got) != 1 {
		t.Errorf("empty value: %q", got)
	}
}

func TestDialogTextEscapesSandboxValues(t *testing.T) {
	evil := `</span><span size="99999">x</span>&amp;<b>`
	for _, req := range []ApprovalRequest{
		{Kind: "fetch", URL: "https://e.example/" + evil, Host: "e.example", Project: "/p/" + evil},
		{Kind: "search", Query: evil, Host: "api.tavily.com", Project: "/p"},
	} {
		d := dialogText(req)
		if strings.Contains(d, `size="99999"`) || strings.Contains(d, "</span><span") || strings.Contains(d, "&amp;<b>") {
			t.Errorf("sandbox value not escaped: %q", d)
		}
		if strings.Count(d, "<b>") != 3 || strings.Count(d, "<span") != 1 {
			t.Errorf("unexpected markup: %q", d)
		}
	}
	if !strings.Contains(strings.Join(ZenityArgs(ApprovalRequest{Kind: "search"}), " "), "--title Search the web?") {
		t.Error("search title missing")
	}
}

func TestParseGeometry(t *testing.T) {
	x, y, ok := ParseGeometry("WINDOW=2097156\nX=412\nY=230\nWIDTH=858\nHEIGHT=407\nSCREEN=0\n")
	if !ok || x != 412 || y != 230 {
		t.Errorf("got %d %d %v", x, y, ok)
	}
	if _, _, ok := ParseGeometry("WINDOW=1\nX=3\n"); ok {
		t.Error("missing Y must fail")
	}
}
