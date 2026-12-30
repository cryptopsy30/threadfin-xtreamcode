package src

import (
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// InitMaintenance : Wartungsprozess initialisieren
func InitMaintenance() (err error) {

	rand.Seed(time.Now().Unix())
	System.TimeForAutoUpdate = fmt.Sprintf("0%d%d", randomTime(0, 2), randomTime(10, 59))

	go maintenance()
	StartXtreamHealthMonitor()

	return
}

// dueScheduledUpdates returns scheduled HHMM slots that match now and have not
// yet run today, updating lastFired so a sub-minute polling cadence never
// skips a scheduled minute or runs the same slot twice in one day.
func dueScheduledUpdates(now time.Time, schedules []string, lastFired map[string]string) []string {
	today := now.Format("2006-01-02")
	hhmm := now.Format("1504")
	var due []string
	for _, raw := range schedules {
		slot := strings.TrimSpace(raw)
		if slot == "" || slot != hhmm {
			continue
		}
		if lastFired[slot] == today {
			continue
		}
		lastFired[slot] = today
		due = append(due, slot)
	}
	return due
}

func maintenance() {
	lastFiredSchedule := make(map[string]string)
	var pendingSchedules []string
	lastAutoUpdateDay := ""

	for {

		var t = time.Now()
		pendingSchedules = append(pendingSchedules, dueScheduledUpdates(t, Settings.Update, lastFiredSchedule)...)

		// Aktualisierung der Playlist und XMLTV Dateien
		systemMutex.Lock()
		if System.ScanInProgress == 0 {
			systemMutex.Unlock()
			toRun := pendingSchedules
			pendingSchedules = nil
			for _, schedule := range toRun {

				showInfo("Update:" + schedule)

				// Backup erstellen
				err := ThreadfinAutoBackup()
				if err != nil {
					ShowError(err, 000)
				}

				// Playlist und XMLTV Dateien aktualisieren
				getProviderData("m3u", "")
				getProviderData("hdhr", "")
				SyncAllXtreamProviders(true, Settings.EpgSource == "XEPG")

				if Settings.EpgSource == "XEPG" {
					// Xtream-managed XMLTVs were already refreshed by SyncAllXtreamProviders above.
					getProviderDataWithOptions("xmltv", "", true)
				}

				// Datenbank für DVR erstellen
				err = buildDatabaseDVR()
				if err != nil {
					ShowError(err, 000)
				}

				systemMutex.Lock()
				if !Settings.CacheImages && System.ImageCachingInProgress == 0 {
					systemMutex.Unlock()
					removeChildItems(System.Folder.ImagesCache)
				} else {
					systemMutex.Unlock()
				}

				// XEPG Dateien erstellen
				buildXEPG(true)

			}

			// Per-provider custom refresh intervals for Xtream providers
			runDuePerProviderXtreamRefreshes(t)

			// Update Threadfin (Binary)
			today := t.Format("2006-01-02")
			systemMutex.Lock()
			if System.TimeForAutoUpdate == t.Format("1504") && lastAutoUpdateDay != today {
				lastAutoUpdateDay = today
				systemMutex.Unlock()
				BinaryUpdate()
			} else {
				systemMutex.Unlock()
			}

		} else {
			systemMutex.Unlock()
		}

		// Poll every 15s (with per-day deduplication) so slow updates or timer
		// jitter never drift past and skip a scheduled HHMM minute.
		time.Sleep(15 * time.Second)

	}
}

func randomTime(min, max int) int {
	rand.Seed(time.Now().Unix())
	return rand.Intn(max-min) + min
}
