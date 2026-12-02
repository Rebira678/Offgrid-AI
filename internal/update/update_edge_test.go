package update

import (
	"context"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestParseRejectsMalformedAndInjectionTags(t *testing.T) {
	bad := []string{
		"",
		"   ",
		"v",
		"1.2",
		"1.2.3.4",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"-1.2.3",
		"1.2.3-",
		"1.2.3-alpha..1",
		"1.2.3-.alpha",
		"1.2.3-alpha.",
		"1.2.3-rc1\x1b[2J",
		"1.2.3-rc 1",
		"1.2.3-rc\n1",
		"1.2.3-rc$bad",
		"1.2.3-01",
		"1.2.3-alpha.01",
		"1.2.3+",
		"9999999999999999999999999.0.0",
		"1.2.x",
		"latest",
	}
	for _, s := range bad {
		if v, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) unexpectedly succeeded: %+v", s, v)
		}
	}

	okCases := map[string]Version{
		" v1.2.3 ":            {1, 2, 3, ""},
		"1.2.3-rc.1+build.42": {1, 2, 3, "rc.1"},
		"1.2.3+build-1":       {1, 2, 3, ""},
		"1.2.3-01a":           {1, 2, 3, "01a"},
		"1.2.3-0":             {1, 2, 3, "0"},
		"0.0.0":               {0, 0, 0, ""},
	}
	for in, want := range okCases {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
}

func TestCompareSemVerPrereleaseNumericAndLex(t *testing.T) {
	order := []string{
		"1.0.0-1",
		"1.0.0-2",
		"1.0.0-10",
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.2",
		"1.0.0-alpha.10",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-rc.2",
		"1.0.0-rc.10",
		"1.0.0",
	}
	for i := range order {
		for j := range order {
			a, err := Parse(order[i])
			if err != nil {
				t.Fatal(err)
			}
			b, err := Parse(order[j])
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
}

func TestCheckSafeLinkAndWhitespaceSanitization(t *testing.T) {
	badURLs := []string{
		"javascript:alert(1)",
		"https://evil.com/\x00foo",
		"https://evil.com/\x1b[31mred",
		"https://evil.com/\u009bfoo",
		"https://user:pass@github.com/o/r",
		"http://github.com/o/r",
		"/relative/path",
		"://broken",
	}
	for _, u := range badURLs {
		if got := safeLink(u); got != "" {
			t.Errorf("safeLink(%q) = %q, want empty", u, got)
		}
	}

	s := serve(t, 200, `{"tag_name":" v2.0.0 \n","html_url":"https://github.com/o/r/releases/tag/v2.0.0"}`)
	defer s.Close()
	r, err := Check(context.Background(), "v1.0.0", s.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Current != "1.0.0" || r.Latest != "2.0.0" || r.Status != "newer" {
		t.Fatalf("unexpected result formatting: %+v", r)
	}
}

func TestCheckRedirectsAndLoopbackVariants(t *testing.T) {
	// TLS server redirecting > 3 hops must fail cleanly.
	var hops int
	var ts *httptest.Server
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops++
		http.Redirect(w, r, ts.URL, http.StatusFound)
	}))
	defer ts.Close()
	if _, err := Check(context.Background(), "1.0.0", ts.URL, ts.Client()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("excessive redirect was not refused: %v", err)
	}
	if hops > 5 {
		t.Fatalf("redirect loop exceeded limit: %d hops", hops)
	}

	// Single valid HTTPS -> HTTPS redirect succeeds.
	var tlsSrv *httptest.Server
	tlsSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, tlsSrv.URL+"/latest", http.StatusMovedPermanently)
			return
		}
		w.Write([]byte(`{"tag_name":"v1.5.0","html_url":"https://github.com/o/r/releases/tag/v1.5.0"}`))
	}))
	defer tlsSrv.Close()
	if res, err := Check(context.Background(), "1.0.0", tlsSrv.URL+"/old", tlsSrv.Client()); err != nil || res.Status != "newer" || res.Latest != "1.5.0" {
		t.Fatalf("valid HTTPS redirect failed: %+v, %v", res, err)
	}

	// Case-insensitive localhost URL accepted; empty host refused.
	srv := serve(t, 200, `{"tag_name":"v1.0.0","html_url":"https://github.com/o/r"}`)
	defer srv.Close()
	upperURL := strings.Replace(srv.URL, "127.0.0.1", "LOCALHOST", 1)
	if res, err := Check(context.Background(), "1.0.0", upperURL, nil); err != nil || res.Status != "current" {
		t.Fatalf("LOCALHOST loopback check failed: %+v, %v", res, err)
	}
	if _, err := Check(context.Background(), "1.0.0", "https:///nohost", nil); err == nil {
		t.Fatal("missing host URL accepted")
	}
}

func TestCompareBigNumericSymmetryAndAlphanumericOrder(t *testing.T) {
	// Numeric pre-release identifiers larger than int64 must still compare numerically.
	order := []string{
		"1.0.0-99999999999999999999",
		"1.0.0-100000000000000000000",
		"1.0.0-1a",
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
	}
	for i := range order {
		for j := range order {
			a, err := Parse(order[i])
			if err != nil {
				t.Fatal(err)
			}
			b, err := Parse(order[j])
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}

	// Structs built without Parse must still satisfy Compare(a,b) == -Compare(b,a).
	a := Version{1, 0, 0, "01"}
	b := Version{1, 0, 0, "1"}
	ab, ba := Compare(a, b), Compare(b, a)
	if ab == 0 || ab != -ba {
		t.Fatalf("antisymmetry broken for leading zeros: Compare(01,1)=%d Compare(1,01)=%d", ab, ba)
	}
}

func TestCheckSecurityBoundariesAndClientPreservation(t *testing.T) {
	// 1. Initial URL with userinfo is refused before any network request is made.
	for _, u := range []string{
		"https://secret:token@127.0.0.1:1/latest",
		"http://user@127.0.0.1:1/latest",
	} {
		if _, err := Check(context.Background(), "1.0.0", u, nil); err == nil {
			t.Errorf("Check accepted URL with userinfo: %s", u)
		}
	}

	// 2. Caller's *http.Client is not mutated and cookies in its Jar are never sent.
	jar, _ := cookiejar.New(nil)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := r.Header.Get("Cookie"); c != "" {
			t.Errorf("unexpected cookie sent: %q", c)
		}
		w.Write([]byte(`{"tag_name":"v1.1.0","html_url":"https://github.com/o/r\u202espoof"}`))
	}))
	defer srv.Close()
	srvURL = srv.URL
	u, _ := url.Parse(srvURL)
	jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "secret"}})

	origRedirect := func(req *http.Request, via []*http.Request) error { return nil }
	hc := &http.Client{Jar: jar, CheckRedirect: origRedirect}
	res, err := Check(context.Background(), "1.0.0", srvURL, hc)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if res.URL != "" {
		t.Fatalf("bidi override link should be stripped, got %q", res.URL)
	}
	if hc.Jar != jar || hc.CheckRedirect == nil {
		t.Fatal("Check mutated caller's http.Client")
	}

	// 3. IPv6 loopback ([::1]) accepted cleanly when host supports IPv6.
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		s6 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"tag_name":"v1.1.0","html_url":"https://github.com/o/r"}`))
		}))
		s6.Listener = ln6
		s6.Start()
		res6, err6 := Check(context.Background(), "1.0.0", s6.URL, nil)
		s6.Close()
		if err6 != nil || res6.Status != "newer" {
			t.Fatalf("IPv6 loopback check failed (%s): %+v %v", s6.URL, res6, err6)
		}
	}

	// 4. Trailing JSON garbage and >1MiB documents (even with valid leading JSON) are rejected.
	for name, body := range map[string]string{
		"trailing garbage": `{"tag_name":"v2.0.0"} trailing`,
		"oversized tail":   `{"tag_name":"v2.0.0"}` + strings.Repeat(" ", maxBody),
		"json null":        `null`,
		"empty":            ``,
	} {
		badSrv := serve(t, 200, body)
		_, err := Check(context.Background(), "1.0.0", badSrv.URL, nil)
		badSrv.Close()
		if err == nil {
			t.Errorf("%s was unexpectedly accepted", name)
		}
	}

	// 5. Exactly 3 HTTPS redirects succeed; HTTPS redirect containing userinfo is rejected.
	var hops int
	var redirSrv *httptest.Server
	redirSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userinfo":
			http.Redirect(w, r, strings.Replace(redirSrv.URL, "https://", "https://u:p@", 1)+"/done", http.StatusFound)
		case "/hop0":
			hops++
			http.Redirect(w, r, redirSrv.URL+"/hop1", http.StatusFound)
		case "/hop1":
			hops++
			http.Redirect(w, r, redirSrv.URL+"/hop2", http.StatusFound)
		case "/hop2":
			hops++
			http.Redirect(w, r, redirSrv.URL+"/done", http.StatusFound)
		default:
			w.Write([]byte(`{"tag_name":"v1.2.0","html_url":"https://github.com/o/r"}`))
		}
	}))
	defer redirSrv.Close()
	if res, err := Check(context.Background(), "1.0.0", redirSrv.URL+"/hop0", redirSrv.Client()); err != nil || res.Latest != "1.2.0" || hops != 3 {
		t.Fatalf("3-hop HTTPS redirect failed: res=%+v err=%v hops=%d", res, err, hops)
	}
	if _, err := Check(context.Background(), "1.0.0", redirSrv.URL+"/userinfo", redirSrv.Client()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect with userinfo should be refused: %v", err)
	}
}

func TestParseAndCheckConcurrencyAndHTTPStatusEdgeCases(t *testing.T) {
	// NUL, CR, non-ASCII digits, and multi-part leading zeroes must fail.
	for _, bad := range []string{
		"1.2.3\x00",
		"1.2.\r3",
		"١.٢.٣",
		"1.0.0-0.01",
		"1.0.0-alpha-1.",
		"1.0.0-alpha..1",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) unexpectedly succeeded", bad)
		}
	}
	if v, err := Parse("1.0.0-0.0"); err != nil || v.Pre != "0.0" {
		t.Fatalf("Parse(1.0.0-0.0) = %+v, %v", v, err)
	}

	// Non-200 HTTP codes (204, 304, 429) must return clear error.
	for _, code := range []int{http.StatusNoContent, http.StatusNotModified, http.StatusTooManyRequests} {
		s := serve(t, code, `{"tag_name":"v2.0.0"}`)
		_, err := Check(context.Background(), "1.0.0", s.URL, nil)
		s.Close()
		if err == nil {
			t.Errorf("HTTP %d should fail", code)
		}
	}

	// Pre-canceled context never touches server.
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{"tag_name":"v2.0.0"}`))
	}))
	defer s.Close()
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Check(cctx, "1.0.0", s.URL, nil); err == nil {
		t.Fatal("canceled context succeeded")
	}
	if hits.Load() != 0 {
		t.Fatalf("canceled context still hit server %d times", hits.Load())
	}

	// Concurrent Check calls under -race with shared *http.Client.
	shared := &http.Client{}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := Check(context.Background(), "1.0.0", s.URL, shared)
			if err != nil || res.Status != "newer" {
				t.Errorf("concurrent Check failed: %+v %v", res, err)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkParseAndCompare(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v1, err := Parse("v1.12.3-rc.10+build.42")
		if err != nil {
			b.Fatal(err)
		}
		v2, err := Parse("1.12.3-rc.2")
		if err != nil {
			b.Fatal(err)
		}
		_ = Compare(v1, v2)
	}
}
