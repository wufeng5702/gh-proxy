package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// latestPlaceholder is replaced by the matching part of a real asset name
	// in /releases/latest/download/<asset> URLs.
	latestPlaceholder = "@latest"
	latestTTL         = 10 * time.Minute
	latestCacheLimit  = 512
)

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type latestCacheEntry struct {
	assets    []releaseAsset
	expiresAt time.Time
}

type latestResolver struct {
	baseURL string
	token   string
	client  *http.Client
	ttl     time.Duration

	mu    sync.Mutex
	cache map[string]latestCacheEntry
}

func newLatestResolver(token string) *latestResolver {
	return &latestResolver{
		baseURL: "https://api.github.com",
		token:   token,
		client:  &http.Client{Timeout: 15 * time.Second},
		ttl:     latestTTL,
		cache:   make(map[string]latestCacheEntry),
	}
}

// resolve finds the single asset of the latest release whose name matches the
// placeholder template and returns its real download URL.
func (lr *latestResolver) resolve(ctx context.Context, owner, repo, template string) (string, error) {
	pattern, err := compileAssetTemplate(template)
	if err != nil {
		return "", &httpError{http.StatusBadRequest, err.Error()}
	}

	assets, err := lr.assets(ctx, owner, repo)
	if err != nil {
		return "", &httpError{http.StatusBadGateway, fmt.Sprintf("resolve latest release: %v", err)}
	}

	var matched []releaseAsset
	for _, asset := range assets {
		if pattern.MatchString(asset.Name) {
			matched = append(matched, asset)
		}
	}

	switch len(matched) {
	case 0:
		return "", &httpError{http.StatusNotFound, fmt.Sprintf("no asset in latest release matches %q", template)}
	case 1:
		return matched[0].BrowserDownloadURL, nil
	default:
		names := make([]string, len(matched))
		for i, asset := range matched {
			names[i] = asset.Name
		}
		return "", &httpError{http.StatusConflict, fmt.Sprintf("multiple assets in latest release match %q: %s", template, strings.Join(names, ", "))}
	}
}

// compileAssetTemplate turns a file name template into an anchored regexp where
// each placeholder matches any non-empty string without a slash.
func compileAssetTemplate(template string) (*regexp.Regexp, error) {
	parts := strings.Split(template, latestPlaceholder)
	if len(parts) < 2 {
		return nil, fmt.Errorf("template %q has no %s placeholder", template, latestPlaceholder)
	}
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	return regexp.Compile("^" + strings.Join(parts, "[^/]+") + "$")
}

func (lr *latestResolver) assets(ctx context.Context, owner, repo string) ([]releaseAsset, error) {
	key := strings.ToLower(owner + "/" + repo)
	now := time.Now()

	lr.mu.Lock()
	if entry, ok := lr.cache[key]; ok && now.Before(entry.expiresAt) {
		lr.mu.Unlock()
		return entry.assets, nil
	}
	lr.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	assets, err := lr.fetch(ctx, owner, repo)
	if err != nil {
		return nil, err
	}

	lr.mu.Lock()
	if len(lr.cache) >= latestCacheLimit {
		for k, entry := range lr.cache {
			if !now.Before(entry.expiresAt) {
				delete(lr.cache, k)
			}
		}
	}
	lr.cache[key] = latestCacheEntry{assets: assets, expiresAt: now.Add(lr.ttl)}
	lr.mu.Unlock()
	return assets, nil
}

func (lr *latestResolver) fetch(ctx context.Context, owner, repo string) ([]releaseAsset, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", strings.TrimRight(lr.baseURL, "/"), url.PathEscape(owner), url.PathEscape(repo))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gh-proxy-go")
	if lr.token != "" {
		req.Header.Set("Authorization", "Bearer "+lr.token)
	}

	resp, err := lr.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("repository or latest release not found")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github API %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	var release struct {
		Assets []releaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}
	return release.Assets, nil
}
