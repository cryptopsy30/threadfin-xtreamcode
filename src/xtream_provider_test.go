package src

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestXtreamProvider_FullPlaylistURLFallback(t *testing.T) {
	initTestEnvironment(t)
	srv := newMockXtreamServer(t)
	defer srv.Close()

	fullLink := srv.URL + "/playlist/demo/secretpass/m3u_plus?output=hls"

	// 1. TestXtreamProvider should extract credentials from ServerURL when Username/Password are omitted
	testResp, err := TestXtreamProvider(XtreamTestRequest{
		ServerURL: fullLink,
	})
	if err != nil {
		t.Fatalf("TestXtreamProvider with full playlist link failed: %v", err)
	}
	if testResp.AccountStatus.HealthState != "active" {
		t.Fatalf("expected active health state, got %+v", testResp.AccountStatus)
	}

	// 2. SaveXtreamProvider should extract server URL, credentials, HLS stream format, and suggested name
	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		ServerURL:    fullLink,
		ImportLive:   true,
		CategoryMode: "all",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider with full playlist link failed: %v", err)
	}
	if saved.ServerURL != srv.URL {
		t.Fatalf("ServerURL = %q, want %q", saved.ServerURL, srv.URL)
	}
	if saved.Username != "demo" {
		t.Fatalf("Username = %q, want %q", saved.Username, "demo")
	}
	if saved.StreamFormat != "m3u8" {
		t.Fatalf("StreamFormat = %q, want %q", saved.StreamFormat, "m3u8")
	}
	if saved.Name != "127.0.0.1" {
		t.Fatalf("Name = %q, want %q", saved.Name, "127.0.0.1")
	}
}

func newMockPlexXtreamServer(t *testing.T) *httptest.Server {
	t.Helper()
	now := time.Now().UTC()
	start := now.Add(-15 * time.Minute).Format("20060102150405 +0000")
	stop := now.Add(45 * time.Minute).Format("20060102150405 +0000")
	xmlPayload := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="tva.ca"><display-name>TVA</display-name></channel>
  <channel id="espn.us"><display-name>ESPN</display-name></channel>
  <programme start="%s" stop="%s" channel="tva.ca"><title lang="fr">TVA Nouvelles</title></programme>
  <programme start="%s" stop="%s" channel="espn.us"><title lang="en">SportsCenter</title></programme>
</tv>`, start, stop, start, stop)

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/xmltv.php" {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(xmlPayload))
			return
		}
		switch q.Get("action") {
		case "":
			_, _ = w.Write([]byte(`{"user_info":{"username":"demo","status":"Active","auth":1,"exp_date":"1893456000","active_cons":"0","max_connections":"2"}}`))
		case "get_live_categories":
			_, _ = w.Write([]byte(`[{"category_id":"10","category_name":"CA | French"},{"category_id":"20","category_name":"US | Sports"}]`))
		case "get_live_streams":
			switch q.Get("category_id") {
			case "10":
				// Both category 10 and category 20 start at num=1, matching real XUI/Xtream panels!
				// Category 10 also has two distinct feeds (HD and FHD) sharing epg_channel_id="tva.ca".
				_, _ = w.Write([]byte(`[
					{"num":1,"name":"CA TVA MONTREAL HD","stream_type":"live","stream_id":101,"epg_channel_id":"tva.ca","category_id":"10"},
					{"num":2,"name":"CA TVA MONTREAL FHD","stream_type":"live","stream_id":102,"epg_channel_id":"tva.ca","category_id":"10"}
				]`))
			case "20":
				_, _ = w.Write([]byte(`[
					{"num":1,"name":"US ESPN HD","stream_type":"live","stream_id":201,"epg_channel_id":"espn.us","category_id":"20"}
				]`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestXtreamPlexDVR_UniqueGuideNumbersAndSelfHealCollisions(t *testing.T) {
	initTestEnvironment(t)
	srv := newMockPlexXtreamServer(t)
	defer srv.Close()

	_, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "Test IPTV",
		ServerURL:              srv.URL,
		Username:               "demo",
		Password:               "secretpass",
		ImportLive:             true,
		CategoryMode:           "selected",
		SelectedLiveCategories: []string{"10", "20"},
		StreamFormat:           "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}

	lineupBytes, err := getLineup()
	if err != nil {
		t.Fatalf("getLineup: %v", err)
	}
	var lineup []LineupStream
	if err := json.Unmarshal(lineupBytes, &lineup); err != nil {
		t.Fatalf("unmarshal lineup: %v", err)
	}
	if len(lineup) != 3 {
		t.Fatalf("expected 3 active channels in lineup, got %d: %+v", len(lineup), lineup)
	}

	seenNums := map[string]string{}
	for _, item := range lineup {
		if prev, dup := seenNums[item.GuideNumber]; dup {
			t.Fatalf("duplicate GuideNumber %q shared by %q and %q", item.GuideNumber, prev, item.GuideName)
		}
		seenNums[item.GuideNumber] = item.GuideName
		if item.GuideNumber == "1" || item.GuideNumber == "2" {
			t.Fatalf("expected Xtream channels to use MappingFirstChannel (>=1000) rather than per-category num, got GuideNumber=%q for %q", item.GuideNumber, item.GuideName)
		}
	}

	// Simulate an already-corrupted xepg.json where all 3 channels collided on XChannelID="2"
	for id, raw := range Data.XEPG.Channels {
		var ch XEPGChannelStruct
		_ = json.Unmarshal([]byte(mapToJSON(raw)), &ch)
		ch.XChannelID = "2"
		ch.TvgChno = "2"
		Data.XEPG.Channels[id] = ch
	}
	if err := saveMapToJSONFile(System.File.XEPG, Data.XEPG.Channels); err != nil {
		t.Fatalf("save collided xepg.json: %v", err)
	}

	// Rebuild XEPG and verify self-healing reassigns unique GuideNumbers and XMLTV channel IDs
	buildXEPG(false)

	lineupBytes, _ = getLineup()
	lineup = nil
	_ = json.Unmarshal(lineupBytes, &lineup)
	seenAfterHeal := map[string]string{}
	for _, item := range lineup {
		if prev, dup := seenAfterHeal[item.GuideNumber]; dup {
			t.Fatalf("expected self-healed unique GuideNumbers, but %q is still shared by %q and %q", item.GuideNumber, prev, item.GuideName)
		}
		seenAfterHeal[item.GuideNumber] = item.GuideName
	}

	xmlBytes, err := os.ReadFile(System.File.XML)
	if err != nil {
		t.Fatalf("read threadfin.xml: %v", err)
	}
	var parsedXML XMLTV
	if err := xml.Unmarshal(xmlBytes, &parsedXML); err != nil {
		t.Fatalf("unmarshal threadfin.xml: %v", err)
	}
	seenXMLIDs := map[string]bool{}
	for _, ch := range parsedXML.Channel {
		if seenXMLIDs[ch.ID] {
			t.Fatalf("duplicate <channel id=%q> in threadfin.xml", ch.ID)
		}
		seenXMLIDs[ch.ID] = true
	}
}

func TestXtreamPlexDVR_SiblingFeedsSharingEPGIDDoNotDuplicateOrClobberURLs(t *testing.T) {
	initTestEnvironment(t)
	srv := newMockPlexXtreamServer(t)
	defer srv.Close()

	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "Test IPTV",
		ServerURL:              srv.URL,
		Username:               "demo",
		Password:               "secretpass",
		ImportLive:             true,
		CategoryMode:           "selected",
		SelectedLiveCategories: []string{"10", "20"},
		StreamFormat:           "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}

	// Run multiple XEPG rebuilds (simulating periodic playlist/EPG syncs)
	buildXEPG(false)
	buildXEPG(false)

	lineupBytes, err := getLineup()
	if err != nil {
		t.Fatalf("getLineup: %v", err)
	}
	var lineup []LineupStream
	if err := json.Unmarshal(lineupBytes, &lineup); err != nil {
		t.Fatalf("unmarshal lineup: %v", err)
	}

	nameCounts := map[string]int{}
	for _, item := range lineup {
		nameCounts[item.GuideName]++
	}
	for _, wantName := range []string{"CA TVA MONTREAL HD", "CA TVA MONTREAL FHD", "US ESPN HD"} {
		if nameCounts[wantName] != 1 {
			t.Fatalf("expected %q to appear once in lineup after rebuilds, got count=%d (lineup=%+v)", wantName, nameCounts[wantName], lineup)
		}
	}

	urlByName := map[string]string{}
	for _, raw := range Data.XEPG.Channels {
		var ch XEPGChannelStruct
		_ = json.Unmarshal([]byte(mapToJSON(raw)), &ch)
		urlByName[ch.XName] = ch.URL
	}
	wantHD := fmt.Sprintf("xtream://%s/live/101.ts", saved.ID)
	wantFHD := fmt.Sprintf("xtream://%s/live/102.ts", saved.ID)
	if urlByName["CA TVA MONTREAL HD"] != wantHD {
		t.Fatalf("CA TVA MONTREAL HD URL clobbered: got %q, want %q", urlByName["CA TVA MONTREAL HD"], wantHD)
	}
	if urlByName["CA TVA MONTREAL FHD"] != wantFHD {
		t.Fatalf("CA TVA MONTREAL FHD URL clobbered: got %q, want %q", urlByName["CA TVA MONTREAL FHD"], wantFHD)
	}

	// Simulate an already-corrupted xepg.json with a clobbered ghost duplicate of CA TVA MONTREAL HD
	for _, raw := range Data.XEPG.Channels {
		var ch XEPGChannelStruct
		_ = json.Unmarshal([]byte(mapToJSON(raw)), &ch)
		if ch.XName == "CA TVA MONTREAL HD" {
			ghost := ch
			ghost.XEPG = "x-ID.999"
			ghost.XChannelID = "1999"
			ghost.TvgChno = "1999"
			ghost.URL = wantFHD // clobbered URL from old bug
			Data.XEPG.Channels["x-ID.999"] = ghost
			break
		}
	}
	_ = saveMapToJSONFile(System.File.XEPG, Data.XEPG.Channels)

	buildXEPG(false)

	lineupBytes, _ = getLineup()
	lineup = nil
	_ = json.Unmarshal(lineupBytes, &lineup)
	if len(lineup) != 3 {
		t.Fatalf("expected ghost duplicate to collapse back to 3 unique channels, got %d: %+v", len(lineup), lineup)
	}
}

func TestXtreamPlexDVR_XMLTVDisplayNamesAndSortedLineup(t *testing.T) {
	initTestEnvironment(t)
	srv := newMockPlexXtreamServer(t)
	defer srv.Close()

	_, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                   "Test IPTV",
		ServerURL:              srv.URL,
		Username:               "demo",
		Password:               "secretpass",
		ImportLive:             true,
		CategoryMode:           "selected",
		SelectedLiveCategories: []string{"10", "20"},
		StreamFormat:           "ts",
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}

	lineupBytes, err := getLineup()
	if err != nil {
		t.Fatalf("getLineup: %v", err)
	}
	var lineup []LineupStream
	if err := json.Unmarshal(lineupBytes, &lineup); err != nil {
		t.Fatalf("unmarshal lineup: %v", err)
	}

	xmlBytes, err := os.ReadFile(System.File.XML)
	if err != nil {
		t.Fatalf("read threadfin.xml: %v", err)
	}
	var parsedXML XMLTV
	if err := xml.Unmarshal(xmlBytes, &parsedXML); err != nil {
		t.Fatalf("unmarshal threadfin.xml: %v", err)
	}

	if len(parsedXML.Channel) != len(lineup) {
		t.Fatalf("channel count mismatch: xml=%d lineup=%d", len(parsedXML.Channel), len(lineup))
	}

	for i, xmlCh := range parsedXML.Channel {
		// Verify lineup.json and threadfin.xml are in identical ascending GuideNumber order
		if lineup[i].GuideNumber != xmlCh.ID {
			t.Fatalf("index %d order mismatch: lineup GuideNumber=%q vs xml channel id=%q", i, lineup[i].GuideNumber, xmlCh.ID)
		}
		// Verify <display-name>[0] is the clean channel name and <display-name>[1] is the GuideNumber
		if len(xmlCh.DisplayName) < 2 {
			t.Fatalf("channel id=%q expected 2 <display-name> tags [name, number], got %+v", xmlCh.ID, xmlCh.DisplayName)
		}
		if xmlCh.DisplayName[0].Value != lineup[i].GuideName {
			t.Fatalf("channel id=%q first display-name=%q, want clean GuideName %q", xmlCh.ID, xmlCh.DisplayName[0].Value, lineup[i].GuideName)
		}
		if xmlCh.DisplayName[1].Value != lineup[i].GuideNumber {
			t.Fatalf("channel id=%q second display-name=%q, want GuideNumber %q", xmlCh.ID, xmlCh.DisplayName[1].Value, lineup[i].GuideNumber)
		}
	}
}
