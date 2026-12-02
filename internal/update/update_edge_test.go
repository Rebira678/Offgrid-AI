package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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

