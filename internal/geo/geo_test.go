package geo

import (
	"context"
	"net/netip"
	"testing"
)

func TestStatic(t *testing.T) {
	g := Demo()
	cases := map[string]string{
		"168.95.1.1":     "TW",
		"8.8.8.8":        "US",
		"10.0.0.1":       "",
		"127.0.0.1":      "",
		"::ffff:8.8.8.8": "US",
		"9.9.9.9":        "",
	}
	for ip, want := range cases {
		got, err := g.Country(context.Background(), netip.MustParseAddr(ip))
		if err != nil || got != want {
			t.Errorf("%s: got %q,%v want %q", ip, got, err, want)
		}
	}
}

func TestLongestPrefixWins(t *testing.T) {
	g, _ := NewStatic(map[string]string{"8.0.0.0/8": "XX", "8.8.8.0/24": "US"})
	if got, _ := g.Country(context.Background(), netip.MustParseAddr("8.8.8.8")); got != "US" {
		t.Fatalf("got %s", got)
	}
}
