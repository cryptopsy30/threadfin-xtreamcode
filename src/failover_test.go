package src

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAutoGroupMultiProviderFailover(t *testing.T) {
	initTestEnvironment(t)

	Settings.Files.Xtream["XC_PRIMARY"] = &XtreamProviderConfig{
		ID:       "XC_PRIMARY",
		Name:     "Provider A",
		Priority: 1,
		Enabled:  true,
		AccountStatus: XtreamAccountSnapshot{
			HealthState:    "active",
			MaxConnections: 2,
		},
	}
	Settings.Files.Xtream["XC_BACKUP"] = &XtreamProviderConfig{
		ID:       "XC_BACKUP",
		Name:     "Provider B",
		Priority: 2,
		Enabled:  true,
		AccountStatus: XtreamAccountSnapshot{
			HealthState:    "active",
			MaxConnections: 2,
		},
	}

	Data.XEPG.Channels = map[string]interface{}{
		"x-ID.0": XEPGChannelStruct{
			XEPG:             "x-ID.0",
			Name:             "CA | TVA HD",
			FileM3UID:        "XC_BACKUP",
			FileM3UName:      "Provider B",
			URL:              "xtream://XC_BACKUP/live/200.ts",
			XmltvFile:        "epg.xml",
			XMapping:         "tva.ca",
			XActive:          true,
			XtreamProviderID: "XC_BACKUP",
			XtreamStreamID:   200,
		},
		"x-ID.1": XEPGChannelStruct{
			XEPG:             "x-ID.1",
			Name:             "CA | TVA FHD",
			FileM3UID:        "XC_PRIMARY",
			FileM3UName:      "Provider A",
			URL:              "xtream://XC_PRIMARY/live/100.ts",
			XmltvFile:        "epg.xml",
			XMapping:         "tva.ca",
			XActive:          true,
			XtreamProviderID: "XC_PRIMARY",
			XtreamStreamID:   100,
		},
	}

	AutoGroupMultiProviderFailover()

	primary := Data.XEPG.Channels["x-ID.1"].(XEPGChannelStruct)
	secondary := Data.XEPG.Channels["x-ID.0"].(XEPGChannelStruct)

	if primary.IsBackupChannel || primary.XHideChannel {
		t.Fatalf("Priority 1 provider should be primary and visible: %+v", primary)
	}
	if len(primary.BackupStreams) != 1 || primary.BackupStreams[0].PlaylistID != "XC_BACKUP" || primary.BackupChannel1 == nil {
		t.Fatalf("Expected XC_BACKUP attached as backup stream: %+v", primary.BackupStreams)
	}
	if !secondary.IsBackupChannel || !secondary.XHideChannel {
		t.Fatalf("Secondary duplicate should be hidden as backup: %+v", secondary)
	}
}

func TestProxyStreamWithFailover_ErrorsLimitsAndCatchup(t *testing.T) {
	initTestEnvironment(t)
	ResetProviderConnections()
	defer ResetProviderConnections()

	// Primary server returns HTTP 503
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer primarySrv.Close()

	// Backup server serves live stream + timeshift stream and verifies custom User-Agent
	var receivedUA string
	var receivedPath string
	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedUA = r.Header.Get("User-Agent")
		receivedPath = r.URL.Path
		w.Header().Set("Content-Type", "video/mp2t")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("BACKUP-TS-PAYLOAD"))
	}))
	defer backupSrv.Close()

	encPass, err := EncryptSecret("topsecret")
	if err != nil {
		t.Fatalf("EncryptSecret: %v", err)
	}

	Settings.Files.Xtream["XC_P1"] = &XtreamProviderConfig{
		ID:           "XC_P1",
		Name:         "Primary",
		ServerURL:    primarySrv.URL,
		Username:     "user1",
		PasswordEnc:  encPass,
		Enabled:      true,
		StreamFormat: "ts",
		AccountStatus: XtreamAccountSnapshot{
			HealthState:    "active",
			MaxConnections: 1,
		},
	}
	Settings.Files.Xtream["XC_P2"] = &XtreamProviderConfig{
		ID:           "XC_P2",
		Name:         "Backup",
		ServerURL:    backupSrv.URL,
		Username:     "user2",
		PasswordEnc:  encPass,
		Enabled:      true,
		StreamFormat: "ts",
		UserAgent:    "CustomXtreamPlayer/2.0",
		AccountStatus: XtreamAccountSnapshot{
			HealthState:    "active",
			MaxConnections: 2,
		},
	}

	// 1. Failover on HTTP 503 from Primary -> succeeds on Backup
	candidates := []StreamCandidate{
		{PlaylistID: "XC_P1", URL: "xtream://XC_P1/live/101.ts"},
		{PlaylistID: "XC_P2", URL: "xtream://XC_P2/live/202.ts"},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/stream/abc", nil)
	if err := ProxyStreamWithFailover(rec, req, candidates, "TVA"); err != nil {
		t.Fatalf("ProxyStreamWithFailover: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "BACKUP-TS-PAYLOAD" {
		t.Fatalf("expected backup payload, got status=%d body=%q", rec.Code, rec.Body.String())
	}
	if receivedUA != "CustomXtreamPlayer/2.0" {
		t.Fatalf("expected custom UA, got %q", receivedUA)
	}
	if !strings.Contains(receivedPath, "/live/user2/topsecret/202.ts") {
		t.Fatalf("unexpected upstream path: %q", receivedPath)
	}

	// 2. Failover when Primary is at max_connections
	if !AcquireProviderConnection("XC_P1") {
		t.Fatalf("expected to acquire slot 1 on XC_P1")
	}
	if AcquireProviderConnection("XC_P1") {
		t.Fatalf("expected XC_P1 to reject 2nd slot (max_connections=1)")
	}
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/stream/abc", nil)
	if err := ProxyStreamWithFailover(rec2, req2, candidates, "TVA"); err != nil {
		t.Fatalf("expected failover when XC_P1 at limit: %v", err)
	}
	ReleaseProviderConnection("XC_P1")

	// 3. Catch-up / timeshift proxy hides credentials
	catchupAttr := BuildCatchupM3UAttributes(XEPGChannelStruct{
		XtreamProviderID:        "XC_P2",
		XtreamStreamID:          202,
		XtreamTVArchive:         1,
		XtreamTVArchiveDuration: 7,
	})
	if strings.Contains(catchupAttr, "topsecret") || !strings.Contains(catchupAttr, "/timeshift/xtream/XC_P2/") {
		t.Fatalf("bad catchup attrs: %q", catchupAttr)
	}

	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/timeshift/xtream/XC_P2/60/2026-12-01:12-00/202.ts", nil)
	XtreamTimeshiftHandler(rec3, req3)
	if rec3.Code != http.StatusOK || !strings.Contains(receivedPath, "/timeshift/user2/topsecret/60/2026-12-01:12-00/202.ts") {
		t.Fatalf("timeshift proxy failed: code=%d path=%q", rec3.Code, receivedPath)
	}
}
