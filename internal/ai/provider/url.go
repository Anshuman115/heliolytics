package provider

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var tailscale = netip.MustParsePrefix("100.64.0.0/10")

// CleanURL checks an address the owner typed and returns its stored form.
// Plain http is allowed only for a private or local host.
func CleanURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.ContainsAny(raw, "?#") {
		return "", errors.New("provider: address has a query or fragment")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" {
		return "", errors.New("provider: not a full address")
	}
	if u.User != nil {
		return "", errors.New("provider: address has a user name")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errors.New("provider: bad port")
		}
	}
	u.Host = strings.ToLower(u.Host)
	switch u.Scheme {
	case "https":
	case "http":
		if !localHost(u.Hostname()) {
			return "", errors.New("provider: http is only for a private address")
		}
	default:
		return "", errors.New("provider: address must start with https")
	}
	clean := strings.TrimRight(u.String(), "/")
	for _, route := range []string{"/chat/completions", "/responses"} {
		clean = strings.TrimSuffix(clean, route)
	}
	return strings.TrimRight(clean, "/"), nil
}

func localHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate() || tailscale.Contains(ip)
	}
	if strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	// Resolvers read a bare number as an IPv4 address, which can be public.
	_, err := strconv.ParseUint(host, 0, 64)
	return !strings.Contains(host, ".") && !strings.Contains(host, ":") && err != nil
}
