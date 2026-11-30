package telemetry

import (
	"encoding/json"
	"net/http"
)

// Handler serves /metrics, /healthz and /readyz from a Collector. None of them takes input, none writes, and
// none returns free text: the bodies are numbers, fixed words and short codes.
//
//	/healthz  200 if the process is up (it does not read the database: a liveness check must not fail because of it)
//	/readyz   200 if the database can be read and is at the schema this program expects; else 503 with codes
//	/metrics  Prometheus text format 0.0.4
func Handler(c *Collector) http.Handler {
	mux := http.NewServeMux()
	Mount(mux, c)
	return mux
}

// Mount adds the three endpoints to a mux.
func Mount(mux *http.ServeMux, c *Collector) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		s := c.Snapshot(r.Context())
		ready, failing := Readiness(s)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		if failing == nil {
			failing = []string{}
		}
		_ = json.NewEncoder(w).Encode(struct {
			Ready   bool     `json:"ready"`
			Failing []string `json:"failing"`
		}{ready, failing})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		s := c.Snapshot(r.Context())
		text, _ := Metrics(s, c.C.Thresholds)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(text))
	})
}
