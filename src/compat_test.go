package src

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackwardCompatibility_LegacyThreadfinConfig(t *testing.T) {
	tmp := initTestEnvironment(t)

	// Write a vanilla Threadfin settings.json without any Xtream fields
	legacySettings := `{
		"api": false,
		"authentication.api": false,
		"authentication.m3u": false,
		"authentication.pms": false,
		"authentication.web": false,
		"authentication.xml": false,
		"backup.keep": 10,
		"backup.path": "` + filepath.ToSlash(System.Folder.Backup) + `",
		"buffer": "-",
		"buffer.size.kb": 1024,
		"buffer.timeout": 500,
		"cache.images": false,
		"epgSource": "XEPG",
		"files": {
			"hdhr": {},
			"m3u": {},
			"xmltv": {}
		},
		"files.update": true,
		"filter": {},
		"language": "en",
		"log.entries.ram": 500,
		"mapping.first.channel": 1000,
		"port": "34400",
		"ssdp": false,
		"temp.path": "` + filepath.ToSlash(System.Folder.Temp) + `",
		"tuner": 2,
		"update": ["0000"],
		"user.agent": "Threadfin",
		"uuid": "2024-01-LEGACY-TEST",
		"version": "0.5.0"
	}`
	if err := os.WriteFile(filepath.Join(tmp, "settings.json"), []byte(legacySettings), 0644); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}

	loaded, err := loadSettings()
	if err != nil {
		t.Fatalf("loadSettings failed on legacy config: %v", err)
	}
	if loaded.UUID != "2024-01-LEGACY-TEST" || loaded.Tuner != 2 {
		t.Fatalf("legacy settings values corrupted: %+v", loaded)
	}
	if loaded.Files.Xtream == nil {
		t.Fatalf("expected Files.Xtream initialized to empty map")
	}
	if loaded.EpgFuzzyAutoThreshold != 0.90 || loaded.EpgFuzzyReviewThreshold != 0.70 || loaded.XtreamHealthIntervalMin != 10 {
		t.Fatalf("expected Xtream defaults populated on legacy config: auto=%v review=%v health=%v",
			loaded.EpgFuzzyAutoThreshold, loaded.EpgFuzzyReviewThreshold, loaded.XtreamHealthIntervalMin)
	}
}
