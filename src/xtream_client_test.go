package src

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newMockXtreamServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("username") != "demo" || q.Get("password") != "secretpass" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"user_info":{"auth":0}}`))
			return
		}

		if r.URL.Path == "/xmltv.php" {
			xmlPayload := `<?xml version="1.0" encoding="UTF-8"?><tv><channel id="tva.ca"><display-name>TVA</display-name></channel></tv>`
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			_, _ = gz.Write([]byte(xmlPayload))
			_ = gz.Close()
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write(buf.Bytes())
			return
		}

		switch q.Get("action") {
		case "":
			_, _ = w.Write([]byte(`{
				"user_info": {
					"username": "demo",
					"status": "Active",
					"auth": 1,
					"exp_date": "1893456000",
					"is_trial": "0",
					"active_cons": "1",
					"max_connections": "3",
					"allowed_output_formats": ["m3u8", "ts"]
				},
				"server_info": {
					"url": "mock.local",
					"port": "8080",
					"server_protocol": "http"
				}
			}`))
		case "get_live_categories":
			_, _ = w.Write([]byte(`[{"category_id":"10","category_name":"CA | General","parent_id":0},{"category_id":20,"category_name":"US | Sports","parent_id":"0"}]`))
		case "get_live_streams":
			if q.Get("category_id") == "10" {
				_, _ = w.Write([]byte(`[{"num":1,"name":"CA | TVA HD","stream_type":"live","stream_id":470481,"stream_icon":"http://img/tva.png","epg_channel_id":"tva.ca","category_id":"10","tv_archive":1,"tv_archive_duration":"7"}]`))
			} else {
				_, _ = w.Write([]byte(`[{"num":1,"name":"CA | TVA HD","stream_type":"live","stream_id":470481,"stream_icon":"http://img/tva.png","epg_channel_id":"tva.ca","category_id":"10","tv_archive":1,"tv_archive_duration":"7"},{"num":2,"name":"US | ESPN FHD","stream_type":"live","stream_id":500,"epg_channel_id":"espn.us","category_id":"20","tv_archive":0,"tv_archive_duration":0}]`))
			}
		case "get_vod_categories":
			_, _ = w.Write([]byte(`[{"category_id":"100","category_name":"Action"}]`))
		case "get_vod_streams":
			_, _ = w.Write([]byte(`[{"num":1,"name":"The Matrix (1999)","stream_id":9001,"category_id":"100","container_extension":"mkv"}]`))
		case "get_series_categories":
			_, _ = w.Write([]byte(`[{"category_id":"200","category_name":"Sci-Fi"}]`))
		case "get_series":
			_, _ = w.Write([]byte(`[{"num":1,"name":"Andor","series_id":301,"category_id":"200"}]`))
		case "get_series_info":
			_, _ = w.Write([]byte(`{"episodes":{"1":[{"id":"8001","episode_num":1,"title":"Kassa","container_extension":"mp4","season":1}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestNormalizeXtreamServerURL(t *testing.T) {
	u, err := NormalizeXtreamServerURL("iptv.example.com:8080/player_api.php?username=a")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if u != "http://iptv.example.com:8080" {
		t.Fatalf("got %q want %q", u, "http://iptv.example.com:8080")
	}
}

func TestParseXtreamURL_PlaylistLink(t *testing.T) {
	parsed, err := ParseXtreamURL("http://domains.com/playlist/user/pass/m3u_plus?output=hls")
	if err != nil {
		t.Fatalf("ParseXtreamURL unexpected err: %v", err)
	}
	if parsed.ServerURL != "http://domains.com" {
		t.Fatalf("ServerURL = %q, want %q", parsed.ServerURL, "http://domains.com")
	}
	if parsed.Username != "user" {
		t.Fatalf("Username = %q, want %q", parsed.Username, "user")
	}
	if parsed.Password != "pass" {
		t.Fatalf("Password = %q, want %q", parsed.Password, "pass")
	}
	if parsed.StreamFormat != "m3u8" {
		t.Fatalf("StreamFormat = %q, want %q", parsed.StreamFormat, "m3u8")
	}
	if parsed.SuggestedName != "domains.com" {
		t.Fatalf("SuggestedName = %q, want %q", parsed.SuggestedName, "domains.com")
	}
}

func TestParseXtreamURL_Variants(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		wantServer string
		wantUser   string
		wantPass   string
		wantFormat string
		wantName   string
	}{
		{
			name:       "classic get.php with query params and mpegts",
			input:      "https://iptv.domains.com:8443/get.php?username=alice&password=p%40ss%21&type=m3u_plus&output=mpegts",
			wantServer: "https://iptv.domains.com:8443",
			wantUser:   "alice",
			wantPass:   "p@ss!",
			wantFormat: "ts",
			wantName:   "iptv.domains.com",
		},
		{
			name:       "live stream link with .m3u8 extension",
			input:      "http://line.provider.net:8080/live/myuser/mypass/470481.m3u8",
			wantServer: "http://line.provider.net:8080",
			wantUser:   "myuser",
			wantPass:   "mypass",
			wantFormat: "m3u8",
			wantName:   "line.provider.net",
		},
		{
			name:       "panel subpath with URL-encoded credentials",
			input:      "http://domains.com/panel/playlist/user%40mail.com/pa%2Fss/m3u_plus?output=ts",
			wantServer: "http://domains.com/panel",
			wantUser:   "user@mail.com",
			wantPass:   "pa/ss",
			wantFormat: "ts",
			wantName:   "domains.com",
		},
		{
			name:       "basic auth credentials",
			input:      "http://bob:sec%3Aret@tv.example.org:2095",
			wantServer: "http://tv.example.org:2095",
			wantUser:   "bob",
			wantPass:   "sec:ret",
			wantFormat: "",
			wantName:   "tv.example.org",
		},
		{
			name:       "quoted link from email or chat",
			input:      `"http://domains.com/playlist/user/pass/m3u_plus?output=hls"`,
			wantServer: "http://domains.com",
			wantUser:   "user",
			wantPass:   "pass",
			wantFormat: "m3u8",
			wantName:   "domains.com",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseXtreamURL(tc.input)
			if err != nil {
				t.Fatalf("ParseXtreamURL(%q) error: %v", tc.input, err)
			}
			if got.ServerURL != tc.wantServer || got.Username != tc.wantUser || got.Password != tc.wantPass || got.StreamFormat != tc.wantFormat || got.SuggestedName != tc.wantName {
				t.Fatalf("ParseXtreamURL(%q) = %+v, want server=%q user=%q pass=%q fmt=%q name=%q",
					tc.input, got, tc.wantServer, tc.wantUser, tc.wantPass, tc.wantFormat, tc.wantName)
			}
		})
	}
}

func TestXtreamClient_AllEndpoints(t *testing.T) {
	srv := newMockXtreamServer(t)
	defer srv.Close()

	client, err := NewXtreamClient(srv.URL, "demo", "secretpass", "CustomUA/1.0", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewXtreamClient: %v", err)
	}

	ctx := context.Background()
	auth, err := client.Authenticate(ctx)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if auth.UserInfo.Status != "Active" || auth.UserInfo.MaxConnections != 3 || auth.UserInfo.ActiveCons != 1 {
		t.Fatalf("unexpected user_info: %+v", auth.UserInfo)
	}

	cats, err := client.GetLiveCategories(ctx)
	if err != nil || len(cats) != 2 || cats[1].CategoryID != "20" {
		t.Fatalf("GetLiveCategories failed: len=%d err=%v", len(cats), err)
	}

	streams, err := client.GetLiveStreams(ctx, "10")
	if err != nil || len(streams) != 1 || streams[0].StreamID != 470481 || streams[0].EPGChannelID != "tva.ca" || streams[0].TVArchiveDuration != 7 {
		t.Fatalf("GetLiveStreams failed: %+v err=%v", streams, err)
	}

	vods, err := client.GetVodStreams(ctx, "")
	if err != nil || len(vods) != 1 || vods[0].ContainerExtension != "mkv" {
		t.Fatalf("GetVodStreams failed: %+v err=%v", vods, err)
	}

	series, err := client.GetSeries(ctx, "")
	if err != nil || len(series) != 1 || series[0].SeriesID != 301 {
		t.Fatalf("GetSeries failed: %+v err=%v", series, err)
	}

	sinfo, err := client.GetSeriesInfo(ctx, 301)
	if err != nil || len(sinfo.Episodes["1"]) != 1 || sinfo.Episodes["1"][0].ID != "8001" {
		t.Fatalf("GetSeriesInfo failed: %+v err=%v", sinfo, err)
	}

	xmlBytes, err := client.DownloadXMLTV(ctx)
	if err != nil || !strings.Contains(string(xmlBytes), `id="tva.ca"`) {
		t.Fatalf("DownloadXMLTV failed: %q err=%v", string(xmlBytes), err)
	}

	// Bad credentials
	badClient, _ := NewXtreamClient(srv.URL, "demo", "wrongpass", "", "", 5*time.Second)
	if _, err := badClient.Authenticate(ctx); err == nil {
		t.Fatalf("expected auth error for wrong password")
	}
}
