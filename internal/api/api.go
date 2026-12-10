// Package api exposes the service over HTTP.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/clientip"
	"github.com/estateangela/geo-velocity-guard/internal/metrics"
	"github.com/estateangela/geo-velocity-guard/internal/service"
	"github.com/estateangela/geo-velocity-guard/internal/store"
	"github.com/estateangela/geo-velocity-guard/web"
)

type Options struct {
	Service    *service.Service
	ClientIP   *clientip.Extractor
	Metrics    *metrics.Registry
	Log        *slog.Logger
	AdminToken string // empty disables the operator endpoint
	// SimulateIP lets callers pass "simulate_ip" in the body. Only for the
	// public demo; never enable it where the decision matters.
	SimulateIP bool
	Version    string
}

func New(o Options) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := o.Service.Store.Ping(r.Context()); err != nil {
			http.Error(w, "store unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": o.Version})
	})
	mux.Handle("GET /metrics", o.Metrics)
	mux.HandleFunc("POST /v1/activities", o.recordActivity)
	mux.HandleFunc("GET /v1/users/{id}/status", o.status)
	mux.HandleFunc("PUT /v1/users/{id}/list", o.setList)
	mux.HandleFunc("GET /v1/whoami", o.whoami)

	static, _ := fs.Sub(web.FS, "static")
	files := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no directory listings
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web.FS, "index.html")
	})
	return securityHeaders(logRequests(o.Log, mux))
}

// whoami reports how the service sees the caller, plus the rule settings the
// demo page needs.
func (o Options) whoami(w http.ResponseWriter, r *http.Request) {
	ip := o.ClientIP.ClientIP(r)
	country, err := o.Service.Geo.Country(r.Context(), ip)
	if err != nil {
		country = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ip":          ip.String(),
		"country":     country,
		"version":     o.Version,
		"simulate_ip": o.SimulateIP,
		"rule": map[string]any{
			"window":       o.Service.Rule.Window.String(),
			"window_human": humanDuration(o.Service.Rule.Window),
			"threshold":    o.Service.Rule.Threshold,
		},
	})
}

func humanDuration(d time.Duration) string {
	if d%time.Hour == 0 {
		if h := int(d / time.Hour); h != 1 {
			return fmt.Sprintf("%d hours", h)
		}
		return "1 hour"
	}
	return d.String()
}

type activityReq struct {
	UserID     string `json:"user_id"`
	Kind       string `json:"kind"`
	SimulateIP string `json:"simulate_ip,omitempty"`
}

func (o Options) recordActivity(w http.ResponseWriter, r *http.Request) {
	var req activityReq
	if !decode(w, r, &req) {
		return
	}
	if req.UserID == "" {
		writeErr(w, http.StatusBadRequest, "user_id is required")
		return
	}
	ip := o.ClientIP.ClientIP(r)
	if req.SimulateIP != "" {
		if !o.SimulateIP {
			writeErr(w, http.StatusBadRequest, "simulate_ip is disabled on this deployment")
			return
		}
		a, err := netip.ParseAddr(req.SimulateIP)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "simulate_ip is not an IP address")
			return
		}
		ip = a.Unmap()
	}
	res, err := o.Service.Record(r.Context(), req.UserID, strings.ToUpper(req.Kind), ip)
	switch {
	case errors.Is(err, service.ErrBadKind):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		o.Log.Error("record activity", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
	default:
		writeJSON(w, http.StatusOK, res)
	}
}

func (o Options) status(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, err := o.Service.Store.Status(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "unknown user")
		return
	}
	if err != nil {
		o.Log.Error("status", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	logs, err := o.Service.Store.Logs(r.Context(), id, 20)
	if err != nil {
		o.Log.Error("logs", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": st, "logs": logs})
}

type listReq struct {
	List     store.List `json:"list"`
	Operator string     `json:"operator"`
	Memo     string     `json:"memo"`
}

func (o Options) setList(w http.ResponseWriter, r *http.Request) {
	if o.AdminToken == "" {
		writeErr(w, http.StatusNotFound, "operator endpoint disabled")
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(o.AdminToken)) != 1 {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req listReq
	if !decode(w, r, &req) {
		return
	}
	if err := o.Service.SetList(r.Context(), r.PathValue("id"), req.List, req.Operator, req.Memo); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v) // client went away; nothing useful to do
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// securityHeaders applies a strict policy: the demo page loads only its own
// script and stylesheet, so nothing inline or third-party is allowed.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (s *statusRecorder) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }

func logRequests(l *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path != "/healthz" {
			l.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.code)
		}
	})
}
