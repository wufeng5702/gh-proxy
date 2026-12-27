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

func TestCompileAssetTemplate(t *testing.T) {
	re, err := compileAssetTemplate("DemonicMahjongMod-@latest.zip")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"DemonicMahjongMod-v0.7.3.zip",
		"DemonicMahjongMod-0.7.3.zip",
		"DemonicMahjongMod-@latest.zip",
	} {
		if !re.MatchString(name) {
			t.Errorf("expected %q to match", name)
		}
	}
	for _, name := range []string{
		"DemonicMahjongMod-v0.7.3.zip.sha256",
		"DemonicMahjongMod-.zip",
		"prefix-DemonicMahjongMod-v0.7.3.zip",
	} {
		if re.MatchString(name) {
			t.Errorf("expected %q not to match", name)
		}
	}

	re, err = compileAssetTemplate("app.v1+@latest-linux.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if !re.MatchString("app.v1+1.2.3-linux.tar.gz") || re.MatchString("appXv1+1.2.3-linux.tar.gz") {
		t.Error("literal regexp characters must be quoted")
	}

	re, err = compileAssetTemplate("app-@latest-@latest.zip")
	if err != nil {
		t.Fatal(err)
	}
	if !re.MatchString("app-1.0-2.0.zip") {
		t.Error("expected multiple placeholders to match")
	}

	if _, err := compileAssetTemplate("no-placeholder.zip"); err == nil {
		t.Error("expected error for template without placeholder")
	}
}

func TestLatestResolverResolve(t *testing.T) {
	const dlURL = "https://github.com/wufeng5702/demonicmahjong-mod/releases/download/v0.7.3/DemonicMahjongMod-v0.7.3.zip"

	var apiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/wufeng5702/demonicmahjong-mod/releases/latest" {
			http.NotFound(w, r)
			return
		}
		apiCalls.Add(1)
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("unexpected Accept header: %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-token" {
			t.Errorf("unexpected Authorization header: %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.7.3",
			"assets": []releaseAsset{
				{Name: "DemonicMahjongMod-v0.7.3.zip", BrowserDownloadURL: dlURL},
				{Name: "DemonicMahjongMod-v0.7.3.zip.sha256", BrowserDownloadURL: dlURL + ".sha256"},
			},
		})
	}))
	defer srv.Close()

	lr := newLatestResolver("secret-token")
	lr.baseURL = srv.URL
	lr.client = srv.Client()
	ctx := context.Background()

	got, err := lr.resolve(ctx, "wufeng5702", "demonicmahjong-mod", "DemonicMahjongMod-@latest.zip")
	if err != nil || got != dlURL {
		t.Fatalf("resolve = (%q, %v), want (%q, nil)", got, err, dlURL)
	}
	if apiCalls.Load() != 1 {
		t.Fatalf("api calls = %d, want 1", apiCalls.Load())
	}

	// Same repository with different owner casing is served from cache.
	got, err = lr.resolve(ctx, "WuFeng5702", "demonicmahjong-mod", "DemonicMahjongMod-@latest.zip")
	if err != nil || got != dlURL {
		t.Fatalf("cached resolve = (%q, %v), want (%q, nil)", got, err, dlURL)
	}
	if apiCalls.Load() != 1 {
		t.Fatalf("api calls after cached resolve = %d, want 1", apiCalls.Load())
	}

	var he *httpError
	if _, err := lr.resolve(ctx, "wufeng5702", "demonicmahjong-mod", "DemonicMahjongMod-@latest.tar.gz"); !errors.As(err, &he) || he.status != http.StatusNotFound {
		t.Errorf("no-match error = %v, want 404", err)
	}

	he = nil
	_, err = lr.resolve(ctx, "wufeng5702", "demonicmahjong-mod", "DemonicMahjongMod-@latest")
	if !errors.As(err, &he) || he.status != http.StatusConflict || !strings.Contains(he.msg, "sha256") {
		t.Errorf("ambiguous resolve error = %v, want 409 listing candidates", err)
	}

	he = nil
	if _, err := lr.resolve(ctx, "wufeng5702", "demonicmahjong-mod", "DemonicMahjongMod.zip"); !errors.As(err, &he) || he.status != http.StatusBadRequest {
		t.Errorf("template without placeholder error = %v, want 400", err)
	}

	if apiCalls.Load() != 1 {
		t.Errorf("api calls = %d, want 1", apiCalls.Load())
	}
}

func TestLatestResolverUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()

	lr := newLatestResolver("")
	lr.baseURL = srv.URL
	lr.client = srv.Client()

	_, err := lr.resolve(context.Background(), "wufeng5702", "demonicmahjong-mod", "DemonicMahjongMod-@latest.zip")
	var he *httpError
	if !errors.As(err, &he) || he.status != http.StatusBadGateway {
		t.Fatalf("error = %v, want 502", err)
	}
}
