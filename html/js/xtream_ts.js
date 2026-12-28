// Native Xtream Codes UI: Provider Dashboard, Add/Edit Wizard Modal,
// Category Picker, EPG Fuzzy Review Queue, EPG Source Priority & Webhooks.
// Styled natively to match Threadfin's #111/#222/#333/#444/#00E6FF/lawngreen/red theme.
var XTREAM_TEST_CACHE = null;
var XTREAM_EDIT_ID = "";
function normalizeXtreamFormatToken(raw) {
    var val = (raw || "").trim().toLowerCase();
    if (val === "hls" || val === "m3u8")
        return "m3u8";
    if (val === "ts" || val === "mpegts")
        return "ts";
    return undefined;
}
function safeDecodeURIComponent(str) {
    try {
        return decodeURIComponent(str);
    }
    catch (e) {
        return str;
    }
}
function parseXtreamLink(rawUrl) {
    var s = (rawUrl || "").trim().replace(/^["'<>]+|["'<>]+$/g, "").trim();
    if (!s)
        return null;
    if (!/^https?:\/\//i.test(s)) {
        s = "http://" + s;
    }
    var u;
    try {
        u = new URL(s);
    }
    catch (e) {
        return null;
    }
    if (!u.hostname)
        return null;
    var out = {
        serverUrl: "",
        suggestedName: u.hostname
    };
    if (u.username) {
        out.username = safeDecodeURIComponent(u.username);
    }
    if (u.password) {
        out.password = safeDecodeURIComponent(u.password);
    }
    var qUser = u.searchParams.get("username") || u.searchParams.get("user") || "";
    if (qUser) {
        out.username = qUser;
    }
    var qPass = u.searchParams.get("password") || u.searchParams.get("pass") || "";
    if (qPass) {
        out.password = qPass;
    }
    var fmt = normalizeXtreamFormatToken(u.searchParams.get("output") || "");
    if (fmt) {
        out.streamFormat = fmt;
    }
    var rawSegments = u.pathname.split("/").filter(function (seg) { return seg.length > 0; });
    var baseSegments = rawSegments.slice();
    for (var i = 0; i < rawSegments.length; i++) {
        var segLower = rawSegments[i].toLowerCase();
        var isPlaylist = segLower === "playlist" && i + 2 < rawSegments.length;
        var isStream = (segLower === "live" || segLower === "movie" || segLower === "series") && i + 3 < rawSegments.length;
        if (isPlaylist || isStream) {
            out.username = safeDecodeURIComponent(rawSegments[i + 1]);
            out.password = safeDecodeURIComponent(rawSegments[i + 2]);
            baseSegments = rawSegments.slice(0, i);
            if (!out.streamFormat && i + 3 < rawSegments.length) {
                var tailLower = rawSegments[rawSegments.length - 1].toLowerCase();
                if (/\.m3u8$/i.test(tailLower)) {
                    out.streamFormat = "m3u8";
                }
                else if (/\.ts$/i.test(tailLower)) {
                    out.streamFormat = "ts";
                }
            }
            break;
        }
    }
    if (baseSegments.length > 0) {
        var lastLower = baseSegments[baseSegments.length - 1].toLowerCase();
        if (lastLower === "player_api.php" || lastLower === "panel_api.php" || lastLower === "get.php" || lastLower === "xmltv.php") {
            baseSegments.pop();
        }
    }
    var basePath = baseSegments.length > 0 ? "/" + baseSegments.map(safeDecodeURIComponent).join("/") : "";
    out.serverUrl = u.protocol + "//" + u.host + basePath;
    return out;
}
function applyXtreamLinkToForm(rawUrl) {
    var parsed = parseXtreamLink(rawUrl);
    if (!parsed)
        return false;
    if (!parsed.username && !parsed.password && !parsed.streamFormat) {
        return false;
    }
    var urlEl = document.getElementById("xc-url");
    var userEl = document.getElementById("xc-user");
    var passEl = document.getElementById("xc-pass");
    var fmtEl = document.getElementById("xc-format");
    var nameEl = document.getElementById("xc-name");
    var statusEl = document.getElementById("xc-test-status");
    if (urlEl && parsed.serverUrl) {
        urlEl.value = parsed.serverUrl;
    }
    if (userEl && parsed.username !== undefined) {
        userEl.value = parsed.username;
    }
    if (passEl && parsed.password !== undefined) {
        passEl.value = parsed.password;
    }
    if (fmtEl && parsed.streamFormat) {
        fmtEl.value = parsed.streamFormat;
    }
    if (nameEl && !nameEl.value.trim() && parsed.suggestedName) {
        nameEl.value = parsed.suggestedName;
    }
    if (statusEl) {
        var details = ["server"];
        if (parsed.username || parsed.password)
            details.push("credentials");
        if (parsed.streamFormat) {
            details.push(parsed.streamFormat === "m3u8" ? "HLS (.m3u8)" : "MPEG-TS (.ts)");
        }
        statusEl.innerHTML =
            '<span class="xc-badge xc-badge-active"><i class="fas fa-check-circle"></i> Auto-filled</span> ' +
                '<span class="ms-1 xc-meta-muted">Extracted ' + escapeHtmlXtream(details.join(", ")) + ' from link</span>';
    }
    return true;
}
function handleXtreamUrlPaste(evt, clearInput) {
    var clip = evt && evt.clipboardData ? evt.clipboardData.getData("text") : "";
    if (!clip)
        return;
    if (applyXtreamLinkToForm(clip)) {
        evt.preventDefault();
        if (clearInput && evt.target) {
            evt.target.value = "";
        }
    }
}
function escapeHtmlXtream(str) {
    if (str === undefined || str === null)
        return "";
    return String(str)
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
}
function formatUnixExpiry(exp) {
    if (!exp || exp <= 0)
        return "Unlimited";
    var d = new Date(exp * 1000);
    var now = Date.now();
    var diffDays = Math.ceil((d.getTime() - now) / (1000 * 3600 * 24));
    var dateStr = d.toISOString().slice(0, 10);
    if (diffDays < 0)
        return dateStr + " (Expired)";
    if (diffDays <= 7)
        return dateStr + " (" + diffDays + "d left)";
    return dateStr + " (" + diffDays + "d)";
}
function healthBadgeHtml(state) {
    switch (state) {
        case "active":
            return '<span class="xc-badge xc-badge-active"><i class="fas fa-check-circle"></i> Active</span>';
        case "expiring_soon":
            return '<span class="xc-badge xc-badge-warn"><i class="fas fa-clock"></i> Expiring Soon</span>';
        case "expired":
            return '<span class="xc-badge xc-badge-err"><i class="fas fa-times-circle"></i> Expired</span>';
        case "disabled":
            return '<span class="xc-badge xc-badge-err"><i class="fas fa-ban"></i> Disabled</span>';
        case "connection_limit":
            return '<span class="xc-badge xc-badge-warn"><i class="fas fa-exclamation-triangle"></i> Conn Limit</span>';
        case "error":
            return '<span class="xc-badge xc-badge-err"><i class="fas fa-exclamation-circle"></i> Error</span>';
        default:
            return '<span class="xc-badge">Unknown</span>';
    }
}
function cardStateClass(state) {
    switch (state) {
        case "active":
            return "xc-state-active";
        case "expiring_soon":
        case "connection_limit":
            return "xc-state-warn";
        case "expired":
        case "disabled":
        case "error":
            return "xc-state-err";
        default:
            return "";
    }
}
function renderXtreamMenu(doc, interaction) {
    // Native Threadfin action buttons (black bg, cyan hover)
    var addBtn = document.createElement("input");
    addBtn.setAttribute("type", "button");
    addBtn.setAttribute("value", "+ Add IPTV Provider");
    addBtn.onclick = function () { openXtreamProviderModal(""); };
    interaction.appendChild(addBtn);
    var refreshAllBtn = document.createElement("input");
    refreshAllBtn.setAttribute("type", "button");
    refreshAllBtn.setAttribute("value", "Refresh All");
    refreshAllBtn.onclick = function () { refreshXtreamProvider(""); };
    interaction.appendChild(refreshAllBtn);
    var healthBtn = document.createElement("input");
    healthBtn.setAttribute("type", "button");
    healthBtn.setAttribute("value", "Check Health");
    healthBtn.onclick = function () {
        var srv = new Server("checkXtreamHealth");
        srv.request({});
    };
    interaction.appendChild(healthBtn);
    var container = document.createElement("div");
    container.id = "xtream-dashboard";
    container.className = "container-fluid mt-2 px-0";
    var baseOrigin = window.location.origin;
    var endpointsBar = document.createElement("div");
    endpointsBar.className = "xc-endpoints-bar";
    endpointsBar.innerHTML =
        '<div><strong>Live M3U:</strong> <code>' + escapeHtmlXtream(baseOrigin + '/m3u/threadfin.m3u') + '</code></div>' +
            '<div><strong>VOD M3U:</strong> <code>' + escapeHtmlXtream(baseOrigin + '/m3u/vod.m3u') + '</code></div>' +
            '<div><strong>Series M3U:</strong> <code>' + escapeHtmlXtream(baseOrigin + '/m3u/series.m3u') + '</code></div>' +
            '<div><strong>Health API:</strong> <code>' + escapeHtmlXtream(baseOrigin + '/api/xtream/health') + '</code></div>';
    container.appendChild(endpointsBar);
    var providers = (SERVER && SERVER["settings"] && SERVER["settings"]["files"] && SERVER["settings"]["files"]["xtream"]) || {};
    var keys = getObjKeys(providers);
    if (keys.length === 0) {
        var empty = document.createElement("div");
        empty.className = "xc-empty-state";
        empty.innerHTML =
            '<h4>No Xtream Providers Configured</h4>' +
                '<p class="xc-meta-muted mb-3">Add your IPTV provider using server URL, username, and password — Threadfin will automatically import Live TV, EPG, optional Movies/Series, and map channels intelligently.</p>' +
                '<div><button type="button" class="xc-btn xc-btn-primary" onclick="openXtreamProviderModal(\'\')"><i class="fas fa-plus"></i> Add IPTV Provider</button></div>';
        container.appendChild(empty);
        doc.appendChild(container);
        return;
    }
    // Sort by priority
    keys.sort(function (a, b) {
        var pa = (providers[a]["priority"] || 999);
        var pb = (providers[b]["priority"] || 999);
        return pa - pb;
    });
    var row = document.createElement("div");
    row.className = "row g-3";
    keys.forEach(function (id) {
        var p = providers[id];
        var status = p["account_status"] || {};
        var stats = p["stats"] || {};
        var state = status["health_state"] || "unknown";
        var maxCons = p["max_connections_override"] > 0 ? p["max_connections_override"] : (status["max_connections"] || 1);
        var activeCons = status["active_cons"] || 0;
        var pct = maxCons > 0 ? Math.min(100, Math.round((activeCons / maxCons) * 100)) : 0;
        var barClass = pct >= 90 ? "xc-bar-err" : (pct >= 70 ? "xc-bar-warn" : "");
        var col = document.createElement("div");
        col.className = "col-md-6 col-xl-4";
        var errBanner = status["last_error"]
            ? '<div class="xc-error-box">' + escapeHtmlXtream(status["last_error"]) + '</div>'
            : '';
        var modes = [];
        if (p["import_live"])
            modes.push('<span class="xc-badge xc-badge-accent">Live (' + (stats["live_count"] || 0) + ')</span>');
        if (p["import_vod"])
            modes.push('<span class="xc-badge">Movies (' + (stats["vod_count"] || 0) + ')</span>');
        if (p["import_series"])
            modes.push('<span class="xc-badge">Series (' + (stats["series_count"] || 0) + ')</span>');
        modes.push('<span class="xc-badge">' + escapeHtmlXtream((p["stream_format"] || "ts").toUpperCase()) + '</span>');
        col.innerHTML =
            '<div class="xc-provider-card ' + cardStateClass(state) + '">' +
                '<div class="xc-card-header">' +
                '<div class="text-truncate"><span class="xc-badge me-1">#' + (p["priority"] || 1) + '</span> <strong>' + escapeHtmlXtream(p["name"]) + '</strong></div>' +
                healthBadgeHtml(state) +
                '</div>' +
                '<div class="xc-card-body">' +
                '<div class="mb-2 xc-meta-muted text-truncate"><i class="fas fa-server"></i> ' + escapeHtmlXtream(p["server_url"]) + ' &bull; <strong style="color:#fff;">' + escapeHtmlXtream(p["username"]) + '</strong></div>' +
                '<div class="mb-2 d-flex flex-wrap gap-1">' + modes.join("") + '</div>' +
                '<div class="xc-meta-row"><span>Expires:</span><strong>' + escapeHtmlXtream(formatUnixExpiry(status["exp_date"])) + '</strong></div>' +
                '<div class="xc-meta-row"><span>Connections:</span><strong>' + activeCons + ' / ' + maxCons + '</strong></div>' +
                '<div class="xc-progress"><div class="xc-progress-bar ' + barClass + '" style="width:' + pct + '%"></div></div>' +
                '<div class="xc-meta-row xc-meta-muted"><span>Last Sync:</span><span>' + escapeHtmlXtream(p["last.update"] || "Never") + '</span></div>' +
                '<div class="xc-meta-row xc-meta-muted"><span>Health Check:</span><span>' + escapeHtmlXtream(p["last.health.check"] || "Never") + '</span></div>' +
                errBanner +
                '</div>' +
                '<div class="xc-card-footer">' +
                '<button type="button" class="xc-btn xc-btn-sm" onclick="openXtreamProviderModal(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-edit"></i> Edit</button>' +
                '<button type="button" class="xc-btn xc-btn-sm" onclick="refreshXtreamProvider(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-sync-alt"></i> Refresh</button>' +
                '<button type="button" class="xc-btn xc-btn-sm xc-btn-danger xc-btn-icon" title="Delete provider" onclick="deleteXtreamProvider(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-trash"></i></button>' +
                '</div>' +
                '</div>';
        row.appendChild(col);
    });
    container.appendChild(row);
    doc.appendChild(container);
}
function openXtreamProviderModal(providerID) {
    XTREAM_EDIT_ID = providerID || "";
    XTREAM_TEST_CACHE = null;
    var existing = null;
    if (providerID && SERVER && SERVER["settings"] && SERVER["settings"]["files"] && SERVER["settings"]["files"]["xtream"]) {
        existing = SERVER["settings"]["files"]["xtream"][providerID];
    }
    var header = document.getElementById("popup_header");
    var body = document.getElementById("popup-custom");
    var footer = document.getElementById("popup_footer");
    if (!header || !body || !footer)
        return;
    header.innerHTML = '<h4 class="modal-title">' + (existing ? 'Edit IPTV Provider' : 'Add IPTV Provider') + '</h4>' +
        '<button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>';
    var nameVal = existing ? (existing["name"] || "") : "";
    var urlVal = existing ? (existing["server_url"] || "") : "";
    var userVal = existing ? (existing["username"] || "") : "";
    var formatVal = existing ? (existing["stream_format"] || "ts") : "ts";
    var uaVal = existing ? (existing["user_agent"] || "") : "";
    var prioVal = existing ? (existing["priority"] || 1) : 1;
    var maxConnVal = existing ? (existing["max_connections_override"] || 0) : 0;
    var refIntVal = existing ? (existing["refresh_interval_minutes"] || 0) : 0;
    var epgIntVal = existing ? (existing["epg_refresh_interval_minutes"] || 0) : 0;
    var bufferVal = existing ? (existing["buffer"] || "") : "";
    var importLive = existing ? !!existing["import_live"] : true;
    var importVod = existing ? !!existing["import_vod"] : false;
    var importSeries = existing ? !!existing["import_series"] : false;
    var catMode = existing ? (existing["category_mode"] || "selected") : "selected";
    var strmEnabled = existing ? !!existing["strm_export_enabled"] : false;
    var strmPath = existing ? (existing["strm_export_path"] || "") : "";
    var enabled = existing ? existing["enabled"] !== false : true;
    body.innerHTML =
        '<div class="xc-form p-1">' +
            '<div class="row g-3">' +
            '<div class="col-12">' +
            '<label class="xc-label" for="xc-quick-link"><i class="fas fa-link" style="color:#00E6FF;"></i> Quick Fill from Playlist / Xtream Link <span class="xc-meta-muted">(optional)</span></label>' +
            '<input type="text" id="xc-quick-link" placeholder="Paste http://domain.com/playlist/user/pass/m3u_plus?output=hls or get.php?..." ' +
            'onpaste="handleXtreamUrlPaste(event, true)" ' +
            'oninput="applyXtreamLinkToForm(this.value)" ' +
            'onchange="if(applyXtreamLinkToForm(this.value)){this.value=\'\';}">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="xc-label" for="xc-name">Provider Name</label>' +
            '<input type="text" id="xc-name" placeholder="My IPTV Provider" value="' + escapeHtmlXtream(nameVal) + '">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="xc-label" for="xc-url">Provider URL</label>' +
            '<input type="text" id="xc-url" placeholder="http://provider.example.com:8080 (or paste full link)" value="' + escapeHtmlXtream(urlVal) + '" ' +
            'onpaste="handleXtreamUrlPaste(event, false)" ' +
            'onchange="applyXtreamLinkToForm(this.value)">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="xc-label" for="xc-user">Username</label>' +
            '<input type="text" id="xc-user" placeholder="username" value="' + escapeHtmlXtream(userVal) + '">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="xc-label" for="xc-pass">Password</label>' +
            '<input type="password" id="xc-pass" placeholder="' + (existing ? 'Leave blank to keep existing encrypted password' : 'password') + '">' +
            '</div>' +
            '</div>' +
            '<div class="mt-3 d-flex flex-wrap align-items-center gap-3">' +
            '<button type="button" class="xc-btn xc-btn-primary xc-btn-sm" onclick="testXtreamCredentials()"><i class="fas fa-plug"></i> Test &amp; Load Categories</button>' +
            '<div id="xc-test-status" class="small"></div>' +
            '</div>' +
            '<hr class="my-3">' +
            '<h6 style="color:#00E6FF;margin-bottom:10px;">Import Content Types</h6>' +
            '<div class="row g-2 mb-3">' +
            '<div class="col-md-4"><label class="xc-toggle-row"><input class="xc-checkbox" type="checkbox" id="xc-import-live"' + (importLive ? ' checked' : '') + '><span><strong>Live TV</strong> (Enabled)</span></label></div>' +
            '<div class="col-md-4"><label class="xc-toggle-row"><input class="xc-checkbox" type="checkbox" id="xc-import-vod"' + (importVod ? ' checked' : '') + '><span><strong>Movies</strong> (Optional)</span></label></div>' +
            '<div class="col-md-4"><label class="xc-toggle-row"><input class="xc-checkbox" type="checkbox" id="xc-import-series"' + (importSeries ? ' checked' : '') + '><span><strong>Series</strong> (Optional)</span></label></div>' +
            '</div>' +
            '<div class="row g-2 align-items-center mb-3">' +
            '<div class="col-auto"><label class="xc-label mb-0" for="xc-cat-mode">Category Mode:</label></div>' +
            '<div class="col-md-7">' +
            '<select id="xc-cat-mode" onchange="toggleXtreamCategoryPickers()">' +
            '<option value="selected"' + (catMode === 'selected' ? ' selected' : '') + '>Selected Categories Only (new upstream categories ignored)</option>' +
            '<option value="all"' + (catMode === 'all' ? ' selected' : '') + '>Import All Categories</option>' +
            '</select>' +
            '</div>' +
            '</div>' +
            '<div id="xc-categories-container" class="mb-2"></div>' +
            '<details class="xc-details">' +
            '<summary>Advanced Options (Format, Priority, User-Agent, Refresh, .strm Export)</summary>' +
            '<div class="row g-2 mt-2">' +
            '<div class="col-md-3"><label class="xc-label" for="xc-format">Stream Format</label><select id="xc-format"><option value="ts"' + (formatVal === 'ts' ? ' selected' : '') + '>MPEG-TS (.ts)</option><option value="m3u8"' + (formatVal === 'm3u8' ? ' selected' : '') + '>HLS (.m3u8)</option></select></div>' +
            '<div class="col-md-3"><label class="xc-label" for="xc-priority">Failover Priority</label><input type="number" min="1" id="xc-priority" value="' + prioVal + '"></div>' +
            '<div class="col-md-3"><label class="xc-label" for="xc-max-cons">Max Conns (0=auto)</label><input type="number" min="0" id="xc-max-cons" value="' + maxConnVal + '"></div>' +
            '<div class="col-md-3"><label class="xc-label" for="xc-buffer">Buffer Mode</label><select id="xc-buffer"><option value=""' + (bufferVal === '' ? ' selected' : '') + '>Inherit Global</option><option value="-"' + (bufferVal === '-' ? ' selected' : '') + '>Pass-Through Proxy (-)</option><option value="ffmpeg"' + (bufferVal === 'ffmpeg' ? ' selected' : '') + '>FFmpeg</option><option value="vlc"' + (bufferVal === 'vlc' ? ' selected' : '') + '>VLC</option></select></div>' +
            '<div class="col-md-4"><label class="xc-label" for="xc-ua">Custom User-Agent</label><input type="text" id="xc-ua" placeholder="Threadfin/Xtream" value="' + escapeHtmlXtream(uaVal) + '"></div>' +
            '<div class="col-md-4"><label class="xc-label" for="xc-refresh-min">Playlist Refresh (min, 0=global)</label><input type="number" min="0" id="xc-refresh-min" value="' + refIntVal + '"></div>' +
            '<div class="col-md-4"><label class="xc-label" for="xc-epg-min">EPG Refresh (min, 0=global)</label><input type="number" min="0" id="xc-epg-min" value="' + epgIntVal + '"></div>' +
            '<div class="col-md-4 pt-2"><label class="xc-toggle-row"><input class="xc-checkbox" type="checkbox" id="xc-enabled"' + (enabled ? ' checked' : '') + '><span>Provider Enabled</span></label></div>' +
            '<div class="col-md-4 pt-2"><label class="xc-toggle-row"><input class="xc-checkbox" type="checkbox" id="xc-strm-enabled"' + (strmEnabled ? ' checked' : '') + '><span>Export .strm Library</span></label></div>' +
            '<div class="col-md-4"><label class="xc-label" for="xc-strm-path">.strm Export Path (optional)</label><input type="text" id="xc-strm-path" placeholder="Default: data/strm/<name>" value="' + escapeHtmlXtream(strmPath) + '"></div>' +
            '</div>' +
            '</details>' +
            '</div>';
    footer.innerHTML =
        '<button type="button" class="xc-btn xc-btn-cancel" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="xc-btn xc-btn-primary" onclick="submitXtreamProvider()"><i class="fas fa-download"></i> ' + (existing ? 'Save Provider' : 'Import Provider') + '</button>';
    // Render already-cached categories if editing an existing provider
    if (existing && existing["stats"]) {
        renderCategoryChecklists(existing["stats"]["live_categories"] || [], existing["stats"]["vod_categories"] || [], existing["stats"]["series_categories"] || [], existing["selected_live_categories"] || [], existing["selected_vod_categories"] || [], existing["selected_series_categories"] || []);
    }
    toggleXtreamCategoryPickers();
    showElement("popup", true);
}
function toggleXtreamCategoryPickers() {
    var sel = document.getElementById("xc-cat-mode");
    var box = document.getElementById("xc-categories-container");
    if (!sel || !box)
        return;
    box.style.display = sel.value === "selected" ? "block" : "none";
}
function testXtreamCredentials() {
    var statusEl = document.getElementById("xc-test-status");
    if (statusEl) {
        statusEl.innerHTML = '<span style="color:#00E6FF;"><i class="fas fa-spinner fa-spin"></i> Connecting to provider...</span>';
    }
    var payload = {
        xtreamTest: {
            id: XTREAM_EDIT_ID,
            server_url: document.getElementById("xc-url").value,
            username: document.getElementById("xc-user").value,
            password: document.getElementById("xc-pass").value,
            user_agent: document.getElementById("xc-ua").value
        }
    };
    var srv = new Server("testXtreamProvider");
    srv.request(payload);
}
function onXtreamTestResponse(resp) {
    XTREAM_TEST_CACHE = resp;
    var statusEl = document.getElementById("xc-test-status");
    if (statusEl && resp && resp["account_status"]) {
        var st = resp["account_status"];
        statusEl.innerHTML = healthBadgeHtml(st["health_state"]) +
            ' <span class="ms-2">Expires: <strong>' + escapeHtmlXtream(formatUnixExpiry(st["exp_date"])) + '</strong></span>' +
            ' <span class="ms-2">Max Conns: <strong>' + (st["max_connections"] || 1) + '</strong></span>';
    }
    var existing = null;
    if (XTREAM_EDIT_ID && SERVER && SERVER["settings"] && SERVER["settings"]["files"] && SERVER["settings"]["files"]["xtream"]) {
        existing = SERVER["settings"]["files"]["xtream"][XTREAM_EDIT_ID];
    }
    renderCategoryChecklists(resp["live_categories"] || [], resp["vod_categories"] || [], resp["series_categories"] || [], existing ? (existing["selected_live_categories"] || []) : [], existing ? (existing["selected_vod_categories"] || []) : [], existing ? (existing["selected_series_categories"] || []) : []);
}
function renderCategoryChecklists(liveCats, vodCats, seriesCats, selLive, selVod, selSeries) {
    var container = document.getElementById("xc-categories-container");
    if (!container)
        return;
    function buildSection(title, prefix, cats, selected) {
        if (!cats || cats.length === 0)
            return "";
        var selMap = {};
        selected.forEach(function (id) { selMap[String(id)] = true; });
        var itemsHtml = cats.map(function (c) {
            var cid = String(c["category_id"]);
            var rawName = String(c["category_name"] || "");
            var cname = escapeHtmlXtream(rawName);
            var checked = selMap[cid] ? " checked" : "";
            return '<label class="xc-cat-item" data-name="' + escapeHtmlXtream(rawName.toLowerCase()) + '">' +
                '<input type="checkbox" class="xc-checkbox xc-cat-' + prefix + '" value="' + escapeHtmlXtream(cid) + '"' + checked + '> ' +
                '<span>' + cname + '</span>' +
                '</label>';
        }).join("");
        return '<div class="xc-cat-box">' +
            '<div class="xc-cat-header">' +
            '<div><strong>' + title + '</strong> <span id="xc-cat-count-' + prefix + '" class="xc-meta-muted small">(' + cats.length + ')</span></div>' +
            '<div class="xc-cat-controls">' +
            '<input type="text" class="xc-cat-filter" placeholder="Filter categories..." oninput="filterXtreamCategoryList(this, \'' + prefix + '\')" onkeyup="filterXtreamCategoryList(this, \'' + prefix + '\')">' +
            '<button type="button" class="xc-btn xc-btn-sm" onclick="setAllXtreamCats(\'' + prefix + '\', true)">All</button>' +
            '<button type="button" class="xc-btn xc-btn-sm xc-btn-cancel" onclick="setAllXtreamCats(\'' + prefix + '\', false)">None</button>' +
            '</div>' +
            '</div>' +
            '<div id="xc-cat-list-' + prefix + '" class="xc-cat-list">' + itemsHtml + '</div>' +
            '</div>';
    }
    container.innerHTML =
        buildSection("Live TV Categories", "live", liveCats, selLive) +
            buildSection("Movie (VOD) Categories", "vod", vodCats, selVod) +
            buildSection("Series Categories", "series", seriesCats, selSeries);
}
function filterXtreamCategoryList(input, prefix) {
    var q = (input.value || "").trim().toLowerCase();
    var list = document.getElementById("xc-cat-list-" + prefix);
    if (!list)
        return;
    var labels = list.getElementsByClassName("xc-cat-item");
    var visibleCount = 0;
    for (var i = 0; i < labels.length; i++) {
        var el = labels[i];
        var name = (el.getAttribute("data-name") || el.textContent || "").toLowerCase();
        var matches = q === "" || name.indexOf(q) >= 0;
        if (matches) {
            el.classList.remove("xc-hidden");
            visibleCount++;
        }
        else {
            el.classList.add("xc-hidden");
        }
    }
    var countEl = document.getElementById("xc-cat-count-" + prefix);
    if (countEl) {
        countEl.textContent = q === ""
            ? "(" + labels.length + ")"
            : "(" + visibleCount + " / " + labels.length + ")";
    }
}
function setAllXtreamCats(prefix, checked) {
    var boxes = document.getElementsByClassName("xc-cat-" + prefix);
    for (var i = 0; i < boxes.length; i++) {
        var cb = boxes[i];
        if (cb.parentElement && !cb.parentElement.classList.contains("xc-hidden")) {
            cb.checked = checked;
        }
    }
}
function getCheckedXtreamCats(prefix) {
    var out = [];
    var boxes = document.getElementsByClassName("xc-cat-" + prefix);
    for (var i = 0; i < boxes.length; i++) {
        var cb = boxes[i];
        if (cb.checked)
            out.push(cb.value);
    }
    return out;
}
function submitXtreamProvider() {
    var payload = {
        xtreamSave: {
            id: XTREAM_EDIT_ID,
            name: document.getElementById("xc-name").value,
            server_url: document.getElementById("xc-url").value,
            username: document.getElementById("xc-user").value,
            password: document.getElementById("xc-pass").value,
            priority: parseInt(document.getElementById("xc-priority").value || "1", 10),
            enabled: document.getElementById("xc-enabled").checked,
            import_live: document.getElementById("xc-import-live").checked,
            import_vod: document.getElementById("xc-import-vod").checked,
            import_series: document.getElementById("xc-import-series").checked,
            category_mode: document.getElementById("xc-cat-mode").value,
            selected_live_categories: getCheckedXtreamCats("live"),
            selected_vod_categories: getCheckedXtreamCats("vod"),
            selected_series_categories: getCheckedXtreamCats("series"),
            stream_format: document.getElementById("xc-format").value,
            user_agent: document.getElementById("xc-ua").value,
            buffer: document.getElementById("xc-buffer").value,
            max_connections_override: parseInt(document.getElementById("xc-max-cons").value || "0", 10),
            refresh_interval_minutes: parseInt(document.getElementById("xc-refresh-min").value || "0", 10),
            epg_refresh_interval_minutes: parseInt(document.getElementById("xc-epg-min").value || "0", 10),
            strm_export_enabled: document.getElementById("xc-strm-enabled").checked,
            strm_export_path: document.getElementById("xc-strm-path").value
        }
    };
    showElement("loading", true);
    var srv = new Server("saveXtreamProvider");
    srv.request(payload);
}
function refreshXtreamProvider(providerID) {
    showElement("loading", true);
    var srv = new Server("refreshXtreamProvider");
    srv.request({ xtreamProviderID: providerID });
}
function deleteXtreamProvider(providerID) {
    if (!confirm("Delete this Xtream provider and its cached playlist/EPG?"))
        return;
    showElement("loading", true);
    var srv = new Server("deleteXtreamProvider");
    srv.request({ xtreamProviderID: providerID });
}
// --- EPG Review Queue Modal ---
function openEpgReviewQueueModal() {
    var queue = (SERVER && SERVER["epgReviewQueue"]) || {};
    var keys = getObjKeys(queue);
    var header = document.getElementById("popup_header");
    var body = document.getElementById("popup-custom");
    var footer = document.getElementById("popup_footer");
    if (!header || !body || !footer)
        return;
    header.innerHTML = '<h4 class="modal-title">Intelligent EPG Review Queue (' + keys.length + ')</h4>' +
        '<button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>';
    if (keys.length === 0) {
        body.innerHTML = '<div class="xc-empty-state"><span class="xc-badge xc-badge-active mb-2"><i class="fas fa-check"></i> All Clear</span><p class="mb-0">No medium-confidence fuzzy EPG matches waiting for review.</p></div>';
    }
    else {
        var rows = keys.map(function (id) {
            var s = queue[id];
            var pct = Math.round((s["confidence"] || 0) * 100);
            return '<tr>' +
                '<td><strong>' + escapeHtmlXtream(s["channel_name"]) + '</strong><br><small class="xc-meta-muted">' + escapeHtmlXtream(s["provider_name"]) + ' / ' + escapeHtmlXtream(s["group_title"]) + '</small></td>' +
                '<td>' + escapeHtmlXtream(s["candidate_display_name"]) + '<br><code style="color:#00E6FF;">' + escapeHtmlXtream(s["candidate_xmltv_id"]) + '</code></td>' +
                '<td><span class="xc-badge xc-badge-warn">' + pct + '%</span></td>' +
                '<td class="text-end">' +
                '<button type="button" class="xc-btn xc-btn-sm xc-btn-primary me-1" onclick="sendEpgSuggestion(\'approve\', \'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-check"></i> Approve</button>' +
                '<button type="button" class="xc-btn xc-btn-sm xc-btn-cancel" onclick="sendEpgSuggestion(\'reject\', \'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-times"></i></button>' +
                '</td>' +
                '</tr>';
        }).join("");
        body.innerHTML =
            '<p class="small xc-meta-muted">Approving a suggestion applies the EPG mapping and locks it as a manual override so refreshes will never overwrite it.</p>' +
                '<div class="table-responsive"><table class="xc-table"><thead><tr><th>Channel</th><th>Suggested XMLTV Match</th><th>Confidence</th><th></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    }
    footer.innerHTML =
        '<button type="button" class="xc-btn xc-btn-cancel" data-bs-dismiss="modal">Close</button>' +
            (keys.length > 0 ? '<button type="button" class="xc-btn xc-btn-primary" onclick="sendEpgSuggestion(\'approve_all\', \'\')"><i class="fas fa-check-double"></i> Approve All</button>' : '');
    showElement("popup", true);
}
function sendEpgSuggestion(action, xepgID) {
    var srv = new Server("handleEpgSuggestion");
    srv.request({ epgSuggestion: { action: action, xepg_id: xepgID } });
}
// --- EPG Source Priority Modal ---
var EPG_PRIORITY_LIST = [];
function openEpgSourcePriorityModal() {
    var xmltvFiles = (SERVER && SERVER["settings"] && SERVER["settings"]["files"] && SERVER["settings"]["files"]["xmltv"]) || {};
    var configured = (SERVER && SERVER["settings"] && SERVER["settings"]["epg.source.priority"]) || [];
    var list = [];
    var seen = {};
    function pushUnique(item) {
        if (!item || seen[item])
            return;
        seen[item] = true;
        list.push(item);
    }
    if (configured.length > 0) {
        configured.forEach(pushUnique);
    }
    pushUnique("provider-own");
    getObjKeys(xmltvFiles).forEach(function (id) {
        var entry = xmltvFiles[id];
        if (entry && !entry["xtream.managed"]) {
            pushUnique(id + ".xml");
        }
    });
    EPG_PRIORITY_LIST = list;
    renderEpgPriorityModal();
    showElement("popup", true);
}
function renderEpgPriorityModal() {
    var header = document.getElementById("popup_header");
    var body = document.getElementById("popup-custom");
    var footer = document.getElementById("popup_footer");
    if (!header || !body || !footer)
        return;
    var xmltvFiles = (SERVER && SERVER["settings"] && SERVER["settings"]["files"] && SERVER["settings"]["files"]["xmltv"]) || {};
    header.innerHTML = '<h4 class="modal-title">EPG Source Priority &amp; Fallback Order</h4>' +
        '<button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>';
    var rows = EPG_PRIORITY_LIST.map(function (item, idx) {
        var label = item === "provider-own" ? "Channel's Own Xtream Provider (xmltv.php)" : item;
        var baseId = item.replace(/\.xml$/, "");
        if (xmltvFiles[baseId] && xmltvFiles[baseId]["name"]) {
            label = xmltvFiles[baseId]["name"] + " (" + item + ")";
        }
        return '<li class="xc-priority-item">' +
            '<span><span class="xc-badge xc-badge-accent me-2">#' + (idx + 1) + '</span>' + escapeHtmlXtream(label) + '</span>' +
            '<div class="d-flex gap-1">' +
            '<button type="button" class="xc-btn xc-btn-sm" ' + (idx === 0 ? 'disabled' : '') + ' onclick="moveEpgPriority(' + idx + ', -1)"><i class="fas fa-arrow-up"></i></button>' +
            '<button type="button" class="xc-btn xc-btn-sm" ' + (idx === EPG_PRIORITY_LIST.length - 1 ? 'disabled' : '') + ' onclick="moveEpgPriority(' + idx + ', 1)"><i class="fas fa-arrow-down"></i></button>' +
            '</div>' +
            '</li>';
    }).join("");
    body.innerHTML = '<p class="small xc-meta-muted">Sources are evaluated top-to-bottom. If a matched channel has 0 upcoming programs, Threadfin automatically falls back to the next source.</p>' +
        '<ul class="xc-priority-list">' + rows + '</ul>';
    footer.innerHTML =
        '<button type="button" class="xc-btn xc-btn-cancel" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="xc-btn xc-btn-primary" onclick="saveEpgSourcePriority()">Save Priority &amp; Re-Map</button>';
}
function moveEpgPriority(idx, delta) {
    var target = idx + delta;
    if (target < 0 || target >= EPG_PRIORITY_LIST.length)
        return;
    var tmp = EPG_PRIORITY_LIST[idx];
    EPG_PRIORITY_LIST[idx] = EPG_PRIORITY_LIST[target];
    EPG_PRIORITY_LIST[target] = tmp;
    renderEpgPriorityModal();
}
function saveEpgSourcePriority() {
    showElement("loading", true);
    var srv = new Server("saveEpgSourcePriority");
    srv.request({ epgSourcePriority: EPG_PRIORITY_LIST });
}
// --- Webhooks Modal ---
var WEBHOOKS_DRAFT = [];
function openWebhooksModal() {
    WEBHOOKS_DRAFT = JSON.parse(JSON.stringify((SERVER && SERVER["settings"] && SERVER["settings"]["webhooks"]) || []));
    renderWebhooksModal();
    showElement("popup", true);
}
function renderWebhooksModal() {
    var header = document.getElementById("popup_header");
    var body = document.getElementById("popup-custom");
    var footer = document.getElementById("popup_footer");
    if (!header || !body || !footer)
        return;
    header.innerHTML = '<h4 class="modal-title">Xtream Provider Alert Webhooks</h4>' +
        '<button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>';
    var listHtml = WEBHOOKS_DRAFT.map(function (wh, idx) {
        return '<div class="xc-webhook-row xc-form">' +
            '<div class="row g-2 align-items-center">' +
            '<div class="col-md-3"><input type="text" placeholder="Name" value="' + escapeHtmlXtream(wh.name) + '" onchange="WEBHOOKS_DRAFT[' + idx + '].name=this.value"></div>' +
            '<div class="col-md-2"><select onchange="WEBHOOKS_DRAFT[' + idx + '].type=this.value"><option value="discord"' + (wh.type === 'discord' ? ' selected' : '') + '>Discord</option><option value="generic"' + (wh.type !== 'discord' ? ' selected' : '') + '>Generic JSON</option></select></div>' +
            '<div class="col-md-5"><input type="text" placeholder="https://discord.com/api/webhooks/..." value="' + escapeHtmlXtream(wh.url) + '" onchange="WEBHOOKS_DRAFT[' + idx + '].url=this.value"></div>' +
            '<div class="col-md-2 d-flex align-items-center justify-content-end gap-2">' +
            '<input type="checkbox" class="xc-checkbox"' + (wh.enabled ? ' checked' : '') + ' onchange="WEBHOOKS_DRAFT[' + idx + '].enabled=this.checked">' +
            '<button type="button" class="xc-btn xc-btn-sm xc-btn-danger" onclick="WEBHOOKS_DRAFT.splice(' + idx + ',1);renderWebhooksModal();"><i class="fas fa-trash"></i></button>' +
            '</div>' +
            '</div>' +
            '</div>';
    }).join("");
    body.innerHTML =
        '<p class="small xc-meta-muted">Receive alerts when an Xtream provider expires, nears expiration, hits max connections, errors out, or recovers.</p>' +
            listHtml +
            '<button type="button" class="xc-btn xc-btn-sm mt-2" onclick="addWebhookDraft()"><i class="fas fa-plus"></i> Add Webhook</button>';
    footer.innerHTML =
        '<button type="button" class="xc-btn xc-btn-cancel" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="xc-btn xc-btn-primary" onclick="saveWebhooksDraft()">Save Webhooks</button>';
}
function addWebhookDraft() {
    WEBHOOKS_DRAFT.push({
        id: "wh_" + Date.now(),
        name: "Discord Alerts",
        type: "discord",
        url: "",
        enabled: true,
        events: ["expired", "expiring_soon", "connection_limit", "error", "recovered"]
    });
    renderWebhooksModal();
}
function saveWebhooksDraft() {
    var srv = new Server("saveWebhooks");
    srv.request({ webhooks: WEBHOOKS_DRAFT });
}
// Helper for mapping table badges (styled with Threadfin's native dark/cyan/green/gold palette)
function formatMappingSourceBadge(ch) {
    var parts = [];
    var src = ch["x-mapping-source"] || "";
    if (src === "manual" || ch["x-mapping-locked"]) {
        parts.push('<span class="xc-badge xc-badge-warn ms-1" title="Manual override locked">Manual</span>');
    }
    else if (src === "epg_channel_id") {
        parts.push('<span class="xc-badge xc-badge-active ms-1">EPG ID</span>');
    }
    else if (src === "tvg_id") {
        parts.push('<span class="xc-badge xc-badge-accent ms-1">TVG-ID</span>');
    }
    else if (src === "exact_name") {
        parts.push('<span class="xc-badge xc-badge-accent ms-1">Name</span>');
    }
    else if (src === "fuzzy") {
        var pct = Math.round((ch["x-mapping-confidence"] || 0) * 100);
        parts.push('<span class="xc-badge ms-1">Fuzzy ' + pct + '%</span>');
    }
    if (ch["backup_streams"] && ch["backup_streams"].length > 0) {
        parts.push('<span class="xc-badge xc-badge-accent ms-1" title="Automatic multi-provider failover">+' + ch["backup_streams"].length + ' failover</span>');
    }
    if (ch["xtream.tv.archive"] == 1) {
        parts.push('<span class="xc-badge ms-1" title="Catch-up available">Catch-up</span>');
    }
    return parts.join("");
}
