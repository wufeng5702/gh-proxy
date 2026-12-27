package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ownerPattern  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	hostPattern   = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]+$`)
	targetPattern = regexp.MustCompile(`(?i)^(?:https?://?)?github\.com/(.+)$`)
)

var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

type server struct {
	cfg          *Config
	client       *http.Client
	latest       *latestResolver
	allowedHosts map[string]struct{}
}

func newServer(cfg *Config) *server {
	allowedHosts := map[string]struct{}{
		"github.com":                            {},
		"objects.githubusercontent.com":         {},
		"release-assets.githubusercontent.com":  {},
		"github-releases.githubusercontent.com": {},
	}
	return &server{
		cfg:          cfg,
		client:       newDownloadClient(allowedHosts),
		latest:       newLatestResolver(cfg.GitHubToken),
		allowedHosts: allowedHosts,
	}
}

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func writeError(w http.ResponseWriter, err error) {
	var he *httpError
	if errors.As(err, &he) {
		http.Error(w, he.msg, he.status)
		return
	}
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func newDownloadClient(allowedHosts map[string]struct{}) *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirect to non-https URL is not allowed")
			}
			if req.URL.User != nil {
				return errors.New("redirect with userinfo is not allowed")
			}
			if _, ok := allowedHosts[strings.ToLower(req.URL.Hostname())]; !ok {
				return fmt.Errorf("redirect to disallowed host %q", req.URL.Hostname())
			}
			return nil
		},
	}
}

func (s *server) handleProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	owner, repo, rest, ok := parseTargetPath(r.URL.Path)
	if !ok {
		http.Error(w, proxyUsage(r), http.StatusBadRequest)
		return
	}
	if !s.cfg.ownerAllowed(owner) {
		http.Error(w, "owner is not allowed", http.StatusForbidden)
		return
	}

	target, err := s.releaseURL(r.Context(), owner, repo, rest)
	if err != nil {
		writeError(w, err)
		return
	}
	s.serveDownload(w, r, target)
}

func proxyUsage(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(forwardedProto(r), "https") {
		scheme = "https"
	}
	host := r.Host
	if !hostPattern.MatchString(host) {
		host = "<this-host>"
	}
	return fmt.Sprintf("usage: %s://%s/https://github.com/<owner>/<repo>/releases/...", scheme, host)
}

func forwardedProto(r *http.Request) string {
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.TrimSpace(proto)
}

func parseTargetPath(path string) (owner, repo, rest string, ok bool) {
	trimmed := strings.TrimLeft(path, "/")
	matches := targetPattern.FindStringSubmatch(trimmed)
	if matches == nil {
		return "", "", "", false
	}
	segments := strings.Split(matches[1], "/")
	if len(segments) < 3 {
		return "", "", "", false
	}
	owner, repo = segments[0], segments[1]
	if !ownerPattern.MatchString(owner) || !repoPattern.MatchString(repo) || repo == "." || repo == ".." {
		return "", "", "", false
	}
	return owner, repo, strings.Join(segments[2:], "/"), true
}

func validPathSegment(segment string) bool {
	return segment != "" && segment != "." && segment != ".."
}

func (s *server) releaseURL(ctx context.Context, owner, repo, rest string) (string, error) {
	segments := strings.Split(rest, "/")
	if len(segments) != 4 || segments[0] != "releases" || !validPathSegment(segments[2]) || !validPathSegment(segments[3]) {
		return "", &httpError{http.StatusBadRequest, "unsupported GitHub releases URL"}
	}

	switch {
	case segments[1] == "download":
		// Explicit release tag, forwarded as-is.
	case segments[1] == "latest" && segments[2] == "download":
		if strings.Contains(segments[3], latestPlaceholder) {
			resolved, err := s.latest.resolve(ctx, owner, repo, segments[3])
			if err != nil {
				return "", err
			}
			if err := s.validateDownloadURL(resolved); err != nil {
				return "", &httpError{http.StatusBadGateway, fmt.Sprintf("invalid asset URL from GitHub API: %v", err)}
			}
			return resolved, nil
		}
	default:
		return "", &httpError{http.StatusBadRequest, "unsupported GitHub releases URL"}
	}

	u := url.URL{
		Scheme: "https",
		Host:   "github.com",
		Path:   "/" + owner + "/" + repo + "/releases/" + segments[1] + "/" + segments[2] + "/" + segments[3],
	}
	return u.String(), nil
}

func (s *server) validateDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "https" {
		return fmt.Errorf("scheme %q is not https", u.Scheme)
	}
	if u.User != nil {
		return errors.New("userinfo is not allowed")
	}
	if _, ok := s.allowedHosts[strings.ToLower(u.Hostname())]; !ok {
		return fmt.Errorf("host %q is not allowed", u.Hostname())
	}
	return nil
}

func (s *server) serveDownload(w http.ResponseWriter, r *http.Request, target string) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, nil)
	if err != nil {
		http.Error(w, "invalid upstream URL", http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since", "Accept"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	req.Header.Set("User-Agent", "gh-proxy")

	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("upstream request failed: %v", err)
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.ContentLength > s.cfg.SizeLimit {
		http.Error(w, "file exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	}

	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, resp.Body); err != nil && r.Context().Err() == nil {
		log.Printf("stream response failed: %v", err)
	}
}

func copyResponseHeaders(dst, src http.Header) {
	for _, value := range src.Values("Connection") {
		for _, name := range strings.Split(value, ",") {
			if name = textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name)); name != "" {
				src.Del(name)
			}
		}
	}
	for _, name := range hopByHopHeaders {
		src.Del(name)
	}
	src.Del("Set-Cookie")
	for name, values := range src {
		for _, value := range values {
			dst.Add(name, value)
		}
	}
}
