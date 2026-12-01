package src

import (
	"regexp"
	"strings"
	"sync"
)

var (
	redactMu      sync.RWMutex
	redactSecrets = make(map[string]struct{})

	// Matches password=... or pass=... query parameters in URLs
	querySecretRe = regexp.MustCompile(`(?i)([?&](?:password|pass|token|api_key)=)([^&\s"']+)`)
	// Matches http(s)://user:pass@host
	urlUserInfoRe = regexp.MustCompile(`(?i)(https?://[^/\s:@]+:)([^/\s@]+)(@)`)
	// Matches Xtream path formats: /(live|movie|series|timeshift)/<user>/<pass>/
	xtreamPathRe = regexp.MustCompile(`(?i)(/(?:live|movie|series|timeshift)/)([^/\s]+)/([^/\s]+)(/)`)
)

// RegisterRedactedSecret registers a secret string so RedactSecrets always masks it in logs.
func RegisterRedactedSecret(secret string) {
	secret = strings.TrimSpace(secret)
	if len(secret) < 3 {
		return
	}
	redactMu.Lock()
	redactSecrets[secret] = struct{}{}
	redactMu.Unlock()
}

// ClearRedactedSecrets clears registered secrets (primarily for tests).
func ClearRedactedSecrets() {
	redactMu.Lock()
	redactSecrets = make(map[string]struct{})
	redactMu.Unlock()
}

// RedactSecrets masks query-string passwords, URL basic-auth passwords, Xtream stream
// path credentials, and any explicitly registered secrets.
func RedactSecrets(s string) string {
	if s == "" {
		return s
	}

	out := querySecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	out = urlUserInfoRe.ReplaceAllString(out, "${1}[REDACTED]${3}")
	out = xtreamPathRe.ReplaceAllString(out, "${1}[REDACTED]/[REDACTED]${4}")

	redactMu.RLock()
	for secret := range redactSecrets {
		if strings.Contains(out, secret) {
			out = strings.ReplaceAll(out, secret, "[REDACTED]")
		}
	}
	redactMu.RUnlock()

	return out
}
