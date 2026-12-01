package src

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initTestEnvironment(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	ResetSecretKeyCache()
	ClearRedactedSecrets()
	t.Setenv(secretKeyEnv, "")

	System = SystemStruct{}
	System.Name = "Threadfin"
	System.AppName = "threadfin"
	System.DBVersion = "0.5.0"
	System.Compatibility = "0.1.0"
	System.PlexChannelLimit = 480
	System.UnfilteredChannelLimit = 480
	System.ServerProtocol.WEB = "http"
	System.ServerProtocol.M3U = "http"
	System.ServerProtocol.XML = "http"
	System.ServerProtocol.DVR = "http"
	System.Domain = "localhost:34400"
	System.Folder.Config = tmp + string(os.PathSeparator)
	System.Folder.Data = filepath.Join(tmp, "data") + string(os.PathSeparator)
	System.Folder.Backup = filepath.Join(tmp, "backup") + string(os.PathSeparator)
	System.Folder.Cache = filepath.Join(tmp, "cache") + string(os.PathSeparator)
	System.Folder.ImagesCache = filepath.Join(tmp, "cache", "images") + string(os.PathSeparator)
	System.Folder.ImagesUpload = filepath.Join(tmp, "data", "images") + string(os.PathSeparator)
	System.Folder.Temp = filepath.Join(tmp, "tmp") + string(os.PathSeparator)
	System.File.Settings = filepath.Join(tmp, "settings.json")
	System.File.XEPG = filepath.Join(tmp, "xepg.json")
	System.File.URLS = filepath.Join(tmp, "urls.json")
	System.File.XML = filepath.Join(System.Folder.Data, "threadfin.xml")
	System.File.M3U = filepath.Join(System.Folder.Data, "threadfin.m3u")
	System.Compressed.GZxml = filepath.Join(System.Folder.Data, "threadfin.xml.gz")

	for _, dir := range []string{System.Folder.Data, System.Folder.Backup, System.Folder.Cache, System.Folder.ImagesCache, System.Folder.ImagesUpload, System.Folder.Temp} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	_ = saveMapToJSONFile(System.File.XEPG, map[string]interface{}{})
	_ = saveMapToJSONFile(System.File.URLS, map[string]interface{}{})

	Settings = SettingsStruct{
		EpgSource:               "XEPG",
		Port:                    "34400",
		TempPath:                System.Folder.Temp,
		BackupPath:              System.Folder.Backup,
		BackupKeep:              5,
		LogEntriesRAM:           100,
		MappingFirstChannel:     1000,
		Tuner:                   2,
		UserAgent:               "Threadfin",
		UUID:                    "test-uuid",
		Version:                 "0.5.0",
		EpgFuzzyAutoThreshold:   0.90,
		EpgFuzzyReviewThreshold: 0.70,
		XtreamHealthIntervalMin: 10,
	}
	Settings.Files.M3U = map[string]interface{}{}
	Settings.Files.HDHR = map[string]interface{}{}
	Settings.Files.XMLTV = map[string]interface{}{}
	Settings.Files.Xtream = map[string]*XtreamProviderConfig{}
	Settings.Filter = map[int64]interface{}{}
	if err := saveSettings(Settings); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	Data = DataStruct{}
	return tmp
}

func TestXtreamProvider_SaveSyncAndCategorySelection(t *testing.T) {
	tmp := initTestEnvironment(t)
	srv := newMockXtreamServer(t)
	defer srv.Close()

	// 1. Test credentials + category discovery before saving
	testResp, err := TestXtreamProvider(XtreamTestRequest{
		ServerURL: srv.URL,
		Username:  "demo",
		Password:  "secretpass",
	})
	if err != nil {
		t.Fatalf("TestXtreamProvider: %v", err)
	}
	if testResp.AccountStatus.HealthState != "active" || len(testResp.LiveCategories) != 2 {
		t.Fatalf("unexpected testResp: %+v", testResp)
	}

	// 2. Add an unrelated filter for another playlist to ensure Xtream selected categories are NOT blocked
	Settings.Filter[0] = FilterStruct{
		Active: true,
		Name:   "PublicPlaylistOnly",
		Type:   "group-title",
		Filter: "Undefined",
	}
	_ = saveSettings(Settings)

	// 3. Save provider selecting ONLY category "10" (CA | General)
	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "My IPTV",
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
	if !IsXtreamProviderID(saved.ID) {
		t.Fatalf("expected XC prefix, got %q", saved.ID)
	}
	if saved.Stats.LiveCount != 1 {
		t.Fatalf("expected 1 live channel from selected category 10, got %d", saved.Stats.LiveCount)
	}

	// Verify Xtream channel survived cleanupXEPG() and appears in Mapping, M3U, and Plex /lineup.json!
	if len(Data.XEPG.Channels) != 1 || Data.XEPG.XEPGCount != 1 {
		t.Fatalf("expected 1 Xtream channel in Data.XEPG.Channels after cleanupXEPG, got len=%d count=%d", len(Data.XEPG.Channels), Data.XEPG.XEPGCount)
	}
	m3uRaw, err := os.ReadFile(System.File.M3U)
	if err != nil || !strings.Contains(string(m3uRaw), "CA | TVA HD") {
		t.Fatalf("expected CA | TVA HD in threadfin.m3u, got err=%v content=%q", err, string(m3uRaw))
	}
	lineupBytes, err := getLineup()
	if err != nil || !strings.Contains(string(lineupBytes), "CA | TVA HD") {
		t.Fatalf("expected CA | TVA HD in Plex /lineup.json, got err=%v content=%q", err, string(lineupBytes))
	}

	// 3. Verify NO plaintext password exists anywhere in settings.json, data/*.xtream.json, xepg.json, or threadfin.m3u
	for _, path := range []string{
		filepath.Join(tmp, "settings.json"),
		xtreamLiveCachePath(saved.ID),
		System.File.XEPG,
		System.File.M3U,
	} {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("read %s: %v", path, rerr)
		}
		if strings.Contains(string(raw), "secretpass") {
			t.Fatalf("plaintext password leaked in %s!", path)
		}
	}

	// 4. Verify sanitized client response strips PasswordEnc and sets HasPassword
	sanitized := SanitizeSettingsForClient(Settings)
	p := sanitized.Files.Xtream[saved.ID]
	if p == nil || p.PasswordEnc != "" || !p.HasPassword {
		t.Fatalf("SanitizeSettingsForClient failed: %+v", p)
	}

	// 5. Verify XMLTV was automatically imported and registered
	if _, ok := Settings.Files.XMLTV[saved.XMLTVID]; !ok {
		t.Fatalf("expected managed XMLTV entry %s in Settings.Files.XMLTV", saved.XMLTVID)
	}

	// 6. Verify DeleteXtreamProvider cleans up files & XMLTV
	if err := DeleteXtreamProvider(saved.ID); err != nil {
		t.Fatalf("DeleteXtreamProvider: %v", err)
	}
	if _, ok := Settings.Files.Xtream[saved.ID]; ok {
		t.Fatalf("provider should have been removed from Settings.Files.Xtream")
	}
	if _, ok := Settings.Files.XMLTV[saved.XMLTVID]; ok {
		t.Fatalf("linked XMLTV should have been removed")
	}
}
