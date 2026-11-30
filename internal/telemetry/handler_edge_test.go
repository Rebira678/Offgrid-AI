package telemetry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerHTTPMethodsAndHeaders(t *testing.T) {
	c := &Collector{
		C: Config{
			Thresholds: DefaultThresholds(),
		},
	}
	h := Handler(c)

	// 1. Disallowed methods return 405
	disallowed := []struct {
		method string
		path   string
	}{
		{"POST", "/metrics"},
		{"PUT", "/healthz"},
		{"DELETE", "/readyz"},
		{"PATCH", "/metrics"},
	}

	for _, tc := range disallowed {
		t.Run(tc.method+"_"+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
				t.Fatalf("expected 405 or 404 for %s %s, got %d", tc.method, tc.path, rec.Code)
			}
		})
	}

	// 2. Cache-Control no-store header on all endpoints
	validEndpoints := []string{"/healthz", "/readyz", "/metrics"}
	for _, ep := range validEndpoints {
		t.Run("cache_control_"+ep, func(t *testing.T) {
			req := httptest.NewRequest("GET", ep, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			cc := rec.Header().Get("Cache-Control")
			if !strings.Contains(cc, "no-store") {
				t.Errorf("expected Cache-Control: no-store on %s, got %q", ep, cc)
			}
		})
	}

	// 3. /readyz unready condition returns 503 with JSON failing list
	t.Run("readyz_unready_503", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/readyz", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 for unconfigured collector, got %d", rec.Code)
		}
		var body struct {
			Ready   bool     `json:"ready"`
			Failing []string `json:"failing"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("readyz body is not valid JSON: %v", err)
		}
		if body.Ready {
			t.Errorf("expected Ready=false")
		}
		if len(body.Failing) == 0 {
			t.Errorf("expected non-empty Failing alert list")
		}
	})
}
