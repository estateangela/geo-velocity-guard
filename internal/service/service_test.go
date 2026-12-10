package service

import (
	"context"
	"io"
	"log/slog"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/geo"
	"github.com/estateangela/geo-velocity-guard/internal/metrics"
	"github.com/estateangela/geo-velocity-guard/internal/rule"
	"github.com/estateangela/geo-velocity-guard/internal/store"
)

var (
	tw = netip.MustParseAddr("168.95.1.1")
	jp = netip.MustParseAddr("202.12.27.33")
	us = netip.MustParseAddr("8.8.8.8")
	kr = netip.MustParseAddr("168.126.63.1")
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newSvc(t *testing.T, st store.Store, g geo.Resolver) (*Service, *clock) {
	t.Helper()
	c := &clock{time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}
	s := New(st, g, rule.Default, metrics.New(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Now = c.now
	return s, c
}

func record(t *testing.T, s *Service, user string, ip netip.Addr) Result {
	t.Helper()
	r, err := s.Record(context.Background(), user, "LOGIN", ip)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestThirdCountryGraylists(t *testing.T) {
	s, c := newSvc(t, store.NewMemory(), geo.Demo())
	record(t, s, "u1", tw)
	c.advance(time.Hour)
	if r := record(t, s, "u1", jp); r.Graylisted {
		t.Fatal("two countries must not trigger")
	}
	c.advance(time.Hour)
	r := record(t, s, "u1", us)
	if !r.Graylisted || r.List != store.Gray {
		t.Fatalf("expected graylist, got %+v", r)
	}
	logs, _ := s.Store.Logs(context.Background(), "u1", 10)
	if len(logs) != 1 || logs[0].Operator != store.SystemOperator || logs[0].Memo != Memo {
		t.Fatalf("unexpected logs %+v", logs)
	}
	// Already gray: no second log.
	c.advance(time.Minute)
	record(t, s, "u1", kr)
	if logs, _ = s.Store.Logs(context.Background(), "u1", 10); len(logs) != 1 {
		t.Fatalf("expected one log, got %d", len(logs))
	}
}

func TestOperatorReleaseResetsWindow(t *testing.T) {
	s, c := newSvc(t, store.NewMemory(), geo.Demo())
	record(t, s, "u1", tw)
	record(t, s, "u1", jp)
	record(t, s, "u1", us)
	c.advance(time.Minute)
	if err := s.SetList(context.Background(), "u1", store.Normal, "alice", "verified by phone"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if r := record(t, s, "u1", kr); r.Graylisted {
		t.Fatalf("activity before release must not count, got %+v", r)
	}
}

func TestOperatorCannotBeSystem(t *testing.T) {
	s, _ := newSvc(t, store.NewMemory(), geo.Demo())
	if err := s.SetList(context.Background(), "u1", store.Normal, store.SystemOperator, ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestGeoFailureIsCountedNotFatal(t *testing.T) {
	s, _ := newSvc(t, store.NewMemory(), geo.Failing{})
	r := record(t, s, "u1", tw)
	if r.Country != "" {
		t.Fatalf("got %q", r.Country)
	}
	if got := s.Metrics.Get(MetricGeoFailures); got != 1 {
		t.Fatalf("geo failure metric = %d", got)
	}
}

func TestRejectsUnknownKind(t *testing.T) {
	s, _ := newSvc(t, store.NewMemory(), geo.Demo())
	if _, err := s.Record(context.Background(), "u1", "DCA", tw); err == nil {
		t.Fatal("expected error")
	}
}

// RunConcurrencyCheck is shared with the Postgres integration test: many
// simultaneous third-country requests must produce exactly one list change.
func RunConcurrencyCheck(t *testing.T, s *Service, user string) {
	t.Helper()
	record(t, s, user, tw)
	record(t, s, user, jp)
	var wg sync.WaitGroup
	ips := []netip.Addr{us, kr, us, kr, us, kr, us, kr}
	for _, ip := range ips {
		wg.Add(1)
		go func(ip netip.Addr) {
			defer wg.Done()
			if _, err := s.Record(context.Background(), user, "BUY", ip); err != nil {
				t.Error(err)
			}
		}(ip)
	}
	wg.Wait()
	logs, err := s.Store.Logs(context.Background(), user, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("expected exactly one list change, got %d", len(logs))
	}
}

func TestConcurrentTriggersWriteOnce(t *testing.T) {
	s, _ := newSvc(t, store.NewMemory(), geo.Demo())
	RunConcurrencyCheck(t, s, "u1")
}
