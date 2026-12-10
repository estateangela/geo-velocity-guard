package clientip

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	e, err := New([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"direct, no header", "203.0.113.7:5000", nil, "203.0.113.7"},
		{"direct client spoofs header", "203.0.113.7:5000", []string{"8.8.8.8"}, "203.0.113.7"},
		{"behind proxy", "10.1.1.1:443", []string{"203.0.113.7"}, "203.0.113.7"},
		{"behind proxy, client prepends fake hop", "10.1.1.1:443", []string{"8.8.8.8, 203.0.113.7"}, "203.0.113.7"},
		{"two trusted hops", "10.1.1.1:443", []string{"8.8.8.8, 203.0.113.7, 10.2.2.2"}, "203.0.113.7"},
		{"multiple header lines", "10.1.1.1:443", []string{"8.8.8.8", "203.0.113.7"}, "203.0.113.7"},
		{"garbage hop", "10.1.1.1:443", []string{"203.0.113.7, not-an-ip"}, "10.1.1.1"},
		{"ipv4-mapped ipv6", "[::ffff:10.1.1.1]:443", []string{"203.0.113.7"}, "203.0.113.7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := e.ClientIP(r).String(); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

// Documents the bug this package exists to prevent: with the leftmost strategy
// a client pins its apparent country by sending one header.
func TestLeftmostXFFIsSpoofable(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.1.1:443"
	r.Header.Set("X-Forwarded-For", "8.8.8.8, 203.0.113.7")
	if got := LeftmostXFF(r).String(); got != "8.8.8.8" {
		t.Fatalf("expected the spoofed address, got %s", got)
	}
}

func TestNewRejectsBadCIDR(t *testing.T) {
	if _, err := New([]string{"10.0.0.0/33"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestPlatformHeader(t *testing.T) {
	e, _ := New(nil)
	e.WithPlatformHeader("fly-client-ip")
	cases := []struct {
		name string
		vals []string
		want string
	}{
		{"edge sets header", []string{"203.0.113.50"}, "203.0.113.50"},
		{"header missing", nil, "198.51.100.9"},
		{"duplicated header", []string{"8.8.8.8", "203.0.113.50"}, "198.51.100.9"},
		{"garbage", []string{"nope"}, "198.51.100.9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "198.51.100.9:443"
			r.Header.Set("X-Forwarded-For", "1.1.1.1")
			for _, v := range c.vals {
				r.Header.Add("Fly-Client-IP", v)
			}
			if got := e.ClientIP(r).String(); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}
