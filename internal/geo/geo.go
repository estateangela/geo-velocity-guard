// Package geo maps IP addresses to ISO country codes.
package geo

import (
	"context"
	"errors"
	"net/netip"
	"strings"
)

// ErrLookup is returned when the backing database fails. Callers must treat
// it differently from "no country" so outages are visible instead of silently
// weakening rules.
var ErrLookup = errors.New("geo lookup failed")

// Resolver returns the ISO 3166-1 alpha-2 country for an address, or "" when
// the address has no country (private, loopback, unknown).
type Resolver interface {
	Country(ctx context.Context, ip netip.Addr) (string, error)
}

// Static resolves from a fixed prefix table. It backs tests and the demo
// deployment; a MaxMind-backed resolver can implement the same interface.
type Static struct {
	entries []entry
}

type entry struct {
	prefix  netip.Prefix
	country string
}

// NewStatic parses "CIDR=CC" pairs.
func NewStatic(pairs map[string]string) (*Static, error) {
	s := &Static{}
	for cidr, cc := range pairs {
		p, err := netip.ParsePrefix(cidr)
		if err != nil {
			return nil, err
		}
		s.entries = append(s.entries, entry{p.Masked(), strings.ToUpper(cc)})
	}
	return s, nil
}

func (s *Static) Country(_ context.Context, ip netip.Addr) (string, error) {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return "", nil
	}
	best, bestLen := "", -1
	for _, e := range s.entries {
		if e.prefix.Contains(ip) && e.prefix.Bits() > bestLen {
			best, bestLen = e.country, e.prefix.Bits()
		}
	}
	return best, nil
}

// Demo is a small table of well-known public resolvers, enough to simulate
// activity from several countries.
func Demo() *Static {
	s, _ := NewStatic(map[string]string{
		"168.95.0.0/16":   "TW",
		"101.101.0.0/16":  "TW",
		"202.12.27.0/24":  "JP",
		"168.126.0.0/16":  "KR",
		"8.8.8.0/24":      "US",
		"1.1.1.0/24":      "AU",
		"203.0.113.0/24":  "TW", // TEST-NET-3, used in tests
		"198.51.100.0/24": "JP", // TEST-NET-2
		"192.0.2.0/24":    "US", // TEST-NET-1
	})
	return s
}

// Failing simulates a broken geo database.
type Failing struct{}

func (Failing) Country(context.Context, netip.Addr) (string, error) { return "", ErrLookup }
