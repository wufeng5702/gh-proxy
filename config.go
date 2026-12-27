package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	defaultAddr      = ":8080"
	defaultSizeLimit = int64(10 << 30) // 10 GiB
)

// Config holds runtime settings loaded from environment variables.
type Config struct {
	Addr        string
	GitHubToken string
	SizeLimit   int64

	allow map[string]struct{}
	block map[string]struct{}
}

func loadConfig() (*Config, error) {
	sizeLimit := defaultSizeLimit
	if raw := strings.TrimSpace(os.Getenv("SIZE_LIMIT")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid SIZE_LIMIT %q", raw)
		}
		sizeLimit = n
	}

	addr := strings.TrimSpace(os.Getenv("LISTEN_ADDR"))
	if addr == "" {
		addr = defaultAddr
	}

	return newConfig(
		addr,
		strings.Split(os.Getenv("ALLOW_LIST"), ","),
		strings.Split(os.Getenv("BLOCK_LIST"), ","),
		strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		sizeLimit,
	), nil
}

func newConfig(addr string, allowList, blockList []string, token string, sizeLimit int64) *Config {
	if addr == "" {
		addr = defaultAddr
	}
	if sizeLimit <= 0 {
		sizeLimit = defaultSizeLimit
	}
	return &Config{
		Addr:        addr,
		GitHubToken: token,
		SizeLimit:   sizeLimit,
		allow:       toOwnerSet(allowList),
		block:       toOwnerSet(blockList),
	}
}

func toOwnerSet(names []string) map[string]struct{} {
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return set
}

// ownerAllowed reports whether requests for the GitHub owner may be proxied.
// A matching block entry always denies access. Otherwise a non-empty allow
// list restricts access to its entries; an empty allow list allows all owners.
func (c *Config) ownerAllowed(owner string) bool {
	owner = strings.ToLower(owner)
	if _, blocked := c.block[owner]; blocked {
		return false
	}
	if len(c.allow) == 0 {
		return true
	}
	_, allowed := c.allow[owner]
	return allowed
}
