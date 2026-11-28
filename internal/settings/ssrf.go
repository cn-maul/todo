package settings

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxEndpointRunes = 2048
	dnsLookupTimeout = 3 * time.Second
	dialTimeout      = 10 * time.Second
)

var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
}

// ValidateEndpoint normalizes an LLM base URL and rejects schemes and
// destinations that could reach internal metadata or non-HTTP services.
// Plain http is accepted only when allowHTTP is true (local Ollama).
//
// Named hosts are resolved for an early check; a DNS failure is not fatal at
// save time because the safe dialer validates the actual address on connect.
func ValidateEndpoint(ctx context.Context, raw string, allowHTTP bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint is required"}
	}
	if len([]rune(raw)) > maxEndpointRunes {
		return "", &ValidationError{Field: "endpoint", Message: fmt.Sprintf("endpoint must be at most %d characters", maxEndpointRunes)}
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint is not a valid URL"}
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return "", &ValidationError{
				Field:   "endpoint",
				Message: "http endpoints are disabled; set TODO_ALLOW_HTTP_LLM=true for a local model",
			}
		}
	default:
		return "", &ValidationError{Field: "endpoint", Message: "endpoint must use http or https"}
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint must include a host"}
	}
	if u.User != nil {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint must not contain credentials"}
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint must not contain a query or fragment"}
	}

	host := strings.ToLower(u.Hostname())
	if strings.ContainsAny(host, " \t\r\n") {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint host is invalid"}
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", &ValidationError{Field: "endpoint", Message: "endpoint port is invalid"}
		}
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		if forbiddenAddr(ip) {
			return "", &ValidationError{Field: "endpoint", Message: "endpoint points to a disallowed address"}
		}
	} else {
		lookupCtx, cancel := context.WithTimeout(ctx, dnsLookupTimeout)
		addrs, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host)
		cancel()
		if err == nil {
			for _, addr := range addrs {
				if forbiddenAddr(addr) {
					return "", &ValidationError{Field: "endpoint", Message: "endpoint resolves to a disallowed address"}
				}
			}
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}

	u.Scheme = scheme
	switch {
	case port != "":
		u.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		// An IPv6 literal without a port still needs brackets, otherwise
		// u.String() produces an unparseable URL such as https://::1/v1.
		u.Host = "[" + host + "]"
	default:
		u.Host = host
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	u.ForceQuery = false
	return strings.TrimRight(u.String(), "/"), nil
}

func forbiddenAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.Zone() != "" {
		return true
	}
	if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, prefix := range reservedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// newSafeHTTPClient returns a client whose dialer re-resolves every host and
// refuses metadata/link-local/reserved destinations. Proxy use is disabled
// so an HTTP(S)_PROXY environment variable cannot bypass the address checks.
// Redirects are also constrained: no https->http downgrade, no plain http
// unless explicitly allowed, and credentials never follow a cross-host hop.
func newSafeHTTPClient(allowHTTP bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = safeDialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 25 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.ForceAttemptHTTP2 = true
	// No client Timeout: rosetta bounds unary calls with context deadlines.
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.User != nil {
				return errors.New("redirect target must not contain credentials")
			}
			switch req.URL.Scheme {
			case "https":
			case "http":
				if !allowHTTP {
					return errors.New("redirect to http is not allowed")
				}
				if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" {
					return errors.New("refusing https to http redirect")
				}
			default:
				return errors.New("redirect target must use http or https")
			}
			if len(via) > 0 && !sameOrigin(via[len(via)-1].URL, req.URL) {
				// net/http strips Authorization/Cookie itself, but not
				// provider headers such as x-api-key.
				for _, h := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key", "Api-Key"} {
					req.Header.Del(h)
				}
			}
			return nil
		},
	}
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Hostname(), b.Hostname()) && effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("invalid dial address: %w", err)
	}
	host = strings.Trim(host, "[]")

	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		addrs, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("resolve LLM endpoint: %w", err)
		}
	}

	var lastErr error
	for _, addr := range addrs {
		addr = addr.Unmap()
		if forbiddenAddr(addr) {
			lastErr = errors.New("LLM endpoint address is not allowed")
			continue
		}
		if network == "tcp4" && !addr.Is4() {
			continue
		}
		if network == "tcp6" && !addr.Is6() {
			continue
		}
		dialer := net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("LLM endpoint has no allowed address")
	}
	return nil, lastErr
}
