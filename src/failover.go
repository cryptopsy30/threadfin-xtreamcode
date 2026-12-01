package src

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	providerConnMu     sync.Mutex
	providerActiveCons = make(map[string]int)
)

// AcquireProviderConnection reserves one concurrent stream slot for providerID.
// Returns false if the provider has reached its EffectiveXtreamMaxConnections limit.
func AcquireProviderConnection(providerID string) bool {
	p, ok := GetXtreamProvider(providerID)
	if !ok || p == nil {
		return true
	}
	limit := EffectiveXtreamMaxConnections(p)

	providerConnMu.Lock()
	defer providerConnMu.Unlock()
	if providerActiveCons[providerID] >= limit {
		return false
	}
	providerActiveCons[providerID]++
	return true
}

// ReleaseProviderConnection releases one concurrent stream slot for providerID.
func ReleaseProviderConnection(providerID string) {
	providerConnMu.Lock()
	defer providerConnMu.Unlock()
	if providerActiveCons[providerID] > 0 {
		providerActiveCons[providerID]--
	}
}

// GetProviderActiveConnections returns the number of currently active proxied connections for providerID.
func GetProviderActiveConnections(providerID string) int {
	providerConnMu.Lock()
	defer providerConnMu.Unlock()
	return providerActiveCons[providerID]
}

// ResetProviderConnections clears the connection tracker (primarily for tests).
func ResetProviderConnections() {
	providerConnMu.Lock()
	defer providerConnMu.Unlock()
	providerActiveCons = make(map[string]int)
}

func providerPriorityForPlaylist(playlistID string) int {
	if IsXtreamProviderID(playlistID) {
		if p, ok := Settings.Files.Xtream[playlistID]; ok && p != nil {
			if p.Priority > 0 {
				return p.Priority
			}
			return 100
		}
	}
	return 500
}

// AutoGroupMultiProviderFailover deduplicates active channels across multiple providers that resolve
// to the same EPG channel (or normalized channel name), electing the highest-priority provider as
// primary and attaching the other providers' streams as ordered BackupStreams.
func AutoGroupMultiProviderFailover() {
	if len(Data.XEPG.Channels) < 2 {
		return
	}

	type chanRecord struct {
		xepgID   string
		ch       XEPGChannelStruct
		priority int
	}

	// First reset previously auto-linked backup visibility for non-locked channels so re-runs stay clean
	records := make([]chanRecord, 0, len(Data.XEPG.Channels))
	for xepgID, raw := range Data.XEPG.Channels {
		var ch XEPGChannelStruct
		if err := json.Unmarshal([]byte(mapToJSON(raw)), &ch); err != nil {
			continue
		}
		if ch.IsBackupChannel && !ch.BackupStreamsLocked {
			ch.IsBackupChannel = false
			ch.XHideChannel = false
			Data.XEPG.Channels[xepgID] = ch
		}
		if !ch.XActive {
			continue
		}
		records = append(records, chanRecord{
			xepgID:   xepgID,
			ch:       ch,
			priority: providerPriorityForPlaylist(ch.FileM3UID),
		})
	}

	// Group channels by logical identity:
	// 1. Resolved XMLTV channel (XmltvFile + XMapping) when mapped to real XMLTV
	// 2. Normalized channel name + region + timeshift when unmapped
	groups := make(map[string][]chanRecord)
	for _, rec := range records {
		key := failoverGroupKey(rec.ch)
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], rec)
	}

	linkedGroups := 0
	for _, grp := range groups {
		if len(grp) < 2 {
			continue
		}

		// Ensure at least 2 distinct providers are represented in this group
		distinctProviders := make(map[string]struct{}, len(grp))
		for _, rec := range grp {
			distinctProviders[rec.ch.FileM3UID] = struct{}{}
		}
		if len(distinctProviders) < 2 {
			continue
		}

		// Sort by provider priority (ascending), then playable health, then xepgID for determinism
		sort.Slice(grp, func(i, j int) bool {
			if grp[i].priority != grp[j].priority {
				return grp[i].priority < grp[j].priority
			}
			iPlayable := !IsXtreamProviderID(grp[i].ch.FileM3UID) || IsXtreamProviderPlayable(Settings.Files.Xtream[grp[i].ch.FileM3UID])
			jPlayable := !IsXtreamProviderID(grp[j].ch.FileM3UID) || IsXtreamProviderPlayable(Settings.Files.Xtream[grp[j].ch.FileM3UID])
			if iPlayable != jPlayable {
				return iPlayable
			}
			return grp[i].xepgID < grp[j].xepgID
		})

		primary := grp[0]
		if primary.ch.BackupStreamsLocked {
			// Respect manual user failover edits
			continue
		}

		backups := make([]BackupStream, 0, len(grp)-1)
		usedProviders := map[string]struct{}{primary.ch.FileM3UID: {}}

		for _, sec := range grp[1:] {
			// Attach one best backup stream per distinct secondary provider
			if _, seenProv := usedProviders[sec.ch.FileM3UID]; seenProv {
				continue
			}
			usedProviders[sec.ch.FileM3UID] = struct{}{}

			backups = append(backups, BackupStream{
				PlaylistID:   sec.ch.FileM3UID,
				URL:          sec.ch.URL,
				ProviderName: sec.ch.FileM3UName,
				StreamID:     sec.ch.XtreamStreamID,
			})

			// Hide secondary duplicate from public M3U/HDHR lineup while keeping it tracked in xepg.json
			sec.ch.IsBackupChannel = true
			sec.ch.XHideChannel = true
			Data.XEPG.Channels[sec.xepgID] = sec.ch
		}

		if len(backups) == 0 {
			continue
		}

		primary.ch.BackupStreams = backups
		primary.ch.BackupChannel1 = nil
		primary.ch.BackupChannel2 = nil
		primary.ch.BackupChannel3 = nil
		if len(backups) >= 1 {
			b := backups[0]
			primary.ch.BackupChannel1 = &b
		}
		if len(backups) >= 2 {
			b := backups[1]
			primary.ch.BackupChannel2 = &b
		}
		if len(backups) >= 3 {
			b := backups[2]
			primary.ch.BackupChannel3 = &b
		}
		primary.ch.IsBackupChannel = false
		Data.XEPG.Channels[primary.xepgID] = primary.ch
		linkedGroups++
	}

	if linkedGroups > 0 {
		showInfo(fmt.Sprintf("Failover:Auto-grouped %d multi-provider failover channel(s)", linkedGroups))
	}
}

func failoverGroupKey(ch XEPGChannelStruct) string {
	// If mapped to a real XMLTV channel, group by the exact EPG channel identity (normalized across files by channel ID)
	if ch.XmltvFile != "" && ch.XmltvFile != "-" && ch.XmltvFile != "Threadfin Dummy" && ch.XMapping != "" && ch.XMapping != "-" {
		return "epg:" + strings.ToLower(strings.TrimSpace(ch.XMapping))
	}
	// If Xtream epg_channel_id is populated, group by that
	if strings.TrimSpace(ch.XtreamEPGChannelID) != "" {
		return "epg:" + strings.ToLower(strings.TrimSpace(ch.XtreamEPGChannelID))
	}
	// Otherwise group by normalized channel name + region + timeshift
	norm := NormalizeChannelName(ch.Name)
	if norm.BaseName == "" {
		return ""
	}
	return fmt.Sprintf("name:%s|%s|%s", norm.BaseName, norm.Region, norm.Timeshift)
}
