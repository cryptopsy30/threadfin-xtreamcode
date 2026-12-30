package src

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	monitorStartOnce       sync.Once
	monitorMu              sync.Mutex
	lastAlertedState       = make(map[string]string)
	lastFailedPlaylistSync = make(map[string]time.Time)
	lastFailedEPGSync      = make(map[string]time.Time)
)

const (
	defaultXtreamEPGRefreshInterval = 6 * time.Hour
	xtreamRefreshFailureBackoff     = 10 * time.Minute
)

// ResetXtreamRefreshBackoff clears per-provider failure backoff timers (used by tests).
func ResetXtreamRefreshBackoff() {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	lastFailedPlaylistSync = make(map[string]time.Time)
	lastFailedEPGSync = make(map[string]time.Time)
}

func recordXtreamRefreshFailure(providerID string, playlistFailed, epgFailed bool, now time.Time) {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	if playlistFailed {
		lastFailedPlaylistSync[providerID] = now
	}
	if epgFailed {
		lastFailedEPGSync[providerID] = now
	}
}

func clearXtreamPlaylistBackoff(providerID string) {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	delete(lastFailedPlaylistSync, providerID)
}

func clearXtreamEPGBackoff(providerID string) {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	delete(lastFailedEPGSync, providerID)
}

func clearXtreamProviderBackoff(providerID string) {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	delete(lastFailedPlaylistSync, providerID)
	delete(lastFailedEPGSync, providerID)
}

func isXtreamPlaylistInBackoff(providerID string, now time.Time) bool {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	if t, ok := lastFailedPlaylistSync[providerID]; ok && now.Sub(t) < xtreamRefreshFailureBackoff {
		return true
	}
	return false
}

func isXtreamEPGInBackoff(providerID string, now time.Time) bool {
	monitorMu.Lock()
	defer monitorMu.Unlock()
	if t, ok := lastFailedEPGSync[providerID]; ok && now.Sub(t) < xtreamRefreshFailureBackoff {
		return true
	}
	return false
}

func effectiveXtreamEPGRefreshInterval(p *XtreamProviderConfig) time.Duration {
	if p == nil || !p.Enabled || !p.ImportLive {
		return 0
	}
	if p.EPGRefreshIntervalMinutes > 0 {
		return time.Duration(p.EPGRefreshIntervalMinutes) * time.Minute
	}
	return defaultXtreamEPGRefreshInterval
}

// StartXtreamHealthMonitor launches the periodic background provider health check loop once.
func StartXtreamHealthMonitor() {
	monitorStartOnce.Do(func() {
		go func() {
			// Initial delay so startup finishes cleanly
			time.Sleep(15 * time.Second)
			for {
				intervalMin := Settings.XtreamHealthIntervalMin
				if intervalMin <= 0 {
					intervalMin = 10
				}
				if len(Settings.Files.Xtream) > 0 {
					CheckAllXtreamProvidersHealth()
				}
				time.Sleep(time.Duration(intervalMin) * time.Minute)
			}
		}()
	})
}

// CheckAllXtreamProvidersHealth runs a lightweight player_api.php check on all enabled Xtream providers.
func CheckAllXtreamProvidersHealth() {
	ids := sortedXtreamProviderIDs()
	changed := false
	for _, id := range ids {
		p := Settings.Files.Xtream[id]
		if p == nil || !p.Enabled {
			continue
		}
		if CheckXtreamProviderHealth(id) {
			changed = true
		}
	}
	if changed {
		_ = saveSettings(Settings)
	}
}

// CheckXtreamProviderHealth checks one Xtream provider and fires deduplicated notifications/webhooks on transitions.
func CheckXtreamProviderHealth(providerID string) bool {
	p, ok := Settings.Files.Xtream[providerID]
	if !ok || p == nil || !p.Enabled {
		return false
	}

	prevState := p.AccountStatus.HealthState
	client, err := BuildXtreamClientForProvider(p)
	var snap XtreamAccountSnapshot
	if err != nil {
		snap = EvaluateXtreamAccountSnapshot(nil, err)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		auth, authErr := client.Authenticate(ctx)
		cancel()
		snap = EvaluateXtreamAccountSnapshot(auth, authErr)
	}

	// Factor in local proxied active connections if higher than server-reported count
	localCons := GetProviderActiveConnections(providerID)
	if localCons > snap.ActiveCons {
		snap.ActiveCons = localCons
	}
	effMax := EffectiveXtreamMaxConnections(p)
	if snap.HealthState == "active" && effMax > 0 && snap.ActiveCons >= effMax {
		snap.HealthState = "connection_limit"
	}

	p.AccountStatus = snap
	p.LastHealthCheck = time.Now().Format("2006-01-02 15:04:05")

	// Deduplicated alert transitions
	monitorMu.Lock()
	prevAlerted := lastAlertedState[providerID]
	newState := snap.HealthState
	shouldNotify := false
	eventType := ""

	if newState != prevAlerted {
		switch newState {
		case "expired", "disabled", "error", "connection_limit", "expiring_soon":
			shouldNotify = true
			eventType = newState
			lastAlertedState[providerID] = newState
		case "active":
			if prevAlerted != "" && prevAlerted != "active" && prevAlerted != "unknown" {
				shouldNotify = true
				eventType = "recovered"
			}
			lastAlertedState[providerID] = "active"
		}
	}
	monitorMu.Unlock()

	if shouldNotify {
		msg := formatHealthTransitionMessage(p.Name, eventType, snap)
		notifType := "warning"
		if eventType == "expired" || eventType == "disabled" || eventType == "error" {
			notifType = "error"
		} else if eventType == "recovered" {
			notifType = "info"
		}
		showInfo(fmt.Sprintf("Xtream Monitor:[%s] %s", strings.ToUpper(eventType), msg))
		_ = addNotification(Notification{
			Headline: fmt.Sprintf("Xtream Provider: %s", p.Name),
			Message:  msg,
			Type:     notifType,
		})
		DispatchXtreamWebhooks(eventType, p.Name, msg, snap)
	}

	return prevState != newState || true
}

func formatHealthTransitionMessage(name, eventType string, snap XtreamAccountSnapshot) string {
	switch eventType {
	case "expired":
		return fmt.Sprintf("Provider '%s' account has EXPIRED (status: %s).", name, snap.Status)
	case "disabled":
		return fmt.Sprintf("Provider '%s' account is DISABLED/BANNED (status: %s).", name, snap.Status)
	case "expiring_soon":
		daysLeft := 0
		if snap.ExpDate > 0 {
			daysLeft = int(time.Until(time.Unix(snap.ExpDate, 0)).Hours() / 24)
			if daysLeft < 0 {
				daysLeft = 0
			}
		}
		return fmt.Sprintf("Provider '%s' expires in %d day(s).", name, daysLeft)
	case "connection_limit":
		return fmt.Sprintf("Provider '%s' reached connection limit (%d / %d active).", name, snap.ActiveCons, snap.MaxConnections)
	case "error":
		return fmt.Sprintf("Provider '%s' health check failed: %s", name, snap.LastError)
	case "recovered":
		return fmt.Sprintf("Provider '%s' recovered and is Active (%d / %d connections).", name, snap.ActiveCons, snap.MaxConnections)
	default:
		return fmt.Sprintf("Provider '%s' health state changed to %s.", name, eventType)
	}
}

// DispatchXtreamWebhooks sends alert payloads to all enabled webhooks subscribed to eventType.
func DispatchXtreamWebhooks(eventType, providerName, message string, snap XtreamAccountSnapshot) {
	if len(Settings.Webhooks) == 0 {
		return
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, wh := range Settings.Webhooks {
		if !wh.Enabled || strings.TrimSpace(wh.URL) == "" {
			continue
		}
		if !webhookAcceptsEvent(wh.Events, eventType) {
			continue
		}

		var payload []byte
		var err error
		if strings.EqualFold(wh.Type, "discord") {
			color := 0xF59E0B // amber
			switch eventType {
			case "expired", "disabled", "error":
				color = 0xEF4444 // red
			case "recovered":
				color = 0x10B981 // green
			}
			discordBody := map[string]interface{}{
				"embeds": []map[string]interface{}{
					{
						"title":       fmt.Sprintf("Threadfin Xtream Alert — %s", providerName),
						"description": message,
						"color":       color,
						"fields": []map[string]interface{}{
							{"name": "Event", "value": eventType, "inline": true},
							{"name": "Connections", "value": fmt.Sprintf("%d / %d", snap.ActiveCons, snap.MaxConnections), "inline": true},
						},
						"timestamp": time.Now().UTC().Format(time.RFC3339),
					},
				},
			}
			payload, err = json.Marshal(discordBody)
		} else {
			genericBody := map[string]interface{}{
				"source":         "threadfin-xtream",
				"event":          eventType,
				"provider":       providerName,
				"message":        message,
				"account_status": snap,
				"timestamp":      time.Now().UTC().Format(time.RFC3339),
			}
			payload, err = json.Marshal(genericBody)
		}
		if err != nil {
			continue
		}

		req, reqErr := http.NewRequest(http.MethodPost, wh.URL, bytes.NewReader(payload))
		if reqErr != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := client.Do(req)
		if doErr != nil {
			showInfo(fmt.Sprintf("Xtream Webhook:Delivery failed for %s: %s", wh.Name, RedactSecrets(doErr.Error())))
			continue
		}
		resp.Body.Close()
	}
}

func webhookAcceptsEvent(events []string, eventType string) bool {
	if len(events) == 0 {
		return true
	}
	for _, e := range events {
		if strings.EqualFold(strings.TrimSpace(e), eventType) || e == "*" {
			return true
		}
	}
	return false
}

// ResetMonitorAlertState clears deduplicated alert state (for tests).
func ResetMonitorAlertState() {
	monitorMu.Lock()
	lastAlertedState = make(map[string]string)
	monitorMu.Unlock()
}

// XtreamHealthProviderSummary is the sanitized JSON entry returned by GET /api/xtream/health.
type XtreamHealthProviderSummary struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	Enabled          bool                  `json:"enabled"`
	Priority         int                   `json:"priority"`
	AccountStatus    XtreamAccountSnapshot `json:"account_status"`
	LocalActiveCons  int                   `json:"local_active_cons"`
	EffectiveMaxCons int                   `json:"effective_max_cons"`
	LiveCount        int                   `json:"live_count"`
	VodCount         int                   `json:"vod_count"`
	SeriesCount      int                   `json:"series_count"`
	LastUpdate       string                `json:"last_update"`
	LastEPGUpdate    string                `json:"last_epg_update"`
	LastHealthCheck  string                `json:"last_health_check"`
}

// XtreamHealthHandler serves GET /api/xtream/health with sanitized provider health metrics.
func XtreamHealthHandler(w http.ResponseWriter, r *http.Request) {
	if Settings.AuthenticationAPI {
		if _, err := basicAuth(r, "authentication.api"); err != nil {
			httpStatusError(w, r, http.StatusForbidden)
			return
		}
	}

	summaries := make([]XtreamHealthProviderSummary, 0, len(Settings.Files.Xtream))
	overallHealthy := true
	for _, id := range sortedXtreamProviderIDs() {
		p := Settings.Files.Xtream[id]
		if p == nil {
			continue
		}
		if p.Enabled && (p.AccountStatus.HealthState == "expired" || p.AccountStatus.HealthState == "disabled" || p.AccountStatus.HealthState == "error") {
			overallHealthy = false
		}
		summaries = append(summaries, XtreamHealthProviderSummary{
			ID:               p.ID,
			Name:             p.Name,
			Enabled:          p.Enabled,
			Priority:         p.Priority,
			AccountStatus:    p.AccountStatus,
			LocalActiveCons:  GetProviderActiveConnections(p.ID),
			EffectiveMaxCons: EffectiveXtreamMaxConnections(p),
			LiveCount:        p.Stats.LiveCount,
			VodCount:         p.Stats.VodCount,
			SeriesCount:      p.Stats.SeriesCount,
			LastUpdate:       p.LastUpdate,
			LastEPGUpdate:    p.LastEPGUpdate,
			LastHealthCheck:  p.LastHealthCheck,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    overallHealthy,
		"providers": summaries,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

// runDuePerProviderXtreamRefreshes checks providers with custom (or default 6h) refresh intervals
// and syncs any that are due, applying failure backoff so failing upstreams never trigger 15s storms.
func runDuePerProviderXtreamRefreshes(now time.Time) {
	if len(Settings.Files.Xtream) == 0 {
		return
	}
	systemMutex.Lock()
	busy := System.ScanInProgress != 0
	systemMutex.Unlock()
	if busy {
		return
	}

	anyUpdated := false
	for _, id := range sortedXtreamProviderIDs() {
		p := Settings.Files.Xtream[id]
		if p == nil || !p.Enabled {
			continue
		}
		needPlaylist := false
		needEPG := false

		if p.RefreshIntervalMinutes > 0 && !isXtreamPlaylistInBackoff(id, now) {
			if lastT, err := time.ParseInLocation("2006-01-02 15:04:05", p.LastUpdate, time.Local); err != nil || now.Sub(lastT) >= time.Duration(p.RefreshIntervalMinutes)*time.Minute {
				needPlaylist = true
			}
		}
		if epgInterval := effectiveXtreamEPGRefreshInterval(p); epgInterval > 0 && Settings.EpgSource == "XEPG" && !isXtreamEPGInBackoff(id, now) {
			if lastT, err := time.ParseInLocation("2006-01-02 15:04:05", p.LastEPGUpdate, time.Local); err != nil || now.Sub(lastT) >= epgInterval {
				needEPG = true
			}
		}

		if needPlaylist || needEPG {
			showInfo(fmt.Sprintf("Xtream Schedule:Refreshing %s (playlist=%t, epg=%t)", p.Name, needPlaylist, needEPG))
			outcome, err := syncXtreamProviderAt(id, needPlaylist, needEPG, now)
			if err != nil {
				ShowError(err, 0)
			}
			if needPlaylist && !outcome.PlaylistUpdated {
				recordXtreamRefreshFailure(id, true, false, now)
			}
			if needEPG && !outcome.EPGUpdated {
				recordXtreamRefreshFailure(id, false, true, now)
			}
			if outcome.PlaylistUpdated || outcome.EPGUpdated {
				anyUpdated = true
			}
		}
	}

	if anyUpdated {
		if err := buildDatabaseDVR(); err == nil {
			buildXEPG(true)
		}
	}
}
