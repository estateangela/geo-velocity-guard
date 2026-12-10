package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/api"
	"github.com/estateangela/geo-velocity-guard/internal/clientip"
	"github.com/estateangela/geo-velocity-guard/internal/geo"
	"github.com/estateangela/geo-velocity-guard/internal/metrics"
	"github.com/estateangela/geo-velocity-guard/internal/rule"
	"github.com/estateangela/geo-velocity-guard/internal/service"
	"github.com/estateangela/geo-velocity-guard/internal/store"
)

// Set at build time: -ldflags "-X main.version=..."
var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := rule.Default
	if v := os.Getenv("RULE_WINDOW"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return err
		}
		cfg.Window = d
	}
	if v := os.Getenv("RULE_THRESHOLD"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 {
			return errors.New("RULE_THRESHOLD must be an integer >= 2")
		}
		cfg.Threshold = n
	}

	var st store.Store
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		pg, err := store.NewPostgres(ctx, dsn)
		if err != nil {
			return err
		}
		defer pg.Close()
		if err := pg.Migrate(ctx); err != nil {
			return err
		}
		st = pg
	} else {
		log.Warn("DATABASE_URL not set; using in-memory store (data is lost on restart)")
		st = store.NewMemory()
	}

	ext, err := clientip.New(strings.Split(os.Getenv("TRUSTED_PROXIES"), ","))
	if err != nil {
		return err
	}
	if h := os.Getenv("CLIENT_IP_HEADER"); h != "" {
		ext.WithPlatformHeader(h)
	}
	m := metrics.New()
	h := api.New(api.Options{
		Service:    service.New(st, geo.Demo(), cfg, m, log),
		ClientIP:   ext,
		Metrics:    m,
		Log:        log,
		AdminToken: os.Getenv("ADMIN_TOKEN"),
		SimulateIP: os.Getenv("DEMO_SIMULATE_IP") == "true",
		Version:    version,
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	srv := &http.Server{Addr: ":" + port, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "port", port, "version", version, "window", cfg.Window.String(), "threshold", cfg.Threshold)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
