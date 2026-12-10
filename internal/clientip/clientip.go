// Package clientip extracts the real client IP from an HTTP request.
//
// The naive approach — taking the leftmost X-Forwarded-For entry — lets any
// client choose its own IP by sending the header itself. Proxies append to
// X-Forwarded-For, so the only entries we can trust are the ones added by our
// own proxies, i.e. the rightmost ones. This package walks the header from the
// right, skipping trusted proxy hops, and returns the first untrusted address.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Extractor resolves client IPs given a set of trusted proxy networks.
type Extractor struct {
	trusted []netip.Prefix
}

// New builds an Extractor. trustedCIDRs lists the networks of proxies we
// operate (load balancer, ingress). An empty list means "no proxy in front",
// and the header is ignored entirely.
func New(trustedCIDRs []string) (*Extractor, error) {
	e := &Extractor{}
	for _, c := range trustedCIDRs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		p, err := netip.ParsePrefix(c)
		if err != nil {
			return nil, err
		}
		e.trusted = append(e.trusted, p.Masked())
	}
	return e, nil
}

func (e *Extractor) isTrusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range e.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ClientIP returns the client address for r. It never returns an address
// that the client could have injected unless every hop is untrusted.
func (e *Extractor) ClientIP(r *http.Request) netip.Addr {
	remote := parseRemote(r.RemoteAddr)
	if !remote.IsValid() || !e.isTrusted(remote) {
		// Direct connection from an untrusted peer: the header is attacker-controlled.
		return remote
	}
	hops := forwardedHops(r.Header.Values("X-Forwarded-For"))
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(hops[i])
		if err != nil {
			// Garbage in the chain: stop at the last address we could verify.
			return remote
		}
		a = a.Unmap()
		if !e.isTrusted(a) {
			return a
		}
		remote = a
	}
	return remote
}

// LeftmostXFF is the vulnerable strategy, kept only so tests can demonstrate
// why it must not be used.
func LeftmostXFF(r *http.Request) netip.Addr {
	hops := forwardedHops(r.Header.Values("X-Forwarded-For"))
	if len(hops) > 0 {
		if a, err := netip.ParseAddr(hops[0]); err == nil {
			return a.Unmap()
		}
	}
	return parseRemote(r.RemoteAddr)
}

func forwardedHops(values []string) []string {
	var hops []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	return hops
}

func parseRemote(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}
