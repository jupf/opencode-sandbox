package oc

import (
	"bytes"
	"context"
	"strings"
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
	ask := func(_ context.Context, r ApprovalRequest) bool {
		asked = append(asked, r.Host)
		return r.Host == "docs.example.com"
	}
	var out bytes.Buffer
	if err := ServeApprovals(context.Background(), strings.NewReader(in), &out, ask); err != nil {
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

func TestTerminalAskDropsStaleInputAndTimesOut(t *testing.T) {
	lines := make(chan string, 1)
	lines <- "y" // typed before the question
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if TerminalAsk(&out, lines)(ctx, ApprovalRequest{ID: 1, URL: "u", Host: "h"}) {
		t.Fatal("stale 'y' approved a request")
	}
	if !strings.Contains(out.String(), "no answer") {
		t.Errorf("want timeout message, got %q", out.String())
	}
}

func TestZenityArgs(t *testing.T) {
	req := ApprovalRequest{ID: 1, URL: "https://x.example/<b>&amp;", Host: "x.example"}
	args := ZenityArgs(req, 60*time.Second)
	joined := strings.Join(args, "\x00")
	for _, want := range []string{"--question", "--no-markup", "--default-cancel", "--timeout\x0060"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, args)
		}
	}
	if !strings.Contains(joined, req.URL) {
		t.Errorf("URL not shown verbatim: %q", args)
	}
}
