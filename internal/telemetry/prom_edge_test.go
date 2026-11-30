package telemetry

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestPromBuilderValidationAndRejectionMatrix(t *testing.T) {
	cases := []struct {
		name        string
		metricName  string
		metricType  string
		help        string
		val         float64
		kv          []string
		wantDropSub string
	}{
		{
			name:        "uppercase_in_name",
			metricName:  "offgrid_Store_ops",
			metricType:  "gauge",
			val:         1.0,
			wantDropSub: "bad metric name",
		},
		{
			name:        "no_offgrid_prefix",
			metricName:  "node_cpu_seconds",
			metricType:  "gauge",
			val:         1.0,
			wantDropSub: "bad metric name",
		},
		{
			name:        "counter_without_total_suffix",
			metricName:  "offgrid_sync_rounds",
			metricType:  "counter",
			val:         1.0,
			wantDropSub: "a counter must end in _total",
		},
		{
			name:        "gauge_with_total_suffix",
			metricName:  "offgrid_tasks_total",
			metricType:  "gauge",
			val:         1.0,
			wantDropSub: "a gauge must not end in _total",
		},
		{
			name:        "nan_value",
			metricName:  "offgrid_value_nan",
			metricType:  "gauge",
			val:         math.NaN(),
			wantDropSub: "not a finite number",
		},
		{
			name:        "inf_pos_value",
			metricName:  "offgrid_value_inf_pos",
			metricType:  "gauge",
			val:         math.Inf(1),
			wantDropSub: "not a finite number",
		},
		{
			name:        "inf_neg_value",
			metricName:  "offgrid_value_inf_neg",
			metricType:  "gauge",
			val:         math.Inf(-1),
			wantDropSub: "not a finite number",
		},
		{
			name:        "odd_label_list",
			metricName:  "offgrid_odd_labels",
			metricType:  "gauge",
			val:         1.0,
			kv:          []string{"status"},
			wantDropSub: "odd label list",
		},
		{
			name:        "unauthorized_label_name",
			metricName:  "offgrid_bad_label_key",
			metricType:  "gauge",
			val:         1.0,
			kv:          []string{"unauthorized_key", "value"},
			wantDropSub: "is not allowed",
		},
		{
			name:        "status_value_not_in_closed_set",
			metricName:  "offgrid_bad_status_val",
			metricType:  "gauge",
			val:         1.0,
			kv:          []string{"status", "bogus_status"},
			wantDropSub: "is not allowed",
		},
		{
			name:        "duplicate_label_key_in_call",
			metricName:  "offgrid_dup_label_key",
			metricType:  "gauge",
			val:         1.0,
			kv:          []string{"status", "open", "status", "done"},
			wantDropSub: "is not allowed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuilder()
			if tc.metricType == "counter" {
				b.Counter(tc.metricName, tc.help, tc.val, tc.kv...)
			} else {
				b.Gauge(tc.metricName, tc.help, tc.val, tc.kv...)
			}

			probs := b.Problems()
			if len(probs) == 0 {
				t.Fatalf("expected drop problem for %s, but succeeded with render:\n%s", tc.name, b.Render())
			}
			found := false
			for _, p := range probs {
				if strings.Contains(p, tc.wantDropSub) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected drop message containing %q, got: %v", tc.wantDropSub, probs)
			}
		})
	}
}

func TestPromBuilderMaxSeriesCapAndDuplicateSeries(t *testing.T) {
	b := NewBuilder()

	// 1. Add valid peer series up to MaxSeries (32)
	for i := 0; i < MaxSeries; i++ {
		peer := fmt.Sprintf("127.0.0.1:%d", 8000+i)
		b.Gauge("offgrid_peer_latency_seconds", "Peer latency", float64(i)*0.01, "peer", peer)
	}

	if len(b.Problems()) != 0 {
		t.Fatalf("expected 0 problems within MaxSeries, got: %v", b.Problems())
	}

	// 2. 33rd series must be rejected
	b.Gauge("offgrid_peer_latency_seconds", "Peer latency", 0.99, "peer", "127.0.0.1:9999")
	probs := b.Problems()
	if len(probs) != 1 || !strings.Contains(probs[0], "more than 32 series") {
		t.Fatalf("expected max series rejection, got: %v", probs)
	}

	// 3. Duplicate identical series under same family
	b2 := NewBuilder()
	b2.Gauge("offgrid_store_status", "Store status", 1.0, "status", "open")
	b2.Gauge("offgrid_store_status", "Store status", 1.0, "status", "open")
	probs2 := b2.Problems()
	if len(probs2) != 1 || !strings.Contains(probs2[0], "the same series twice") {
		t.Fatalf("expected duplicate series rejection, got: %v", probs2)
	}
}

func TestPromBuilderRenderingAndEscaping(t *testing.T) {
	b := NewBuilder()
	b.Gauge("offgrid_escaped_info", "Help line 1\nHelp line 2 with \\backslash", 42.5,
		"version", "1.0.0+build.1",
		"status", "open",
	)

	rendered := b.Render()
	if !strings.Contains(rendered, `Help line 1\nHelp line 2 with \\backslash`) {
		t.Errorf("help string not properly escaped: %s", rendered)
	}
	if !strings.Contains(rendered, `offgrid_escaped_info{status="open",version="1.0.0+build.1"} 42.5`) {
		t.Errorf("metric series line not properly rendered: %s", rendered)
	}
}
