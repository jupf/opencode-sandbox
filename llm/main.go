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
//	OCBOX_LLM_TOKEN     what a session has to present instead (ocbox makes
//	                    it up and gives it to the sessions as their key)
//
// Only the paths an LLM client needs are forwarded (allowed below), to
// exactly one server: the agent cannot reach other endpoints of that server
// (key management, files, admin pages) with the user's key.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	// prefix prefixes every path of the gateway, whatever the path of the
	// upstream is: the managed config of the sandbox image names it.
	prefix = "/v1/"
	// reasonHeader marks an answer the gateway made up itself and says why
	// ("token", "path", "upstream"); `ocbox doctor` reads it. Answers of the
	// LLM server never carry it.
	reasonHeader = "X-Ocbox-Llm"
	// maxBody bounds a request (prompts with images are a few MB).
	maxBody = 100 << 20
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

// newGateway returns the handler: it checks token and path, then forwards
// to upstream with key.
func newGateway(upstream, key, token string) (http.Handler, error) {
	up, err := url.Parse(upstream)
	if err != nil || (up.Scheme != "http" && up.Scheme != "https") || up.Host == "" || up.User != nil || up.RawQuery != "" || up.Fragment != "" {
		return nil, fmt.Errorf("OCBOX_LLM_UPSTREAM must be an http(s) URL without user, query or fragment (got %q)", upstream)
	}
	if token == "" {
		return nil, errors.New("OCBOX_LLM_TOKEN is empty")
	}
	base := strings.TrimRight(up.Path, "/")
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			rest := strings.TrimPrefix(r.In.URL.Path, prefix)
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = up.Scheme, up.Host, up.Host
			r.Out.URL.Path, r.Out.URL.RawPath = base+"/"+rest, ""
			// the key in the form the client used for the token: "Authorization:
			// Bearer" (OpenAI API) or "x-api-key" (Anthropic API)
			bearer, apiKey := r.In.Header.Get("Authorization") != "", r.In.Header.Get("X-Api-Key") != ""
			for _, h := range []string{"Authorization", "X-Api-Key", "Proxy-Authorization", "Cookie"} {
				r.Out.Header.Del(h)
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
			// straight to the server, like the fetcher: no proxy from the environment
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
			if errors.Is(err, context.Canceled) {
				return // the client went away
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
		if !presents(r, token) {
			refuse(w, http.StatusUnauthorized, "token", "the LLM gateway does not know this key (sessions get theirs from ocbox)")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		proxy.ServeHTTP(w, r)
	}), nil
}

// presents reports whether the request carries the session token, as a
// bearer token or as x-api-key.
func presents(r *http.Request, token string) bool {
	eq := func(v string) bool { return subtle.ConstantTimeCompare([]byte(v), []byte(token)) == 1 }
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && eq(strings.TrimSpace(v)) {
		return true
	}
	return eq(r.Header.Get("X-Api-Key"))
}

func refuse(w http.ResponseWriter, status int, reason, msg string) {
	w.Header().Set(reasonHeader, reason)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":{"type":"ocbox_llm_gateway","message":%q}}`+"\n", msg)
}

// logged writes one line per request: who, what, status, how long. Never
// headers or bodies.
func logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		client, _, _ := net.SplitHostPort(r.RemoteAddr)
		log.Printf("%s %s %s %d %s", client, r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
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
	gw, err := newGateway(os.Getenv("OCBOX_LLM_UPSTREAM"), strings.TrimSpace(os.Getenv("OCBOX_LLM_API_KEY")), strings.TrimSpace(os.Getenv("OCBOX_LLM_TOKEN")))
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: ":8080", Handler: logged(gw), ReadHeaderTimeout: 30 * time.Second}
	log.Printf("LLM gateway for %s", os.Getenv("OCBOX_LLM_UPSTREAM"))
	log.Fatal(srv.ListenAndServe())
}
