package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mash/kioku/internal/store"
)

type readCountingCatalog struct {
	catalog
	reads atomic.Int32
}

func (c *readCountingCatalog) Read(ctx context.Context, fn func(*store.Queries) error) error {
	c.reads.Add(1)
	return c.catalog.Read(ctx, fn)
}

func assetTestServer(t *testing.T, limit int) *e2e {
	t.Helper()
	var reads *readCountingCatalog
	var server *Server
	e := newConfiguredE2E(t, func(s *Server) {
		reads = &readCountingCatalog{catalog: s.Store}
		s.Store = reads
		s.Config.RatePerMinute = limit
		server = s
	})
	handler := server.Handler()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", webFixtureTime.Format(http.TimeFormat))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	// Keep Origin checks bound to the actual HTTP server used by the requests.
	server.Config.BaseURL = "http://" + ts.Listener.Addr().String()
	ts.Start()
	e.url = ts.URL
	t.Cleanup(func() {
		if got := reads.reads.Load(); got != 0 {
			t.Errorf("assets performed %d catalog reads", got)
		}
	})
	return e
}

func assetRequest(t *testing.T, e *e2e, method, path string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, e.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer ignored-asset-credential")
	r.AddCookie(&http.Cookie{Name: "kioku_session", Value: "also-ignored"})
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	res, err := e.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, body
}

func TestEmbeddedAssetsGETAndHEAD(t *testing.T) {
	t.Parallel()
	e := assetTestServer(t, 100)
	for _, tc := range []struct {
		name, mediaType, hash string
		size                  int
	}{
		{"geist-sans.woff2", "font/woff2", "3626eba547294501c8a4d662c7d9ea3b49734409a4c5a1ccf12fa86429b1687e", 69488},
		{"geist-mono.woff2", "font/woff2", "5d93ee62680bbec1abc5405c2658311f9396f6f9a821ef8551ec463887e600d4", 71212},
		{"geist-OFL.txt", "text/plain; charset=utf-8", "930853ee1daa68554d9e35c8a9175affb74f699fad9a5da6ee5ebe76379d9137", 4368},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/assets/" + tc.name
			status, h, b := assetRequest(t, e, "GET", path, nil)
			if status != 200 || h.Get("Content-Type") != tc.mediaType || h.Get("Content-Length") != strconv.Itoa(tc.size) ||
				h.Get("Cache-Control") != "public, max-age=31536000, immutable" || len(b) != tc.size ||
				fmt.Sprintf("%x", sha256.Sum256(b)) != tc.hash {
				t.Fatalf("GET = %d, %v, %d bytes (SHA-256 %x)", status, h, len(b), sha256.Sum256(b))
			}
			code, head, empty := assetRequest(t, e, "HEAD", path, nil)
			if code != status || !reflect.DeepEqual(h, head) || len(empty) != 0 {
				t.Fatalf("HEAD = %d, %v, %d bytes", code, head, len(empty))
			}
			code, partial, data := assetRequest(t, e, "GET", path, map[string]string{"Range": "bytes=2-9"})
			if code != http.StatusPartialContent || partial.Get("Content-Range") != fmt.Sprintf("bytes 2-9/%d", tc.size) || !bytes.Equal(data, b[2:10]) {
				t.Fatalf("Range = %d, %v, %x", code, partial, data)
			}
		})
	}
}

func TestAssetMissDoesNotUseProjectRoute(t *testing.T) {
	t.Parallel()
	e := assetTestServer(t, 100)
	for _, name := range []string{"x.css", "nested%2Fgeist-sans.woff2", "nested%5Cgeist-sans.woff2", "%2e%2e", "a..b"} {
		t.Run(name, func(t *testing.T) {
			path := "/assets/" + name
			status, get, b := assetRequest(t, e, "GET", path, nil)
			code, head, empty := assetRequest(t, e, "HEAD", path, nil)
			if status != 404 || get.Get("Content-Type") != "text/html; charset=utf-8" ||
				get.Get("Cache-Control") != "no-store" || get.Get("Content-Length") != strconv.Itoa(len(b)) ||
				!bytes.Contains(b, []byte("<h1>Page not found</h1>")) {
				t.Fatalf("GET miss = %d, %v, %q", status, get, b)
			}
			if code != status || !reflect.DeepEqual(get, head) || len(empty) != 0 {
				t.Fatalf("HEAD miss = %d, %v, %d bytes", code, head, len(empty))
			}
		})
	}
	path := "/assets/geist-sans.woff2"
	if code, _, _ := assetRequest(t, e, "POST", path, map[string]string{"Origin": "https://other.example"}); code != 403 {
		t.Fatalf("foreign Origin returned %d", code)
	}
	for _, method := range []string{"POST", "PUT", "OPTIONS"} {
		if code, head, _ := assetRequest(t, e, method, path, map[string]string{"Origin": e.url}); code != 405 || head.Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s = %d, %v", method, code, head)
		}
	}
	for _, limit := range []int{1, 2} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			e := assetTestServer(t, limit)
			type reply struct {
				code int
				h    http.Header
				body []byte
			}
			start := make(chan struct{})
			results := make(chan reply, 2)
			for range 2 {
				go func() {
					<-start
					// This client is exercised only against this test's loopback server.
					req, _ := http.NewRequestWithContext(t.Context(), "GET", e.url+path, nil)
					res, err := e.client.Do(req)
					if err != nil {
						t.Error(err)
						results <- reply{}
						return
					}
					defer func() { _ = res.Body.Close() }()
					b, err := io.ReadAll(res.Body)
					if err != nil {
						t.Error(err)
					}
					results <- reply{res.StatusCode, res.Header, b}
				}()
			}
			close(start)
			a, b := <-results, <-results
			if a.code > b.code {
				a, b = b, a
			}
			if a.code != 200 || limit == 2 && (b.code != 200 || !bytes.Equal(a.body, b.body)) ||
				limit == 1 && (b.code != 429 || b.h.Get("Retry-After") != "60" || b.h.Get("Content-Type") != "application/json; charset=utf-8") {
				t.Fatalf("rate limit %d: %d, %d (%v)", limit, a.code, b.code, b.h)
			}
		})
	}
}

func TestWebCSPFontSourceOrder(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	for _, tc := range []struct{ path, token, suffix string }{
		{"/", "", ""},
		{"/" + p.Namespace, reader, ""},
		{"/" + p.Namespace, owner, projectSettingsCSP},
		{"/" + p.Namespace + "/views/wiki", owner, "; img-src data:" + viewSettingsCSP},
	} {
		req, err := http.NewRequestWithContext(t.Context(), "GET", f.url+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.token != "" {
			req.AddCookie(&http.Cookie{Name: "kioku_session", Value: tc.token})
		}
		res, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		policy := res.Header.Get("Content-Security-Policy")
		if res.StatusCode != http.StatusOK || !strings.HasSuffix(policy, "font-src 'self'; form-action 'self'"+tc.suffix) {
			t.Errorf("%s CSP = %q (HTTP %d)", tc.path, policy, res.StatusCode)
		}
		if tc.path != "/" && res.Header.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s changed Referrer-Policy", tc.path)
		}
		if tc.token == owner {
			_, rest, found := bytes.Cut(body, []byte("<script>"))
			script, _, closed := bytes.Cut(rest, []byte("</script>"))
			hash := sha256.Sum256(script)
			if !found || !closed || !strings.Contains(policy, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(hash[:])+"'") {
				t.Errorf("%s CSP does not match the rendered settings script", tc.path)
			}
			if !bytes.Contains(script, []byte("options.headers['"+viewSettingsVersionHeader+"']")) {
				t.Errorf("%s settings script uses the wrong version header", tc.path)
			}
		}
	}
}
