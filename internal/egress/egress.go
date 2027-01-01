// Package egress limits which hosts Actilo may contact. Model providers get
// an http.RoundTripper that refuses any host outside the allowlist, so a
// misconfigured base URL or a redirect cannot send screenshots elsewhere.
//
// The allowlist is built from the configured provider and decider base URLs
// plus ACTILO_EGRESS_ALLOW (comma-separated hosts). Loopback is always
// allowed for local models. "*" in ACTILO_EGRESS_ALLOW disables the check.
package egress

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
)

// Policy is a host allowlist.
type Policy struct {
	mu       sync.RWMutex
	hosts    map[string]bool
	allowAll bool
}

// New builds a policy from base URLs and extra host names.
func New(baseURLs []string, extra []string) *Policy {
	p := &Policy{hosts: map[string]bool{}}
	for _, u := range baseURLs {
		p.AllowURL(u)
	}
	for _, h := range extra {
		h = strings.ToLower(strings.TrimSpace(h))
		switch h {
		case "":
		case "*":
			p.allowAll = true
		default:
			p.hosts[h] = true
		}
	}
	return p
}

// FromEnv builds a policy from base URLs plus ACTILO_EGRESS_ALLOW.
func FromEnv(baseURLs ...string) *Policy {
	return New(baseURLs, strings.Split(os.Getenv("ACTILO_EGRESS_ALLOW"), ","))
}

// AllowURL adds the host of rawURL to the allowlist.
func (p *Policy) AllowURL(rawURL string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return
	}
	p.mu.Lock()
	p.hosts[strings.ToLower(u.Hostname())] = true
	p.mu.Unlock()
}

// Allowed reports whether host may be contacted.
func (p *Policy) Allowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if isLoopback(host) {
		return true
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.allowAll {
		return true
	}
	return p.hosts[host]
}

// Hosts returns the allowlisted hosts, sorted.
func (p *Policy) Hosts() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]string, 0, len(p.hosts))
	for h := range p.hosts {
		out = append(out, h)
	}
	sort.Strings(out)
	if p.allowAll {
		out = append(out, "*")
	}
	return out
}

// ErrBlocked is returned for requests to hosts outside the allowlist.
type ErrBlocked struct{ Host string }

func (e ErrBlocked) Error() string {
	return fmt.Sprintf("egress blocked: %q is not an allowed host (add it to ACTILO_EGRESS_ALLOW if you trust it)", e.Host)
}

// Transport wraps base (nil = http.DefaultTransport) with the policy.
func (p *Policy) Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return roundTripper{p: p, base: base}
}

// Client returns an http.Client using the guarded transport. It also checks
// every redirect target.
func (p *Policy) Client(c *http.Client) *http.Client {
	if c == nil {
		c = &http.Client{}
	}
	cp := *c
	cp.Transport = p.Transport(c.Transport)
	prev := c.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !p.Allowed(req.URL.Host) {
			return ErrBlocked{Host: req.URL.Hostname()}
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 5 {
			return fmt.Errorf("egress: too many redirects")
		}
		return nil
	}
	return &cp
}

type roundTripper struct {
	p    *Policy
	base http.RoundTripper
}

func (rt roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !rt.p.Allowed(req.URL.Host) {
		return nil, ErrBlocked{Host: req.URL.Hostname()}
	}
	return rt.base.RoundTrip(req)
}

// CloseIdleConnections lets http.Client drop the connections of the transport
// under the guard.
func (rt roundTripper) CloseIdleConnections() {
	if c, ok := rt.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func isLoopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
