package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// StreamCandidate represents one playable stream source in a failover chain.
type StreamCandidate struct {
	PlaylistID   string
	URL          string
	ProviderName string
	StreamID     int
}

// IsXtreamRefURI reports whether u is an internal credential-free xtream:// reference URI.
func IsXtreamRefURI(u string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(u)), "xtream://")
}

// ResolveXtreamStreamURL resolves an internal xtream:// reference URI into a real upstream URL
// using decrypted credentials in memory. Non-xtream URLs are returned unchanged.
func ResolveXtreamStreamURL(refURI string) (resolvedURL, userAgent, proxyURL, providerID string, err error) {
	refURI = strings.TrimSpace(refURI)
	if !IsXtreamRefURI(refURI) {
		ua := Settings.UserAgent
		if ua == "" {
			ua = "Threadfin"
		}
		return refURI, ua, "", "", nil
	}

	u, err := url.Parse(refURI)
	if err != nil {
		return "", "", "", "", fmt.Errorf("invalid xtream ref URI: %w", err)
	}
	providerID = u.Host
	p, ok := GetXtreamProvider(providerID)
	if !ok || p == nil {
		return "", "", "", providerID, fmt.Errorf("xtream provider %s not found", providerID)
	}
	client, err := BuildXtreamClientForProvider(p)
	if err != nil {
		return "", "", "", providerID, err
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", "", "", providerID, fmt.Errorf("malformed xtream ref path: %s", u.Path)
	}

	kind := strings.ToLower(parts[0])
	switch kind {
	case "live":
		streamPart := parts[1]
		sidStr, ext := splitIDAndExt(streamPart, p.StreamFormat)
		sid, convErr := strconv.Atoi(sidStr)
		if convErr != nil {
			return "", "", "", providerID, fmt.Errorf("invalid live stream ID %q", sidStr)
		}
		resolvedURL = client.BuildLiveStreamURL(sid, ext)

	case "movie", "vod":
		streamPart := parts[1]
		sidStr, ext := splitIDAndExt(streamPart, "mp4")
		sid, convErr := strconv.Atoi(sidStr)
		if convErr != nil {
			return "", "", "", providerID, fmt.Errorf("invalid vod stream ID %q", sidStr)
		}
		resolvedURL = client.BuildVodStreamURL(sid, ext)

	case "series":
		streamPart := parts[1]
		epID, ext := splitIDAndExt(streamPart, "mp4")
		resolvedURL = client.BuildSeriesEpisodeURL(epID, ext)

	case "timeshift":
		// xtream://<providerID>/timeshift/<duration>/<start>/<streamID>.<ext>
		if len(parts) < 4 {
			return "", "", "", providerID, fmt.Errorf("malformed xtream timeshift path: %s", u.Path)
		}
		duration := parts[1]
		start := parts[2]
		sidStr, ext := splitIDAndExt(parts[3], p.StreamFormat)
		sid, convErr := strconv.Atoi(sidStr)
		if convErr != nil {
			return "", "", "", providerID, fmt.Errorf("invalid timeshift stream ID %q", sidStr)
		}
		resolvedURL = client.BuildTimeshiftURL(sid, duration, start, ext)

	default:
		return "", "", "", providerID, fmt.Errorf("unsupported xtream stream kind %q", kind)
	}

	return resolvedURL, client.UserAgent, client.ProxyURL, providerID, nil
}

func splitIDAndExt(segment, defaultExt string) (id string, ext string) {
	idx := strings.LastIndex(segment, ".")
	if idx > 0 && idx < len(segment)-1 {
		return segment[:idx], segment[idx+1:]
	}
	return segment, defaultExt
}

// BuildStreamCandidates assembles the deduplicated ordered failover chain from a StreamInfo.
func BuildStreamCandidates(info StreamInfo) []StreamCandidate {
	candidates := make([]StreamCandidate, 0, 1+len(info.BackupStreams)+3)
	seen := make(map[string]struct{})
	add := func(pid, rawURL, pname string, sid int) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			return
		}
		key := pid + "|" + rawURL
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		candidates = append(candidates, StreamCandidate{
			PlaylistID:   pid,
			URL:          rawURL,
			ProviderName: pname,
			StreamID:     sid,
		})
	}

	add(info.PlaylistID, info.URL, "", 0)
	for _, b := range info.BackupStreams {
		add(b.PlaylistID, b.URL, b.ProviderName, b.StreamID)
	}
	if info.BackupChannel1 != nil {
		add(info.BackupChannel1.PlaylistID, info.BackupChannel1.URL, info.BackupChannel1.ProviderName, info.BackupChannel1.StreamID)
	}
	if info.BackupChannel2 != nil {
		add(info.BackupChannel2.PlaylistID, info.BackupChannel2.URL, info.BackupChannel2.ProviderName, info.BackupChannel2.StreamID)
	}
	if info.BackupChannel3 != nil {
		add(info.BackupChannel3.PlaylistID, info.BackupChannel3.URL, info.BackupChannel3.ProviderName, info.BackupChannel3.StreamID)
	}
	return candidates
}

// ProxyStreamWithFailover streams media to the HTTP client without exposing upstream credentials,
// automatically failing over across candidates on expired accounts, connection limits, startup errors,
// and mid-stream upstream drops.
func ProxyStreamWithFailover(w http.ResponseWriter, r *http.Request, candidates []StreamCandidate, channelName string) error {
	if len(candidates) == 0 {
		return errors.New("no stream candidates available")
	}

	headersWritten := false
	flusher, canFlush := w.(http.Flusher)
	var lastErr error

	for idx, cand := range candidates {
		// Client disconnected? Stop immediately.
		if r.Context().Err() != nil {
			return r.Context().Err()
		}

		// Check Xtream provider health and per-provider max_connections before dialing
		providerID := cand.PlaylistID
		if IsXtreamProviderID(providerID) {
			p, ok := GetXtreamProvider(providerID)
			if !ok || !IsXtreamProviderPlayable(p) {
				lastErr = fmt.Errorf("provider %s unavailable or expired", providerID)
				showInfo(fmt.Sprintf("Failover:Skipping unavailable provider %s for %s (attempt %d/%d)", providerID, channelName, idx+1, len(candidates)))
				continue
			}
			if !AcquireProviderConnection(providerID) {
				lastErr = fmt.Errorf("provider %s reached max_connections", p.Name)
				showInfo(fmt.Sprintf("Failover:Provider %s at connection limit for %s, trying backup (%d/%d)", p.Name, channelName, idx+1, len(candidates)))
				continue
			}
		}

		resolvedURL, userAgent, proxyURL, _, resErr := ResolveXtreamStreamURL(cand.URL)
		if resErr != nil {
			if IsXtreamProviderID(providerID) {
				ReleaseProviderConnection(providerID)
			}
			lastErr = resErr
			showInfo(fmt.Sprintf("Failover:Failed resolving candidate %d/%d for %s: %s", idx+1, len(candidates), channelName, RedactSecrets(resErr.Error())))
			continue
		}

		resp, dialErr := dialUpstreamStream(r.Context(), resolvedURL, userAgent, proxyURL, r.Header.Get("Range"))
		if dialErr != nil {
			if IsXtreamProviderID(providerID) {
				ReleaseProviderConnection(providerID)
			}
			lastErr = dialErr
			showInfo(fmt.Sprintf("Failover:Candidate %d/%d failed for %s (%s), trying next", idx+1, len(candidates), channelName, RedactSecrets(dialErr.Error())))
			continue
		}

		if idx > 0 {
			showInfo(fmt.Sprintf("Failover:Switched %s to backup stream %d/%d [%s]", channelName, idx+1, len(candidates), providerID))
		}

		if !headersWritten {
			ct := resp.Header.Get("Content-Type")
			if ct == "" {
				ct = "video/mp2t"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Cache-Control", "no-cache")
			if cl := resp.Header.Get("Content-Length"); cl != "" {
				w.Header().Set("Content-Length", cl)
			}
			if cr := resp.Header.Get("Content-Range"); cr != "" {
				w.Header().Set("Content-Range", cr)
			}
			if ar := resp.Header.Get("Accept-Ranges"); ar != "" {
				w.Header().Set("Accept-Ranges", ar)
			}
			w.WriteHeader(resp.StatusCode)
			headersWritten = true
		}

		buf := make([]byte, 32*1024)
		streamDropped := false
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				if _, writeErr := w.Write(buf[:n]); writeErr != nil {
					// Client closed connection
					resp.Body.Close()
					if IsXtreamProviderID(providerID) {
						ReleaseProviderConnection(providerID)
					}
					return nil
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if readErr != nil {
				if readErr != io.EOF && r.Context().Err() == nil {
					streamDropped = true
					lastErr = readErr
				} else if readErr == io.EOF && r.Context().Err() == nil && idx < len(candidates)-1 && isLiveStreamURI(cand.URL) {
					// Live stream unexpectedly terminated mid-stream; attempt failover to next backup!
					streamDropped = true
					lastErr = io.ErrUnexpectedEOF
				}
				break
			}
		}

		resp.Body.Close()
		if IsXtreamProviderID(providerID) {
			ReleaseProviderConnection(providerID)
		}

		if !streamDropped {
			return nil
		}
		showInfo(fmt.Sprintf("Failover:Upstream dropped mid-stream for %s on %s, attempting next backup", channelName, providerID))
	}

	if lastErr == nil {
		lastErr = errors.New("all stream candidates failed")
	}
	if !headersWritten {
		http.Error(w, "Stream unavailable", http.StatusBadGateway)
	}
	return lastErr
}

func isLiveStreamURI(u string) bool {
	lower := strings.ToLower(u)
	return strings.Contains(lower, "/live/") || (!strings.Contains(lower, "/movie/") && !strings.Contains(lower, "/series/") && !strings.Contains(lower, "/timeshift/"))
}

func dialUpstreamStream(ctx context.Context, upstreamURL, userAgent, proxyURL, rangeHeader string) (*http.Response, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 15 * time.Second
	if proxyURL != "" {
		if pu, err := url.Parse(proxyURL); err == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{
		Transport: transport,
		// No overall Timeout because live streams run indefinitely
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL, nil)
	if err != nil {
		return nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dial upstream: %s", RedactSecrets(err.Error()))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// XtreamTimeshiftHandler proxies catch-up playback requests cleanly without exposing credentials:
// GET /timeshift/xtream/<providerID>/<duration>/<start>/<streamID>.<ext>
func XtreamTimeshiftHandler(w http.ResponseWriter, r *http.Request) {
	if err := urlAuth(r, "m3u"); err != nil {
		httpStatusError(w, r, http.StatusForbidden)
		return
	}

	trimmed := strings.TrimPrefix(r.URL.Path, "/timeshift/xtream/")
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) < 4 {
		httpStatusError(w, r, http.StatusBadRequest)
		return
	}
	providerID := parts[0]
	duration := parts[1]
	start := parts[2]
	streamPart := parts[3]

	refURI := fmt.Sprintf("xtream://%s/timeshift/%s/%s/%s", providerID, duration, start, streamPart)
	cand := StreamCandidate{
		PlaylistID: providerID,
		URL:        refURI,
	}
	if err := ProxyStreamWithFailover(w, r, []StreamCandidate{cand}, "Catch-up "+streamPart); err != nil {
		ShowError(err, 0)
	}
}

// BuildCatchupM3UAttributes returns standard M3U catch-up attributes routed through Threadfin's proxy.
func BuildCatchupM3UAttributes(ch XEPGChannelStruct) string {
	if ch.XtreamProviderID == "" || ch.XtreamTVArchive != 1 || ch.XtreamStreamID <= 0 {
		return ""
	}
	days := ch.XtreamTVArchiveDuration
	if days <= 0 {
		days = 3
	}
	ext := "ts"
	if p, ok := GetXtreamProvider(ch.XtreamProviderID); ok && p != nil && p.StreamFormat != "" {
		ext = p.StreamFormat
	}
	proto := System.ServerProtocol.M3U
	domain := System.Domain
	if Settings.ForceHttps && Settings.HttpsThreadfinDomain != "" {
		proto = "https"
		domain = Settings.HttpsThreadfinDomain
	}
	catchupSource := fmt.Sprintf("%s://%s/timeshift/xtream/%s/${duration}/${start}/%d.%s",
		proto, domain, ch.XtreamProviderID, ch.XtreamStreamID, ext)

	return fmt.Sprintf(` catchup="xc" catchup-days="%d" catchup-source="%s"`, days, catchupSource)
}
