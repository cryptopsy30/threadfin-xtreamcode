package src

// XtreamProviderConfig stores a native Xtream Codes provider definition in settings.json.
// PasswordEnc stores AES-256-GCM ciphertext ("enc:v1:...") and is stripped before sending to the Web UI.
type XtreamProviderConfig struct {
	ID                        string                `json:"id"`
	Name                      string                `json:"name"`
	ServerURL                 string                `json:"server_url"`
	Username                  string                `json:"username"`
	PasswordEnc               string                `json:"password_enc,omitempty"`
	HasPassword               bool                  `json:"has_password,omitempty"`
	Priority                  int                   `json:"priority"`
	Enabled                   bool                  `json:"enabled"`
	ImportLive                bool                  `json:"import_live"`
	ImportVod                 bool                  `json:"import_vod"`
	ImportSeries              bool                  `json:"import_series"`
	CategoryMode              string                `json:"category_mode"` // "selected" | "all"
	SelectedLiveCategories    []string              `json:"selected_live_categories"`
	SelectedVodCategories     []string              `json:"selected_vod_categories"`
	SelectedSeriesCategories  []string              `json:"selected_series_categories"`
	StreamFormat              string                `json:"stream_format"` // "ts" | "m3u8"
	UserAgent                 string                `json:"user_agent"`
	HttpProxyIP               string                `json:"http_proxy.ip"`
	HttpProxyPort             string                `json:"http_proxy.port"`
	Buffer                    string                `json:"buffer"` // "", "-", "threadfin", "ffmpeg", "vlc"
	MaxConnectionsOverride    int                   `json:"max_connections_override"`
	RefreshIntervalMinutes    int                   `json:"refresh_interval_minutes"`
	EPGRefreshIntervalMinutes int                   `json:"epg_refresh_interval_minutes"`
	StrmExportEnabled         bool                  `json:"strm_export_enabled"`
	StrmExportPath            string                `json:"strm_export_path"`
	XMLTVID                   string                `json:"xmltv_id"`
	LastUpdate                string                `json:"last.update"`
	LastEPGUpdate             string                `json:"last.epg.update"`
	LastHealthCheck           string                `json:"last.health.check"`
	AccountStatus             XtreamAccountSnapshot `json:"account_status"`
	Stats                     XtreamProviderStats   `json:"stats"`
}

// XtreamAccountSnapshot holds non-secret account health metadata from player_api.php.
type XtreamAccountSnapshot struct {
	HealthState    string   `json:"health_state"` // active, expiring_soon, expired, disabled, connection_limit, error, unknown
	Status         string   `json:"status"`
	ExpDate        int64    `json:"exp_date"`
	IsTrial        bool     `json:"is_trial"`
	ActiveCons     int      `json:"active_cons"`
	MaxConnections int      `json:"max_connections"`
	AllowedFormats []string `json:"allowed_formats,omitempty"`
	LastError      string   `json:"last_error,omitempty"`
}

// XtreamProviderStats holds counts and cached category catalogs for a provider.
type XtreamProviderStats struct {
	LiveCount        int              `json:"live_count"`
	VodCount         int              `json:"vod_count"`
	SeriesCount      int              `json:"series_count"`
	LiveCategories   []XtreamCategory `json:"live_categories,omitempty"`
	VodCategories    []XtreamCategory `json:"vod_categories,omitempty"`
	SeriesCategories []XtreamCategory `json:"series_categories,omitempty"`
}

// XtreamCachedChannel is persisted in data/<providerID>.xtream.json with NO credentials.
type XtreamCachedChannel struct {
	ProviderID        string `json:"provider_id"`
	ProviderName      string `json:"provider_name"`
	StreamID          int    `json:"stream_id"`
	Name              string `json:"name"`
	GroupTitle        string `json:"group_title"`
	CategoryID        string `json:"category_id"`
	EPGChannelID      string `json:"epg_channel_id"`
	TvgID             string `json:"tvg_id"`
	TvgLogo           string `json:"tvg_logo"`
	TvgChno           string `json:"tvg_chno"`
	TVArchive         int    `json:"tv_archive"`
	TVArchiveDuration int    `json:"tv_archive_duration"`
	URL               string `json:"url"` // credential-free internal URI: xtream://<providerID>/live/<streamID>.<ext>
}

// XtreamTestRequest is sent from the UI to validate credentials and fetch categories before saving.
type XtreamTestRequest struct {
	ID            string `json:"id,omitempty"`
	ServerURL     string `json:"server_url"`
	Username      string `json:"username"`
	Password      string `json:"password,omitempty"`
	UserAgent     string `json:"user_agent,omitempty"`
	HttpProxyIP   string `json:"http_proxy.ip,omitempty"`
	HttpProxyPort string `json:"http_proxy.port,omitempty"`
}

// XtreamTestResponse returns account health and category lists to the Add/Edit Provider modal.
type XtreamTestResponse struct {
	AccountStatus    XtreamAccountSnapshot `json:"account_status"`
	LiveCategories   []XtreamCategory      `json:"live_categories"`
	VodCategories    []XtreamCategory      `json:"vod_categories"`
	SeriesCategories []XtreamCategory      `json:"series_categories"`
}

// XtreamSaveRequest is sent from the UI to add, edit, refresh, or delete an Xtream provider.
type XtreamSaveRequest struct {
	ID                        string   `json:"id,omitempty"`
	Name                      string   `json:"name"`
	ServerURL                 string   `json:"server_url"`
	Username                  string   `json:"username"`
	Password                  string   `json:"password,omitempty"` // blank on edit keeps existing password
	Priority                  int      `json:"priority"`
	Enabled                   bool     `json:"enabled"`
	ImportLive                bool     `json:"import_live"`
	ImportVod                 bool     `json:"import_vod"`
	ImportSeries              bool     `json:"import_series"`
	CategoryMode              string   `json:"category_mode"`
	SelectedLiveCategories    []string `json:"selected_live_categories"`
	SelectedVodCategories     []string `json:"selected_vod_categories"`
	SelectedSeriesCategories  []string `json:"selected_series_categories"`
	StreamFormat              string   `json:"stream_format"`
	UserAgent                 string   `json:"user_agent"`
	HttpProxyIP               string   `json:"http_proxy.ip"`
	HttpProxyPort             string   `json:"http_proxy.port"`
	Buffer                    string   `json:"buffer"`
	MaxConnectionsOverride    int      `json:"max_connections_override"`
	RefreshIntervalMinutes    int      `json:"refresh_interval_minutes"`
	EPGRefreshIntervalMinutes int      `json:"epg_refresh_interval_minutes"`
	StrmExportEnabled         bool     `json:"strm_export_enabled"`
	StrmExportPath            string   `json:"strm_export_path"`
	Delete                    bool     `json:"delete,omitempty"`
}

// EpgReviewSuggestion represents a medium-confidence fuzzy EPG match waiting for user review.
type EpgReviewSuggestion struct {
	XEPGID               string  `json:"xepg_id"`
	ChannelName          string  `json:"channel_name"`
	ProviderName         string  `json:"provider_name"`
	GroupTitle           string  `json:"group_title"`
	CandidateXMLTVFile   string  `json:"candidate_xmltv_file"`
	CandidateXMLTVID     string  `json:"candidate_xmltv_id"`
	CandidateDisplayName string  `json:"candidate_display_name"`
	Confidence           float64 `json:"confidence"`
	Reason               string  `json:"reason"`
}

// EpgSuggestionAction is sent from the UI to approve/reject fuzzy EPG suggestions.
type EpgSuggestionAction struct {
	XEPGID  string   `json:"xepg_id,omitempty"`
	XEPGIDs []string `json:"xepg_ids,omitempty"`
	Action  string   `json:"action"` // "approve" | "reject" | "approve_all"
}

// WebhookConfig configures Discord or generic JSON alerts on provider health transitions.
type WebhookConfig struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"` // "discord" | "generic"
	URL     string   `json:"url"`
	Enabled bool     `json:"enabled"`
	Events  []string `json:"events"` // "expired", "expiring_soon", "connection_limit", "error", "recovered"
}
