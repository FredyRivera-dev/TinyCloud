package domains

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

var (
	labelRE     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	reservedSub = map[string]bool{
		"api":   true,
		"www":   true,
		"mail":  true,
		"smtp":  true,
		"imap":  true,
		"pop":   true,
		"ftp":   true,
		"admin": true,
	}
)

// NormalizeDomain accepts an ASCII DNS zone name without a scheme, path or
// trailing dot. Internationalized names must be supplied in punycode form.
func NormalizeDomain(raw string) (string, error) {
	domain := strings.ToLower(strings.TrimSpace(raw))
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" {
		return "", fmt.Errorf("domain is required")
	}
	if strings.Contains(domain, "://") || strings.ContainsAny(domain, " /:@?#") {
		return "", fmt.Errorf("enter a domain without a scheme or path, for example example.com")
	}
	if net.ParseIP(domain) != nil {
		return "", fmt.Errorf("enter a domain name, not an IP address")
	}
	if len(domain) > 253 {
		return "", fmt.Errorf("domain is too long")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("enter a full domain, for example example.com")
	}
	for _, label := range labels {
		if !labelRE.MatchString(label) {
			return "", fmt.Errorf("domain contains an invalid label %q", label)
		}
	}
	return domain, nil
}

// NormalizeSubdomain accepts one DNS label. An empty value or "@" means the
// zone apex, which Cloudflare supports through CNAME flattening.
func NormalizeSubdomain(raw string) (string, error) {
	sub := strings.ToLower(strings.TrimSpace(raw))
	if sub == "@" {
		sub = ""
	}
	if sub == "" {
		return "", nil
	}
	if strings.Contains(sub, ".") {
		return "", fmt.Errorf("subdomain must be a single label, for example cloud")
	}
	if len(sub) > 63 {
		return "", fmt.Errorf("subdomain must be 63 characters or less")
	}
	if !labelRE.MatchString(sub) {
		return "", fmt.Errorf("subdomain must use lowercase letters, numbers and hyphens, and cannot start or end with a hyphen")
	}
	if reservedSub[sub] {
		return "", fmt.Errorf("subdomain %q is reserved", sub)
	}
	return sub, nil
}

// BuildHostname combines a validated domain and subdomain.
func BuildHostname(domain, subdomain string) (string, error) {
	if subdomain == "" {
		return domain, nil
	}
	hostname := subdomain + "." + domain
	if len(hostname) > 253 {
		return "", fmt.Errorf("hostname is too long")
	}
	return hostname, nil
}
