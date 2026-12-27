package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseTargetPath(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		ok    bool
		owner string
		repo  string
		rest  string
	}{
		{
			name:  "https prefix",
			path:  "/https://github.com/wufeng5702/demonicmahjong-mod/releases/latest/download/a.zip",
			ok:    true,
			owner: "wufeng5702",
			repo:  "demonicmahjong-mod",
			rest:  "releases/latest/download/a.zip",
		},
		{
			name:  "host only",
			path:  "/github.com/o/r/releases/download/v1/a.zip",
			ok:    true,
			owner: "o",
			repo:  "r",
			rest:  "releases/download/v1/a.zip",
		},
		{
			name:  "collapsed slashes",
			path:  "/https:/github.com/o/r/releases/latest/download/a.zip",
			ok:    true,
			owner: "o",
			repo:  "r",
			rest:  "releases/latest/download/a.zip",
		},
		{
			name:  "case-insensitive scheme and host",
			path:  "//HTTPS://GitHub.com/o/r/releases/download/v1/a.zip",
			ok:    true,
			owner: "o",
			repo:  "r",
			rest:  "releases/download/v1/a.zip",
		},
		{
			name:  "http prefix normalized",
			path:  "/http://github.com/o/r/releases/download/v1/a.zip",
			ok:    true,
			owner: "o",
			repo:  "r",
			rest:  "releases/download/v1/a.zip",
		},
		{
			name:  "collapsed http prefix normalized",
			path:  "/http:/github.com/o/r/releases/download/v1/a.zip",
			ok:    true,
			owner: "o",
			repo:  "r",
			rest:  "releases/download/v1/a.zip",
		},
		{name: "other host", path: "/https://gitlab.com/o/r/releases/download/v1/a.zip"},
		{name: "missing repo and rest", path: "/https://github.com/o"},
		{name: "invalid owner", path: "/https://github.com/bad_owner/r/releases/download/v1/a.zip"},
		{name: "root", path: "/"},
		{name: "empty", path: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, repo, rest, ok := parseTargetPath(tt.path)
			if ok != tt.ok || owner != tt.owner || repo != tt.repo || rest != tt.rest {
				t.Fatalf("parseTargetPath(%q) = (%q, %q, %q, %v), want (%q, %q, %q, %v)",
					tt.path, owner, repo, rest, ok, tt.owner, tt.repo, tt.rest, tt.ok)
			}
		})
	}
}

func TestHTTPInputUsesHTTPSUpstream(t *testing.T) {
	owner, repo, rest, ok := parseTargetPath("/http://github.com/wufeng5702/demonicmahjong-mod/releases/download/v0.7.3/DemonicMahjongMod.zip")
	if !ok {
		t.Fatal("http target URL should be accepted")
	}
	s := newServer(newConfig("", nil, nil, "", 0))
	target, err := s.releaseURL(context.Background(), owner, repo, rest)
	if err != nil || !strings.HasPrefix(target, "https://github.com/") {
		t.Fatalf("releaseURL = (%q, %v), want https upstream URL", target, err)
	}
}

func TestReleaseURL(t *testing.T) {
	s := newServer(newConfig("", nil, nil, "", 0))
	ctx := context.Background()

	tests := []struct {
		name   string
		rest   string
		want   string
		status int
	}{
		{
			name: "explicit tag",
			rest: "releases/download/v0.7.3/DemonicMahjongMod.zip",
			want: "https://github.com/wufeng5702/demonicmahjong-mod/releases/download/v0.7.3/DemonicMahjongMod.zip",
		},
		{
			name: "latest without placeholder is passed through",
			rest: "releases/latest/download/DemonicMahjongMod.zip",
			want: "https://github.com/wufeng5702/demonicmahjong-mod/releases/latest/download/DemonicMahjongMod.zip",
		},
		{
			name: "asset name with spaces is escaped",
			rest: "releases/download/v1/My App.zip",
			want: "https://github.com/wufeng5702/demonicmahjong-mod/releases/download/v1/My%20App.zip",
		},
		{name: "unsupported path", rest: "issues/1", status: http.StatusBadRequest},
		{name: "missing asset", rest: "releases/download/v1", status: http.StatusBadRequest},
		{name: "extra segment", rest: "releases/download/v1/a/b.zip", status: http.StatusBadRequest},
		{name: "dot-dot tag", rest: "releases/download/../a.zip", status: http.StatusBadRequest},
		{name: "unknown latest subpath", rest: "releases/latest/edit/a.zip", status: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.releaseURL(ctx, "wufeng5702", "demonicmahjong-mod", tt.rest)
			if tt.status != 0 {
				var he *httpError
				if !errors.As(err, &he) || he.status != tt.status {
					t.Fatalf("releaseURL error = %v, want status %d", err, tt.status)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("releaseURL = (%q, %v), want (%q, nil)", got, err, tt.want)
			}
		})
	}
}

func TestDownloadClientRedirectPolicy(t *testing.T) {
	tests := []struct {
		name     string
		location string
		wantErr  string
	}{
		{"disallowed host", "https://evil.example/asset.zip", "disallowed host"},
		{"plain http", "http://github.com/asset.zip", "non-https"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, tt.location, http.StatusFound)
			}))
			defer srv.Close()

			client := newDownloadClient(map[string]struct{}{"127.0.0.1": {}, "github.com": {}})
			_, err := client.Get(srv.URL)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestProxyUsage(t *testing.T) {
	tests := []struct {
		name   string
		target string
		proto  string
		host   string
		want   string
	}{
		{
			name:   "plain http",
			target: "http://127.0.0.1:8080/bad",
			want:   "usage: http://127.0.0.1:8080/https://github.com/<owner>/<repo>/releases/...",
		},
		{
			name:   "https request",
			target: "https://gh-proxy.wufeng.site/bad",
			want:   "usage: https://gh-proxy.wufeng.site/https://github.com/<owner>/<repo>/releases/...",
		},
		{
			name:   "forwarded https proto",
			target: "http://gh-proxy.wufeng.site/bad",
			proto:  "https, http",
			want:   "usage: https://gh-proxy.wufeng.site/https://github.com/<owner>/<repo>/releases/...",
		},
		{
			name:   "invalid host is hidden",
			target: "http://example.com/bad",
			host:   "bad host",
			want:   "usage: http://<this-host>/https://github.com/<owner>/<repo>/releases/...",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tt.target, nil)
			if tt.proto != "" {
				r.Header.Set("X-Forwarded-Proto", tt.proto)
			}
			if tt.host != "" {
				r.Host = tt.host
			}
			if got := proxyUsage(r); got != tt.want {
				t.Fatalf("proxyUsage = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCopyResponseHeaders(t *testing.T) {
	src := http.Header{}
	src.Set("Accept-Ranges", "bytes")
	src.Set("Content-Disposition", `attachment; filename="app.zip"`)
	src.Set("Content-Length", "123")
	src.Set("Content-Range", "bytes 0-122/123")
	src.Set("Content-Type", "application/zip")
	src.Set("ETag", `"abc"`)
	src.Set("Last-Modified", "Wed, 23 Dec 2026 16:42:46 GMT")
	src.Set("Content-Security-Policy", strings.Repeat("default-src 'none'; ", 300))
	src.Set("Set-Cookie", "session=secret")
	src.Set("X-Upstream-Only", "ignored")

	dst := http.Header{}
	copyResponseHeaders(dst, src)

	for _, name := range proxyResponseHeaders {
		if got, want := dst.Get(name), src.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Content-Security-Policy", "Set-Cookie", "X-Upstream-Only"} {
		if got := dst.Get(name); got != "" {
			t.Errorf("unexpected forwarded header %s = %q", name, got)
		}
	}
}

func TestProxyHandler(t *testing.T) {
	var apiCalls atomic.Int32
	var assetSrv *httptest.Server
	assetSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/wufeng5702/demonicmahjong-mod/releases/latest":
			apiCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"assets": []releaseAsset{
					{Name: "DemonicMahjongMod-v0.7.3.zip", BrowserDownloadURL: assetSrv.URL + "/download/v0.7.3/DemonicMahjongMod-v0.7.3.zip"},
					{Name: "DemonicMahjongMod-v0.7.3.zip.sha256", BrowserDownloadURL: assetSrv.URL + "/download/v0.7.3/DemonicMahjongMod-v0.7.3.zip.sha256"},
				},
			})
		case "/download/v0.7.3/DemonicMahjongMod-v0.7.3.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="DemonicMahjongMod-v0.7.3.zip"`)
			if r.Header.Get("Range") == "bytes=0-4" {
				w.Header().Set("Content-Range", "bytes 0-4/11")
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Content-Length", "5")
				w.WriteHeader(http.StatusPartialContent)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte("hello"))
				}
				return
			}
			w.Header().Set("Content-Length", "11")
			if r.Method != http.MethodHead {
				_, _ = w.Write([]byte("zip-content"))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer assetSrv.Close()

	cfg := newConfig("", []string{"wufeng5702"}, nil, "", 1<<20)
	s := newServer(cfg)
	s.allowedHosts["127.0.0.1"] = struct{}{}
	s.client = assetSrv.Client()
	s.latest.baseURL = assetSrv.URL
	s.latest.client = assetSrv.Client()

	handler := s.routes()
	do := func(method, target string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	const base = "/https://github.com/wufeng5702/demonicmahjong-mod/releases/latest/download/"

	rec := do(http.MethodGet, base+"DemonicMahjongMod-@latest.zip", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "zip-content" {
		t.Fatalf("GET status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/zip" {
		t.Errorf("Content-Type = %q, want application/zip", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "DemonicMahjongMod-v0.7.3.zip") {
		t.Errorf("Content-Disposition = %q", got)
	}
	if apiCalls.Load() != 1 {
		t.Fatalf("api calls = %d, want 1", apiCalls.Load())
	}

	// Percent-encoded placeholder resolves to the same template and uses the cache.
	rec = do(http.MethodGet, base+"DemonicMahjongMod-%40latest.zip", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "zip-content" {
		t.Fatalf("encoded GET status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if apiCalls.Load() != 1 {
		t.Fatalf("api calls = %d, want 1", apiCalls.Load())
	}

	// Range requests are forwarded and return 206.
	rec = do(http.MethodGet, base+"DemonicMahjongMod-@latest.zip", map[string]string{"Range": "bytes=0-4"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "hello" {
		t.Fatalf("range GET status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 0-4/11" {
		t.Errorf("Content-Range = %q, want bytes 0-4/11", got)
	}

	// HEAD returns headers without a body.
	rec = do(http.MethodHead, base+"DemonicMahjongMod-@latest.zip", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD status = %d, body len = %d", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Length"); got != "11" {
		t.Errorf("HEAD Content-Length = %q, want 11", got)
	}

	// No match and ambiguous templates.
	rec = do(http.MethodGet, base+"DemonicMahjongMod-@latest.tar.gz", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("no-match status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	rec = do(http.MethodGet, base+"DemonicMahjongMod-@latest", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "sha256") {
		t.Errorf("ambiguous status = %d, body = %q", rec.Code, rec.Body.String())
	}

	// Owner not in a non-empty allow list.
	rec = do(http.MethodGet, "/https://github.com/someone-else/app/releases/latest/download/app-@latest.zip", nil)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-allowed owner status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	// Unsupported path and method.
	rec = do(http.MethodGet, "/https://github.com/wufeng5702/demonicmahjong-mod/issues/1", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unsupported path status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	rec = do(http.MethodPost, base+"DemonicMahjongMod-@latest.zip", nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST status = %d, Allow = %q", rec.Code, rec.Header().Get("Allow"))
	}

	// Size limit is enforced against the upstream Content-Length.
	cfg.SizeLimit = 5
	rec = do(http.MethodGet, base+"DemonicMahjongMod-@latest.zip", nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	cfg.SizeLimit = 1 << 20

	// Health check.
	rec = do(http.MethodGet, "/healthz", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Errorf("healthz status = %d, body = %q", rec.Code, rec.Body.String())
	}

	if apiCalls.Load() != 1 {
		t.Errorf("api calls = %d, want 1", apiCalls.Load())
	}
}
