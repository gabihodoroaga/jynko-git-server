package governance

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
	"syscall"
	"time"
	"unicode"
)

const (
	// MaxHookResponseBytes caps how many bytes are read from external pre-receive or webhook HTTP responses (64 KiB).
	MaxHookResponseBytes = 64 * 1024

	// MaxHookErrorMessageChars caps the length of external hook error messages echoed back to Git clients.
	MaxHookErrorMessageChars = 512
)

// ErrBlockedHookURL is returned when an outbound hook or webhook URL targets a disallowed scheme, host, or non-public IP.
var ErrBlockedHookURL = errors.New("blocked outbound hook URL")

var blockedIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// CheckPublicIP returns nil only if `addr` is a valid, globally routable unicast IP address
// (rejecting loopback, RFC1918 private, CGNAT, link-local / 169.254.169.254 metadata, NAT64, multicast, and reserved ranges).
func CheckPublicIP(addr netip.Addr) error {
	if !addr.IsValid() {
		return fmt.Errorf("%w: invalid IP address", ErrBlockedHookURL)
	}
	unmapped := addr.Unmap()
	if unmapped.IsLoopback() ||
		unmapped.IsPrivate() ||
		unmapped.IsLinkLocalUnicast() ||
		unmapped.IsLinkLocalMulticast() ||
		unmapped.IsMulticast() ||
		unmapped.IsUnspecified() {
		return fmt.Errorf("%w: non-public IP address %s is not allowed", ErrBlockedHookURL, unmapped.String())
	}
	for _, prefix := range blockedIPPrefixes {
		if prefix.Contains(unmapped) {
			return fmt.Errorf("%w: IP address %s falls within restricted range %s", ErrBlockedHookURL, unmapped.String(), prefix.String())
		}
	}
	return nil
}

// ValidateOutboundHookURL validates that `rawURL` uses `http` or `https`, has no embedded credentials,
// and does not target localhost, cloud metadata hostnames, obfuscated numeric IPs, or non-public IP literals.
func ValidateOutboundHookURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: URL is empty", ErrBlockedHookURL)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed URL: %v", ErrBlockedHookURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q is not allowed (must be http or https)", ErrBlockedHookURL, u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: embedded URL credentials are not allowed", ErrBlockedHookURL)
	}

	rawHost := strings.TrimSpace(u.Hostname())
	host := strings.TrimSuffix(strings.ToLower(rawHost), ".")
	if host == "" {
		return nil, fmt.Errorf("%w: hostname is required", ErrBlockedHookURL)
	}

	if portStr := u.Port(); portStr != "" {
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum < 1 || portNum > 65535 {
			return nil, fmt.Errorf("%w: invalid port %q", ErrBlockedHookURL, portStr)
		}
	}

	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		host == "metadata" ||
		host == "metadata.google.internal" ||
		strings.HasSuffix(host, ".google.internal") {
		return nil, fmt.Errorf("%w: hostname %q is not allowed", ErrBlockedHookURL, rawHost)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if err := CheckPublicIP(addr); err != nil {
			return nil, err
		}
		return u, nil
	}

	// Reject IPv6 zone-ID literals (`fe80::1%lo0`) or non-canonical/numeric IP encodings (`2130706433`, `0x7f000001`, `0177.0.0.1`).
	if strings.Contains(rawHost, ":") || isNumericOrHexIPForm(host) {
		return nil, fmt.Errorf("%w: non-canonical or restricted IP literal %q is not allowed", ErrBlockedHookURL, rawHost)
	}

	return u, nil
}

func isNumericOrHexIPForm(host string) bool {
	if _, err := strconv.ParseUint(host, 0, 64); err == nil {
		return true
	}
	parts := strings.Split(host, ".")
	allNumericOrHex := len(parts) > 0
	for _, p := range parts {
		if p == "" {
			return false
		}
		if _, err := strconv.ParseUint(p, 0, 64); err != nil {
			allNumericOrHex = false
			break
		}
	}
	return allNumericOrHex
}

// NewSafeWebhookHTTPClient builds an `*http.Client` hardened against SSRF and DNS rebinding:
// - Resolves DNS once per dial, verifies every candidate IP via `CheckPublicIP`, and dials the verified IP literal directly;
// - Enforces a raw socket `Control` check on the remote `netip.AddrPort` before `connect(2)` completes;
// - Refuses to follow any `3xx` HTTP redirects (`http.ErrUseLastResponse`).
func NewSafeWebhookHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	baseDialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("%w: invalid peer address %q: %v", ErrBlockedHookURL, address, err)
			}
			return CheckPublicIP(ap.Addr())
		},
	}

	transport := &http.Transport{
		Proxy:                 nil, // Never allow environment proxy variables to route internal requests
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			cleanHost := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
			if cleanHost == "localhost" ||
				strings.HasSuffix(cleanHost, ".localhost") ||
				cleanHost == "metadata" ||
				cleanHost == "metadata.google.internal" ||
				strings.HasSuffix(cleanHost, ".google.internal") {
				return nil, fmt.Errorf("%w: hostname %q is not allowed", ErrBlockedHookURL, host)
			}

			var ips []netip.Addr
			if parsedIP, err := netip.ParseAddr(cleanHost); err == nil {
				if err := CheckPublicIP(parsedIP); err != nil {
					return nil, err
				}
				ips = []netip.Addr{parsedIP.Unmap()}
			} else {
				resolved, err := net.DefaultResolver.LookupNetIP(ctx, "ip", cleanHost)
				if err != nil {
					return nil, err
				}
				if len(resolved) == 0 {
					return nil, fmt.Errorf("%w: hostname %q resolved to no IP addresses", ErrBlockedHookURL, host)
				}
				for _, ip := range resolved {
					if err := CheckPublicIP(ip); err != nil {
						return nil, fmt.Errorf("host %q resolved to blocked address: %w", host, err)
					}
					ips = append(ips, ip.Unmap())
				}
			}

			var lastErr error
			for _, ip := range ips {
				conn, dialErr := baseDialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func sanitizeHookMessage(raw string) string {
	var b strings.Builder
	count := 0
	truncated := false
	for _, r := range strings.TrimSpace(raw) {
		if count >= MaxHookErrorMessageChars {
			truncated = true
			break
		}
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			count++
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		count++
	}
	out := strings.TrimSpace(b.String())
	if truncated {
		out += "..."
	}
	return out
}
