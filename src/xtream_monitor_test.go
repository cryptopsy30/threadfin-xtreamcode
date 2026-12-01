package src

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestXtreamHealthMonitor_TransitionsWebhooksAndAPI(t *testing.T) {
	initTestEnvironment(t)
	ResetMonitorAlertState()
	defer ResetMonitorAlertState()

	var currentStatus atomic.Value
	currentStatus.Store("Expired")

	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := currentStatus.Load().(string)
		_, _ = w.Write([]byte(`{"user_info":{"username":"u","status":"` + st + `","auth":1,"exp_date":"1893456000","active_cons":"0","max_connections":"2"}}`))
	}))
	defer panel.Close()

	var webhookCalls int32
	var lastPayload string
	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&webhookCalls, 1)
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		lastPayload = string(buf[:n])
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhookSrv.Close()

	encPass, _ := EncryptSecret("monsecret")
	Settings.Files.Xtream["XC_MON"] = &XtreamProviderConfig{
		ID:          "XC_MON",
		Name:        "MonitorTest",
		ServerURL:   panel.URL,
		Username:    "u",
		PasswordEnc: encPass,
		Enabled:     true,
		Priority:    1,
	}
	Settings.Webhooks = []WebhookConfig{
		{
			ID:      "wh1",
			Name:    "Discord Alerts",
			Type:    "discord",
			URL:     webhookSrv.URL,
			Enabled: true,
			Events:  []string{"expired", "recovered"},
		},
	}

	// 1. First check -> detects expired and fires Discord webhook once
	CheckXtreamProviderHealth("XC_MON")
	if Settings.Files.Xtream["XC_MON"].AccountStatus.HealthState != "expired" {
		t.Fatalf("expected expired state, got %+v", Settings.Files.Xtream["XC_MON"].AccountStatus)
	}
	if atomic.LoadInt32(&webhookCalls) != 1 || !strings.Contains(lastPayload, "EXPIRED") {
		t.Fatalf("expected 1 webhook call with EXPIRED, got calls=%d payload=%s", webhookCalls, lastPayload)
	}

	// 2. Repeated check while still expired -> deduplicated, NO second webhook
	CheckXtreamProviderHealth("XC_MON")
	if atomic.LoadInt32(&webhookCalls) != 1 {
		t.Fatalf("expected deduplicated alerts (still 1 call), got %d", webhookCalls)
	}

	// 3. Recovery -> transitions to active and fires "recovered" webhook
	currentStatus.Store("Active")
	CheckXtreamProviderHealth("XC_MON")
	if Settings.Files.Xtream["XC_MON"].AccountStatus.HealthState != "active" {
		t.Fatalf("expected active state after recovery")
	}
	if atomic.LoadInt32(&webhookCalls) != 2 || !strings.Contains(lastPayload, "recovered") {
		t.Fatalf("expected recovery webhook, got calls=%d payload=%s", webhookCalls, lastPayload)
	}

	// 4. GET /api/xtream/health returns sanitized JSON with zero credentials
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/xtream/health", nil)
	XtreamHealthHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "monsecret") || strings.Contains(rec.Body.String(), "enc:v1:") {
		t.Fatalf("health API leaked secrets: %s", rec.Body.String())
	}
	var healthResp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &healthResp); err != nil || healthResp["status"] != true {
		t.Fatalf("unexpected health response: %s", rec.Body.String())
	}
}
