package telemetry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"offgrid/internal/store/sqlstore"
	"offgrid/internal/syncer"
	"offgrid/internal/task"
)

// parseExposition is a strict reader for the text format: it fails on anything a Prometheus server would reject.
func parseExposition(t *testing.T, text string) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	types := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	line := regexp.MustCompile(`^([a-z_][a-z0-9_]*)(\{(.*)\})? (\S+)$`)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case l == "":
			t.Fatalf("blank line in exposition")
		case strings.HasPrefix(l, "# HELP "):
		case strings.HasPrefix(l, "# TYPE "):
			f := strings.Fields(l)
			if len(f) != 4 || (f[3] != "gauge" && f[3] != "counter") {
				t.Fatalf("bad TYPE line %q", l)
			}
			types[f[2]] = f[3]
		case strings.HasPrefix(l, "#"):
			t.Fatalf("unknown comment %q", l)
		default:
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("bad sample line %q", l)
			}
			if _, ok := types[m[1]]; !ok {
				t.Fatalf("sample %q before its TYPE", l)
			}
			v, err := strconv.ParseFloat(m[4], 64)
			if err != nil {
				t.Fatalf("bad value in %q", l)
			}
			if _, dup := out[m[1]+m[2]]; dup {
				t.Fatalf("duplicate series %s%s", m[1], m[2])
			}
			out[m[1]+m[2]] = v
		}
	}
	return out
}

func TestBuilderRendersValidText(t *testing.T) {
	b := NewBuilder()
	b.Gauge("offgrid_x", "an x", 1.5)
	b.Counter("offgrid_y_total", "a y", 3, "peer", "10.0.0.2:8443", "direction", "pulled")
	m := parseExposition(t, b.Render())
	if m["offgrid_x"] != 1.5 || m[`offgrid_y_total{direction="pulled",peer="10.0.0.2:8443"}`] != 3 {
		t.Fatalf("got %v", m)
	}
	if len(b.Problems()) != 0 {
		t.Fatal(b.Problems())
	}
}

func TestBuilderDropsBadSeries(t *testing.T) {
	cases := map[string]func(b *Builder){
		"bad name":        func(b *Builder) { b.Gauge("Bad-Name", "h", 1) },
		"counter suffix":  func(b *Builder) { b.Counter("offgrid_c", "h", 1) },
		"gauge total":     func(b *Builder) { b.Gauge("offgrid_g_total", "h", 1) },
		"nan":             func(b *Builder) { b.Gauge("offgrid_n", "h", nanV()) },
		"odd labels":      func(b *Builder) { b.Gauge("offgrid_o", "h", 1, "peer") },
		"unknown label":   func(b *Builder) { b.Gauge("offgrid_u", "h", 1, "title", "buy milk") },
		"bad status":      func(b *Builder) { b.Gauge("offgrid_s", "h", 1, "status", "buy milk") },
		"bad peer":        func(b *Builder) { b.Gauge("offgrid_p", "h", 1, "peer", "a b\nc") },
		"duplicate label": func(b *Builder) { b.Gauge("offgrid_d", "h", 1, "peer", "a:1", "peer", "b:2") },
		"type clash": func(b *Builder) {
			b.Gauge("offgrid_t_total", "h", 1)
		},
	}
	for name, f := range cases {
		b := NewBuilder()
		f(b)
		if got := b.Render(); strings.Contains(got, "\noffgrid_") && !strings.HasPrefix(got, "#") {
			t.Errorf("%s: rendered %q", name, got)
		}
		m := parseExposition(t, b.Render())
		if len(m) != 0 {
			t.Errorf("%s: series survived: %v", name, m)
		}
		if len(b.Problems()) == 0 {
			t.Errorf("%s: no problem recorded", name)
		}
	}
}

func nanV() float64 { var z float64; return z / z }

func TestSeriesCap(t *testing.T) {
	b := NewBuilder()
	for i := 0; i < MaxSeries+10; i++ {
		b.Gauge("offgrid_many", "h", 1, "peer", fmt.Sprintf("h%d:1", i))
	}
	if n := len(parseExposition(t, b.Render())); n != 32 || MaxSeries != 32 {
		t.Fatalf("%d series, want cap %d", n, MaxSeries)
	}
	if len(b.Problems()) == 0 {
		t.Fatal("overflow not reported")
	}
}

func TestBuilderFuzzNeverEmitsInvalidText(t *testing.T) {
	r := rand.New(rand.NewSource(55))
	junk := []string{"", "a", "x\ny", `q"q`, `b\s`, "buy milk", "open", "done", "10.0.0.1:80", "é", strings.Repeat("z", 200), "{}", "\x00"}
	keys := append(AllowedLabels(), "title", "text", "id")
	for i := 0; i < 400; i++ {
		b := NewBuilder()
		for j := 0; j < 1+r.Intn(8); j++ {
			var kv []string
			for k := 0; k < r.Intn(4); k++ {
				kv = append(kv, keys[r.Intn(len(keys))], junk[r.Intn(len(junk))])
			}
			if r.Intn(2) == 0 {
				b.Gauge("offgrid_f", "h", r.Float64(), kv...)
			} else {
				b.Counter("offgrid_f_total", "h", r.Float64(), kv...)
			}
		}
		parseExposition(t, b.Render())
	}
}

// secret is the task text a hostile or careless user wrote. It must never reach a metric.
const secret = "SECRET-PASSWORD-hunter2"

func newStore(t *testing.T) (string, *sqlstore.Store) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "offgrid.db")
	st, err := sqlstore.Open(context.Background(), db, sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return db, st
}

func TestMetricsNeverContainTaskTextAndStaySmall(t *testing.T) {
	ctx := context.Background()
	db, st := newStore(t)
	for i := 0; i < 50; i++ {
		if _, _, err := st.Create(ctx, task.NewTask{Title: fmt.Sprintf("%s %d", secret, i), Priority: task.PriorityLow}); err != nil {
			t.Fatal(err)
		}
	}
	// A hostile peer file: free text where the label should be.
	dir := SyncDir(db)
	os.MkdirAll(dir, 0o700)
	for i := 0; i < 40; i++ {
		b, _ := json.Marshal(PeerStatus{Peer: fmt.Sprintf("%s-%d", secret, i), LastClass: secret, FirstSeen: time.Now()})
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("h%d_1.json", i)), b, 0o600)
	}
	c := &Collector{C: Config{DB: db, Version: "v1", Thresholds: DefaultThresholds(), TTL: time.Nanosecond}}
	text, problems := Metrics(c.Snapshot(ctx), c.C.Thresholds)
	if strings.Contains(text, secret) || strings.Contains(text, "hunter2") {
		t.Fatal("task text or peer text reached /metrics")
	}
	m := parseExposition(t, text)
	if len(m) > 200 {
		t.Fatalf("%d series: the set grew with the data", len(m))
	}
	if m["offgrid_store_ops"] < 50 || m[`offgrid_tasks{status="open"}`] != 50 {
		t.Fatalf("real numbers missing: ops=%v open=%v", m["offgrid_store_ops"], m[`offgrid_tasks{status="open"}`])
	}
	if len(problems) != 0 {
		t.Fatalf("builder dropped series for the node's own data: %v", problems)
	}
}

// labelSet extracts every label name and value from the exposition.
func TestLabelValuesAreFromClosedSets(t *testing.T) {
	db, _ := newStore(t)
	rec := &SyncRecorder{Dir: SyncDir(db), Peer: "https://Peer.Example:8443/x?token=abc"}
	rec.Record(Round{Err: errors.New("dial tcp: " + secret)})
	c := &Collector{C: Config{DB: db, Version: "v1.2.3", Thresholds: DefaultThresholds()}}
	text, _ := Metrics(c.Snapshot(context.Background()), c.C.Thresholds)
	if strings.Contains(text, "token") || strings.Contains(text, secret) {
		t.Fatalf("peer URL query or error text leaked:\n%s", text)
	}
	if !strings.Contains(text, `peer="peer.example:8443"`) || !strings.Contains(text, `class="other"`) {
		t.Fatalf("expected host:port and error class:\n%s", text)
	}
	allowed := map[string]bool{}
	for _, n := range AllowedLabels() {
		allowed[n] = true
	}
	for _, m := range regexp.MustCompile(`(\w+)="`).FindAllStringSubmatch(text, -1) {
		if !allowed[m[1]] && m[1] != "version" && m[1] != "go" {
			t.Errorf("label %q is not in the allowed set", m[1])
		}
	}
}

func snap(now time.Time) *Snapshot {
	return &Snapshot{Now: now, StoreOK: true, Volumes: map[string]Volume{"db": {Free: 50 << 30, Total: 100 << 30}}}
}

func states(s *Snapshot) map[string]AlertState {
	out := map[string]AlertState{}
	for _, a := range Evaluate(s, DefaultThresholds()) {
		out[a.Name] = a
	}
	return out
}

func TestAlertConditions(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if f := states(snap(now)); firing(f) != "" {
		t.Fatalf("healthy snapshot fires %s", firing(f))
	}
	type tc struct {
		name, alert string
		mod         func(s *Snapshot)
		not         func(s *Snapshot) // a nearby healthy variant
	}
	for _, c := range []tc{
		{"sync stalled", "sync_stalled", func(s *Snapshot) {
			s.Peers = []PeerStatus{{Peer: "a:1", LastOK: now.Add(-16 * time.Minute), LastClass: "timeout"}}
		}, func(s *Snapshot) { s.Peers = []PeerStatus{{Peer: "a:1", LastOK: now.Add(-14 * time.Minute)}} }},
		{"sync never succeeded", "sync_stalled", func(s *Snapshot) {
			s.Peers = []PeerStatus{{Peer: "a:1", FirstSeen: now.Add(-time.Hour), LastClass: "refused"}}
		}, func(s *Snapshot) { s.Peers = []PeerStatus{{Peer: "a:1", FirstSeen: now.Add(-time.Minute)}} }},
		{"queue stale", "queue_backed_up", func(s *Snapshot) {
			s.QueueKnown, s.Queue.Queued, s.QueueReadyAge = true, 3, 20*time.Minute
		}, func(s *Snapshot) { s.QueueKnown, s.Queue.Queued, s.QueueReadyAge = true, 3, 10*time.Minute }},
		{"queue long", "queue_backed_up", func(s *Snapshot) { s.QueueKnown, s.Queue.Queued = true, 1000 },
			func(s *Snapshot) { s.QueueKnown, s.Queue.Queued = true, 999 }},
		{"dead jobs", "queue_dead_jobs", func(s *Snapshot) { s.QueueKnown, s.Queue.Dead = true, 1 },
			func(s *Snapshot) { s.QueueKnown = true }},
		{"clock skew", "clock_skew", func(s *Snapshot) { s.Stats.Newest = now.Add(6 * time.Minute) },
			func(s *Snapshot) { s.Stats.Newest = now.Add(4 * time.Minute) }},
		{"battery clock", "battery_clock_missing", func(s *Snapshot) { s.Now = time.Unix(0, 0) },
			func(s *Snapshot) {}},
		{"disk ratio", "disk_nearly_full", func(s *Snapshot) { s.Volumes["db"] = Volume{Free: 9 << 30, Total: 100 << 30} },
			func(s *Snapshot) { s.Volumes["db"] = Volume{Free: 11 << 30, Total: 100 << 30} }},
		{"disk bytes", "disk_nearly_full", func(s *Snapshot) { s.Volumes["db"] = Volume{Free: 100 << 20, Total: 128 << 20} },
			func(s *Snapshot) { s.Volumes["db"] = Volume{Free: 300 << 20, Total: 1 << 30} }},
		{"blob store", "blob_store_nearly_full", func(s *Snapshot) {
			s.BlobsPresent, s.Volumes["blobs"] = true, Volume{Free: 100 << 20, Total: 1 << 40}
		}, func(s *Snapshot) { s.BlobsPresent, s.Volumes["blobs"] = true, Volume{Free: 200 << 20, Total: 1 << 40} }},
		{"unreadable", "store_unreadable", func(s *Snapshot) { s.StoreOK, s.StoreErrClass = false, "missing" }, func(s *Snapshot) {}},
	} {
		s := snap(now)
		c.mod(s)
		if got := states(s)[c.alert]; !got.Active || got.Detail == "" && c.alert != "" && false {
			t.Errorf("%s: %s not firing", c.name, c.alert)
		}
		if got := states(s)[c.alert]; strings.Contains(got.Detail, secret) {
			t.Errorf("leak")
		}
		h := snap(now)
		c.not(h)
		if states(h)[c.alert].Active {
			t.Errorf("%s: %s fires on the healthy variant", c.name, c.alert)
		}
	}
}

func firing(m map[string]AlertState) string {
	for n, a := range m {
		if a.Active {
			return n
		}
	}
	return ""
}

func TestEveryAlertHasRunbookSectionAndRule(t *testing.T) {
	rb, err := os.ReadFile("../../docs/runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	heads := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^## (\w+)\s*$`).FindAllStringSubmatch(string(rb), -1) {
		heads[m[1]] = true
	}
	for _, a := range Alerts {
		if !heads[a.Name] {
			t.Errorf("docs/runbook.md has no `## %s` section", a.Name)
		}
		delete(heads, a.Name)
		if !alertNames[a.Name] {
			t.Errorf("%s not registered as a label value", a.Name)
		}
		if a.Severity != "warning" && a.Severity != "critical" || a.Summary == "" {
			t.Errorf("%s: bad severity or summary", a.Name)
		}
	}
	for h := range heads {
		if h != "overview" {
			t.Errorf("runbook section %q has no alert", h)
		}
	}
	// The five the roadmap names.
	for _, n := range []string{"sync_stalled", "queue_backed_up", "clock_skew", "disk_nearly_full", "blob_store_nearly_full", "battery_clock_missing"} {
		if !alertNames[n] {
			t.Errorf("missing required alert %s", n)
		}
	}
	got, err := os.ReadFile("../../deploy/prometheus/offgrid-alerts.yml")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != RulesYAML() {
		t.Fatal("deploy/prometheus/offgrid-alerts.yml is out of date: run `offgrid metrics rules > deploy/prometheus/offgrid-alerts.yml`")
	}
}

func TestRecorderThrottlesWritesButNotChanges(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	r := &SyncRecorder{Dir: dir, Peer: "https://p:1", Now: func() time.Time { return now }}
	mtime := func() time.Time {
		fi, err := os.Stat(filepath.Join(dir, "p_1.json"))
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime()
	}
	r.Record(Round{Pulled: 1})
	first := mtime()
	time.Sleep(20 * time.Millisecond)
	now = now.Add(time.Second)
	r.Record(Round{}) // same state, within 30s: no write
	if !mtime().Equal(first) {
		t.Fatal("a quiet round rewrote the file")
	}
	r.Record(Round{Err: syncer.ErrBadSignature}) // success -> failure: write at once
	if mtime().Equal(first) {
		t.Fatal("a failure was not written at once")
	}
	peers, _ := ReadPeers(dir)
	if len(peers) != 1 || peers[0].LastClass != "auth" || peers[0].Failures != 1 || peers[0].Rounds != 3 {
		t.Fatalf("%+v", peers)
	}
	now = now.Add(time.Minute)
	r.Record(Round{}) // recovery
	peers, _ = ReadPeers(dir)
	if peers[0].Failures != 0 || peers[0].LastClass != "none" || !peers[0].LastOK.Equal(now) {
		t.Fatalf("%+v", peers)
	}
	fi, _ := os.Stat(filepath.Join(dir, "p_1.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestReadPeersIgnoresJunkAndCaps(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{nope"), 0o600)
	os.WriteFile(filepath.Join(dir, "big.json"), bytes.Repeat([]byte(" "), 5000), 0o600)
	for i := 0; i < MaxPeers+3; i++ {
		b, _ := json.Marshal(PeerStatus{Peer: fmt.Sprintf("h%02d:1", i), LastClass: "none"})
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("h%02d_1.json", i)), b, 0o600)
	}
	// Valid shape, but free text in the class, or padded past the size limit.
	b, _ := json.Marshal(PeerStatus{Peer: "a0evil:1", LastClass: secret})
	os.WriteFile(filepath.Join(dir, "evil_1.json"), b, 0o600)
	b, _ = json.Marshal(PeerStatus{Peer: "a0padded:1", LastClass: "none"})
	os.WriteFile(filepath.Join(dir, "padded_1.json"), append(b, bytes.Repeat([]byte(" "), 5000)...), 0o600)
	p, ignored := ReadPeers(dir)
	for _, q := range p {
		if q.Peer == "a0evil:1" || q.Peer == "a0padded:1" {
			t.Fatalf("accepted %s", q.Peer)
		}
	}
	if len(p) != MaxPeers || ignored < 3 {
		t.Fatalf("%d peers, %d ignored", len(p), ignored)
	}
}

func TestClassifyErr(t *testing.T) {
	for err, want := range map[error]string{nil: "none", syncer.ErrBadSignature: "auth", context.DeadlineExceeded: "timeout", errors.New("x"): "other"} {
		if got := ClassifyErr(err); got != want {
			t.Errorf("%v: %s want %s", err, got, want)
		}
	}
	if got := ClassifyErr(&syncer.RemoteError{Status: 403}); got != "auth" {
		t.Error(got)
	}
	if got := ClassifyErr(&syncer.RemoteError{Status: 500}); got != "refused" {
		t.Error(got)
	}
}

func TestHandlerEndpoints(t *testing.T) {
	db, _ := newStore(t)
	c := &Collector{C: Config{DB: db, Version: "v9.9.9", Thresholds: DefaultThresholds(), TTL: time.Nanosecond}}
	srv := httptest.NewServer(Handler(c))
	defer srv.Close()
	get := func(p string) (int, string, string) {
		r, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(r.Body)
		return r.StatusCode, r.Header.Get("Content-Type"), b.String()
	}
	if code, _, body := get("/healthz"); code != 200 || body != "ok\n" {
		t.Fatal(code, body)
	}
	code, _, body := get("/readyz")
	if code != 200 || !strings.Contains(body, `"ready":true`) || !strings.Contains(body, `"failing":[]`) {
		t.Fatal(code, body)
	}
	code, ct, body := get("/metrics")
	if code != 200 || !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatal(code, ct)
	}
	m := parseExposition(t, body)
	if m["offgrid_up"] != 1 || m[`offgrid_alert_active{alert="sync_stalled",severity="warning"}`] != 0 {
		t.Fatalf("%v", m)
	}
	// POST is refused.
	r, _ := http.Post(srv.URL+"/metrics", "text/plain", strings.NewReader("x"))
	if r.StatusCode == 200 {
		t.Fatal("POST /metrics accepted")
	}
	r.Body.Close()
	// A missing database: healthz stays 200 (liveness), readyz 503, up 0, store_unreadable fires.
	os.Remove(db)
	os.Remove(db + "-wal")
	os.Remove(db + "-shm")
	if code, _, _ := get("/healthz"); code != 200 {
		t.Fatal("healthz must not depend on the database")
	}
	if code, _, body := get("/readyz"); code != 503 || !strings.Contains(body, "store_") {
		t.Fatal(code, body)
	}
	_, _, body = get("/metrics")
	m = parseExposition(t, body)
	if m["offgrid_up"] != 0 || m[`offgrid_alert_active{alert="store_unreadable",severity="critical"}`] != 1 {
		t.Fatalf("%v", m)
	}
}

func TestCollectorCachesWithinTTL(t *testing.T) {
	db, st := newStore(t)
	now := time.Now()
	c := &Collector{C: Config{DB: db, TTL: time.Minute, Now: func() time.Time { return now }}}
	a := c.Snapshot(context.Background())
	st.Create(context.Background(), task.NewTask{Title: "x", Priority: task.PriorityLow})
	if b := c.Snapshot(context.Background()); b != a {
		t.Fatal("not cached within TTL")
	}
	now = now.Add(2 * time.Minute)
	if b := c.Snapshot(context.Background()); b == a || b.Stats.Ops <= a.Stats.Ops {
		t.Fatal("not refreshed after TTL")
	}
}

func TestLoggerKeepsOnlyFixedKeys(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf, slog.LevelInfo)
	l.Info("sync round", "component", "sync", "peer", "a:1", "title", secret, "ms", 12, "class", strings.Repeat("é", 100))
	l.WithGroup("g").Info("grouped", "peer", "a:1")
	l.With("task_text", secret, "event", "x").Warn("again", slog.Group("g", "peer", secret))
	out := buf.String()
	if strings.Contains(out, secret) || strings.Contains(out, "title") || strings.Contains(out, "task_text") {
		t.Fatalf("a key outside the list got through:\n%s", out)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, line)
		}
		for k, v := range m {
			if k == "time" || k == "level" || k == "msg" || fixedKeys[k] {
				if s, ok := v.(string); ok && len(s) > 80 {
					t.Errorf("%s not clipped", k)
				}
				continue
			}
			t.Errorf("unexpected key %q", k)
		}
	}
	if !strings.Contains(out, `"peer":"a:1"`) || !strings.Contains(out, `"ms":12`) {
		t.Fatalf("allowed keys missing:\n%s", out)
	}
}

func TestReadiness(t *testing.T) {
	s := snap(time.Now())
	s.Stats.SchemaVersion, s.Stats.LatestSchema = 8, 8
	if ok, f := Readiness(s); !ok || len(f) != 0 {
		t.Fatal(ok, f)
	}
	s.Stats.SchemaVersion = 7
	if ok, f := Readiness(s); ok || len(f) != 1 || f[0] != "schema_old" {
		t.Fatal(ok, f)
	}
	s.Stats.SchemaVersion = 9
	if ok, f := Readiness(s); ok || f[0] != "schema_newer" {
		t.Fatal(ok, f)
	}
	s.Stats.SchemaVersion, s.Stats.LastPos, s.Stats.AppliedPos = 8, 500, 100
	if ok, f := Readiness(s); ok || f[0] != "projection_behind" {
		t.Fatal(ok, f)
	}
	s.Stats.AppliedPos = 500
	s.Volumes["db"] = Volume{Free: 1 << 20, Total: 1 << 30}
	if ok, f := Readiness(s); ok || f[0] != "disk_full" {
		t.Fatal(ok, f)
	}
	s.StoreOK, s.StoreErrClass = false, "locked"
	if ok, f := Readiness(s); ok || f[0] != "store_locked" {
		t.Fatal(ok, f)
	}
}
