package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseAndCompare(t *testing.T) {
	order := []string{"0.9.9", "1.0.0-rc1", "1.0.0-rc2", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0"}
	for i := range order {
		for j := range order {
			a, _ := Parse(order[i])
			b, _ := Parse(order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%s,%s)=%d want %d", order[i], order[j], got, want)
			}
		}
	}
	if v, err := Parse("v1.2.3+build.5"); err != nil || v != (Version{1, 2, 3, ""}) {
		t.Fatal(v, err)
	}
	for _, bad := range []string{"", "1.2", "1.2.x", "01.2.3", "1.2.3.4", "-1.0.0", "latest"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func serve(t *testing.T, code int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "offgrid-update-check" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("request carries more than it should: %v", r.Header)
		}
		w.WriteHeader(code)
		w.Write([]byte(body))
	}))
}

func TestCheckStatuses(t *testing.T) {
	for _, c := range []struct{ cur, tag, want string }{
		{"0.30.1", "v0.31.0", "newer"}, {"0.31.0", "v0.31.0", "current"}, {"0.32.0", "v0.31.0", "ahead"}, {"1.0.0-rc1", "v1.0.0", "newer"},
	} {
		s := serve(t, 200, `{"tag_name":"`+c.tag+`","html_url":"https://github.com/o/r/releases/tag/`+c.tag+`"}`)
		r, err := Check(context.Background(), c.cur, s.URL, nil)
		s.Close()
		if err != nil || r.Status != c.want || r.Latest != strings.TrimPrefix(c.tag, "v") || !strings.HasPrefix(r.URL, "https://") {
			t.Errorf("%+v: %+v %v", c, r, err)
		}
	}
}

func TestCheckRefusesBadAnswers(t *testing.T) {
	big := `{"tag_name":"v9.0.0","html_url":"https://x/` + strings.Repeat("a", 2<<20) + `"}`
	for name, tc := range map[string]struct {
		code int
		body string
	}{
		"server error": {500, ""}, "error with a valid body": {503, `{"tag_name":"v9.0.0"}`}, "not found": {404, `{"tag_name":"v9.0.0"}`}, "not json": {200, "<html>"}, "bad tag": {200, `{"tag_name":"nightly"}`},
		"prerelease": {200, `{"tag_name":"v9.0.0","prerelease":true}`}, "draft": {200, `{"tag_name":"v9.0.0","draft":true}`},
		"oversized": {200, big},
	} {
		s := serve(t, tc.code, tc.body)
		if _, err := Check(context.Background(), "1.0.0", s.URL, nil); err == nil {
			t.Errorf("%s accepted", name)
		}
		s.Close()
	}
	// A hostile link is dropped, not printed.
	s := serve(t, 200, `{"tag_name":"v9.0.0","html_url":"javascript:alert(1)\u001b[2J"}`)
	defer s.Close()
	r, err := Check(context.Background(), "1.0.0", s.URL, nil)
	if err != nil || r.URL != "" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestCheckOnlyHTTPSOrLoopback(t *testing.T) {
	for _, u := range []string{"http://example.com/x", "ftp://x/y", "file:///etc/passwd", "http://192.168.1.5/x", "::bad"} {
		if _, err := Check(context.Background(), "1.0.0", u, nil); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

func TestCheckDoesNotFollowRedirectToPlainHTTP(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/x", http.StatusFound)
	}))
	defer s.Close()
	if _, err := Check(context.Background(), "1.0.0", s.URL, nil); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("%v", err)
	}
}

func TestCheckHonoursContext(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(2 * time.Second) }))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Check(ctx, "1.0.0", s.URL, nil); err == nil || time.Since(start) > time.Second {
		t.Fatal(err, time.Since(start))
	}
}
