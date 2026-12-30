package src

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var xtreamSyncMu sync.Mutex

// IsXtreamProviderID returns true if the playlist ID belongs to a native Xtream provider.
func IsXtreamProviderID(id string) bool {
	return strings.HasPrefix(id, "XC")
}

// GetXtreamProvider safely returns a provider config by ID.
func GetXtreamProvider(id string) (*XtreamProviderConfig, bool) {
	systemMutex.Lock()
	defer systemMutex.Unlock()
	if Settings.Files.Xtream == nil {
		return nil, false
	}
	p, ok := Settings.Files.Xtream[id]
	return p, ok
}

// SanitizeSettingsForClient returns a shallow copy of Settings with all Xtream
// encrypted passwords stripped and HasPassword populated.
func SanitizeSettingsForClient(s SettingsStruct) SettingsStruct {
	if len(s.Files.Xtream) == 0 {
		return s
	}
	clean := make(map[string]*XtreamProviderConfig, len(s.Files.Xtream))
	for id, p := range s.Files.Xtream {
		if p == nil {
			continue
		}
		cp := *p
		cp.HasPassword = cp.PasswordEnc != ""
		cp.PasswordEnc = ""
		clean[id] = &cp
	}
	s.Files.Xtream = clean
	return s
}

// BuildXtreamClientForProvider decrypts credentials and returns a configured XtreamClient.
func BuildXtreamClientForProvider(p *XtreamProviderConfig) (*XtreamClient, error) {
	if p == nil {
		return nil, errors.New("xtream provider is nil")
	}
	plainPass, err := DecryptSecret(p.PasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt xtream password for %s: %w", p.Name, err)
	}
	proxyURL := ""
	if p.HttpProxyIP != "" && p.HttpProxyPort != "" {
		proxyURL = fmt.Sprintf("http://%s:%s", p.HttpProxyIP, p.HttpProxyPort)
	}
	timeout := 30 * time.Second
	if Settings.BufferTimeout > 0 && Settings.BufferTimeout >= 5 {
		timeout = time.Duration(Settings.BufferTimeout) * time.Second
	}
	return NewXtreamClient(p.ServerURL, p.Username, plainPass, p.UserAgent, proxyURL, timeout)
}

// EvaluateXtreamAccountSnapshot converts an XtreamAuthResponse into a normalized XtreamAccountSnapshot.
func EvaluateXtreamAccountSnapshot(auth *XtreamAuthResponse, fetchErr error) XtreamAccountSnapshot {
	snap := XtreamAccountSnapshot{
		HealthState: "unknown",
	}
	if fetchErr != nil {
		snap.HealthState = "error"
		snap.LastError = RedactSecrets(fetchErr.Error())
		return snap
	}
	if auth == nil {
		snap.HealthState = "error"
		snap.LastError = "empty response from provider"
		return snap
	}

	u := auth.UserInfo
	snap.Status = string(u.Status)
	snap.ExpDate = int64(u.ExpDate)
	snap.IsTrial = int(u.IsTrial) == 1
	snap.ActiveCons = int(u.ActiveCons)
	snap.MaxConnections = int(u.MaxConnections)
	for _, f := range u.AllowedOutputFormats {
		snap.AllowedFormats = append(snap.AllowedFormats, string(f))
	}

	statusLower := strings.ToLower(strings.TrimSpace(snap.Status))
	now := time.Now().Unix()

	switch {
	case int(u.Auth) == 0:
		snap.HealthState = "error"
		snap.LastError = "authentication rejected by provider"
	case statusLower == "banned" || statusLower == "disabled":
		snap.HealthState = "disabled"
	case statusLower == "expired" || (snap.ExpDate > 0 && snap.ExpDate <= now):
		snap.HealthState = "expired"
	case snap.MaxConnections > 0 && snap.ActiveCons >= snap.MaxConnections:
		snap.HealthState = "connection_limit"
	case snap.ExpDate > 0 && (snap.ExpDate-now) <= 7*24*3600:
		snap.HealthState = "expiring_soon"
	case statusLower == "active" || statusLower == "":
		snap.HealthState = "active"
	default:
		snap.HealthState = "error"
		snap.LastError = fmt.Sprintf("provider status: %s", snap.Status)
	}

	return snap
}

// EffectiveXtreamMaxConnections returns the effective per-provider connection limit.
func EffectiveXtreamMaxConnections(p *XtreamProviderConfig) int {
	if p == nil {
		return 1
	}
	if p.MaxConnectionsOverride > 0 {
		return p.MaxConnectionsOverride
	}
	if p.AccountStatus.MaxConnections > 0 {
		return p.AccountStatus.MaxConnections
	}
	return 1
}

// IsXtreamProviderPlayable reports whether a provider can currently serve streams.
func IsXtreamProviderPlayable(p *XtreamProviderConfig) bool {
	if p == nil || !p.Enabled {
		return false
	}
	switch p.AccountStatus.HealthState {
	case "expired", "disabled":
		return false
	default:
		return true
	}
}

// TestXtreamProvider validates login credentials and fetches live/VOD/series categories.
func TestXtreamProvider(req XtreamTestRequest) (*XtreamTestResponse, error) {
	parsedURL, err := ParseXtreamURL(req.ServerURL)
	if err != nil {
		return nil, err
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = parsedURL.Username
	}
	password := req.Password
	if password == "" {
		password = parsedURL.Password
	}
	if password == "" && req.ID != "" {
		if existing, ok := GetXtreamProvider(req.ID); ok {
			dec, err := DecryptSecret(existing.PasswordEnc)
			if err != nil {
				return nil, fmt.Errorf("load stored credentials: %w", err)
			}
			password = dec
		}
	}

	proxyURL := ""
	if req.HttpProxyIP != "" && req.HttpProxyPort != "" {
		proxyURL = fmt.Sprintf("http://%s:%s", req.HttpProxyIP, req.HttpProxyPort)
	}

	client, err := NewXtreamClient(parsedURL.ServerURL, username, password, req.UserAgent, proxyURL, 20*time.Second)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	auth, err := client.Authenticate(ctx)
	if err != nil {
		return nil, err
	}
	snap := EvaluateXtreamAccountSnapshot(auth, nil)

	liveCats, _ := client.GetLiveCategories(ctx)
	vodCats, _ := client.GetVodCategories(ctx)
	seriesCats, _ := client.GetSeriesCategories(ctx)

	return &XtreamTestResponse{
		AccountStatus:    snap,
		LiveCategories:   liveCats,
		VodCategories:    vodCats,
		SeriesCategories: seriesCats,
	}, nil
}

// SaveXtreamProvider creates, updates, or deletes a native Xtream provider and triggers sync.
func SaveXtreamProvider(req XtreamSaveRequest) (*XtreamProviderConfig, error) {
	if Settings.Files.Xtream == nil {
		Settings.Files.Xtream = make(map[string]*XtreamProviderConfig)
	}

	// Handle delete
	if req.Delete {
		if req.ID == "" {
			return nil, errors.New("provider ID required for delete")
		}
		if err := DeleteXtreamProvider(req.ID); err != nil {
			return nil, err
		}
		return nil, nil
	}

	parsedURL, err := ParseXtreamURL(req.ServerURL)
	if err != nil {
		return nil, err
	}
	normalizedURL := parsedURL.ServerURL
	if strings.TrimSpace(req.Username) == "" && parsedURL.Username != "" {
		req.Username = parsedURL.Username
	}
	if strings.TrimSpace(req.Password) == "" && parsedURL.Password != "" {
		req.Password = parsedURL.Password
	}
	if strings.TrimSpace(req.StreamFormat) == "" && parsedURL.StreamFormat != "" {
		req.StreamFormat = parsedURL.StreamFormat
	}
	if strings.TrimSpace(req.Name) == "" && parsedURL.SuggestedName != "" {
		req.Name = parsedURL.SuggestedName
	}

	isNew := req.ID == "" || req.ID == "-"
	var provider *XtreamProviderConfig

	if isNew {
		if strings.TrimSpace(req.Password) == "" {
			return nil, errors.New("password is required for a new Xtream provider")
		}
		encPass, err := EncryptSecret(req.Password)
		if err != nil {
			return nil, fmt.Errorf("encrypt password: %w", err)
		}
		id := "XC" + randomString(18)
		priority := req.Priority
		if priority <= 0 {
			priority = len(Settings.Files.Xtream) + 1
		}
		catMode := req.CategoryMode
		if catMode != "all" && catMode != "selected" {
			if len(req.SelectedLiveCategories) > 0 || len(req.SelectedVodCategories) > 0 || len(req.SelectedSeriesCategories) > 0 {
				catMode = "selected"
			} else {
				catMode = "all"
			}
		}
		format := strings.ToLower(strings.TrimSpace(req.StreamFormat))
		if format != "ts" && format != "m3u8" {
			format = "ts"
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = normalizedURL
		}

		provider = &XtreamProviderConfig{
			ID:                        id,
			Name:                      name,
			ServerURL:                 normalizedURL,
			Username:                  strings.TrimSpace(req.Username),
			PasswordEnc:               encPass,
			Priority:                  priority,
			Enabled:                   true,
			ImportLive:                req.ImportLive,
			ImportVod:                 req.ImportVod,
			ImportSeries:              req.ImportSeries,
			CategoryMode:              catMode,
			SelectedLiveCategories:    dedupeStrings(req.SelectedLiveCategories),
			SelectedVodCategories:     dedupeStrings(req.SelectedVodCategories),
			SelectedSeriesCategories:  dedupeStrings(req.SelectedSeriesCategories),
			StreamFormat:              format,
			UserAgent:                 strings.TrimSpace(req.UserAgent),
			HttpProxyIP:               strings.TrimSpace(req.HttpProxyIP),
			HttpProxyPort:             strings.TrimSpace(req.HttpProxyPort),
			Buffer:                    strings.TrimSpace(req.Buffer),
			MaxConnectionsOverride:    req.MaxConnectionsOverride,
			RefreshIntervalMinutes:    req.RefreshIntervalMinutes,
			EPGRefreshIntervalMinutes: req.EPGRefreshIntervalMinutes,
			StrmExportEnabled:         req.StrmExportEnabled,
			StrmExportPath:            strings.TrimSpace(req.StrmExportPath),
			XMLTVID:                   "X" + id,
		}
		// Default ImportLive to true when nothing explicitly set on initial creation
		if !provider.ImportLive && !provider.ImportVod && !provider.ImportSeries {
			provider.ImportLive = true
		}
	} else {
		existing, ok := Settings.Files.Xtream[req.ID]
		if !ok || existing == nil {
			return nil, fmt.Errorf("xtream provider %s not found", req.ID)
		}
		cp := *existing
		cp.Name = strings.TrimSpace(req.Name)
		if cp.Name == "" {
			cp.Name = existing.Name
		}
		cp.ServerURL = normalizedURL
		cp.Username = strings.TrimSpace(req.Username)
		if strings.TrimSpace(req.Password) != "" {
			encPass, err := EncryptSecret(req.Password)
			if err != nil {
				return nil, fmt.Errorf("encrypt password: %w", err)
			}
			cp.PasswordEnc = encPass
		}
		if req.Priority > 0 {
			cp.Priority = req.Priority
		}
		cp.Enabled = req.Enabled
		cp.ImportLive = req.ImportLive
		cp.ImportVod = req.ImportVod
		cp.ImportSeries = req.ImportSeries
		if req.CategoryMode == "all" || req.CategoryMode == "selected" {
			cp.CategoryMode = req.CategoryMode
		}
		cp.SelectedLiveCategories = dedupeStrings(req.SelectedLiveCategories)
		cp.SelectedVodCategories = dedupeStrings(req.SelectedVodCategories)
		cp.SelectedSeriesCategories = dedupeStrings(req.SelectedSeriesCategories)
		format := strings.ToLower(strings.TrimSpace(req.StreamFormat))
		if format == "ts" || format == "m3u8" {
			cp.StreamFormat = format
		}
		cp.UserAgent = strings.TrimSpace(req.UserAgent)
		cp.HttpProxyIP = strings.TrimSpace(req.HttpProxyIP)
		cp.HttpProxyPort = strings.TrimSpace(req.HttpProxyPort)
		cp.Buffer = strings.TrimSpace(req.Buffer)
		cp.MaxConnectionsOverride = req.MaxConnectionsOverride
		cp.RefreshIntervalMinutes = req.RefreshIntervalMinutes
		cp.EPGRefreshIntervalMinutes = req.EPGRefreshIntervalMinutes
		cp.StrmExportEnabled = req.StrmExportEnabled
		cp.StrmExportPath = strings.TrimSpace(req.StrmExportPath)
		if cp.XMLTVID == "" {
			cp.XMLTVID = "X" + cp.ID
		}
		provider = &cp
	}

	// Ensure Settings uses XEPG when native Xtream providers are added so intelligent EPG works out of the box
	if isNew && Settings.EpgSource != "XEPG" {
		Settings.EpgSource = "XEPG"
	}

	Settings.Files.Xtream[provider.ID] = provider
	if err := saveSettings(Settings); err != nil {
		return nil, err
	}

	// Sync provider data immediately
	if provider.Enabled {
		if err := SyncXtreamProvider(provider.ID, true, true); err != nil {
			if isNew {
				delete(Settings.Files.Xtream, provider.ID)
				_ = saveSettings(Settings)
			}
			return nil, err
		}
	}

	if err := buildDatabaseDVR(); err != nil {
		return nil, err
	}
	buildXEPG(false)

	return provider, nil
}

// DeleteXtreamProvider removes an Xtream provider, its cached data files, and its linked XMLTV file.
func DeleteXtreamProvider(id string) error {
	if Settings.Files.Xtream == nil {
		return nil
	}
	p, ok := Settings.Files.Xtream[id]
	if !ok {
		return nil
	}

	// Remove linked XMLTV entry if present
	if p.XMLTVID != "" && Settings.Files.XMLTV != nil {
		delete(Settings.Files.XMLTV, p.XMLTVID)
		_ = os.Remove(filepath.Join(System.Folder.Data, p.XMLTVID+".xml"))
		invalidateXMLTVCache(p.XMLTVID + ".xml")
	}

	delete(Settings.Files.Xtream, id)
	clearXtreamProviderBackoff(id)
	_ = os.Remove(xtreamLiveCachePath(id))
	_ = os.Remove(xtreamVodCachePath(id))

	if err := saveSettings(Settings); err != nil {
		return err
	}
	if err := buildDatabaseDVR(); err != nil {
		return err
	}
	buildXEPG(false)
	return nil
}

func xtreamLiveCachePath(providerID string) string {
	return filepath.Join(System.Folder.Data, providerID+".xtream.json")
}

func xtreamVodCachePath(providerID string) string {
	return filepath.Join(System.Folder.Data, providerID+".xtream.vod.json")
}

// SyncAllXtreamProviders refreshes all enabled Xtream providers.
func SyncAllXtreamProviders(syncPlaylist, syncEPG bool) {
	if len(Settings.Files.Xtream) == 0 {
		return
	}
	ids := sortedXtreamProviderIDs()
	for _, id := range ids {
		p := Settings.Files.Xtream[id]
		if p == nil || !p.Enabled {
			continue
		}
		if err := SyncXtreamProvider(id, syncPlaylist, syncEPG); err != nil {
			ShowError(fmt.Errorf("xtream sync [%s]: %w", p.Name, err), 0)
		}
	}
}

func sortedXtreamProviderIDs() []string {
	ids := make([]string, 0, len(Settings.Files.Xtream))
	for id := range Settings.Files.Xtream {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		pi := Settings.Files.Xtream[ids[i]]
		pj := Settings.Files.Xtream[ids[j]]
		if pi == nil || pj == nil {
			return ids[i] < ids[j]
		}
		if pi.Priority != pj.Priority {
			return pi.Priority < pj.Priority
		}
		return pi.Name < pj.Name
	})
	return ids
}

// XtreamSyncOutcome reports which portions of an Xtream provider sync actually updated.
type XtreamSyncOutcome struct {
	PlaylistUpdated bool
	EPGUpdated      bool
	EPGError        error
}

// SyncXtreamProvider fetches account health, categories, Live TV streams, XMLTV, and optional VOD/Series.
func SyncXtreamProvider(providerID string, syncPlaylist, syncEPG bool) error {
	_, err := SyncXtreamProviderDetailed(providerID, syncPlaylist, syncEPG)
	return err
}

// SyncXtreamProviderDetailed runs SyncXtreamProvider and reports granular playlist/EPG outcomes.
func SyncXtreamProviderDetailed(providerID string, syncPlaylist, syncEPG bool) (XtreamSyncOutcome, error) {
	return syncXtreamProviderAt(providerID, syncPlaylist, syncEPG, time.Now())
}

func syncXtreamProviderAt(providerID string, syncPlaylist, syncEPG bool, now time.Time) (XtreamSyncOutcome, error) {
	xtreamSyncMu.Lock()
	defer xtreamSyncMu.Unlock()

	var outcome XtreamSyncOutcome

	p, ok := Settings.Files.Xtream[providerID]
	if !ok || p == nil {
		return outcome, fmt.Errorf("xtream provider %s not found", providerID)
	}

	client, err := BuildXtreamClientForProvider(p)
	if err != nil {
		p.AccountStatus = EvaluateXtreamAccountSnapshot(nil, err)
		p.LastHealthCheck = now.Format("2006-01-02 15:04:05")
		_ = saveSettings(Settings)
		return outcome, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// 1. Authenticate & refresh account snapshot
	auth, authErr := client.Authenticate(ctx)
	snap := EvaluateXtreamAccountSnapshot(auth, authErr)
	p.AccountStatus = snap
	p.LastHealthCheck = now.Format("2006-01-02 15:04:05")
	if authErr != nil {
		_ = saveSettings(Settings)
		return outcome, authErr
	}

	nowStr := now.Format("2006-01-02 15:04:05")

	// 2. Sync Live TV streams (with pre-import category selection)
	if syncPlaylist && p.ImportLive {
		showInfo(fmt.Sprintf("Xtream Live:Syncing provider %s", p.Name))
		liveCats, err := client.GetLiveCategories(ctx)
		if err != nil {
			return outcome, fmt.Errorf("fetch live categories: %w", err)
		}
		p.Stats.LiveCategories = liveCats

		catNameByID := make(map[string]string, len(liveCats))
		for _, c := range liveCats {
			catNameByID[string(c.CategoryID)] = string(c.CategoryName)
		}

		selectedSet := make(map[string]struct{}, len(p.SelectedLiveCategories))
		for _, cid := range p.SelectedLiveCategories {
			selectedSet[cid] = struct{}{}
		}

		var fetched []XtreamLiveStream
		if p.CategoryMode == "selected" {
			// Fetch only selected categories; newly added provider categories stay unselected!
			for _, cid := range p.SelectedLiveCategories {
				catStreams, catErr := client.GetLiveStreams(ctx, cid)
				if catErr != nil {
					showInfo(fmt.Sprintf("Xtream Live:Category %s fetch warning: %s", cid, RedactSecrets(catErr.Error())))
					continue
				}
				fetched = append(fetched, catStreams...)
			}
		} else {
			fetched, err = client.GetLiveStreams(ctx, "")
			if err != nil {
				return outcome, fmt.Errorf("fetch live streams: %w", err)
			}
		}

		ext := p.StreamFormat
		if ext == "" {
			ext = "ts"
		}

		channels := make([]XtreamCachedChannel, 0, len(fetched))
		seenStreamIDs := make(map[int]struct{}, len(fetched))
		for _, st := range fetched {
			sid := int(st.StreamID)
			if sid <= 0 {
				continue
			}
			if _, dup := seenStreamIDs[sid]; dup {
				continue
			}
			catID := string(st.CategoryID)
			if p.CategoryMode == "selected" && len(selectedSet) > 0 {
				if _, ok := selectedSet[catID]; !ok {
					continue
				}
			}
			seenStreamIDs[sid] = struct{}{}

			groupTitle := catNameByID[catID]
			if groupTitle == "" {
				groupTitle = p.Name
			}

			epgID := strings.TrimSpace(string(st.EPGChannelID))
			tvgID := epgID
			if tvgID == "" {
				tvgID = fmt.Sprintf("%s-%d", p.ID, sid)
			}

			channels = append(channels, XtreamCachedChannel{
				ProviderID:        p.ID,
				ProviderName:      p.Name,
				StreamID:          sid,
				Name:              strings.TrimSpace(string(st.Name)),
				GroupTitle:        groupTitle,
				CategoryID:        catID,
				EPGChannelID:      epgID,
				TvgID:             tvgID,
				TvgLogo:           strings.TrimSpace(string(st.StreamIcon)),
				TvgChno:           "",
				TVArchive:         int(st.TVArchive),
				TVArchiveDuration: int(st.TVArchiveDuration),
				URL:               fmt.Sprintf("xtream://%s/live/%d.%s", p.ID, sid, ext),
			})
		}

		payload, err := json.MarshalIndent(channels, "", "  ")
		if err != nil {
			return outcome, fmt.Errorf("marshal xtream live cache: %w", err)
		}
		if err := writeByteToFile(xtreamLiveCachePath(p.ID), payload); err != nil {
			return outcome, fmt.Errorf("write xtream live cache: %w", err)
		}
		p.Stats.LiveCount = len(channels)
		p.LastUpdate = nowStr
		outcome.PlaylistUpdated = true
		clearXtreamPlaylistBackoff(p.ID)
		showInfo(fmt.Sprintf("Xtream Live:Imported %d channels from %s", len(channels), p.Name))
	} else if syncPlaylist && !p.ImportLive {
		_ = writeByteToFile(xtreamLiveCachePath(p.ID), []byte("[]"))
		p.Stats.LiveCount = 0
		p.LastUpdate = nowStr
		outcome.PlaylistUpdated = true
		clearXtreamPlaylistBackoff(p.ID)
	}

	// 3. Sync provider XMLTV (xmltv.php) with its own dedicated timeout and atomic disk replacement.
	if syncEPG && p.ImportLive {
		showInfo(fmt.Sprintf("Xtream EPG:Downloading xmltv.php for %s", p.Name))
		epgCtx, epgCancel := context.WithTimeout(context.Background(), minXtreamXMLTVTimeout)
		xmlBytes, xmlErr := client.DownloadXMLTV(epgCtx)
		epgCancel()
		if xmlErr != nil {
			outcome.EPGError = xmlErr
			recordXtreamRefreshFailure(p.ID, false, true, now)
			showInfo(fmt.Sprintf("Xtream EPG:Download failed for %s (%s) - keeping existing cached XMLTV", p.Name, RedactSecrets(xmlErr.Error())))
			if p.XMLTVID != "" && Settings.Files.XMLTV != nil {
				if existing, ok := Settings.Files.XMLTV[p.XMLTVID].(map[string]interface{}); ok {
					errCount, _ := existing["counter.error"].(float64)
					existing["counter.error"] = errCount + 1.0
				}
			}
			_ = saveSettings(Settings)
			if !syncPlaylist {
				return outcome, fmt.Errorf("download xtream xmltv: %w", xmlErr)
			}
		} else if len(xmlBytes) > 0 {
			if p.XMLTVID == "" {
				p.XMLTVID = "X" + p.ID
			}
			xmlFilename := p.XMLTVID + ".xml"
			xmlPath := filepath.Join(System.Folder.Data, xmlFilename)
			tmpXMLPath := xmlPath + ".tmp"
			if err := writeByteToFile(tmpXMLPath, xmlBytes); err != nil {
				return outcome, fmt.Errorf("write xtream xmltv temp: %w", err)
			}
			if err := os.Rename(tmpXMLPath, xmlPath); err != nil {
				_ = os.Remove(tmpXMLPath)
				return outcome, fmt.Errorf("replace xtream xmltv: %w", err)
			}
			if Settings.Files.XMLTV == nil {
				Settings.Files.XMLTV = make(map[string]interface{})
			}
			var prevDownloads, prevErrors float64
			if existing, ok := Settings.Files.XMLTV[p.XMLTVID].(map[string]interface{}); ok {
				prevDownloads, _ = existing["counter.download"].(float64)
				prevErrors, _ = existing["counter.error"].(float64)
			}
			Settings.Files.XMLTV[p.XMLTVID] = map[string]interface{}{
				"id.provider":           p.XMLTVID,
				"name":                  fmt.Sprintf("%s (Xtream EPG)", p.Name),
				"description":           "Managed automatically by Xtream provider " + p.Name,
				"type":                  "xmltv",
				"file." + System.AppName: xmlFilename,
				"file.source":           fmt.Sprintf("xtream://%s/xmltv.php", p.ID),
				"last.update":           nowStr,
				"provider.availability": 100,
				"counter.download":      prevDownloads + 1.0,
				"counter.error":         prevErrors,
				"xtream.managed":        true,
				"xtream.provider.id":    p.ID,
				"compatibility":         map[string]interface{}{},
			}
			_ = checkXMLCompatibility(p.XMLTVID, xmlBytes)
			invalidateXMLTVCache(xmlFilename)
			p.LastEPGUpdate = nowStr
			outcome.EPGUpdated = true
			clearXtreamEPGBackoff(p.ID)
			showInfo(fmt.Sprintf("Xtream EPG:Saved xmltv.php for %s [ID: %s]", p.Name, p.XMLTVID))
		}
	}

	// 4. Sync optional VOD Movies & Series (handled by xtream_vod.go)
	if syncPlaylist && (p.ImportVod || p.ImportSeries) {
		if vodErr := syncXtreamVodAndSeries(ctx, client, p); vodErr != nil {
			showInfo(fmt.Sprintf("Xtream VOD/Series:Sync warning for %s: %s", p.Name, RedactSecrets(vodErr.Error())))
		}
	}

	return outcome, saveSettings(Settings)
}

// parseXtreamPlaylist loads data/<providerID>.xtream.json into Threadfin's internal M3U channel map slice.
func parseXtreamPlaylist(filename string) ([]interface{}, error) {
	raw, err := readByteFromFile(filename)
	if err != nil {
		return nil, err
	}
	var cached []XtreamCachedChannel
	if err := json.Unmarshal(raw, &cached); err != nil {
		return nil, fmt.Errorf("parse xtream playlist cache: %w", err)
	}

	channels := make([]interface{}, 0, len(cached))
	for _, ch := range cached {
		m := map[string]string{
			"name":                     ch.Name,
			"tvg-name":                 ch.Name,
			"tvg-id":                   ch.TvgID,
			"tvg-logo":                   ch.TvgLogo,
			"tvg-chno":                   "",
			"group-title":                ch.GroupTitle,
			"url":                      ch.URL,
			"_uuid.key":                "xtream.stream.id",
			"_uuid.value":              fmt.Sprintf("%s:%d", ch.ProviderID, ch.StreamID),
			"_values":                  fmt.Sprintf("%s %s %s", ch.GroupTitle, ch.Name, ch.EPGChannelID),
			"liveEvent":                "false",
			"xtream.provider.id":       ch.ProviderID,
			"xtream.stream.id":         strconv.Itoa(ch.StreamID),
			"xtream.epg.channel.id":    ch.EPGChannelID,
			"xtream.category.id":       ch.CategoryID,
			"xtream.tv.archive":        strconv.Itoa(ch.TVArchive),
			"xtream.tv.archive.duration": strconv.Itoa(ch.TVArchiveDuration),
		}
		channels = append(channels, m)
	}
	return channels, nil
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
