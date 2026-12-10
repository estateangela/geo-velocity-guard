package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/geo"
	"github.com/estateangela/geo-velocity-guard/internal/store"
)

// Runs only when TEST_DATABASE_URL is set (CI provides a Postgres service).
func pg(t *testing.T) *store.Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	p, err := store.NewPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func uniqueUser(t *testing.T) string { return fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()) }

func TestPostgresConcurrentTriggersWriteOnce(t *testing.T) {
	s, _ := newSvc(t, pg(t), geo.Demo())
	s.Now = func() time.Time { return time.Now().UTC() }
	RunConcurrencyCheck(t, s, uniqueUser(t))
}

func TestPostgresReleaseResetsWindow(t *testing.T) {
	s, _ := newSvc(t, pg(t), geo.Demo())
	s.Now = func() time.Time { return time.Now().UTC() }
	u := uniqueUser(t)
	record(t, s, u, tw)
	record(t, s, u, jp)
	if r := record(t, s, u, us); !r.Graylisted {
		t.Fatal("expected graylist")
	}
	if err := s.SetList(context.Background(), u, store.Normal, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if r := record(t, s, u, kr); r.Graylisted {
		t.Fatal("window should restart at release")
	}
	st, err := s.Store.Status(context.Background(), u)
	if err != nil || st.ReleasedAt == nil {
		t.Fatalf("bad status %+v %v", st, err)
	}
}
