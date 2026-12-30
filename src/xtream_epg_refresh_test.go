package src

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func buildTestXMLTV(programmeTitle string) string {
	now := time.Now().UTC()
	start := now.Add(-15 * time.Minute).Format("20060102150405 +0000")
	stop := now.Add(45 * time.Minute).Format("20060102150405 +0000")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE tv SYSTEM "xmltv.dtd">
<tv generator-info-name="MockXtream">
  <channel id="tva.ca"><display-name>CA TVA HD</display-name></channel>
  <programme start="%s" stop="%s" channel="tva.ca">
    <title lang="en">%s</title>
  </programme>
</tv>`, start, stop, programmeTitle)
}

type mockXMLTVResponse struct {
	statusCode int
	body       []byte
}

func newControllableEPGXtreamServer(t *testing.T, xmltvResp *atomic.Value, xmltvHits *atomic.Int32, lastUA *atomic.Value) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lastUA != nil {
			lastUA.Store(r.Header.Get("User-Agent"))
		}
		q := r.URL.Query()
		if q.Get("username") != "demo" || q.Get("password") != "secretpass" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"user_info":{"auth":0}}`))
			return
		}

		if r.URL.Path == "/xmltv.php" {
			if xmltvHits != nil {
				xmltvHits.Add(1)
			}
			resp := xmltvResp.Load().(mockXMLTVResponse)
			code := resp.statusCode
			if code == 0 {
				code = http.StatusOK
			}
			w.WriteHeader(code)
			_, _ = w.Write(resp.body)
			return
		}

		switch q.Get("action") {
		case "":
			_, _ = w.Write([]byte(`{"user_info":{"username":"demo","status":"Active","auth":1,"exp_date":"1893456000","active_cons":"0","max_connections":"2"}}`))
		case "get_live_categories":
			_, _ = w.Write([]byte(`[{"category_id":"10","category_name":"CA | General"}]`))
		case "get_live_streams":
			_, _ = w.Write([]byte(`[{"num":1,"name":"CA TVA HD","stream_type":"live","stream_id":101,"epg_channel_id":"tva.ca","category_id":"10"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestXtreamEPG_InvalidOrHTMLPayloadRejectedPreservesCachedXMLTV(t *testing.T) {
	initTestEnvironment(t)
	ResetXtreamRefreshBackoff()
	defer ResetXtreamRefreshBackoff()

	var xmltvResp atomic.Value
	var lastUA atomic.Value
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Morning News Initial")),
	})

	srv := newControllableEPGXtreamServer(t, &xmltvResp, nil, &lastUA)
	defer srv.Close()

	// Blank global UserAgent to verify non-empty fallback User-Agent header is sent
	Settings.UserAgent = "   "

	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "Resilient IPTV",
		ServerURL:              srv.URL,
		Username:               "demo",
		Password:               "secretpass",
		ImportLive:             true,
		CategoryMode:           "selected",
		SelectedLiveCategories: []string{"10"},
		StreamFormat:           "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}
	if ua, _ := lastUA.Load().(string); strings.TrimSpace(ua) == "" {
		t.Fatalf("expected non-empty fallback User-Agent header on xmltv.php request")
	}

	cachedXMLPath := filepath.Join(System.Folder.Data, saved.XMLTVID+".xml")
	origBytes, err := os.ReadFile(cachedXMLPath)
	if err != nil || !strings.Contains(string(origBytes), "Morning News Initial") {
		t.Fatalf("expected cached XMLTV with Morning News Initial, err=%v content=%q", err, string(origBytes))
	}

	// Pin an older timestamp to verify failed EPG syncs do not advance LastEPGUpdate
	pinnedTimestamp := "2026-01-01 08:00:00"
	Settings.Files.Xtream[saved.ID].LastEPGUpdate = pinnedTimestamp
	_ = saveSettings(Settings)

	badPayloads := []struct {
		name string
		resp mockXMLTVResponse
	}{
		{
			name: "HTML rate-limit page with HTTP 200",
			resp: mockXMLTVResponse{
				statusCode: http.StatusOK,
				body:       []byte(`<!DOCTYPE html><html><head><title>429 Too Many Requests</title></head><body>Rate limit exceeded</body></html>`),
			},
		},
		{
			name: "empty HTTP 200 body",
			resp: mockXMLTVResponse{
				statusCode: http.StatusOK,
				body:       []byte("   \n\t  "),
			},
		},
		{
			name: "JSON auth error on xmltv.php with HTTP 200",
			resp: mockXMLTVResponse{
				statusCode: http.StatusOK,
				body:       []byte(`{"user_info":{"auth":0,"message":"rate limited"}}`),
			},
		},
		{
			name: "truncated XMLTV missing closing </tv>",
			resp: mockXMLTVResponse{
				statusCode: http.StatusOK,
				body:       []byte(`<?xml version="1.0" encoding="UTF-8"?><tv><channel id="tva.ca"><display-name>CA TVA HD</display-name></channel><programme start="20261230120000 +0000"`),
			},
		},
		{
			name: "corrupt raw gzip stream",
			resp: mockXMLTVResponse{
				statusCode: http.StatusOK,
				body:       []byte{0x1f, 0x8b, 0x08, 0x00, 0xde, 0xad, 0xbe, 0xef},
			},
		},
	}

	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			xmltvResp.Store(tc.resp)
			syncErr := SyncXtreamProvider(saved.ID, false, true)
			if syncErr == nil {
				t.Fatalf("expected SyncXtreamProvider(epgOnly) to fail on %s, got nil", tc.name)
			}

			afterBytes, rErr := os.ReadFile(cachedXMLPath)
			if rErr != nil {
				t.Fatalf("read cached XMLTV after failed refresh: %v", rErr)
			}
			if string(afterBytes) != string(origBytes) {
				t.Fatalf("cached XMLTV was overwritten on %s!\ngot:  %q\nwant: %q", tc.name, string(afterBytes), string(origBytes))
			}
			if gotTS := Settings.Files.Xtream[saved.ID].LastEPGUpdate; gotTS != pinnedTimestamp {
				t.Fatalf("LastEPGUpdate mutated on failed refresh: got %q, want %q", gotTS, pinnedTimestamp)
			}
		})
	}
}

func TestXtreamEPG_SuccessfulRefreshInvalidatesAllCachePathVariantsAndRebuildsXEPG(t *testing.T) {
	initTestEnvironment(t)
	ResetXtreamRefreshBackoff()
	defer ResetXtreamRefreshBackoff()

	var xmltvResp atomic.Value
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Initial Daytime Programme")),
	})

	srv := newControllableEPGXtreamServer(t, &xmltvResp, nil, nil)
	defer srv.Close()

	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "Cache Invalidation IPTV",
		ServerURL:              srv.URL,
		Username:               "demo",
		Password:               "secretpass",
		ImportLive:             true,
		CategoryMode:           "selected",
		SelectedLiveCategories: []string{"10"},
		StreamFormat:           "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}

	// Simulate trailing double-separator in System.Folder.Data so string concatenation
	// and filepath.Join produce distinct path strings.
	baseDataDir := strings.TrimRight(System.Folder.Data, string(os.PathSeparator))
	System.Folder.Data = baseDataDir + string(os.PathSeparator) + string(os.PathSeparator)

	xmlFilename := saved.XMLTVID + ".xml"
	trailingConcatKey := System.Folder.Data + xmlFilename
	cleanedJoinKey := filepath.Join(System.Folder.Data, xmlFilename)
	if trailingConcatKey == cleanedJoinKey {
		t.Fatalf("expected distinct raw vs cleaned keys for test setup, both were %q", cleanedJoinKey)
	}

	staleXML := XMLTV{
		Generator: "StaleCachedEntry",
		Channel:   []*Channel{{ID: "tva.ca", DisplayName: []DisplayName{{Value: "Stale"}}}},
	}
	Data.Cache.XMLTV = map[string]XMLTV{
		trailingConcatKey: staleXML,
		cleanedJoinKey:    staleXML,
	}

	oldEPGUpdate := "2026-01-01 00:00:00"
	Settings.Files.Xtream[saved.ID].LastEPGUpdate = oldEPGUpdate
	_ = saveSettings(Settings)

	// Serve updated schedule from xmltv.php (with UTF-8 BOM prefix to verify BOM handling too)
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       append([]byte("\xef\xbb\xbf"), []byte(buildTestXMLTV("Fresh PrimeTime Schedule"))...),
	})

	if err := SyncXtreamProvider(saved.ID, false, true); err != nil {
		t.Fatalf("SyncXtreamProvider EPG refresh failed: %v", err)
	}

	if _, exists := Data.Cache.XMLTV[trailingConcatKey]; exists {
		t.Fatalf("expected uncleaned/trailing-slash key %q to be evicted from Data.Cache.XMLTV", trailingConcatKey)
	}
	if _, exists := Data.Cache.XMLTV[cleanedJoinKey]; exists {
		t.Fatalf("expected cleaned key %q to be evicted from Data.Cache.XMLTV", cleanedJoinKey)
	}

	updatedProvider := Settings.Files.Xtream[saved.ID]
	if updatedProvider.LastEPGUpdate == "" || updatedProvider.LastEPGUpdate == oldEPGUpdate {
		t.Fatalf("expected LastEPGUpdate to advance from %q, got %q", oldEPGUpdate, updatedProvider.LastEPGUpdate)
	}

	// Rebuild XEPG and verify both threadfin.xml and threadfin.xml.gz contain the fresh programme
	buildXEPG(false)
	if !waitForXEPGScan(5 * time.Second) {
		t.Fatalf("timed out waiting for XEPG scan to finish")
	}

	xmlOut, err := os.ReadFile(System.File.XML)
	if err != nil {
		t.Fatalf("read threadfin.xml: %v", err)
	}
	if !strings.Contains(string(xmlOut), "Fresh PrimeTime Schedule") || strings.Contains(string(xmlOut), "Initial Daytime Programme") {
		t.Fatalf("threadfin.xml did not pick up updated Xtream EPG:\n%s", string(xmlOut))
	}

	gzFile, err := os.Open(System.Compressed.GZxml)
	if err != nil {
		t.Fatalf("open threadfin.xml.gz: %v", err)
	}
	defer gzFile.Close()
	gzReader, err := gzip.NewReader(gzFile)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer gzReader.Close()
	gzOut, err := io.ReadAll(gzReader)
	if err != nil {
		t.Fatalf("read threadfin.xml.gz: %v", err)
	}
	if !strings.Contains(string(gzOut), "Fresh PrimeTime Schedule") {
		t.Fatalf("threadfin.xml.gz did not pick up updated Xtream EPG:\n%s", string(gzOut))
	}
}

func TestXtreamEPG_PerProviderFailureBackoffAndNoFalseBuildXEPG(t *testing.T) {
	initTestEnvironment(t)
	ResetXtreamRefreshBackoff()
	defer ResetXtreamRefreshBackoff()

	var xmltvResp atomic.Value
	var xmltvHits atomic.Int32
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Schedule v1")),
	})

	srv := newControllableEPGXtreamServer(t, &xmltvResp, &xmltvHits, nil)
	defer srv.Close()

	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                      "Backoff Test IPTV",
		ServerURL:                 srv.URL,
		Username:                  "demo",
		Password:                  "secretpass",
		ImportLive:                true,
		CategoryMode:              "selected",
		SelectedLiveCategories:    []string{"10"},
		EPGRefreshIntervalMinutes: 30,
		StreamFormat:              "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}
	if !waitForXEPGScan(5 * time.Second) {
		t.Fatalf("timed out waiting for initial XEPG build")
	}

	baseNow := time.Date(2026, 12, 30, 14, 0, 0, 0, time.Local)
	dueLastEPG := baseNow.Add(-35 * time.Minute).Format("2006-01-02 15:04:05")
	Settings.Files.Xtream[saved.ID].LastEPGUpdate = dueLastEPG
	_ = saveSettings(Settings)

	// Make xmltv.php fail with an HTML error page
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(`<html><body>Panel temporarily overloaded</body></html>`),
	})
	xmltvHits.Store(0)
	buildsBefore := getBuildXEPGCount()

	// 1. First due tick attempts refresh once, fails validation, records backoff, and MUST NOT trigger buildXEPG
	runDuePerProviderXtreamRefreshes(baseNow)
	if got := xmltvHits.Load(); got != 1 {
		t.Fatalf("expected 1 xmltv.php attempt on due tick, got %d", got)
	}
	if gotBuilds := getBuildXEPGCount(); gotBuilds != buildsBefore {
		t.Fatalf("failed EPG refresh falsely triggered buildXEPG: count went from %d to %d", buildsBefore, gotBuilds)
	}

	// 2. Subsequent 15s polling ticks inside the backoff window MUST NOT retry xmltv.php or trigger buildXEPG
	for _, offset := range []time.Duration{15 * time.Second, 30 * time.Second, 2 * time.Minute, 9 * time.Minute} {
		runDuePerProviderXtreamRefreshes(baseNow.Add(offset))
		if got := xmltvHits.Load(); got != 1 {
			t.Fatalf("expected backoff to suppress retry at +%s, but xmltvHits=%d", offset, got)
		}
		if gotBuilds := getBuildXEPGCount(); gotBuilds != buildsBefore {
			t.Fatalf("unexpected buildXEPG during backoff at +%s", offset)
		}
	}

	// 3. Once backoff expires and upstream recovers, EPG refreshes and triggers buildXEPG
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Schedule v2 Recovered")),
	})
	recoveryNow := baseNow.Add(xtreamRefreshFailureBackoff + 15*time.Second)
	runDuePerProviderXtreamRefreshes(recoveryNow)
	if !waitForXEPGScan(5 * time.Second) {
		t.Fatalf("timed out waiting for recovery XEPG build")
	}

	if got := xmltvHits.Load(); got != 2 {
		t.Fatalf("expected retry after backoff expiry (xmltvHits=2), got %d", got)
	}
	if gotBuilds := getBuildXEPGCount(); gotBuilds != buildsBefore+1 {
		t.Fatalf("expected buildXEPGCount=%d after recovery, got %d", buildsBefore+1, gotBuilds)
	}
	if gotTS := Settings.Files.Xtream[saved.ID].LastEPGUpdate; gotTS != recoveryNow.Format("2006-01-02 15:04:05") {
		t.Fatalf("expected LastEPGUpdate=%q, got %q", recoveryNow.Format("2006-01-02 15:04:05"), gotTS)
	}

	xmlOut, err := os.ReadFile(System.File.XML)
	if err != nil || !strings.Contains(string(xmlOut), "Schedule v2 Recovered") {
		t.Fatalf("expected Schedule v2 Recovered in threadfin.xml after recovery, err=%v content=%s", err, string(xmlOut))
	}
}

func TestXtreamEPG_DefaultRefreshIntervalWhenZero(t *testing.T) {
	initTestEnvironment(t)
	ResetXtreamRefreshBackoff()
	defer ResetXtreamRefreshBackoff()

	var xmltvResp atomic.Value
	var xmltvHits atomic.Int32
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Midnight Schedule")),
	})

	srv := newControllableEPGXtreamServer(t, &xmltvResp, &xmltvHits, nil)
	defer srv.Close()

	// Save with EPGRefreshIntervalMinutes == 0 (default)
	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                      "Default Interval IPTV",
		ServerURL:                 srv.URL,
		Username:                  "demo",
		Password:                  "secretpass",
		ImportLive:                true,
		CategoryMode:              "selected",
		SelectedLiveCategories:    []string{"10"},
		EPGRefreshIntervalMinutes: 0,
		StreamFormat:              "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}
	if !waitForXEPGScan(5 * time.Second) {
		t.Fatalf("timed out waiting for initial XEPG build")
	}

	t0 := time.Date(2026, 12, 30, 0, 5, 0, 0, time.Local)
	Settings.Files.Xtream[saved.ID].LastEPGUpdate = t0.Format("2006-01-02 15:04:05")
	_ = saveSettings(Settings)
	xmltvHits.Store(0)

	// 1 hour later (< defaultXtreamEPGRefreshInterval): should NOT refresh yet
	runDuePerProviderXtreamRefreshes(t0.Add(1 * time.Hour))
	if xmltvHits.Load() != 0 {
		t.Fatalf("expected 0 refreshes at +1h for default interval, got %d", xmltvHits.Load())
	}

	// After defaultXtreamEPGRefreshInterval (6h): MUST refresh even without custom interval
	xmltvResp.Store(mockXMLTVResponse{
		statusCode: http.StatusOK,
		body:       []byte(buildTestXMLTV("Afternoon Rolling Schedule")),
	})
	runDuePerProviderXtreamRefreshes(t0.Add(defaultXtreamEPGRefreshInterval + time.Minute))
	if !waitForXEPGScan(5 * time.Second) {
		t.Fatalf("timed out waiting for default-interval XEPG build")
	}
	if xmltvHits.Load() != 1 {
		t.Fatalf("expected 1 refresh after default interval elapsed, got %d", xmltvHits.Load())
	}
	xmlOut, err := os.ReadFile(System.File.XML)
	if err != nil || !strings.Contains(string(xmlOut), "Afternoon Rolling Schedule") {
		t.Fatalf("expected Afternoon Rolling Schedule in threadfin.xml, err=%v", err)
	}
}
