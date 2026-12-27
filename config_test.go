package main

import "testing"

func TestOwnerAllowed(t *testing.T) {
	tests := []struct {
		name  string
		allow []string
		block []string
		owner string
		want  bool
	}{
		{"empty lists allow all", nil, nil, "anyone", true},
		{"block list denies", nil, []string{"spammer"}, "Spammer", false},
		{"block list allows others", nil, []string{"spammer"}, "wufeng5702", true},
		{"allow list allows listed owner", []string{"wufeng5702"}, nil, "wufeng5702", true},
		{"allow list is case-insensitive", []string{"WuFeng5702"}, nil, "wufeng5702", true},
		{"allow list rejects others", []string{"wufeng5702"}, nil, "someone", false},
		{"allow list is exact, not prefix", []string{"wufeng"}, nil, "wufeng5702", false},
		{"block wins over allow", []string{"wufeng5702"}, []string{"wufeng5702"}, "wufeng5702", false},
		{"whitespace and empty entries ignored", []string{" wufeng5702 ", ""}, nil, "wufeng5702", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newConfig("", tt.allow, tt.block, "", 0)
			if got := cfg.ownerAllowed(tt.owner); got != tt.want {
				t.Fatalf("ownerAllowed(%q) = %v, want %v", tt.owner, got, tt.want)
			}
		})
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("LISTEN_ADDR", ":9090")
	t.Setenv("ALLOW_LIST", "wufeng5702, Foo ")
	t.Setenv("BLOCK_LIST", "bar")
	t.Setenv("GITHUB_TOKEN", " secret ")
	t.Setenv("SIZE_LIMIT", "1234")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9090" || cfg.GitHubToken != "secret" || cfg.SizeLimit != 1234 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.ownerAllowed("wufeng5702") || !cfg.ownerAllowed("foo") || cfg.ownerAllowed("bar") || cfg.ownerAllowed("other") {
		t.Fatalf("unexpected allow/block behavior: %+v", cfg)
	}
}

func TestLoadConfigRejectsInvalidSizeLimit(t *testing.T) {
	t.Setenv("SIZE_LIMIT", "not-a-number")
	if _, err := loadConfig(); err == nil {
		t.Fatal("expected error for invalid SIZE_LIMIT")
	}
}
