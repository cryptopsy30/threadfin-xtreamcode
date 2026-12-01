package src

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// XtreamVodCacheItem stores cached movie metadata without credentials.
type XtreamVodCacheItem struct {
	ProviderID   string `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	StreamID     int    `json:"stream_id"`
	Name         string `json:"name"`
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
	Icon         string `json:"icon"`
	Ext          string `json:"ext"`
	URL          string `json:"url"` // xtream://<providerID>/movie/<streamID>.<ext>
}

// XtreamEpisodeCacheItem stores cached series episode metadata without credentials.
type XtreamEpisodeCacheItem struct {
	ProviderID   string `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	SeriesID     int    `json:"series_id"`
	SeriesName   string `json:"series_name"`
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
	Season       int    `json:"season"`
	EpisodeNum   int    `json:"episode_num"`
	EpisodeID    string `json:"episode_id"`
	Title        string `json:"title"`
	Cover        string `json:"cover"`
	Ext          string `json:"ext"`
	URL          string `json:"url"` // xtream://<providerID>/series/<episodeID>.<ext>
}

// XtreamVodSeriesCache is persisted per provider at data/<providerID>.xtream.vod.json.
type XtreamVodSeriesCache struct {
	UpdatedAt     string                            `json:"updated_at"`
	Movies        []XtreamVodCacheItem              `json:"movies"`
	SeriesList    []XtreamSeriesItem                `json:"series_list"`
	EpisodesByID  map[int][]XtreamEpisodeCacheItem  `json:"episodes_by_id"`
	EpisodeSynced map[int]int64                     `json:"episode_synced"` // unix timestamp per series_id
}

var (
	vodCacheMu      sync.RWMutex
	invalidFSChars  = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
	seriesInfoTTL   = 24 * time.Hour
	seriesFetchConc = 4
)

func loadProviderVodCache(providerID string) XtreamVodSeriesCache {
	vodCacheMu.RLock()
	defer vodCacheMu.RUnlock()

	cache := XtreamVodSeriesCache{
		EpisodesByID:  make(map[int][]XtreamEpisodeCacheItem),
		EpisodeSynced: make(map[int]int64),
	}
	raw, err := readByteFromFile(xtreamVodCachePath(providerID))
	if err != nil {
		return cache
	}
	_ = json.Unmarshal(raw, &cache)
	if cache.EpisodesByID == nil {
		cache.EpisodesByID = make(map[int][]XtreamEpisodeCacheItem)
	}
	if cache.EpisodeSynced == nil {
		cache.EpisodeSynced = make(map[int]int64)
	}
	return cache
}

func saveProviderVodCache(providerID string, cache XtreamVodSeriesCache) error {
	vodCacheMu.Lock()
	defer vodCacheMu.Unlock()

	raw, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return writeByteToFile(xtreamVodCachePath(providerID), raw)
}

// syncXtreamVodAndSeries syncs optional Movies (VOD) and Series for a provider using
// category-scoped fetching, TTL-cached lazy episode resolution, and optional .strm export.
func syncXtreamVodAndSeries(ctx context.Context, client *XtreamClient, p *XtreamProviderConfig) error {
	cache := loadProviderVodCache(p.ID)
	cache.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")

	// 1. Movies (VOD)
	if p.ImportVod {
		vodCats, err := client.GetVodCategories(ctx)
		if err == nil {
			p.Stats.VodCategories = vodCats
		}
		catNameByID := make(map[string]string, len(vodCats))
		for _, c := range vodCats {
			catNameByID[string(c.CategoryID)] = string(c.CategoryName)
		}

		var fetched []XtreamVodStream
		if p.CategoryMode == "selected" {
			for _, cid := range p.SelectedVodCategories {
				items, cErr := client.GetVodStreams(ctx, cid)
				if cErr == nil {
					fetched = append(fetched, items...)
				}
			}
		} else {
			items, cErr := client.GetVodStreams(ctx, "")
			if cErr != nil {
				return fmt.Errorf("fetch vod streams: %w", cErr)
			}
			fetched = items
		}

		movies := make([]XtreamVodCacheItem, 0, len(fetched))
		seen := make(map[int]struct{}, len(fetched))
		for _, v := range fetched {
			sid := int(v.StreamID)
			if sid <= 0 {
				continue
			}
			if _, dup := seen[sid]; dup {
				continue
			}
			seen[sid] = struct{}{}

			ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(v.ContainerExtension))), ".")
			if ext == "" {
				ext = "mp4"
			}
			catID := string(v.CategoryID)
			catName := catNameByID[catID]
			if catName == "" {
				catName = "Movies"
			}
			movies = append(movies, XtreamVodCacheItem{
				ProviderID:   p.ID,
				ProviderName: p.Name,
				StreamID:     sid,
				Name:         strings.TrimSpace(string(v.Name)),
				CategoryID:   catID,
				CategoryName: catName,
				Icon:         strings.TrimSpace(string(v.StreamIcon)),
				Ext:          ext,
				URL:          fmt.Sprintf("xtream://%s/movie/%d.%s", p.ID, sid, ext),
			})
		}
		cache.Movies = movies
		p.Stats.VodCount = len(movies)
		showInfo(fmt.Sprintf("Xtream VOD:Imported %d movies from %s", len(movies), p.Name))
	} else {
		cache.Movies = nil
		p.Stats.VodCount = 0
	}

	// 2. Series (category-scoped + TTL-cached bounded-concurrency episode fetch)
	if p.ImportSeries {
		seriesCats, err := client.GetSeriesCategories(ctx)
		if err == nil {
			p.Stats.SeriesCategories = seriesCats
		}
		catNameByID := make(map[string]string, len(seriesCats))
		for _, c := range seriesCats {
			catNameByID[string(c.CategoryID)] = string(c.CategoryName)
		}

		var fetched []XtreamSeriesItem
		if p.CategoryMode == "selected" {
			for _, cid := range p.SelectedSeriesCategories {
				items, cErr := client.GetSeries(ctx, cid)
				if cErr == nil {
					fetched = append(fetched, items...)
				}
			}
		} else {
			items, cErr := client.GetSeries(ctx, "")
			if cErr != nil {
				return fmt.Errorf("fetch series: %w", cErr)
			}
			fetched = items
		}

		// Deduplicate series list
		deduped := make([]XtreamSeriesItem, 0, len(fetched))
		seenSeries := make(map[int]struct{}, len(fetched))
		for _, s := range fetched {
			sid := int(s.SeriesID)
			if sid <= 0 {
				continue
			}
			if _, dup := seenSeries[sid]; dup {
				continue
			}
			seenSeries[sid] = struct{}{}
			deduped = append(deduped, s)
		}
		cache.SeriesList = deduped
		p.Stats.SeriesCount = len(deduped)

		// Fetch episodes only for series whose cache expired (or missing), bounded concurrency
		nowUnix := time.Now().Unix()
		var toFetch []XtreamSeriesItem
		for _, s := range deduped {
			sid := int(s.SeriesID)
			lastSync := cache.EpisodeSynced[sid]
			if lastSync == 0 || (nowUnix-lastSync) > int64(seriesInfoTTL.Seconds()) {
				toFetch = append(toFetch, s)
			}
		}

		if len(toFetch) > 0 {
			var mu sync.Mutex
			sem := make(chan struct{}, seriesFetchConc)
			var wg sync.WaitGroup

			for _, item := range toFetch {
				if ctx.Err() != nil {
					break
				}
				wg.Add(1)
				sem <- struct{}{}
				go func(sr XtreamSeriesItem) {
					defer wg.Done()
					defer func() { <-sem }()

					sid := int(sr.SeriesID)
					info, sErr := client.GetSeriesInfo(ctx, sid)
					if sErr != nil || info == nil {
						return
					}

					catID := string(sr.CategoryID)
					catName := catNameByID[catID]
					if catName == "" {
						catName = "Series"
					}

					var eps []XtreamEpisodeCacheItem
					for seasonKey, epList := range info.Episodes {
						seasonNum, _ := strconv.Atoi(seasonKey)
						for _, ep := range epList {
							epID := strings.TrimSpace(string(ep.ID))
							if epID == "" {
								continue
							}
							sNum := int(ep.Season)
							if sNum <= 0 {
								sNum = seasonNum
							}
							ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(ep.ContainerExtension))), ".")
							if ext == "" {
								ext = "mp4"
							}
							eps = append(eps, XtreamEpisodeCacheItem{
								ProviderID:   p.ID,
								ProviderName: p.Name,
								SeriesID:     sid,
								SeriesName:   strings.TrimSpace(string(sr.Name)),
								CategoryID:   catID,
								CategoryName: catName,
								Season:       sNum,
								EpisodeNum:   int(ep.EpisodeNum),
								EpisodeID:    epID,
								Title:        strings.TrimSpace(string(ep.Title)),
								Cover:        strings.TrimSpace(string(sr.Cover)),
								Ext:          ext,
								URL:          fmt.Sprintf("xtream://%s/series/%s.%s", p.ID, epID, ext),
							})
						}
					}
					sort.Slice(eps, func(i, j int) bool {
						if eps[i].Season != eps[j].Season {
							return eps[i].Season < eps[j].Season
						}
						return eps[i].EpisodeNum < eps[j].EpisodeNum
					})

					mu.Lock()
					cache.EpisodesByID[sid] = eps
					cache.EpisodeSynced[sid] = nowUnix
					mu.Unlock()
				}(item)
			}
			wg.Wait()
		}

		// Prune removed series from episode cache
		for sid := range cache.EpisodesByID {
			if _, stillPresent := seenSeries[sid]; !stillPresent {
				delete(cache.EpisodesByID, sid)
				delete(cache.EpisodeSynced, sid)
			}
		}
		showInfo(fmt.Sprintf("Xtream Series:Imported %d series from %s", len(deduped), p.Name))
	} else {
		cache.SeriesList = nil
		cache.EpisodesByID = make(map[int][]XtreamEpisodeCacheItem)
		cache.EpisodeSynced = make(map[int]int64)
		p.Stats.SeriesCount = 0
	}

	if err := saveProviderVodCache(p.ID, cache); err != nil {
		return err
	}

	// 3. Optional .strm export for Plex/Jellyfin/Emby VOD/Series libraries
	if p.StrmExportEnabled {
		if err := ExportXtreamStrmLibrary(p, cache); err != nil {
			showInfo(fmt.Sprintf("Xtream STRM:Export warning for %s: %s", p.Name, err.Error()))
		}
	}

	return nil
}

func threadfinBaseURL() string {
	proto := System.ServerProtocol.M3U
	domain := System.Domain
	if Settings.ForceHttps && Settings.HttpsThreadfinDomain != "" {
		proto = "https"
		domain = Settings.HttpsThreadfinDomain
	}
	if proto == "" {
		proto = "http"
	}
	return fmt.Sprintf("%s://%s", proto, domain)
}

// BuildVodM3U builds /m3u/vod.m3u containing all enabled Xtream providers' Movies (credential-free).
func BuildVodM3U() string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	base := threadfinBaseURL()

	for _, id := range sortedXtreamProviderIDs() {
		p := Settings.Files.Xtream[id]
		if p == nil || !p.Enabled || !p.ImportVod {
			continue
		}
		cache := loadProviderVodCache(id)
		for _, m := range cache.Movies {
			streamURL := fmt.Sprintf("%s/stream/xtream-vod/%s/%d.%s", base, m.ProviderID, m.StreamID, m.Ext)
			b.WriteString(fmt.Sprintf(`#EXTINF:-1 tvg-name="%s" tvg-logo="%s" group-title="%s",%s`+"\n%s\n",
				escapeM3UAttr(m.Name), escapeM3UAttr(m.Icon), escapeM3UAttr(m.CategoryName), m.Name, streamURL))
		}
	}
	return b.String()
}

// BuildSeriesM3U builds /m3u/series.m3u containing all enabled Xtream providers' Series episodes (credential-free).
func BuildSeriesM3U() string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	base := threadfinBaseURL()

	for _, id := range sortedXtreamProviderIDs() {
		p := Settings.Files.Xtream[id]
		if p == nil || !p.Enabled || !p.ImportSeries {
			continue
		}
		cache := loadProviderVodCache(id)
		for _, sr := range cache.SeriesList {
			eps := cache.EpisodesByID[int(sr.SeriesID)]
			for _, ep := range eps {
				label := fmt.Sprintf("%s - S%02dE%02d", ep.SeriesName, ep.Season, ep.EpisodeNum)
				if ep.Title != "" && !strings.Contains(strings.ToLower(ep.Title), strings.ToLower(ep.SeriesName)) {
					label = fmt.Sprintf("%s - %s", label, ep.Title)
				}
				streamURL := fmt.Sprintf("%s/stream/xtream-series/%s/%s.%s", base, ep.ProviderID, ep.EpisodeID, ep.Ext)
				b.WriteString(fmt.Sprintf(`#EXTINF:-1 tvg-name="%s" tvg-logo="%s" group-title="%s",%s`+"\n%s\n",
					escapeM3UAttr(label), escapeM3UAttr(ep.Cover), escapeM3UAttr(ep.CategoryName), label, streamURL))
			}
		}
	}
	return b.String()
}

func escapeM3UAttr(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), `"`, `'`)
}

// handleXtreamVodOrSeriesStream serves /stream/xtream-vod/<providerID>/<id>.<ext>
// and /stream/xtream-series/<providerID>/<episodeID>.<ext> via credential-free proxy.
func handleXtreamVodOrSeriesStream(w http.ResponseWriter, r *http.Request, relPath string) {
	if err := urlAuth(r, "m3u"); err != nil {
		httpStatusError(w, r, http.StatusForbidden)
		return
	}

	kind := ""
	rest := ""
	if strings.HasPrefix(relPath, "xtream-vod/") {
		kind = "movie"
		rest = strings.TrimPrefix(relPath, "xtream-vod/")
	} else if strings.HasPrefix(relPath, "xtream-series/") {
		kind = "series"
		rest = strings.TrimPrefix(relPath, "xtream-series/")
	} else {
		httpStatusError(w, r, http.StatusNotFound)
		return
	}

	// Strip query params from path segment if RequestURI was passed
	if qIdx := strings.Index(rest, "?"); qIdx >= 0 {
		rest = rest[:qIdx]
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		httpStatusError(w, r, http.StatusBadRequest)
		return
	}

	providerID := parts[0]
	itemPart := parts[1]
	refURI := fmt.Sprintf("xtream://%s/%s/%s", providerID, kind, itemPart)

	cand := StreamCandidate{
		PlaylistID: providerID,
		URL:        refURI,
	}
	if err := ProxyStreamWithFailover(w, r, []StreamCandidate{cand}, fmt.Sprintf("Xtream %s %s", kind, itemPart)); err != nil {
		ShowError(err, 0)
	}
}

// ExportXtreamStrmLibrary writes .strm files for Movies & Series into a clean media-server folder layout
// and prunes stale .strm files no longer present in the provider catalog.
func ExportXtreamStrmLibrary(p *XtreamProviderConfig, cache XtreamVodSeriesCache) error {
	root := strings.TrimSpace(p.StrmExportPath)
	if root == "" {
		root = filepath.Join(System.Folder.Data, "strm", sanitizeFSName(p.Name))
	}

	base := threadfinBaseURL()
	written := make(map[string]struct{})

	// Movies: <root>/Movies/<Category>/<Movie Title>/<Movie Title>.strm
	if p.ImportVod {
		for _, m := range cache.Movies {
			catDir := sanitizeFSName(m.CategoryName)
			titleDir := sanitizeFSName(m.Name)
			if titleDir == "" {
				titleDir = fmt.Sprintf("Movie_%d", m.StreamID)
			}
			fullDir := filepath.Join(root, "Movies", catDir, titleDir)
			if err := os.MkdirAll(fullDir, 0755); err != nil {
				return err
			}
			strmPath := filepath.Join(fullDir, titleDir+".strm")
			streamURL := fmt.Sprintf("%s/stream/xtream-vod/%s/%d.%s\n", base, m.ProviderID, m.StreamID, m.Ext)
			if err := os.WriteFile(strmPath, []byte(streamURL), 0644); err != nil {
				return err
			}
			written[strmPath] = struct{}{}
		}
	}

	// Series: <root>/Series/<Series Title>/Season 01/<Series Title> - S01E01.strm
	if p.ImportSeries {
		for _, sr := range cache.SeriesList {
			eps := cache.EpisodesByID[int(sr.SeriesID)]
			seriesTitle := sanitizeFSName(string(sr.Name))
			if seriesTitle == "" {
				seriesTitle = fmt.Sprintf("Series_%d", int(sr.SeriesID))
			}
			for _, ep := range eps {
				seasonDir := fmt.Sprintf("Season %02d", ep.Season)
				fullDir := filepath.Join(root, "Series", seriesTitle, seasonDir)
				if err := os.MkdirAll(fullDir, 0755); err != nil {
					return err
				}
				fileName := fmt.Sprintf("%s - S%02dE%02d.strm", seriesTitle, ep.Season, ep.EpisodeNum)
				strmPath := filepath.Join(fullDir, fileName)
				streamURL := fmt.Sprintf("%s/stream/xtream-series/%s/%s.%s\n", base, ep.ProviderID, ep.EpisodeID, ep.Ext)
				if err := os.WriteFile(strmPath, []byte(streamURL), 0644); err != nil {
					return err
				}
				written[strmPath] = struct{}{}
			}
		}
	}

	// Prune stale .strm files under <root>/Movies and <root>/Series
	for _, sub := range []string{"Movies", "Series"} {
		subRoot := filepath.Join(root, sub)
		if _, err := os.Stat(subRoot); err != nil {
			continue
		}
		_ = filepath.Walk(subRoot, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			if strings.EqualFold(filepath.Ext(path), ".strm") {
				if _, keep := written[path]; !keep {
					_ = os.Remove(path)
				}
			}
			return nil
		})
	}

	showInfo(fmt.Sprintf("Xtream STRM:Exported %d .strm files to %s", len(written), root))
	return nil
}

func sanitizeFSName(raw string) string {
	s := invalidFSChars.ReplaceAllString(strings.TrimSpace(raw), "_")
	s = strings.Trim(s, ". ")
	if len(s) > 120 {
		s = strings.TrimSpace(s[:120])
	}
	return s
}
