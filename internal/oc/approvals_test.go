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
	ask := func(_ context.Context, r ApprovalRequest) Answer {
		asked = append(asked, r.Host)
		defer func() { answered <- struct{}{} }()
		return allowIf(r.Host == "docs.example.com")
	}
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var mu sync.Mutex
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &mu}, ask) }()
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
		go func() { done <- ask(context.Background(), req) == Allow }()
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
	if TerminalAsk(&out, lines)(ctx, ApprovalRequest{ID: 1, URL: "u", Host: "h"}) != Deny {
		t.Fatal("stale 'y' approved a request")
	}
	if !strings.Contains(out.String(), "withdrawn") {
		t.Errorf("want withdrawn message, got %q", out.String())
	}
}

func TestContainerForIP(t *testing.T) {
	out := "ocbox-proxy 172.18.0.2/16 \nocbox-fetch 172.18.0.3/16 \nocbox-myapp-4242 172.18.0.12/16 fd00::c/64\n\n"
	for ip, want := range map[string]string{
		"172.18.0.12": "ocbox-myapp-4242", "fd00::c": "ocbox-myapp-4242", "172.18.0.1": "", "172.18.0.1/16": "",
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
	for _, want := range []string{"--question", "--default-cancel", "Read a web page? · my-app"} {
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
		!strings.Contains(dialog, "Project:</b>\n      /home/u/my-app") || !strings.Contains(dialog, "Read a web page?  –  my-app</span>") {
		t.Errorf("URL or project not shown: %q", dialog)
	}
}

func TestServeApprovalsCancel(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var outMu sync.Mutex
	asked := make(chan string, 4)
	ask := func(ctx context.Context, r ApprovalRequest) Answer {
		asked <- r.Host
		if r.Host == "slow.example" {
			<-ctx.Done() // a dialog nobody answers
			return Allow // must not be sent: the question was withdrawn
		}
		return Allow
	}
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &outMu}, ask) }()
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
	ask := func(_ context.Context, r ApprovalRequest) Answer {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		if r.Host == "a" {
			<-release // b and its cancel arrive while a is still open
		}
		return Allow
	}
	go func() { time.Sleep(30 * time.Millisecond); close(release) }()
	var out bytes.Buffer
	if err := ServeApprovals(context.Background(), strings.NewReader(in), &out, ask); err != nil {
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

func TestDescribeSearch(t *testing.T) {
	d := Describe(ApprovalRequest{Kind: "search", Query: "golang context", Host: "api.tavily.com", Project: "/p"})
	for _, want := range []string{"SEARCH THE WEB  ·  p", "Search:   golang context", "api.tavily.com", "/p"} {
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
	path := hardWrap("/home/dev/projekte/shop/monorepo/services/backend-api-gateway", 40)
	if path[0] != "/home/dev/projekte/shop/monorepo/" {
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
		if strings.Count(d, "<b>") != 3 || strings.Count(d, "<span") != 2 {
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

func TestDialogShowsWaiting(t *testing.T) {
	req := ApprovalRequest{Kind: "fetch", Host: "h.example", URL: "https://h.example/", Project: `C:\Users\me\shop`, WaitingSame: 2, WaitingOther: 1}
	for name, txt := range map[string]string{"zenity": dialogText(req), "plain": PlainDialogText(req), "terminal": Describe(req)} {
		if !strings.Contains(txt, "2 more from this project, 1 from other projects waiting") || !strings.Contains(txt, "shop") {
			t.Errorf("%s: %q", name, txt)
		}
	}
	if d := dialogText(ApprovalRequest{Kind: "fetch", Project: "/p"}); strings.Contains(d, "waiting") {
		t.Errorf("nothing waiting, but shown: %q", d)
	}
	if ProjectName("/home/u/app/") != "app" || ProjectName(`C:\x\y`) != "y" || ProjectName("") != "" {
		t.Error("ProjectName")
	}
}

func TestAllowAllAnswer(t *testing.T) {
	in := `{"id":1,"url":"https://a.example/1","host":"a.example","host_seen":2,"also":[{"url":"https://a.example/2","host":"a.example","host_seen":0}]}` + "\n" +
		`{"id":2,"url":"https://b.example/","host":"b.example"}` + "\n"
	var seen []ApprovalRequest
	answered := make(chan struct{}, 2)
	ask := func(_ context.Context, r ApprovalRequest) Answer {
		seen = append(seen, r)
		defer func() { answered <- struct{}{} }()
		return AllowAll // for request 2 there is nothing else to allow
	}
	pr, pw := io.Pipe()
	var out bytes.Buffer
	var mu sync.Mutex
	done := make(chan error)
	go func() { done <- ServeApprovals(context.Background(), pr, lockedWriter{&out, &mu}, ask) }()
	fmt.Fprint(pw, in)
	<-answered
	<-answered
	time.Sleep(10 * time.Millisecond) // second answer written
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := "{\"id\":1,\"allow\":true,\"allow_also\":true}\n{\"id\":2,\"allow\":true}\n"
	if out.String() != want {
		t.Errorf("answers = %q, want %q", out.String(), want)
	}
	if len(seen) != 2 || len(seen[0].Also) != 1 || seen[0].HostSeen == nil || *seen[0].HostSeen != 2 || seen[1].HostSeen != nil ||
		seen[0].Also[0].HostSeen == nil || *seen[0].Also[0].HostSeen != 0 {
		t.Errorf("requests = %+v", seen)
	}
}

func TestDialogShowsAlsoAndHostHistory(t *testing.T) {
	n := func(i int) *int { return &i }
	req := ApprovalRequest{Kind: "fetch", URL: "https://a.example/1", Host: "a.example", Project: "/p/app", HostSeen: n(0),
		Also: []AlsoRequest{{URL: "https://a.example/2\u202e", Host: "a.example"}, {URL: "https://b.example/", Host: "b.example"}}}
	txt := Describe(req)
	for _, want := range []string{"Host (new in this session):", "Also waiting (1 of 2):", "https://a.example/2", "https://b.example/"} {
		if !strings.Contains(txt, want) {
			t.Errorf("%q missing in:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "\u202e") {
		t.Error("invisible character of an also-URL shown")
	}
	args := strings.Join(ZenityArgs(req), "\x00")
	if !strings.Contains(args, "--extra-button\x00Allow all 3") {
		t.Errorf("no allow-all button: %q", args)
	}
	req.Also, req.HostSeen = nil, n(1)
	if strings.Contains(strings.Join(ZenityArgs(req), " "), "--extra-button") {
		t.Error("allow-all button without waiting fetches")
	}
	if !strings.Contains(Describe(req), "Host (allowed once before in this session):") {
		t.Errorf("host history missing:\n%s", Describe(req))
	}
	req.HostSeen = nil
	if !strings.Contains(Describe(req), "  Host: ") {
		t.Errorf("plain host label expected:\n%s", Describe(req))
	}
	search := ApprovalRequest{Kind: "search", Query: "q", Host: "api.search.example", ResultsFree: true}
	if !strings.Contains(Describe(search), "pages this search returns") {
		t.Errorf("search dialog does not announce the free result pages:\n%s", Describe(search))
	}
	search.ResultsFree = false
	if strings.Contains(Describe(search), "Includes") {
		t.Error("free result pages announced although switched off")
	}
}

// "Allow all" allows the listed fetches like the first one: each of them
// says whether its host is new, in every form of the dialog.
func TestAlsoWaitingShowsHostHistory(t *testing.T) {
	n := func(i int) *int { return &i }
	req := ApprovalRequest{Kind: "fetch", URL: "https://a.example/1", Host: "a.example", Project: "/p/app", HostSeen: n(3),
		Also: []AlsoRequest{
			{URL: "https://a.example/2", Host: "a.example", HostSeen: n(3)},
			{URL: "https://b.example/", Host: "b.example", HostSeen: n(0)},
			{URL: "https://c.example/", Host: "c.example", HostSeen: n(1)},
			{URL: "https://d.example/", Host: "d.example"}}}
	_, task, _ := TaskDialogText(req)
	for name, txt := range map[string]string{"terminal": Describe(req), "zenity": dialogText(req), "message box": PlainDialogText(req), "task dialog": task} {
		for _, want := range []string{
			"Host (allowed 3 times before in this session):",
			"Also waiting (1 of 4), host allowed 3 times before in this session:",
			"Also waiting (2 of 4), host new in this session:",
			"Also waiting (3 of 4), host allowed once before in this session:",
			"Also waiting (4 of 4):", // the fetcher did not say
		} {
			if !strings.Contains(txt, want) {
				t.Errorf("%s: %q missing in:\n%s", name, want, txt)
			}
		}
	}
}

func TestTerminalAskAll(t *testing.T) {
	req := ApprovalRequest{ID: 1, URL: "https://a.example/", Host: "a.example", Also: []AlsoRequest{{URL: "https://a.example/2"}}}
	for in, want := range map[string]Answer{"a": AllowAll, "A ": AllowAll, "y": Allow, "": Deny} {
		lines := make(chan string, 1)
		var out bytes.Buffer
		ask := TerminalAsk(&out, lines)
		done := make(chan Answer)
		go func() { done <- ask(context.Background(), req) }()
		time.Sleep(20 * time.Millisecond)
		lines <- in
		if got := <-done; got != want {
			t.Errorf("%q -> %v, want %v", in, got, want)
		}
		if !strings.Contains(out.String(), "[y/N/a]") {
			t.Errorf("prompt: %q", out.String())
		}
	}
	// without waiting fetches "a" is no yes
	lines := make(chan string, 1)
	var out bytes.Buffer
	done := make(chan Answer)
	go func() {
		done <- TerminalAsk(&out, lines)(context.Background(), ApprovalRequest{ID: 2, URL: "u", Host: "h"})
	}()
	time.Sleep(20 * time.Millisecond)
	lines <- "a"
	if got := <-done; got != Deny {
		t.Errorf("a without also -> %v", got)
	}
}

// The dialog shows what the user would not see as an escape. Nothing is
// removed: a value must not look shorter than what is sent.
func TestDialogShowsInvisibleCharacters(t *testing.T) {
	tags := ""
	for _, c := range "KEY=1" {
		tags += string(rune(0xe0000 + c))
	}
	for value, want := range map[string]string{
		"https://docs.example.com/guide" + tags: `https://docs.example.com/guide\U000e004b\U000e0045\U000e0059\U000e003d\U000e0031`,
		"a\u200bb\u200cc\u200dd\u2060e\u00adf":  `a\u200bb\u200cc\u200dd\u2060e\u00adf`,
		"x\ufe0fy\u202ez":                       `x\ufe0fy\u202ez`,
		"two\nlines\tand a tab":                 "two lines and a tab",
		"plain äöü 日本":                          "plain äöü 日本",
		"\x00\x1b[2J":                           `\x00\x1b[2J`,
	} {
		if got := showInvisible(value); got != want {
			t.Errorf("showInvisible(%q) = %q, want %q", value, got, want)
		}
	}
	txt := Describe(ApprovalRequest{Kind: "search", Query: "go generics\u200b\u2060", Project: "/p/app"})
	if !strings.Contains(txt, `go generics\u200b\u2060`) {
		t.Errorf("query shown without its invisible characters:\n%s", txt)
	}
}

// lockedBuf: the bell rings from a timer goroutine.
type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestBell(t *testing.T) {
	var w lockedBuf
	slow := withBell(func(ctx context.Context, _ ApprovalRequest) Answer {
		time.Sleep(80 * time.Millisecond)
		return Allow
	}, 10*time.Millisecond, &w)
	if slow(context.Background(), ApprovalRequest{}) != Allow || w.String() != "\a" {
		t.Errorf("slow answer: %q", w.String())
	}
	var w2 lockedBuf
	fast := withBell(func(context.Context, ApprovalRequest) Answer { return Deny }, time.Hour, &w2)
	if fast(context.Background(), ApprovalRequest{}) != Deny || w2.String() != "" {
		t.Errorf("fast answer rang: %q", w2.String())
	}
}

func TestBridgeOnce(t *testing.T) {
	f := newFakeDocker(t)
	f.add(fakeRule{Prefix: "exec -i ocbox-fetch python -I /app/approve_bridge.py",
		Out:       `{"id": 7, "kind": "fetch", "url": "https://docs.example.com/a", "host": "docs.example.com", "client": "172.20.0.2", "waiting_same": 2}` + "\n",
		ReadLines: 1})
	var got ApprovalRequest
	err := bridgeOnce(context.Background(), f.d, func(_ context.Context, req ApprovalRequest) Answer {
		got = req
		return Allow
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 7 || got.URL != "https://docs.example.com/a" || got.Client != "172.20.0.2" || got.WaitingSame != 2 {
		t.Errorf("request = %+v", got)
	}
	c := f.calls("exec")
	if len(c) != 1 || string(c[0].Stdin) != `{"id":7,"allow":true}`+"\n" {
		t.Errorf("answer sent to the fetcher: %+v", c)
	}
}

func TestProjectForIP(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network ls", 0, "ocbox-a-1-net ocbox-a-1\nocbox-b-2-net ocbox-b-2\n").
		on("network inspect ocbox-a-1-net", 0, "ocbox-a-1 172.20.0.2/16 \nocbox-proxy 172.20.0.3/16 \n").
		on("network inspect ocbox-b-2-net", 0, "ocbox-b-2 172.21.0.2/16 fd00::2/64\nocbox-fetch 172.21.0.4/16 \n").
		on(`inspect -f {{index .Config.Labels "ocbox-sandbox-project"}} ocbox-a-1`, 0, "/home/u/shop\n").
		on("inspect -f", 0, "<no value>\n")
	for ip, want := range map[string]string{
		"172.20.0.2": "/home/u/shop",
		"fd00::2":    "ocbox-b-2", // no label: the container name
		"172.21.0.4": "unknown (172.21.0.4)",
		"10.9.9.9":   "unknown (10.9.9.9)",
		"":           "unknown",
	} {
		if got := ProjectForIP(f.d, ip); got != want {
			t.Errorf("ProjectForIP(%q) = %q, want %q", ip, got, want)
		}
	}
}
