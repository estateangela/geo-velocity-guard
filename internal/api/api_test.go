package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/estateangela/geo-velocity-guard/internal/clientip"
	"github.com/estateangela/geo-velocity-guard/internal/geo"
	"github.com/estateangela/geo-velocity-guard/internal/metrics"
	"github.com/estateangela/geo-velocity-guard/internal/rule"
	"github.com/estateangela/geo-velocity-guard/internal/service"
	"github.com/estateangela/geo-velocity-guard/internal/store"
)

func server(t *testing.T, simulate bool) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := metrics.New()
	ext, _ := clientip.New([]string{"10.0.0.0/8"})
	return New(Options{
		Service:    service.New(store.NewMemory(), geo.Demo(), rule.Default, m, log),
		ClientIP:   ext,
		Metrics:    m,
		Log:        log,
		AdminToken: "secret",
		SimulateIP: simulate,
	})
}

func do(h http.Handler, method, path, body, xff string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "10.1.1.1:443" // behind our trusted proxy
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestEndToEndGraylistAndRelease(t *testing.T) {
	h := server(t, false)
	for i, ip := range []string{"168.95.1.1", "202.12.27.33", "8.8.8.8"} {
		w := do(h, "POST", "/v1/activities", `{"user_id":"u1","kind":"login"}`, ip, nil)
		if w.Code != 200 {
			t.Fatalf("step %d: %d %s", i, w.Code, w.Body)
		}
		res := result(t, w)
		if wantGray := i == 2; res.Graylisted != wantGray {
			t.Fatalf("step %d: graylisted=%v", i, res.Graylisted)
		}
	}
	if w := do(h, "PUT", "/v1/users/u1/list", `{"list":"NORMAL","operator":"alice"}`, "", nil); w.Code != 401 {
		t.Fatalf("missing token: %d", w.Code)
	}
	w := do(h, "PUT", "/v1/users/u1/list", `{"list":"NORMAL","operator":"alice"}`, "", map[string]string{"Authorization": "Bearer secret"})
	if w.Code != 204 {
		t.Fatalf("release: %d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/v1/users/u1/status", "", "", nil)
	if !strings.Contains(w.Body.String(), `"list":"NORMAL"`) {
		t.Fatalf("status: %s", w.Body)
	}
}

// A client that prepends a fake hop must still be located by the address our
// proxy saw.
func TestSpoofedForwardedForIsIgnored(t *testing.T) {
	h := server(t, false)
	w := do(h, "POST", "/v1/activities", `{"user_id":"u2","kind":"BUY"}`, "8.8.8.8, 168.95.1.1", nil)
	res := result(t, w)
	if res.IP != "168.95.1.1" || res.Country != "TW" {
		t.Fatalf("ip=%q country=%q, want 168.95.1.1/TW", res.IP, res.Country)
	}
}

func TestSimulateIPOnlyWhenEnabled(t *testing.T) {
	body := `{"user_id":"u3","kind":"LOGIN","simulate_ip":"8.8.8.8"}`
	if w := do(server(t, false), "POST", "/v1/activities", body, "", nil); w.Code != 400 {
		t.Fatalf("disabled: %d", w.Code)
	}
	w := do(server(t, true), "POST", "/v1/activities", body, "", nil)
	if !strings.Contains(w.Body.String(), `"country":"US"`) {
		t.Fatalf("enabled: %s", w.Body)
	}
}

func TestValidation(t *testing.T) {
	h := server(t, false)
	for _, body := range []string{`{`, `{"kind":"LOGIN"}`, `{"user_id":"u","kind":"DCA"}`, `{"user_id":"u","kind":"LOGIN","x":1}`} {
		if w := do(h, "POST", "/v1/activities", body, "", nil); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if w := do(h, "GET", "/v1/users/nobody/status", "", "", nil); w.Code != 404 {
		t.Errorf("unknown user: %d", w.Code)
	}
}

func TestMetricsExposed(t *testing.T) {
	w := do(server(t, false), "GET", "/metrics", "", "", nil)
	if !strings.Contains(w.Body.String(), "gvg_geo_lookup_failures_total 0") {
		t.Fatalf("metrics: %s", w.Body)
	}
}

func result(t *testing.T, w *httptest.ResponseRecorder) service.Result {
	t.Helper()
	var res service.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	return res
}

func TestDemoPage(t *testing.T) {
	h := server(t, true)
	w := do(h, "GET", "/", "", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "<title>geo-velocity-guard</title>") {
		t.Fatalf("index: %d %.200s", w.Code, w.Body)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("csp: %q", csp)
	}
	for _, p := range []string{"/static/app.js", "/static/style.css"} {
		if w := do(h, "GET", p, "", "", nil); w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := do(h, "GET", "/nope", "", "", nil); w.Code != 404 {
		t.Errorf("unknown path: %d", w.Code)
	}
	if w := do(h, "GET", "/static/", "", "", nil); w.Code == 200 && strings.Contains(w.Body.String(), "<a href") {
		t.Errorf("static directory listing is exposed")
	}
}

func TestWhoami(t *testing.T) {
	w := do(server(t, true), "GET", "/v1/whoami", "", "168.95.1.1", nil)
	var got struct {
		IP, Country string
		SimulateIP  bool `json:"simulate_ip"`
		Rule        struct {
			Threshold   int
			WindowHuman string `json:"window_human"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.IP != "168.95.1.1" || got.Country != "TW" || !got.SimulateIP || got.Rule.Threshold != 3 || got.Rule.WindowHuman != "12 hours" {
		t.Fatalf("%+v", got)
	}
}
