<div align="center" style="background-color: #111; padding: 100;">
    <a href="https://github.com/Threadfin/Threadfin"><img width="285" height="80" src="html/img/threadfin.png" alt="Threadfin" /></a>
</div>
<br>

# Threadfin
## M3U Proxy for Plex DVR and Emby/Jellyfin Live TV. Based on xTeVe.

You can follow the old xTeVe documentation for now until I update it for Threadfin. Documentation for setup and configuration is [here](https://github.com/xteve-project/xTeVe-Documentation/blob/master/en/configuration.md).

### Donation
[Github Sponsor](https://github.com/sponsors/Fyb3roptik)

### Support
- [Discord](https://discord.gg/CNaSkER2zD)

## Requirements
### Plex
* Plex Media Server (1.11.1.4730 or newer)
* Plex Client with DVR support
* Plex Pass

### Emby
* Emby Server (3.5.3.0 or newer)
* Emby Client with Live-TV support
* Emby Premiere

### Jellyfin
* Jellyfin Server (10.7.1 or newer)
* Jellyfin Client with Live-TV support

--- 

## Threadfin Features

### Native Xtream Codes Support (Fork Extensions)
* **Native Xtream Login**: Add IPTV providers with Server URL, Username, and Password — no manual M3U/XMLTV URL construction.
* **Encrypted Credentials at Rest**: Passwords encrypted with AES-256-GCM using `THREADFIN_SECRET_KEY` (or an auto-generated `0600` `.threadfin.key` in config dir), masked in UI/API, redacted from all logs, and excluded from generated M3U/catch-up URLs.
* **Pre-Import Category Picker**: Select specific Live TV, Movies (VOD), and Series categories before import (new upstream categories stay unselected unless "All" mode is enabled).
* **5-Tier Intelligent EPG Mapping**: Exact `epg_channel_id` → exact `tvg-id` → normalized channel name (with region/number/timeshift guardrails) → fuzzy matching (`>= 90%` auto-applied, `70–89%` queued for one-click UI review) → locked manual override (never silently overwritten).
* **EPG Source Priority & Zero-Program Fallback**: Configurable source priority list (`provider-own` + external XMLTVs + Dummy EPG), automatically falling back if a matched channel has 0 upcoming programs.
* **Multi-Provider Deduplication & Automatic Failover**: Groups identical channels across multiple Xtream providers by priority, enforces per-provider `max_connections`, and fails over on startup errors, connection limits, expired accounts, or mid-stream drops.
* **Movies (VOD) & Series**: Dedicated `/m3u/vod.m3u` and `/m3u/series.m3u` endpoints plus optional `.strm` library folder export (excluded from HDHomeRun/XEPG).
* **Catch-Up (`tv_archive`)**: Standard M3U catch-up tags proxied through `/timeshift/xtream/...` with credentials hidden.
* **Provider Health Monitoring & Alerts**: Periodic `player_api.php` health checks, Web UI status badges, `GET /api/xtream/health`, and Discord / generic JSON webhooks on account expiry, connection limits, errors, and recovery.

* New Bootstrap based UI
* RAM based buffer instead of File based

#### Filter Group
* Can now add a starting channel number for the filter group

#### Map Editor
* Can now multi select Bulk Edit by holding shift
* Now has a separate table for inactive channels
* Can add 3 backup channels for an active channel (backup channels do NOT have to be active)
* Alpha Numeric sorting now sorts correctly
* Can now add a starting channel number for Bulk Edit to renumber multiple channels at a time
* PPV channels can now map the channel name to an EPG
* Removed old Threadfin buffer option, since FFMPEG/VLC will always be a better solution

## xTeVe Features

#### Files
* Merge external M3U files
* Merge external XMLTV files
* Automatic M3U and XMLTV update
* M3U and XMLTV export

#### Channel management
* Filtering streams
* Channel mapping
* Channel order
* Channel logos
* Channel categories

#### Streaming
* Buffer with HLS / M3U8 support
* Re-streaming
* Number of tuners adjustable
* Compatible with Plex / Emby / Jellyfin EPG

---

## Docker Image
[Threadfin](https://hub.docker.com/r/fyb3roptik/threadfin)

* Docker compose example

```
version: "2.3"
services:
  threadfin:
    image: fyb3roptik/threadfin
    container_name: threadfin
    ports:
      - 34400:34400
    environment:
      - PUID=1001
      - PGID=1001
      - TZ=America/Los_Angeles
    volumes:
      - ./data/conf:/home/threadfin/conf
      - ./data/temp:/tmp/threadfin:rw
    restart: unless-stopped
```

---                                                                                             

## Helm Chart on Kubernetes using TrueCharts
[Threadfin](https://truecharts.org/charts/stable/threadfin/)

* Helm-Chart Installation
```helm install threadfin oci://tccr.io/truecharts/threadfin```

---

### Threadfin Beta branch
New features and bug fixes are only available in beta branch. Only after successful testing are they are merged into the main branch.

**It is not recommended to use the beta version in a production system.**  

With the command line argument `branch` the Git Branch can be changed. Threadfin must be started via the terminal.  

#### Switch from master to beta branch:
```
threadfin -branch beta

...
[Threadfin] GitHub:                https://github.com/Threadfin/Threadfin
[Threadfin] Git Branch:            beta [Threadfin]
...
```

#### Switch from beta to master branch:
```
threadfin -branch main

...
[Threadfin] GitHub:                https://github.com/Threadfin/Threadfin
[Threadfin] Git Branch:            main [Threadfin]
...
```

When the branch is changed, an update is only performed if there is a new version and the update function is activated in the settings.  

---

## Build from source code [Go / Golang]

#### Requirements
* [Go](https://golang.org) (go1.18 or newer)

#### Dependencies
* [go-ssdp](https://github.com/koron/go-ssdp)
* [websocket](https://github.com/gorilla/websocket)
* [osext](https://github.com/kardianos/osext)
* [avfs](github.com/avfs/avfs)

#### Build
1. Download source code
2. Install dependencies
```
go mod tidy && go mod vendor
```
3. Build Threadfin
```
go build threadfin.go
```

4. Update web files (optional)

If TypeScript files were changed, run:

```sh
tsc -p ./ts/tsconfig.json
```

Then, to embed updated JavaScript files into the source code (src/webUI.go), run it in development mode at least once:

```sh
go build threadfin.go
threadfin -dev
```

---

## Fork without pull request :mega:
When creating a fork, the Threadfin GitHub account must be changed from the source code or the update function disabled.
Future updates of Threadfin would update your fork.

threadfin.go - Line: 29
```Go
var GitHub = GitHubStruct{Branch: "main", User: "Threadfin", Repo: "Threadfin", Update: true}

/*
  Branch: GitHub Branch
  User:   GitHub Username
  Repo:   GitHub Repository
  Update: Automatic updates from the GitHub repository [true|false]
*/

```


