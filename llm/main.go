// LLM gateway of the OpenCode sandbox (container ocbox-llm).
//
// The sandbox must use the LLM server, but it must not hold the key for it:
// an agent that reads the key can take it along and use it from anywhere.
// So OpenCode talks to this gateway (http://ocbox-llm:8080/v1, fixed in the
// managed config) with a token that is only worth something here, and the
// gateway forwards the request to the real server with the real key.
//
//	OCBOX_LLM_UPSTREAM  base URL of the LLM server (set when the image is
//	                    built: build arg LLM_BASE_URL)
//	OCBOX_LLM_API_KEY   the real key (env file of the user; empty: the
//	                    server gets no key)
//	OCBOX_LLM_SESSIONS  directory with one file per session (default
//	                    /run/ocbox-llm/sessions, mounted read-only): the
//	                    token the session presents instead of the key, and
//	                    the network it has to come from. ocbox writes the
//	                    file when a session starts and removes it at its
//	                    end. Limits of a session (requests to the model,
//	                    a time limit) are further fields of that file.
//	                    See sessions.go and limits.go.
//	OCBOX_LLM_SERVER_TOOLS  1: requests that make the server act itself
//	                    (its own tools, MCP servers, files by address) are
//	                    forwarded too (set when the image is built: build
//	                    arg LLM_SERVER_TOOLS). See body.go.
//	OCBOX_LLM_STRICT    1: only requests whose top-level keys and block
//	                    types are on the lists of body.go are forwarded
//	                    (set when the image is built: build arg LLM_STRICT).
//	                    Without effect with OCBOX_LLM_SERVER_TOOLS=1.
//
// Only the paths an LLM client needs are forwarded (allowed below), to
// exactly one server: the agent cannot reach other endpoints of that server
// (key management, files, admin pages) with the user's key. Of a request
// only the headers an LLM client needs go along (forwarded below), never the
// query, and the body of a prompt is read before it is forwarded (body.go).
// Other requests go without a body.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

const (
	// prefix prefixes every path of the gateway, whatever the path of the
	// upstream is: the managed config of the sandbox image names it.
	prefix = "/v1/"
	// reasonHeader marks an answer the gateway made up itself and says why
	// ("token", "path", "size", "body", "busy", "slow", "limit",
	// "upstream"); `ocbox doctor` reads it. Answers of the LLM server never
	// carry it.
	reasonHeader = "X-Ocbox-Llm"
)

// maxBody bounds a request (prompts with images are a few MB). All requests
// together: buffer.go.
var maxBody int64 = 32 << 20

// The gateway is one process for the sessions of all projects. One sandbox
// must not be able to use it up: so many requests at a time from one
// address (a session; an agent with helpers runs a handful), so many in
// all, and so long for a request body to arrive.
var (
	maxPerClient = 32
	maxInFlight  = 256
	bodyTimeout  = 2 * time.Minute
)

// post are the endpoints of the OpenAI and the Anthropic API that a client
// sends prompts to, relative to the base URL.
var post = map[string]bool{
	"chat/completions":      true,
	"completions":           true,
	"responses":             true,
	"embeddings":            true,
	"messages":              true,
	"messages/count_tokens": true,
}

// forwarded are the request headers that go to the server: what says how to
// read the body and the answer, and what picks the version of the API. All
// others stay here, among them headers that tell a server in front of the
// model where to send the request or on whose account.
var forwarded = map[string]bool{
	"Accept":            true,
	"Accept-Encoding":   true,
	"Content-Type":      true,
	"User-Agent":        true,
	"Anthropic-Version": true,
	"Anthropic-Beta":    true,
	"Openai-Beta":       true,
	"Idempotency-Key":   true,
}

// model matches "models" and "models/<id>"; an id may contain slashes
// (org/name). A segment starts with a letter or digit, so "." and ".." are
// none.
var model = regexp.MustCompile(`^models(/[A-Za-z0-9][A-Za-z0-9._:@-]*){0,3}$`)

// allowed reports whether the gateway forwards method and path (relative to
// the base URL).
func allowed(method, rest string) bool {
	switch method {
	case http.MethodPost:
		return post[rest]
	case http.MethodGet:
		return model.MatchString(rest)
	}
	return false
}

// newGateway returns the handler: it checks token, path and the limits of
// the session, then forwards to upstream with key.
// count: the requests of the sessions (nil: a new one);
// serverTools: also forward requests that make the server act itself,
// unless the session says server-tools=0;
// strict: only requests whose keys and block types are on the lists
// (body.go).
func newGateway(upstream, key string, known sessions, count *counter, serverTools, strict bool) (http.Handler, error) {
	up, err := url.Parse(upstream)
	if err != nil || (up.Scheme != "http" && up.Scheme != "https") || up.Host == "" || up.User != nil || up.RawQuery != "" || up.Fragment != "" {
		// the URL itself stays out of the message: it may hold a password
		return nil, errors.New("OCBOX_LLM_UPSTREAM must be an http(s) URL without user, query or fragment (LLM_BASE_URL of the build)")
	}
	if known == nil {
		return nil, errors.New("no sessions to accept tokens from")
	}
	if count == nil {
		count = newCounter("")
	}
	bodies := newMemory()
	base := strings.TrimRight(up.Path, "/")
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			rest := strings.TrimPrefix(r.In.URL.Path, prefix)
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = up.Scheme, up.Host, up.Host
			r.Out.URL.Path, r.Out.URL.RawPath = base+"/"+rest, ""
			// no endpoint of the list takes its input from the query
			r.Out.URL.RawQuery = ""
			// the key in the form the client used for the token: "Authorization:
			// Bearer" (OpenAI API) or "x-api-key" (Anthropic API)
			bearer, apiKey := r.In.Header.Get("Authorization") != "", r.In.Header.Get("X-Api-Key") != ""
			for h := range r.Out.Header {
				if !forwarded[h] {
					delete(r.Out.Header, h)
				}
			}
			if key != "" {
				if bearer {
					r.Out.Header.Set("Authorization", "Bearer "+key)
				}
				if apiKey {
					r.Out.Header.Set("X-Api-Key", key)
				}
			}
		},
		// answers are streamed (server-sent events): pass on every chunk at once
		FlushInterval: -1,
		Transport: &http.Transport{
			// straight to the server: no proxy from the environment
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ForceAttemptHTTP2:     true,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del(reasonHeader)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
				// the time limit of the session ended before the server answered
				refuseLimit(w, "the time limit of this session ended")
				return
			}
			if errors.Is(err, context.Canceled) {
				return // the client went away
			}
			if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
				refuseTooLarge(w)
				return
			}
			log.Printf("upstream %s: %v", up.Host, err)
			refuse(w, http.StatusBadGateway, "upstream", "the LLM gateway could not reach the LLM server")
		},
		ErrorLog: log.New(os.Stderr, "", log.LstdFlags),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// the decoded path must be one of the known ones, literally: nothing
		// with "..", "//" or an encoded slash gets through
		rest, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok || !allowed(r.Method, rest) {
			refuse(w, http.StatusForbidden, "path", "the LLM gateway does not forward "+r.Method+" "+r.URL.Path)
			return
		}
		// A request to switch protocols (WebSocket, h2c) would turn the
		// connection into a tunnel to the server once it answers 101: any
		// path, no limit, no log line. No LLM endpoint needs one.
		if r.Header.Get("Upgrade") != "" || tokenIn(r.Header.Values("Connection"), "upgrade") {
			refuse(w, http.StatusForbidden, "path", "the LLM gateway does not forward requests to switch protocols (Upgrade)")
			return
		}
		s := presents(r, known)
		if s == nil {
			refuse(w, http.StatusUnauthorized, "token", "the LLM gateway does not know this key for this network (a session gets its own from ocbox, and it counts only there)")
			return
		}
		// before the body is read: a session that may send nothing more
		// costs nothing more
		if why := count.check(s, time.Now(), r.Method == http.MethodPost); why != "" {
			refuseLimit(w, why)
			return
		}
		if r.ContentLength > maxBody {
			refuseTooLarge(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		noTools := !serverTools || s.noTools
		if r.Method == http.MethodPost && (noTools || s.requests > 0) {
			// the body has to be here before anything goes to the server: a
			// client that sends it drop by drop holds nothing but its own slot
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(bodyTimeout))
			body, err := bodies.hold(s.token, r.Body)
			if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
				refuseTooLarge(w)
				return
			} else if errors.Is(err, errNoRoom) {
				// the rest of the body is not read, the connection ends here
				w.Header().Set("Connection", "close")
				refuseBusy(w, "the LLM gateway has too many large requests open at a time")
				return
			} else if errors.Is(err, os.ErrDeadlineExceeded) {
				// the deadline stays: the server must not wait for the rest
				// of the body before it answers, and the connection ends here
				w.Header().Set("Connection", "close")
				refuse(w, http.StatusRequestTimeout, "slow", "the LLM gateway waited too long for the body of the request")
				return
			} else if err != nil {
				return // the client went away
			}
			defer body.Close()
			_ = rc.SetReadDeadline(time.Time{})
			if err := checkBody(rest, body.reader(), rules{tools: !noTools, strict: strict && noTools, once: s.requests > 0}); err != nil {
				why := err.Error()
				if !errors.Is(err, errSeveral) {
					why += ". It forwards prompts with tools the client runs itself, not what makes the LLM server fetch something or act on its own"
				}
				refuse(w, http.StatusForbidden, "body", "the LLM gateway does not forward this request: "+why)
				return
			}
			// its memory is free as soon as the server has it
			r.Body, r.ContentLength = body, body.size
			r.TransferEncoding = nil
		} else if r.Method != http.MethodPost {
			// a list of models is asked for without a body. One that came
			// along stays here like the query: nobody has read it
			r.Body, r.ContentLength = http.NoBody, 0
			r.TransferEncoding = nil
		}
		// counted only now: a request the gateway refused costs nothing
		if why := count.take(s, time.Now(), r.Method == http.MethodPost); why != "" {
			refuseLimit(w, why)
			return
		}
		if !s.until.IsZero() {
			// an answer that is still running when the time is up ends there
			ctx, cancel := context.WithDeadline(r.Context(), s.until)
			defer cancel()
			r = r.WithContext(ctx)
		}
		proxy.ServeHTTP(w, r)
	}), nil
}

// presents returns the session whose token the request carries, as a
// bearer token or as x-api-key, if it comes from the network of that
// session (nil: none).
func presents(r *http.Request, known sessions) *session {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	from := net.ParseIP(host)
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		if s := known.find(strings.TrimSpace(v), from); s != nil {
			return s
		}
	}
	return known.find(r.Header.Get("X-Api-Key"), from)
}

// tokenIn reports whether one of the header values lists token
// ("keep-alive, Upgrade").
func tokenIn(values []string, token string) bool {
	for _, v := range values {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// refuseLimit answers a session that is over one of its limits.
func refuseLimit(w http.ResponseWriter, why string) {
	refuse(w, http.StatusPaymentRequired, "limit", "the LLM gateway forwards no more requests of this session: "+why)
}

func refuseBusy(w http.ResponseWriter, msg string) {
	w.Header().Set("Retry-After", "1")
	refuse(w, http.StatusTooManyRequests, "busy", msg)
}

func refuseTooLarge(w http.ResponseWriter) {
	refuse(w, http.StatusRequestEntityTooLarge, "size", fmt.Sprintf("the LLM gateway forwards requests of up to %d MB", maxBody>>20))
}

// refuse answers for the gateway itself. msg may hold text of the request
// (the path), so it is encoded as JSON, not printed.
func refuse(w http.ResponseWriter, status int, reason, msg string) {
	type e struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	body, _ := json.Marshal(map[string]e{"error": {"ocbox_llm_gateway", msg}})
	w.Header().Set(reasonHeader, reason)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(body, '\n'))
}

// limited lets through maxPerClient requests at a time per client address
// and maxInFlight in all; the rest get a 429 at once.
func limited(next http.Handler) http.Handler {
	var mu sync.Mutex
	perClient, all := map[string]int{}, 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, _, _ := net.SplitHostPort(r.RemoteAddr)
		mu.Lock()
		ok := perClient[client] < maxPerClient && all < maxInFlight
		if ok {
			perClient[client]++
			all++
		}
		mu.Unlock()
		if !ok {
			refuseBusy(w, "the LLM gateway has too many requests open at a time")
			return
		}
		defer func() {
			mu.Lock()
			all--
			if perClient[client]--; perClient[client] <= 0 {
				delete(perClient, client)
			}
			mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

// logged writes one line per request: who, what, status, how long. Never
// headers or bodies. The path is the client's text and is quoted, so that it
// cannot start a line of its own or send control characters to a terminal.
func logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		// deferred: an answer cut off on the way (time limit, client gone)
		// gets its line too
		defer func() {
			client, _, _ := net.SplitHostPort(r.RemoteAddr)
			log.Printf("%s %q %q %d %s", client, r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
		}()
		next.ServeHTTP(rec, r)
	})
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach Flush of the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func main() {
	if len(os.Args) > 1 && os.Args[1] == "ports" {
		// the port forwarders of a session, see ports.go
		log.Fatal(runPorts(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "usage" {
		// the counts of the running gateway, for `ocbox status`, see limits.go
		if err := runUsage(os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "probe" {
		// the listener of `ocbox doctor`, see probe.go
		log.Fatal(runProbe(os.Stdout))
	}
	dir := os.Getenv("OCBOX_LLM_SESSIONS")
	if dir == "" {
		dir = "/run/ocbox-llm/sessions"
	}
	counts := os.Getenv("OCBOX_LLM_COUNTS")
	if counts == "" {
		counts = "/run/ocbox-llm/counts"
	}
	// The container has 512 MB (startInfraOn in ocbox). The bounds of
	// buffer.go stay below this; towards it, garbage is collected more often.
	debug.SetMemoryLimit(400 << 20)
	serverTools, strict := os.Getenv("OCBOX_LLM_SERVER_TOOLS") == "1", os.Getenv("OCBOX_LLM_STRICT") == "1"
	count := newCounter(counts)
	gw, err := newGateway(os.Getenv("OCBOX_LLM_UPSTREAM"), strings.TrimSpace(os.Getenv("OCBOX_LLM_API_KEY")), sessionDir(dir), count, serverTools, strict)
	if err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal(serveUsage(count, dir)) }()
	// IdleTimeout: a connection without a request does not stay forever. No
	// timeout for the answer: a model may think for minutes and stream for longer.
	srv := &http.Server{Addr: ":8080", Handler: logged(limited(gw)), ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	log.Printf("LLM gateway for %s", os.Getenv("OCBOX_LLM_UPSTREAM"))
	switch {
	case serverTools:
		log.Print("requests that use tools of the LLM server itself are forwarded (LLM_SERVER_TOOLS=1 of the build)")
	case strict:
		log.Print("only requests with known keys and block types are forwarded (LLM_STRICT=1 of the build)")
	}
	l, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(srv.Serve(&limitListener{Listener: l, per: map[string]int{}}))
}
