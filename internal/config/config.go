// Package config loads API settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

const (
	defaultRateLimitPerMin        = 120
	defaultRateLimitPerKeyPerMin  = 600
	defaultRequestTimeoutSeconds  = 90
	defaultMaxConcurrentBodyReads = 2

	maxRequestTimeoutSeconds = defaultRequestTimeoutSeconds
	defaultAddr              = ":8080"

	// MaxRequestTimeout is the longest REQUEST_TIMEOUT_SECONDS Load accepts.
	MaxRequestTimeout = maxRequestTimeoutSeconds * time.Second
)

type Config struct {
	Addr                   string
	DBURL                  string
	Keys                   auth.KeySet
	RateLimitPerMin        int
	RateLimitPerKeyPerMin  int
	RequestTimeout         time.Duration
	MaxConcurrentBodyReads int
	TrustProxy             bool
	TrustedProxyCIDRs      []netip.Prefix
	Commit                 string
	BuiltAt                string
}

func Defaults() Config {
	return Config{
		Addr:                   defaultAddr,
		RateLimitPerMin:        defaultRateLimitPerMin,
		RateLimitPerKeyPerMin:  defaultRateLimitPerKeyPerMin,
		RequestTimeout:         defaultRequestTimeoutSeconds * time.Second,
		MaxConcurrentBodyReads: defaultMaxConcurrentBodyReads,
	}
}

var keyEnvNames = map[string]string{
	auth.KidWeb:   "HELIOLYTICS_WEB_API_KEY",
	auth.KidPhone: "HELIOLYTICS_PHONE_API_KEY",
}

func Load() (Config, error) {
	cfg := Defaults()

	var err error
	if cfg.DBURL, err = requiredEnv("DATABASE_URL"); err != nil {
		return Config{}, err
	}
	web, err := requiredEnv(keyEnvNames[auth.KidWeb])
	if err != nil {
		return Config{}, err
	}
	phone, err := requiredEnv(keyEnvNames[auth.KidPhone])
	if err != nil {
		return Config{}, err
	}
	if cfg.Keys, err = auth.ParseKeys(web, phone); err != nil {
		var keyErr *auth.KeyError
		if errors.As(err, &keyErr) {
			return Config{}, fmt.Errorf("config: %s: %w", keyEnvNames[keyErr.Kid], keyErr.Err)
		}
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if cfg.Addr, err = addrEnv(); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitPerMin, err = positiveIntEnv("RATE_LIMIT_PER_MIN", cfg.RateLimitPerMin, 0); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitPerKeyPerMin, err = positiveIntEnv("RATE_LIMIT_PER_KEY_PER_MIN", cfg.RateLimitPerKeyPerMin, 0); err != nil {
		return Config{}, err
	}
	timeout, err := positiveIntEnv("REQUEST_TIMEOUT_SECONDS", int(cfg.RequestTimeout/time.Second), maxRequestTimeoutSeconds)
	if err != nil {
		return Config{}, err
	}
	cfg.RequestTimeout = time.Duration(timeout) * time.Second
	if cfg.MaxConcurrentBodyReads, err = positiveIntEnv("MAX_CONCURRENT_BODY_READS", cfg.MaxConcurrentBodyReads, 0); err != nil {
		return Config{}, err
	}
	if cfg.TrustProxy, err = boolEnv("TRUST_PROXY", false); err != nil {
		return Config{}, err
	}
	if cfg.TrustedProxyCIDRs, err = cidrEnv("TRUSTED_PROXY_CIDRS"); err != nil {
		return Config{}, err
	}
	if cfg.TrustProxy && len(cfg.TrustedProxyCIDRs) == 0 {
		return Config{}, errors.New("config: TRUSTED_PROXY_CIDRS is required when TRUST_PROXY is true")
	}
	return cfg, nil
}

func addrEnv() (string, error) {
	value, ok := os.LookupEnv("ADDR")
	if !ok {
		return defaultAddr, nil
	}
	if value == "" {
		return "", errors.New("config: ADDR must not be empty")
	}
	return value, nil
}

// HealthURL returns the loopback /health URL for the port in ADDR. It reads
// only ADDR, so it works without the server credentials.
func HealthURL() (string, error) {
	addr, err := addrEnv()
	if err != nil {
		return "", err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("config: ADDR is not host:port: %w", err)
	}
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/health", nil
}

func requiredEnv(name string) (string, error) {
	value, ok := os.LookupEnv(name)
	if !ok || value == "" {
		return "", fmt.Errorf("config: %s is required", name)
	}
	return value, nil
}

func positiveIntEnv(name string, def, max int) (int, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return def, nil
	}
	if value == "" {
		return 0, fmt.Errorf("config: %s must not be empty", name)
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer", name)
	}
	if n <= 0 {
		return 0, fmt.Errorf("config: %s must be positive", name)
	}
	if max > 0 && n > max {
		return 0, fmt.Errorf("config: %s must be at most %d", name, max)
	}
	return n, nil
}

func boolEnv(name string, def bool) (bool, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return def, nil
	}
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("config: %s must be true or false", name)
}

func cidrEnv(name string) ([]netip.Prefix, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	out := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("config: %s has an empty entry", name)
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil || prefix.Addr().Zone() != "" {
			return nil, fmt.Errorf("config: %s has an invalid CIDR", name)
		}
		out = append(out, prefix.Masked())
	}
	return out, nil
}
