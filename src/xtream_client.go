package src

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FlexString unmarshals JSON strings, numbers, booleans, or null into a string.
// Xtream Codes panels frequently oscillate between integer and string fields.
type FlexString string

func (f *FlexString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = FlexString(s)
		return nil
	}
	*f = FlexString(trimmed)
	return nil
}

// FlexInt unmarshals JSON numbers, quoted numbers, empty strings, or null into an int.
type FlexInt int

func (f *FlexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		*f = 0
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "null") {
			*f = 0
			return nil
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			// Some panels send float strings like "1.0"
			if fv, ferr := strconv.ParseFloat(s, 64); ferr == nil {
				*f = FlexInt(int(fv))
				return nil
			}
			*f = 0
			return nil
		}
		*f = FlexInt(v)
		return nil
	}
	var v int
	if err := json.Unmarshal(data, &v); err != nil {
		var fv float64
		if ferr := json.Unmarshal(data, &fv); ferr == nil {
			*f = FlexInt(int(fv))
			return nil
		}
		*f = 0
		return nil
	}
	*f = FlexInt(v)
	return nil
}

// FlexInt64 unmarshals JSON integers, quoted integers, empty strings, or null into int64.
type FlexInt64 int64

func (f *FlexInt64) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		*f = 0
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "null") {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			*f = 0
			return nil
		}
		*f = FlexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(data, &v); err != nil {
		*f = 0
		return nil
	}
	*f = FlexInt64(v)
	return nil
}

// XtreamUserInfo maps the user_info object from player_api.php.
type XtreamUserInfo struct {
	Username             FlexString   `json:"username"`
	Status               FlexString   `json:"status"`
	Auth                 FlexInt      `json:"auth"`
	ExpDate              FlexInt64    `json:"exp_date"`
	IsTrial              FlexInt      `json:"is_trial"`
	ActiveCons           FlexInt      `json:"active_cons"`
	CreatedAt            FlexInt64    `json:"created_at"`
	MaxConnections       FlexInt      `json:"max_connections"`
	AllowedOutputFormats []FlexString `json:"allowed_output_formats"`
	Message              FlexString   `json:"message"`
}

// XtreamServerInfo maps the server_info object from player_api.php.
type XtreamServerInfo struct {
	URL            FlexString `json:"url"`
	Port           FlexString `json:"port"`
	HTTPSPort      FlexString `json:"https_port"`
	ServerProtocol FlexString `json:"server_protocol"`
	Timezone       FlexString `json:"timezone"`
	TimeNow        FlexString `json:"time_now"`
	TimestampNow   FlexInt64  `json:"timestamp_now"`
}

// XtreamAuthResponse is returned by player_api.php without an action parameter.
type XtreamAuthResponse struct {
	UserInfo   XtreamUserInfo   `json:"user_info"`
	ServerInfo XtreamServerInfo `json:"server_info"`
}

// XtreamCategory represents a Live, VOD, or Series category.
type XtreamCategory struct {
	CategoryID   FlexString `json:"category_id"`
	CategoryName FlexString `json:"category_name"`
	ParentID     FlexInt    `json:"parent_id"`
}

// XtreamLiveStream represents an item returned by get_live_streams.
type XtreamLiveStream struct {
	Num               FlexInt    `json:"num"`
	Name              FlexString `json:"name"`
	StreamType        FlexString `json:"stream_type"`
	StreamID          FlexInt    `json:"stream_id"`
	StreamIcon        FlexString `json:"stream_icon"`
	EPGChannelID      FlexString `json:"epg_channel_id"`
	Added             FlexString `json:"added"`
	CategoryID        FlexString `json:"category_id"`
	CustomSID         FlexString `json:"custom_sid"`
	TVArchive         FlexInt    `json:"tv_archive"`
	DirectSource      FlexString `json:"direct_source"`
	TVArchiveDuration FlexInt    `json:"tv_archive_duration"`
}

// XtreamVodStream represents an item returned by get_vod_streams.
type XtreamVodStream struct {
	Num                FlexInt    `json:"num"`
	Name               FlexString `json:"name"`
	StreamType         FlexString `json:"stream_type"`
	StreamID           FlexInt    `json:"stream_id"`
	StreamIcon         FlexString `json:"stream_icon"`
	Rating             FlexString `json:"rating"`
	Added              FlexString `json:"added"`
	CategoryID         FlexString `json:"category_id"`
	ContainerExtension FlexString `json:"container_extension"`
	CustomSID          FlexString `json:"custom_sid"`
	DirectSource       FlexString `json:"direct_source"`
}

// XtreamSeriesItem represents an item returned by get_series.
type XtreamSeriesItem struct {
	Num          FlexInt    `json:"num"`
	Name         FlexString `json:"name"`
	SeriesID     FlexInt    `json:"series_id"`
	Cover        FlexString `json:"cover"`
	Plot         FlexString `json:"plot"`
	ReleaseDate  FlexString `json:"releaseDate"`
	LastModified FlexString `json:"last_modified"`
	Rating       FlexString `json:"rating"`
	CategoryID   FlexString `json:"category_id"`
}

// XtreamSeriesEpisode represents a single episode inside get_series_info.
type XtreamSeriesEpisode struct {
	ID                 FlexString `json:"id"`
	EpisodeNum         FlexInt    `json:"episode_num"`
	Title              FlexString `json:"title"`
	ContainerExtension FlexString `json:"container_extension"`
	Season             FlexInt    `json:"season"`
}

// XtreamSeriesInfo represents the payload from get_series_info.
type XtreamSeriesInfo struct {
	Episodes map[string][]XtreamSeriesEpisode `json:"episodes"`
}

// XtreamClient talks to an Xtream Codes compatible IPTV panel.
type XtreamClient struct {
	BaseURL    string
	Username   string
	Password   string
	UserAgent  string
	ProxyURL   string
	HTTPClient *http.Client
}

// NormalizeXtreamServerURL ensures the URL has a scheme and no trailing slash.
func NormalizeXtreamServerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("provider server URL is required")
	}
	if !strings.HasPrefix(strings.ToLower(s), "http://") && !strings.HasPrefix(strings.ToLower(s), "https://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid provider server URL: %s", raw)
	}
	// Strip known API paths if the user pasted player_api.php or get.php
	cleanPath := strings.TrimRight(u.Path, "/")
	for _, suffix := range []string{"/player_api.php", "/get.php", "/xmltv.php"} {
		if strings.HasSuffix(strings.ToLower(cleanPath), suffix) {
			cleanPath = cleanPath[:len(cleanPath)-len(suffix)]
		}
	}
	u.Path = cleanPath
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// NewXtreamClient creates a configured XtreamClient.
func NewXtreamClient(serverURL, username, password, userAgent, proxyURL string, timeout time.Duration) (*XtreamClient, error) {
	normalized, err := NormalizeXtreamServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(username) == "" {
		return nil, errors.New("username is required")
	}
	if strings.TrimSpace(password) == "" {
		return nil, errors.New("password is required")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if strings.TrimSpace(userAgent) == "" {
		if Settings.UserAgent != "" {
			userAgent = Settings.UserAgent
		} else {
			userAgent = "Threadfin/Xtream"
		}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if strings.TrimSpace(proxyURL) != "" {
		parsedProxy, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", err)
		}
		transport.Proxy = http.ProxyURL(parsedProxy)
	}

	RegisterRedactedSecret(password)

	return &XtreamClient{
		BaseURL:   normalized,
		Username:  username,
		Password:  password,
		UserAgent: userAgent,
		ProxyURL:  proxyURL,
		HTTPClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	}, nil
}

func (c *XtreamClient) playerAPIURL(action string, extra map[string]string) string {
	q := url.Values{}
	q.Set("username", c.Username)
	q.Set("password", c.Password)
	if action != "" {
		q.Set("action", action)
	}
	for k, v := range extra {
		if v != "" {
			q.Set(k, v)
		}
	}
	return fmt.Sprintf("%s/player_api.php?%s", c.BaseURL, q.Encode())
}

func (c *XtreamClient) doGet(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build xtream request: %w", err)
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json, application/xml, */*")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xtream request failed: %s", RedactSecrets(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xtream server returned HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	var reader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, gzErr := gzip.NewReader(resp.Body)
		if gzErr != nil {
			return nil, fmt.Errorf("open gzip stream: %w", gzErr)
		}
		defer gz.Close()
		reader = gz
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read xtream response: %w", err)
	}
	return body, nil
}

// Authenticate queries player_api.php and validates user credentials and account info.
func (c *XtreamClient) Authenticate(ctx context.Context) (*XtreamAuthResponse, error) {
	body, err := c.doGet(ctx, c.playerAPIURL("", nil))
	if err != nil {
		return nil, err
	}
	var auth XtreamAuthResponse
	if err := json.Unmarshal(body, &auth); err != nil {
		return nil, fmt.Errorf("parse xtream auth response: %w", err)
	}
	if auth.UserInfo.Auth == 0 && auth.UserInfo.Status == "" {
		return nil, errors.New("xtream authentication failed: invalid credentials or unsupported panel response")
	}
	return &auth, nil
}

// GetLiveCategories fetches live TV categories.
func (c *XtreamClient) GetLiveCategories(ctx context.Context) ([]XtreamCategory, error) {
	return c.getCategories(ctx, "get_live_categories")
}

// GetVodCategories fetches VOD movie categories.
func (c *XtreamClient) GetVodCategories(ctx context.Context) ([]XtreamCategory, error) {
	return c.getCategories(ctx, "get_vod_categories")
}

// GetSeriesCategories fetches Series categories.
func (c *XtreamClient) GetSeriesCategories(ctx context.Context) ([]XtreamCategory, error) {
	return c.getCategories(ctx, "get_series_categories")
}

func (c *XtreamClient) getCategories(ctx context.Context, action string) ([]XtreamCategory, error) {
	body, err := c.doGet(ctx, c.playerAPIURL(action, nil))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" || trimmed == "null" {
		return []XtreamCategory{}, nil
	}
	var cats []XtreamCategory
	if err := json.Unmarshal(body, &cats); err != nil {
		return nil, fmt.Errorf("parse %s response: %w", action, err)
	}
	return cats, nil
}

// GetLiveStreams fetches live channels. If categoryID is non-empty, only streams from that category are fetched.
func (c *XtreamClient) GetLiveStreams(ctx context.Context, categoryID string) ([]XtreamLiveStream, error) {
	extra := map[string]string{}
	if categoryID != "" {
		extra["category_id"] = categoryID
	}
	body, err := c.doGet(ctx, c.playerAPIURL("get_live_streams", extra))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" || trimmed == "null" {
		return []XtreamLiveStream{}, nil
	}
	var streams []XtreamLiveStream
	if err := json.Unmarshal(body, &streams); err != nil {
		return nil, fmt.Errorf("parse get_live_streams response: %w", err)
	}
	return streams, nil
}

// GetVodStreams fetches VOD movies. If categoryID is non-empty, filters by category.
func (c *XtreamClient) GetVodStreams(ctx context.Context, categoryID string) ([]XtreamVodStream, error) {
	extra := map[string]string{}
	if categoryID != "" {
		extra["category_id"] = categoryID
	}
	body, err := c.doGet(ctx, c.playerAPIURL("get_vod_streams", extra))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" || trimmed == "null" {
		return []XtreamVodStream{}, nil
	}
	var streams []XtreamVodStream
	if err := json.Unmarshal(body, &streams); err != nil {
		return nil, fmt.Errorf("parse get_vod_streams response: %w", err)
	}
	return streams, nil
}

// GetSeries fetches series entries. If categoryID is non-empty, filters by category.
func (c *XtreamClient) GetSeries(ctx context.Context, categoryID string) ([]XtreamSeriesItem, error) {
	extra := map[string]string{}
	if categoryID != "" {
		extra["category_id"] = categoryID
	}
	body, err := c.doGet(ctx, c.playerAPIURL("get_series", extra))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" || trimmed == "null" {
		return []XtreamSeriesItem{}, nil
	}
	var items []XtreamSeriesItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("parse get_series response: %w", err)
	}
	return items, nil
}

// GetSeriesInfo fetches season/episode details for a specific series ID.
func (c *XtreamClient) GetSeriesInfo(ctx context.Context, seriesID int) (*XtreamSeriesInfo, error) {
	body, err := c.doGet(ctx, c.playerAPIURL("get_series_info", map[string]string{
		"series_id": strconv.Itoa(seriesID),
	}))
	if err != nil {
		return nil, err
	}
	var info XtreamSeriesInfo
	if err := json.Unmarshal(body, &info); err != nil {
		// Some panels return `"episodes": []` when there are no episodes
		var fallback struct {
			Episodes json.RawMessage `json:"episodes"`
		}
		if ferr := json.Unmarshal(body, &fallback); ferr == nil {
			return &XtreamSeriesInfo{Episodes: map[string][]XtreamSeriesEpisode{}}, nil
		}
		return nil, fmt.Errorf("parse get_series_info response: %w", err)
	}
	if info.Episodes == nil {
		info.Episodes = map[string][]XtreamSeriesEpisode{}
	}
	return &info, nil
}

// DownloadXMLTV downloads xmltv.php and transparently decompresses gzipped payloads.
func (c *XtreamClient) DownloadXMLTV(ctx context.Context) ([]byte, error) {
	q := url.Values{}
	q.Set("username", c.Username)
	q.Set("password", c.Password)
	xmltvURL := fmt.Sprintf("%s/xmltv.php?%s", c.BaseURL, q.Encode())

	// XMLTV files can be large; use at least a 2-minute timeout
	origTimeout := c.HTTPClient.Timeout
	if origTimeout < 2*time.Minute {
		clientCopy := *c.HTTPClient
		clientCopy.Timeout = 2 * time.Minute
		prev := c.HTTPClient
		c.HTTPClient = &clientCopy
		defer func() { c.HTTPClient = prev }()
	}

	body, err := c.doGet(ctx, xmltvURL)
	if err != nil {
		return nil, err
	}

	// Check gzip magic bytes (0x1f, 0x8b) in case server sends raw gzip without Content-Encoding header
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		gz, gzErr := gzip.NewReader(strings.NewReader(string(body)))
		if gzErr == nil {
			defer gz.Close()
			if unzipped, rErr := io.ReadAll(gz); rErr == nil {
				return unzipped, nil
			}
		}
	}
	return body, nil
}

// BuildLiveStreamURL constructs the real upstream Xtream Live TV stream URL.
func (c *XtreamClient) BuildLiveStreamURL(streamID int, format string) string {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
	if ext == "" {
		ext = "ts"
	}
	return fmt.Sprintf("%s/live/%s/%s/%d.%s", c.BaseURL, url.PathEscape(c.Username), url.PathEscape(c.Password), streamID, ext)
}

// BuildVodStreamURL constructs the real upstream Xtream VOD movie URL.
func (c *XtreamClient) BuildVodStreamURL(streamID int, ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "mp4"
	}
	return fmt.Sprintf("%s/movie/%s/%s/%d.%s", c.BaseURL, url.PathEscape(c.Username), url.PathEscape(c.Password), streamID, ext)
}

// BuildSeriesEpisodeURL constructs the real upstream Xtream series episode URL.
func (c *XtreamClient) BuildSeriesEpisodeURL(episodeID, ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "mp4"
	}
	return fmt.Sprintf("%s/series/%s/%s/%s.%s", c.BaseURL, url.PathEscape(c.Username), url.PathEscape(c.Password), url.PathEscape(episodeID), ext)
}

// BuildTimeshiftURL constructs the real upstream Xtream catch-up (timeshift) URL.
func (c *XtreamClient) BuildTimeshiftURL(streamID int, duration, start, format string) string {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
	if ext == "" {
		ext = "ts"
	}
	return fmt.Sprintf("%s/timeshift/%s/%s/%s/%s/%d.%s",
		c.BaseURL,
		url.PathEscape(c.Username),
		url.PathEscape(c.Password),
		url.PathEscape(duration),
		url.PathEscape(start),
		streamID,
		ext,
	)
}
