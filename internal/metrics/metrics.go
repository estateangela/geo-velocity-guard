// Package metrics exposes a few counters in Prometheus text format without
// pulling in the client library.
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
)

type Registry struct {
	mu       sync.Mutex
	counters map[string]uint64
	help     map[string]string
}

func New() *Registry {
	return &Registry{counters: map[string]uint64{}, help: map[string]string{}}
}

// Describe registers a counter so it is exported as 0 before its first Inc.
func (r *Registry) Describe(name, help string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.help[name] = help
	if _, ok := r.counters[name]; !ok {
		r.counters[name] = 0
	}
}

func (r *Registry) Inc(name string) {
	r.mu.Lock()
	r.counters[name]++
	r.mu.Unlock()
}

func (r *Registry) Get(name string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counters[name]
}

func (r *Registry) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.counters))
	for n := range r.counters {
		names = append(names, n)
	}
	sort.Strings(names)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, n := range names {
		if h := r.help[n]; h != "" {
			_, _ = fmt.Fprintf(w, "# HELP %s %s\n", n, h)
		}
		_, _ = fmt.Fprintf(w, "# TYPE %s counter\n%s %d\n", n, n, r.counters[n])
	}
}
