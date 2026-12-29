package src

import (
	"compress/gzip"
	"encoding/xml"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"threadfin/src/internal/imgcache"
)

func TestDueScheduledUpdates_DeduplicatesWithinDayAndRepeatsNextDay(t *testing.T) {
	lastFired := make(map[string]string)
	schedules := []string{"0000", " 1200 "}

	// First tick at 00:00:05 fires "0000"
	t1 := time.Date(2026, 12, 29, 0, 0, 5, 0, time.Local)
	if got := dueScheduledUpdates(t1, schedules, lastFired); len(got) != 1 || got[0] != "0000" {
		t.Fatalf("expected [0000] on first tick, got %v", got)
	}

	// Second tick 15s later in the same minute must NOT re-fire "0000"
	t2 := time.Date(2026, 12, 29, 0, 0, 20, 0, time.Local)
	if got := dueScheduledUpdates(t2, schedules, lastFired); len(got) != 0 {
		t.Fatalf("expected no duplicate trigger within same minute, got %v", got)
	}

	// Trimmed "1200" fires at 12:00:45
	t3 := time.Date(2026, 12, 29, 12, 0, 45, 0, time.Local)
	if got := dueScheduledUpdates(t3, schedules, lastFired); len(got) != 1 || got[0] != "1200" {
		t.Fatalf("expected [1200] at noon, got %v", got)
	}

	// Next day at 00:00:10 fires "0000" again
	t4 := time.Date(2026, 12, 30, 0, 0, 10, 0, time.Local)
	if got := dueScheduledUpdates(t4, schedules, lastFired); len(got) != 1 || got[0] != "0000" {
		t.Fatalf("expected [0000] on next day, got %v", got)
	}
}

func TestCreateXMLTVFile_FlushesBeforeGzipCompression(t *testing.T) {
	initTestEnvironment(t)

	var imgErr error
	Data.Cache.Images, imgErr = imgcache.New(System.Folder.ImagesCache, "http://localhost:34400/images/", false)
	if imgErr != nil {
		t.Fatalf("imgcache.New: %v", imgErr)
	}

	xmltvPath := System.Folder.Data + "test_source.xml"
	rawXML := `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="ch1"><display-name>CA Canada TSN 1</display-name></channel>
  <programme channel="ch1" start="20261229120000 +0000" stop="20261229130000 +0000">
    <title lang="en">SportsCentre</title>
  </programme>
</tv>`
	if err := os.WriteFile(xmltvPath, []byte(rawXML), 0o644); err != nil {
		t.Fatalf("write source xmltv: %v", err)
	}

	Settings.Files.XMLTV = map[string]interface{}{
		"test_source": map[string]interface{}{
			"id.provider":           "test_source",
			"name":                  "Test Source",
			"type":                  "xmltv",
			"file." + System.AppName: "test_source.xml",
		},
	}
	Data.XMLTV.Files = []string{xmltvPath}
	Data.XEPG.Channels = map[string]interface{}{
		"x-ID.0": XEPGChannelStruct{
			XEPG:       "x-ID.0",
			XChannelID: "1000",
			XName:      "CA Canada TSN 1",
			XActive:    true,
			XmltvFile:  "test_source.xml",
			XMapping:   "ch1",
		},
	}

	if err := createXMLTVFile(); err != nil {
		t.Fatalf("createXMLTVFile failed: %v", err)
	}

	// Verify threadfin.xml.gz is complete, valid XML containing </tv> and the programme
	gzFile, err := os.Open(System.Compressed.GZxml)
	if err != nil {
		t.Fatalf("open threadfin.xml.gz: %v", err)
	}
	defer gzFile.Close()

	gzReader, err := gzip.NewReader(gzFile)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer gzReader.Close()

	decompressed, err := io.ReadAll(gzReader)
	if err != nil {
		t.Fatalf("read decompressed threadfin.xml.gz: %v", err)
	}
	if !strings.Contains(string(decompressed), "</tv>") {
		t.Fatalf("threadfin.xml.gz is truncated (missing </tv>): %q", string(decompressed))
	}

	var parsed XMLTV
	if err := xml.Unmarshal(decompressed, &parsed); err != nil {
		t.Fatalf("unmarshal decompressed threadfin.xml.gz failed: %v\ncontent:\n%s", err, string(decompressed))
	}
	if len(parsed.Channel) != 1 || len(parsed.Program) != 1 || parsed.Program[0].Title[0].Value != "SportsCentre" {
		t.Fatalf("unexpected parsed XMLTV from .gz: channels=%d programs=%d", len(parsed.Channel), len(parsed.Program))
	}
}
