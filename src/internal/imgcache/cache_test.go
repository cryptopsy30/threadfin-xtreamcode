package imgcache

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Minimal valid image headers/payloads for tests.
var (
	samplePNG  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	samplePNG2 = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'E', 'N', 'D'}
	sampleJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	sampleWebP = []byte{'R', 'I', 'F', 'F', 0x10, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
	sampleSVG  = []byte(`<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`)
)

func TestCachedURLFormatAndClientHeaders(t *testing.T) {
	var seenUA atomic.Value

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA.Store(r.Header.Get("User-Agent"))
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(samplePNG)
	}))
	defer ts.Close()

	cacheDir := t.TempDir() + string(os.PathSeparator)
	baseCacheURL := "http://example.com:34400/images/"

	c, err := New(cacheDir, baseCacheURL, true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if c.client == nil || c.client.Timeout != 15*time.Second {
		t.Fatalf("expected dedicated http.Client with 15s timeout, got %+v", c.client)
	}

	logoSrc := ts.URL + "/channels/espn.png"

	// First call before Caching() queues the URL and returns original src.
	first := c.Image.GetURL(logoSrc, "", "34400", false, 443, "")
	if first != logoSrc {
		t.Fatalf("expected uncached GetURL to return original %q, got %q", logoSrc, first)
	}
	if len(c.Queue) != 1 || c.Queue[0] != logoSrc {
		t.Fatalf("expected Queue to contain [%q], got %v", logoSrc, c.Queue)
	}

	c.Image.Caching()

	ua, _ := seenUA.Load().(string)
	if !strings.HasPrefix(ua, "Mozilla/5.0") {
		t.Fatalf("expected browser-friendly Mozilla/5.0 User-Agent, got %q", ua)
	}

	expectedName := strToMD5(logoSrc) + ".png"
	expectedURL := baseCacheURL + expectedName

	got := c.Image.GetURL(logoSrc, "", "34400", false, 443, "")
	if got != expectedURL {
		t.Fatalf("expected cached URL %q, got %q", expectedURL, got)
	}
	if strings.Contains(got, cacheDir) || strings.Contains(got, filepath.Clean(cacheDir)) {
		t.Fatalf("cached URL %q must never contain filesystem cache path %q", got, cacheDir)
	}
	if len(c.Queue) != 0 {
		t.Fatalf("expected Queue to be empty after Caching(), got %v", c.Queue)
	}

	diskBytes, err := os.ReadFile(filepath.Join(cacheDir, expectedName))
	if err != nil {
		t.Fatalf("expected cached file on disk: %v", err)
	}
	if !bytes.Equal(diskBytes, samplePNG) {
		t.Fatalf("cached disk bytes mismatch")
	}
}

func TestQueryParameterizedURLsDoNotCollideAndDequeue(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("id") {
		case "1":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(samplePNG)
		case "2":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(samplePNG2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cacheDir := t.TempDir()
	c, err := New(cacheDir, "http://example.com:34400/images/", true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	src1 := ts.URL + "/picon/logo.png?id=1"
	src2 := ts.URL + "/picon/logo.png?id=2"

	_ = c.Image.GetURL(src1, "", "34400", false, 443, "")
	_ = c.Image.GetURL(src2, "", "34400", false, 443, "")

	if len(c.Queue) != 2 {
		t.Fatalf("expected 2 distinct queued URLs, got %v", c.Queue)
	}

	c.Image.Caching()

	if len(c.Queue) != 0 {
		t.Fatalf("expected query-parameterized URLs to be dequeued, remaining: %v", c.Queue)
	}

	url1 := c.Image.GetURL(src1, "", "34400", false, 443, "")
	url2 := c.Image.GetURL(src2, "", "34400", false, 443, "")

	if url1 == url2 {
		t.Fatalf("query-parameterized URLs collided: both produced %q", url1)
	}

	want1 := "http://example.com:34400/images/" + strToMD5(src1) + ".png"
	want2 := "http://example.com:34400/images/" + strToMD5(src2) + ".png"
	if url1 != want1 || url2 != want2 {
		t.Fatalf("unexpected cached URLs:\n got1=%q want1=%q\n got2=%q want2=%q", url1, want1, url2, want2)
	}

	b1, err := os.ReadFile(filepath.Join(cacheDir, strToMD5(src1)+".png"))
	if err != nil {
		t.Fatalf("read cached file 1: %v", err)
	}
	b2, err := os.ReadFile(filepath.Join(cacheDir, strToMD5(src2)+".png"))
	if err != nil {
		t.Fatalf("read cached file 2: %v", err)
	}
	if !bytes.Equal(b1, samplePNG) || !bytes.Equal(b2, samplePNG2) {
		t.Fatalf("cached file payloads collided or mismatched")
	}
}

func TestExtensionlessURLsCachedAndReloadedFromDisk(t *testing.T) {
	var hits atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/logo/123":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(samplePNG)
		case "/logo/webp-magic":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(sampleWebP)
		case "/logo/svg-icon":
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			_, _ = w.Write(sampleSVG)
		case "/get_logo.php":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(sampleJPEG)
		case "/cdn/logo.png":
			// CDN serves WebP bytes for a .png URL; cache must store .webp so Content-Type matches.
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(sampleWebP)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cacheDir := t.TempDir()
	baseCacheURL := "http://example.com:34400/images/"

	c, err := New(cacheDir, baseCacheURL, true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	pngSrc := ts.URL + "/logo/123"
	webpSrc := ts.URL + "/logo/webp-magic"
	svgSrc := ts.URL + "/logo/svg-icon"
	phpSrc := ts.URL + "/get_logo.php?ch=42"
	cdnWebpSrc := ts.URL + "/cdn/logo.png"

	for _, s := range []string{pngSrc, webpSrc, svgSrc, phpSrc, cdnWebpSrc} {
		if got := c.Image.GetURL(s, "", "34400", false, 443, ""); got != s {
			t.Fatalf("expected initial GetURL(%q) == %q, got %q", s, s, got)
		}
	}

	c.Image.Caching()

	cases := []struct {
		src     string
		wantExt string
	}{
		{pngSrc, ".png"},
		{webpSrc, ".webp"},
		{svgSrc, ".svg"},
		{phpSrc, ".jpg"},
		{cdnWebpSrc, ".webp"},
	}

	for _, tc := range cases {
		want := baseCacheURL + strToMD5(tc.src) + tc.wantExt
		if got := c.Image.GetURL(tc.src, "", "34400", false, 443, ""); got != want {
			t.Fatalf("for %q: expected cached URL %q, got %q", tc.src, want, got)
		}
	}

	// Simulate XEPG rebuild / restart creating a fresh Cache on the same directory:
	// extensionless URLs must resolve directly from disk without re-queuing or re-downloading.
	beforeHits := hits.Load()
	reloaded, err := New(cacheDir, baseCacheURL, true)
	if err != nil {
		t.Fatalf("reloaded New failed: %v", err)
	}

	for _, tc := range cases {
		want := baseCacheURL + strToMD5(tc.src) + tc.wantExt
		if got := reloaded.Image.GetURL(tc.src, "", "34400", false, 443, ""); got != want {
			t.Fatalf("after reload for %q: expected %q, got %q", tc.src, want, got)
		}
	}
	if len(reloaded.Queue) != 0 {
		t.Fatalf("expected reloaded cache not to re-queue existing files, got %v", reloaded.Queue)
	}
	if hits.Load() != beforeHits {
		t.Fatalf("expected zero extra HTTP hits on reload, got %d -> %d", beforeHits, hits.Load())
	}
}

func TestHTMLErrorAndInvalidResponsesRejected(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html-error.png":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>error</html>"))
		case "/spoofed-html.png":
			// Lying Content-Type header with HTML error body
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Access Denied</body></html>"))
		case "/spoofed-json.png":
			// Lying Content-Type header with non-image JSON error body
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
		case "/empty.png":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
		case "/notfound.png":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(samplePNG)
		case "/plain-error.png":
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Error: invalid token"))
		}
	}))
	defer ts.Close()

	cacheDir := t.TempDir()
	c, err := New(cacheDir, "http://example.com:34400/images/", true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	badURLs := []string{
		ts.URL + "/html-error.png",
		ts.URL + "/spoofed-html.png",
		ts.URL + "/spoofed-json.png",
		ts.URL + "/empty.png",
		ts.URL + "/notfound.png",
		ts.URL + "/plain-error.png",
	}

	for _, u := range badURLs {
		_ = c.Image.GetURL(u, "", "34400", false, 443, "")
	}

	c.Image.Caching()

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected 0 cached files on disk for rejected responses, found: %v", names)
	}

	for _, u := range badURLs {
		if got := c.Image.GetURL(u, "", "34400", false, 443, ""); got != u {
			t.Fatalf("expected rejected URL %q to fall back to original URL, got %q", u, got)
		}
	}
}

func TestForceHTTPSAndHTTPDomainRewriting(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(samplePNG)
	}))
	defer ts.Close()

	cacheDir := t.TempDir()
	c, err := New(cacheDir, "http://[::1]:34400/images/", true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	src := ts.URL + "/bbc.png"
	_ = c.Image.GetURL(src, "", "34400", false, 443, "")
	c.Image.Caching()

	fileName := strToMD5(src) + ".png"

	// 1. Default cacheURL (IPv6)
	if got := c.Image.GetURL(src, "", "34400", false, 443, ""); got != "http://[::1]:34400/images/"+fileName {
		t.Fatalf("unexpected default URL: %q", got)
	}

	// 2. http_domain without port + http_port
	if got := c.Image.GetURL(src, "tv.example.local", "8088", false, 443, ""); got != "http://tv.example.local:8088/images/"+fileName {
		t.Fatalf("unexpected http_domain+port URL: %q", got)
	}

	// 3. http_domain already containing port
	if got := c.Image.GetURL(src, "tv.example.local:9000", "8088", false, 443, ""); got != "http://tv.example.local:9000/images/"+fileName {
		t.Fatalf("unexpected http_domain(with port) URL: %q", got)
	}

	// 4. http_domain with bare IPv6 and bracketed IPv6
	if got := c.Image.GetURL(src, "::1", "8088", false, 443, ""); got != "http://[::1]:8088/images/"+fileName {
		t.Fatalf("unexpected bare IPv6 http_domain URL: %q", got)
	}
	if got := c.Image.GetURL(src, "[::1]", "8088", false, 443, ""); got != "http://[::1]:8088/images/"+fileName {
		t.Fatalf("unexpected bracketed IPv6 http_domain URL: %q", got)
	}
	if got := c.Image.GetURL(src, "[::1]:9000", "8088", false, 443, ""); got != "http://[::1]:9000/images/"+fileName {
		t.Fatalf("unexpected IPv6+port http_domain URL: %q", got)
	}

	// 5. force_https with https_domain, https_domain+port, and IPv6 fallback
	if got := c.Image.GetURL(src, "tv.example.local", "8088", true, 8443, "secure.example.local"); got != "https://secure.example.local:8443/images/"+fileName {
		t.Fatalf("unexpected force_https URL: %q", got)
	}
	if got := c.Image.GetURL(src, "tv.example.local", "8088", true, 8443, "secure.example.local:9443"); got != "https://secure.example.local:9443/images/"+fileName {
		t.Fatalf("unexpected force_https(with port) URL: %q", got)
	}
	if got := c.Image.GetURL(src, "", "34400", true, 443, ""); got != "https://[::1]:443/images/"+fileName {
		t.Fatalf("unexpected force_https IPv6 fallback URL: %q", got)
	}

	// 6. Passing an already-cached URL back into GetURL does not re-hash or re-queue it
	alreadyCached := "http://127.0.0.1:34400/images/" + fileName
	rewritten := c.Image.GetURL(alreadyCached, "", "34400", true, 443, "secure.example.local")
	if rewritten != "https://secure.example.local:443/images/"+fileName {
		t.Fatalf("expected already-cached URL to rewrite cleanly, got %q", rewritten)
	}
	if len(c.Queue) != 0 {
		t.Fatalf("expected already-cached URL not to be queued, got %v", c.Queue)
	}
}

func TestImageRemoveCleansUnreferencedWithoutDeletingActive(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(samplePNG)
	}))
	defer ts.Close()

	cacheDir := t.TempDir()

	// Pre-populate disk with one unreferenced stale file and one pre-cached active file.
	staleName := "00000000000000000000000000000000.png"
	if err := os.WriteFile(filepath.Join(cacheDir, staleName), samplePNG, 0644); err != nil {
		t.Fatalf("write stale file: %v", err)
	}

	preExistingSrc := ts.URL + "/preexisting/logo"
	preExistingName := strToMD5(preExistingSrc) + ".png"
	if err := os.WriteFile(filepath.Join(cacheDir, preExistingName), samplePNG, 0644); err != nil {
		t.Fatalf("write preexisting file: %v", err)
	}

	c, err := New(cacheDir, "http://example.com:34400/images/", true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// Simulate an in-flight temp file written during Caching(); Remove() must not delete it.
	inFlightTmp := ".imgcache-inflight.tmp"
	if err := os.WriteFile(filepath.Join(cacheDir, inFlightTmp), samplePNG, 0600); err != nil {
		t.Fatalf("write in-flight temp file: %v", err)
	}

	// Reference preExistingSrc via GetURL (hits disk cache) and queue freshSrc for download.
	if got := c.Image.GetURL(preExistingSrc, "", "34400", false, 443, ""); got != "http://example.com:34400/images/"+preExistingName {
		t.Fatalf("expected preexisting file to be served immediately, got %q", got)
	}

	freshSrc := ts.URL + "/fresh.png"
	_ = c.Image.GetURL(freshSrc, "", "34400", false, 443, "")
	c.Image.Caching()

	freshName := strToMD5(freshSrc) + ".png"

	// Run garbage collection.
	c.Image.Remove()

	if _, err := os.Stat(filepath.Join(cacheDir, staleName)); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced stale file %q to be removed, stat err=%v", staleName, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, preExistingName)); err != nil {
		t.Fatalf("expected referenced preexisting file %q to be preserved: %v", preExistingName, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, freshName)); err != nil {
		t.Fatalf("expected newly cached active file %q to be preserved: %v", freshName, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, inFlightTmp)); err != nil {
		t.Fatalf("expected in-flight temp file %q to be preserved during Remove: %v", inFlightTmp, err)
	}
}

func TestCachingReleasesLockDuringNetworkIOAndBoundsConcurrency(t *testing.T) {
	var inFlight atomic.Int32
	var maxSeen atomic.Int32

	cacheDir := t.TempDir()
	c, err := New(cacheDir, "http://example.com:34400/images/", true)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		// Calling GetURL from inside the HTTP server handler while Caching() is mid-download
		// would deadlock if Caching() held c.Lock() across network I/O.
		probe := "http://example.com/probe.png"
		_ = c.Image.GetURL(probe, "", "34400", false, 443, "")

		time.Sleep(15 * time.Millisecond)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(samplePNG)
	}))
	defer ts.Close()

	const totalLogos = 20
	urls := make([]string, totalLogos)
	for i := 0; i < totalLogos; i++ {
		urls[i] = fmt.Sprintf("%s/logo/%d", ts.URL, i)
		_ = c.Image.GetURL(urls[i], "", "34400", false, 443, "")
	}

	done := make(chan struct{})
	go func() {
		c.Image.Caching()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Caching() timed out or deadlocked")
	}

	peak := maxSeen.Load()
	if peak < 2 {
		t.Fatalf("expected concurrent worker downloads (peak >= 2), got peak=%d", peak)
	}
	if peak > defaultWorkerCount {
		t.Fatalf("expected bounded concurrency <= %d, got peak=%d", defaultWorkerCount, peak)
	}

	for _, u := range urls {
		want := "http://example.com:34400/images/" + strToMD5(u) + ".png"
		if got := c.Image.GetURL(u, "", "34400", false, 443, ""); got != want {
			t.Fatalf("expected %q to be cached at %q, got %q", u, want, got)
		}
	}
}
