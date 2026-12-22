package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

var configEnvs = []string{
	"DATABASE_URL",
	"ADDR",
	"RATE_LIMIT_PER_MIN",
	"RATE_LIMIT_PER_DEVICE_PER_MIN",
	"REQUEST_TIMEOUT_SECONDS",
	"MAX_CONCURRENT_BODY_READS",
	"TRUST_PROXY",
	"TRUSTED_PROXY_CIDRS",
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range configEnvs {
		t.Setenv(name, "unused")
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("Unsetenv(%s): %v", name, err)
		}
	}
}

func loadWith(t *testing.T, overrides map[string]string) error {
	t.Helper()
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://app@127.0.0.1:5432/heliolytics")
	for name, value := range overrides {
		t.Setenv(name, value)
	}
	_, err := Load()
	return err
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://app@127.0.0.1:5432/heliolytics")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8080" {
		t.Fatalf("Addr = %q", cfg.Addr)
	}
	if cfg.RateLimitPerMin != 120 {
		t.Fatalf("RateLimitPerMin = %d", cfg.RateLimitPerMin)
	}
	if cfg.RateLimitPerDevicePerMin != 600 {
		t.Fatalf("RateLimitPerDevicePerMin = %d", cfg.RateLimitPerDevicePerMin)
	}
	if cfg.RequestTimeout != 90*time.Second {
		t.Fatalf("RequestTimeout = %s", cfg.RequestTimeout)
	}
	if cfg.MaxConcurrentBodyReads != 2 {
		t.Fatalf("MaxConcurrentBodyReads = %d", cfg.MaxConcurrentBodyReads)
	}
	if cfg.TrustProxy {
		t.Fatal("TrustProxy defaulted to true")
	}
	if len(cfg.TrustedProxyCIDRs) != 0 {
		t.Fatalf("TrustedProxyCIDRs = %v", cfg.TrustedProxyCIDRs)
	}
	if cfg.Commit != "" || cfg.BuiltAt != "" {
		t.Fatalf("build metadata defaulted: %q %q", cfg.Commit, cfg.BuiltAt)
	}
}

func TestLoadOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://app@127.0.0.1:5432/heliolytics")
	t.Setenv("ADDR", "127.0.0.1:9090")
	t.Setenv("RATE_LIMIT_PER_MIN", "5")
	t.Setenv("RATE_LIMIT_PER_DEVICE_PER_MIN", "7")
	t.Setenv("REQUEST_TIMEOUT_SECONDS", "30")
	t.Setenv("MAX_CONCURRENT_BODY_READS", "3")
	t.Setenv("TRUST_PROXY", "true")
	t.Setenv("TRUSTED_PROXY_CIDRS", "127.0.0.1/32, ::1/128")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9090" || cfg.RateLimitPerMin != 5 || cfg.RateLimitPerDevicePerMin != 7 {
		t.Fatalf("address or rates ignored: %+v", cfg)
	}
	if cfg.RequestTimeout != 30*time.Second || cfg.MaxConcurrentBodyReads != 3 {
		t.Fatalf("timeout or slots ignored: %+v", cfg)
	}
	if !cfg.TrustProxy || len(cfg.TrustedProxyCIDRs) != 2 {
		t.Fatalf("proxy settings ignored: %v %v", cfg.TrustProxy, cfg.TrustedProxyCIDRs)
	}
	if got := cfg.TrustedProxyCIDRs[0].String(); got != "127.0.0.1/32" {
		t.Fatalf("first CIDR = %q", got)
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	clearEnv(t)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("missing DATABASE_URL: %v", err)
	}
}

func TestLoadRejectsInvalidOverrides(t *testing.T) {
	cases := map[string]map[string]string{
		"zero rate":            {"RATE_LIMIT_PER_MIN": "0"},
		"negative rate":        {"RATE_LIMIT_PER_DEVICE_PER_MIN": "-5"},
		"non numeric rate":     {"RATE_LIMIT_PER_MIN": "fast"},
		"empty rate":           {"RATE_LIMIT_PER_MIN": ""},
		"non numeric timeout":  {"REQUEST_TIMEOUT_SECONDS": "soon"},
		"zero timeout":         {"REQUEST_TIMEOUT_SECONDS": "0"},
		"ninety one timeout":   {"REQUEST_TIMEOUT_SECONDS": "91"},
		"overflow slots":       {"MAX_CONCURRENT_BODY_READS": "99999999999999999999999"},
		"zero slots":           {"MAX_CONCURRENT_BODY_READS": "0"},
		"bad boolean":          {"TRUST_PROXY": "TRUE"},
		"trusted without CIDR": {"TRUST_PROXY": "true"},
		"bad CIDR":             {"TRUSTED_PROXY_CIDRS": "127.0.0.1"},
		"empty CIDR entry":     {"TRUSTED_PROXY_CIDRS": "127.0.0.1/32,,"},
		"empty address":        {"ADDR": ""},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			if err := loadWith(t, overrides); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestHealthURL(t *testing.T) {
	cases := []struct {
		name, addr, want string
		unset            bool
	}{
		{name: "default", unset: true, want: "http://127.0.0.1:8080/health"},
		{name: "port only", addr: ":9090", want: "http://127.0.0.1:9090/health"},
		{name: "unspecified v4", addr: "0.0.0.0:9090", want: "http://127.0.0.1:9090/health"},
		{name: "unspecified v6", addr: "[::]:9090", want: "http://127.0.0.1:9090/health"},
		{name: "loopback", addr: "127.0.0.1:9090", want: "http://127.0.0.1:9090/health"},
		{name: "v6 host", addr: "[::1]:9090", want: "http://[::1]:9090/health"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			if !tc.unset {
				t.Setenv("ADDR", tc.addr)
			}
			got, err := HealthURL()
			if err != nil || got != tc.want {
				t.Fatalf("HealthURL = %q, %v; want %q", got, err, tc.want)
			}
		})
	}

	for _, addr := range []string{"", "9090"} {
		clearEnv(t)
		t.Setenv("ADDR", addr)
		if _, err := HealthURL(); err == nil {
			t.Fatalf("ADDR %q accepted", addr)
		}
	}
}
