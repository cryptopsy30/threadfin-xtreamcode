package src

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXtreamVodSeriesAndStrmExport(t *testing.T) {
	tmp := initTestEnvironment(t)
	srv := newMockXtreamServer(t)
	defer srv.Close()

	strmDir := filepath.Join(tmp, "strm_out")
	saved, err := SaveXtreamProvider(XtreamSaveRequest{
		Name:                     "VodProvider",
		ServerURL:                srv.URL,
		Username:                 "demo",
		Password:                 "secretpass",
		ImportLive:               true,
		ImportVod:                true,
		ImportSeries:             true,
		CategoryMode:             "selected",
		SelectedLiveCategories:   []string{"10"},
		SelectedVodCategories:    []string{"100"},
		SelectedSeriesCategories: []string{"200"},
		StrmExportEnabled:        true,
		StrmExportPath:           strmDir,
	})
	if err != nil {
		t.Fatalf("SaveXtreamProvider: %v", err)
	}
	if saved.Stats.VodCount != 1 || saved.Stats.SeriesCount != 1 {
		t.Fatalf("expected 1 vod and 1 series, got vod=%d series=%d", saved.Stats.VodCount, saved.Stats.SeriesCount)
	}

	// Verify /m3u/vod.m3u and /m3u/series.m3u contain credential-free proxy URLs
	vodM3U := BuildVodM3U()
	if !strings.Contains(vodM3U, "The Matrix (1999)") || !strings.Contains(vodM3U, "/stream/xtream-vod/") || strings.Contains(vodM3U, "secretpass") {
		t.Fatalf("invalid vod.m3u: %s", vodM3U)
	}
	seriesM3U := BuildSeriesM3U()
	if !strings.Contains(seriesM3U, "Andor - S01E01") || !strings.Contains(seriesM3U, "/stream/xtream-series/") || strings.Contains(seriesM3U, "secretpass") {
		t.Fatalf("invalid series.m3u: %s", seriesM3U)
	}

	// Verify VOD & Series are excluded from Live TV threadfin.m3u
	liveM3U, _ := os.ReadFile(System.File.M3U)
	if strings.Contains(string(liveM3U), "The Matrix") || strings.Contains(string(liveM3U), "Andor") {
		t.Fatalf("VOD/Series leaked into Live TV threadfin.m3u!")
	}

	// Verify .strm files exported cleanly
	movieStrm := filepath.Join(strmDir, "Movies", "Action", "The Matrix (1999)", "The Matrix (1999).strm")
	epStrm := filepath.Join(strmDir, "Series", "Andor", "Season 01", "Andor - S01E01.strm")
	for _, p := range []string{movieStrm, epStrm} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected .strm file %s: %v", p, err)
		}
		if strings.Contains(string(data), "secretpass") {
			t.Fatalf("secret leaked in .strm file %s", p)
		}
	}
}
