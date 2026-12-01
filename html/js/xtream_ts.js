// Native Xtream Codes UI: Provider Dashboard, Add/Edit Wizard Modal,
// Category Picker, EPG Fuzzy Review Queue, EPG Source Priority & Webhooks.
var XTREAM_TEST_CACHE = null;
var XTREAM_EDIT_ID = "";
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
            return '<span class="badge bg-success"><i class="fas fa-check-circle"></i> Active</span>';
        case "expiring_soon":
            return '<span class="badge bg-warning text-dark"><i class="fas fa-clock"></i> Expiring Soon</span>';
        case "expired":
            return '<span class="badge bg-danger"><i class="fas fa-times-circle"></i> Expired</span>';
        case "disabled":
            return '<span class="badge bg-danger"><i class="fas fa-ban"></i> Disabled</span>';
        case "connection_limit":
            return '<span class="badge bg-warning text-dark"><i class="fas fa-exclamation-triangle"></i> Conn Limit</span>';
        case "error":
            return '<span class="badge bg-danger"><i class="fas fa-exclamation-circle"></i> Error</span>';
        default:
            return '<span class="badge bg-secondary">Unknown</span>';
    }
}
function renderXtreamMenu(doc, interaction) {
    // Action buttons
    var addBtn = document.createElement("button");
    addBtn.className = "btn btn-primary me-2";
    addBtn.innerHTML = '<i class="fas fa-plus"></i> Add IPTV Provider';
    addBtn.onclick = function () { openXtreamProviderModal(""); };
    interaction.appendChild(addBtn);
    var refreshAllBtn = document.createElement("button");
    refreshAllBtn.className = "btn btn-outline-info me-2";
    refreshAllBtn.innerHTML = '<i class="fas fa-sync-alt"></i> Refresh All';
    refreshAllBtn.onclick = function () { refreshXtreamProvider(""); };
    interaction.appendChild(refreshAllBtn);
    var healthBtn = document.createElement("button");
    healthBtn.className = "btn btn-outline-success me-2";
    healthBtn.innerHTML = '<i class="fas fa-heartbeat"></i> Check Health';
    healthBtn.onclick = function () {
        var srv = new Server("checkXtreamHealth");
        srv.request({});
    };
    interaction.appendChild(healthBtn);
    var container = document.createElement("div");
    container.id = "xtream-dashboard";
    container.className = "container-fluid mt-3";
    var baseOrigin = window.location.origin;
    var endpointsBar = document.createElement("div");
    endpointsBar.className = "alert alert-dark border border-secondary d-flex flex-wrap gap-3 align-items-center mb-3";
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
        empty.className = "card text-bg-dark border-secondary text-center p-5";
        empty.innerHTML =
            '<h4>No Xtream Providers Configured</h4>' +
                '<p class="text-muted mb-3">Add your IPTV provider using server URL, username, and password — Threadfin will automatically import Live TV, EPG, optional Movies/Series, and map channels intelligently.</p>' +
                '<div><button class="btn btn-primary btn-lg" onclick="openXtreamProviderModal(\'\')"><i class="fas fa-plus"></i> Add IPTV Provider</button></div>';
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
        var maxCons = p["max_connections_override"] > 0 ? p["max_connections_override"] : (status["max_connections"] || 1);
        var activeCons = status["active_cons"] || 0;
        var pct = maxCons > 0 ? Math.min(100, Math.round((activeCons / maxCons) * 100)) : 0;
        var barClass = pct >= 90 ? "bg-danger" : (pct >= 70 ? "bg-warning" : "bg-info");
        var col = document.createElement("div");
        col.className = "col-md-6 col-xl-4";
        var errBanner = status["last_error"]
            ? '<div class="alert alert-danger py-1 px-2 mt-2 mb-0 small">' + escapeHtmlXtream(status["last_error"]) + '</div>'
            : '';
        var modes = [];
        if (p["import_live"])
            modes.push('<span class="badge bg-primary">Live (' + (stats["live_count"] || 0) + ')</span>');
        if (p["import_vod"])
            modes.push('<span class="badge bg-info text-dark">Movies (' + (stats["vod_count"] || 0) + ')</span>');
        if (p["import_series"])
            modes.push('<span class="badge bg-secondary">Series (' + (stats["series_count"] || 0) + ')</span>');
        col.innerHTML =
            '<div class="card text-bg-dark border-secondary h-100">' +
                '<div class="card-header d-flex justify-content-between align-items-center">' +
                '<div><span class="badge bg-secondary me-1">#' + (p["priority"] || 1) + '</span> <strong>' + escapeHtmlXtream(p["name"]) + '</strong></div>' +
                healthBadgeHtml(status["health_state"] || "unknown") +
                '</div>' +
                '<div class="card-body small">' +
                '<div class="mb-1 text-muted text-truncate"><i class="fas fa-server"></i> ' + escapeHtmlXtream(p["server_url"]) + ' &bull; <strong>' + escapeHtmlXtream(p["username"]) + '</strong></div>' +
                '<div class="mb-2 d-flex flex-wrap gap-1">' + modes.join(" ") + ' <span class="badge bg-dark border border-secondary">' + escapeHtmlXtream((p["stream_format"] || "ts").toUpperCase()) + '</span></div>' +
                '<div class="d-flex justify-content-between mb-1"><span>Expires:</span><strong>' + escapeHtmlXtream(formatUnixExpiry(status["exp_date"])) + '</strong></div>' +
                '<div class="d-flex justify-content-between mb-1"><span>Connections:</span><strong>' + activeCons + ' / ' + maxCons + '</strong></div>' +
                '<div class="progress mb-2" style="height:6px;"><div class="progress-bar ' + barClass + '" style="width:' + pct + '%"></div></div>' +
                '<div class="d-flex justify-content-between text-muted"><span>Last Sync:</span><span>' + escapeHtmlXtream(p["last.update"] || "Never") + '</span></div>' +
                '<div class="d-flex justify-content-between text-muted"><span>Health Check:</span><span>' + escapeHtmlXtream(p["last.health.check"] || "Never") + '</span></div>' +
                errBanner +
                '</div>' +
                '<div class="card-footer d-flex justify-content-between gap-2">' +
                '<button class="btn btn-sm btn-outline-light flex-fill" onclick="openXtreamProviderModal(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-edit"></i> Edit</button>' +
                '<button class="btn btn-sm btn-outline-info flex-fill" onclick="refreshXtreamProvider(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-sync-alt"></i> Refresh</button>' +
                '<button class="btn btn-sm btn-outline-danger" onclick="deleteXtreamProvider(\'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-trash"></i></button>' +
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
        '<div class="p-2">' +
            '<div class="row g-3">' +
            '<div class="col-md-6">' +
            '<label class="form-label">Provider Name</label>' +
            '<input type="text" class="form-control" id="xc-name" placeholder="My IPTV Provider" value="' + escapeHtmlXtream(nameVal) + '">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="form-label">Provider URL</label>' +
            '<input type="text" class="form-control" id="xc-url" placeholder="http://provider.example.com:8080" value="' + escapeHtmlXtream(urlVal) + '">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="form-label">Username</label>' +
            '<input type="text" class="form-control" id="xc-user" placeholder="username" value="' + escapeHtmlXtream(userVal) + '">' +
            '</div>' +
            '<div class="col-md-6">' +
            '<label class="form-label">Password</label>' +
            '<input type="password" class="form-control" id="xc-pass" placeholder="' + (existing ? 'Leave blank to keep existing encrypted password' : 'password') + '">' +
            '</div>' +
            '</div>' +
            '<div class="mt-3 d-flex align-items-center gap-3">' +
            '<button type="button" class="btn btn-outline-info" onclick="testXtreamCredentials()"><i class="fas fa-plug"></i> Test &amp; Load Categories</button>' +
            '<div id="xc-test-status" class="small"></div>' +
            '</div>' +
            '<hr class="my-3">' +
            '<h6>Import Content Types</h6>' +
            '<div class="row g-2 mb-3">' +
            '<div class="col-md-4"><div class="form-check form-switch"><input class="form-check-input" type="checkbox" id="xc-import-live"' + (importLive ? ' checked' : '') + '><label class="form-check-label" for="xc-import-live"><strong>Live TV</strong> (Enabled)</label></div></div>' +
            '<div class="col-md-4"><div class="form-check form-switch"><input class="form-check-input" type="checkbox" id="xc-import-vod"' + (importVod ? ' checked' : '') + '><label class="form-check-label" for="xc-import-vod"><strong>Movies</strong> (Optional)</label></div></div>' +
            '<div class="col-md-4"><div class="form-check form-switch"><input class="form-check-input" type="checkbox" id="xc-import-series"' + (importSeries ? ' checked' : '') + '><label class="form-check-label" for="xc-import-series"><strong>Series</strong> (Optional)</label></div></div>' +
            '</div>' +
            '<div class="mb-2 d-flex align-items-center gap-3">' +
            '<label class="form-label mb-0">Category Mode:</label>' +
            '<select id="xc-cat-mode" class="form-select form-select-sm w-auto" onchange="toggleXtreamCategoryPickers()">' +
            '<option value="selected"' + (catMode === 'selected' ? ' selected' : '') + '>Selected Categories Only (new upstream categories ignored)</option>' +
            '<option value="all"' + (catMode === 'all' ? ' selected' : '') + '>Import All Categories</option>' +
            '</select>' +
            '</div>' +
            '<div id="xc-categories-container" class="mb-3"></div>' +
            '<details class="border border-secondary rounded p-2 mt-2">' +
            '<summary class="fw-bold" style="cursor:pointer;">Advanced Options (Format, Priority, User-Agent, Refresh, .strm Export)</summary>' +
            '<div class="row g-2 mt-2">' +
            '<div class="col-md-3"><label class="form-label small">Stream Format</label><select id="xc-format" class="form-select form-select-sm"><option value="ts"' + (formatVal === 'ts' ? ' selected' : '') + '>MPEG-TS (.ts)</option><option value="m3u8"' + (formatVal === 'm3u8' ? ' selected' : '') + '>HLS (.m3u8)</option></select></div>' +
            '<div class="col-md-3"><label class="form-label small">Failover Priority</label><input type="number" min="1" class="form-control form-control-sm" id="xc-priority" value="' + prioVal + '"></div>' +
            '<div class="col-md-3"><label class="form-label small">Max Conns Override (0=auto)</label><input type="number" min="0" class="form-control form-control-sm" id="xc-max-cons" value="' + maxConnVal + '"></div>' +
            '<div class="col-md-3"><label class="form-label small">Buffer Mode</label><select id="xc-buffer" class="form-select form-select-sm"><option value=""' + (bufferVal === '' ? ' selected' : '') + '>Inherit Global</option><option value="-"' + (bufferVal === '-' ? ' selected' : '') + '>Pass-Through Proxy (-)</option><option value="ffmpeg"' + (bufferVal === 'ffmpeg' ? ' selected' : '') + '>FFmpeg</option><option value="vlc"' + (bufferVal === 'vlc' ? ' selected' : '') + '>VLC</option></select></div>' +
            '<div class="col-md-4"><label class="form-label small">Custom User-Agent</label><input type="text" class="form-control form-control-sm" id="xc-ua" placeholder="Threadfin/Xtream" value="' + escapeHtmlXtream(uaVal) + '"></div>' +
            '<div class="col-md-4"><label class="form-label small">Playlist Refresh (min, 0=global)</label><input type="number" min="0" class="form-control form-control-sm" id="xc-refresh-min" value="' + refIntVal + '"></div>' +
            '<div class="col-md-4"><label class="form-label small">EPG Refresh (min, 0=global)</label><input type="number" min="0" class="form-control form-control-sm" id="xc-epg-min" value="' + epgIntVal + '"></div>' +
            '<div class="col-md-4 d-flex align-items-end"><div class="form-check"><input class="form-check-input" type="checkbox" id="xc-enabled"' + (enabled ? ' checked' : '') + '><label class="form-check-label small" for="xc-enabled">Provider Enabled</label></div></div>' +
            '<div class="col-md-4 d-flex align-items-end"><div class="form-check"><input class="form-check-input" type="checkbox" id="xc-strm-enabled"' + (strmEnabled ? ' checked' : '') + '><label class="form-check-label small" for="xc-strm-enabled">Export .strm Library</label></div></div>' +
            '<div class="col-md-4"><label class="form-label small">.strm Export Path (optional)</label><input type="text" class="form-control form-control-sm" id="xc-strm-path" placeholder="Default: data/strm/<name>" value="' + escapeHtmlXtream(strmPath) + '"></div>' +
            '</div>' +
            '</details>' +
            '</div>';
    footer.innerHTML =
        '<button type="button" class="btn btn-secondary" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="btn btn-primary" onclick="submitXtreamProvider()"><i class="fas fa-download"></i> ' + (existing ? 'Save Provider' : 'Import Provider') + '</button>';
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
        statusEl.innerHTML = '<span class="text-info"><i class="fas fa-spinner fa-spin"></i> Connecting to provider...</span>';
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
            var cname = escapeHtmlXtream(c["category_name"]);
            var checked = selMap[cid] ? " checked" : "";
            return '<label class="d-block small xc-cat-item" data-name="' + cname.toLowerCase() + '">' +
                '<input type="checkbox" class="form-check-input me-1 xc-cat-' + prefix + '" value="' + escapeHtmlXtream(cid) + '"' + checked + '> ' + cname +
                '</label>';
        }).join("");
        return '<div class="border border-secondary rounded p-2 mb-2">' +
            '<div class="d-flex justify-content-between align-items-center mb-1">' +
            '<strong>' + title + ' (' + cats.length + ')</strong>' +
            '<div>' +
            '<input type="text" class="form-control form-control-sm d-inline-block w-auto me-1" placeholder="Filter..." oninput="filterXtreamCategoryList(this, \'' + prefix + '\')">' +
            '<button type="button" class="btn btn-sm btn-outline-secondary me-1" onclick="setAllXtreamCats(\'' + prefix + '\', true)">All</button>' +
            '<button type="button" class="btn btn-sm btn-outline-secondary" onclick="setAllXtreamCats(\'' + prefix + '\', false)">None</button>' +
            '</div>' +
            '</div>' +
            '<div id="xc-cat-list-' + prefix + '" style="max-height:150px;overflow-y:auto;">' + itemsHtml + '</div>' +
            '</div>';
    }
    container.innerHTML =
        buildSection("Live TV Categories", "live", liveCats, selLive) +
            buildSection("Movie (VOD) Categories", "vod", vodCats, selVod) +
            buildSection("Series Categories", "series", seriesCats, selSeries);
}
function filterXtreamCategoryList(input, prefix) {
    var q = (input.value || "").toLowerCase();
    var list = document.getElementById("xc-cat-list-" + prefix);
    if (!list)
        return;
    var labels = list.getElementsByClassName("xc-cat-item");
    for (var i = 0; i < labels.length; i++) {
        var el = labels[i];
        var name = el.getAttribute("data-name") || "";
        el.style.display = name.indexOf(q) >= 0 ? "" : "none";
    }
}
function setAllXtreamCats(prefix, checked) {
    var boxes = document.getElementsByClassName("xc-cat-" + prefix);
    for (var i = 0; i < boxes.length; i++) {
        var cb = boxes[i];
        if (cb.parentElement && cb.parentElement.style.display !== "none") {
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
        body.innerHTML = '<div class="alert alert-success">No medium-confidence fuzzy EPG matches waiting for review!</div>';
    }
    else {
        var rows = keys.map(function (id) {
            var s = queue[id];
            var pct = Math.round((s["confidence"] || 0) * 100);
            return '<tr>' +
                '<td><strong>' + escapeHtmlXtream(s["channel_name"]) + '</strong><br><small class="text-muted">' + escapeHtmlXtream(s["provider_name"]) + ' / ' + escapeHtmlXtream(s["group_title"]) + '</small></td>' +
                '<td>' + escapeHtmlXtream(s["candidate_display_name"]) + '<br><code>' + escapeHtmlXtream(s["candidate_xmltv_id"]) + '</code></td>' +
                '<td><span class="badge bg-warning text-dark">' + pct + '%</span></td>' +
                '<td class="text-end">' +
                '<button class="btn btn-sm btn-success me-1" onclick="sendEpgSuggestion(\'approve\', \'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-check"></i> Approve</button>' +
                '<button class="btn btn-sm btn-outline-secondary" onclick="sendEpgSuggestion(\'reject\', \'' + escapeHtmlXtream(id) + '\')"><i class="fas fa-times"></i></button>' +
                '</td>' +
                '</tr>';
        }).join("");
        body.innerHTML =
            '<p class="small text-muted">Approving a suggestion applies the EPG mapping and locks it as a manual override so refreshes will never overwrite it.</p>' +
                '<div class="table-responsive"><table class="table table-dark table-sm align-middle"><thead><tr><th>Channel</th><th>Suggested XMLTV Match</th><th>Confidence</th><th></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    }
    footer.innerHTML =
        '<button type="button" class="btn btn-secondary" data-bs-dismiss="modal">Close</button>' +
            (keys.length > 0 ? '<button type="button" class="btn btn-success" onclick="sendEpgSuggestion(\'approve_all\', \'\')"><i class="fas fa-check-double"></i> Approve All</button>' : '');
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
        return '<li class="list-group-item list-group-item-dark d-flex justify-content-between align-items-center">' +
            '<span><span class="badge bg-primary me-2">#' + (idx + 1) + '</span>' + escapeHtmlXtream(label) + '</span>' +
            '<div>' +
            '<button class="btn btn-sm btn-outline-light me-1" ' + (idx === 0 ? 'disabled' : '') + ' onclick="moveEpgPriority(' + idx + ', -1)"><i class="fas fa-arrow-up"></i></button>' +
            '<button class="btn btn-sm btn-outline-light" ' + (idx === EPG_PRIORITY_LIST.length - 1 ? 'disabled' : '') + ' onclick="moveEpgPriority(' + idx + ', 1)"><i class="fas fa-arrow-down"></i></button>' +
            '</div>' +
            '</li>';
    }).join("");
    body.innerHTML = '<p class="small text-muted">Sources are evaluated top-to-bottom. If a matched channel has 0 upcoming programs, Threadfin automatically falls back to the next source.</p>' +
        '<ul class="list-group">' + rows + '</ul>';
    footer.innerHTML =
        '<button type="button" class="btn btn-secondary" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="btn btn-primary" onclick="saveEpgSourcePriority()">Save Priority &amp; Re-Map</button>';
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
        return '<div class="border border-secondary rounded p-2 mb-2">' +
            '<div class="row g-2 align-items-center">' +
            '<div class="col-md-3"><input class="form-control form-control-sm" placeholder="Name" value="' + escapeHtmlXtream(wh.name) + '" onchange="WEBHOOKS_DRAFT[' + idx + '].name=this.value"></div>' +
            '<div class="col-md-2"><select class="form-select form-select-sm" onchange="WEBHOOKS_DRAFT[' + idx + '].type=this.value"><option value="discord"' + (wh.type === 'discord' ? ' selected' : '') + '>Discord</option><option value="generic"' + (wh.type !== 'discord' ? ' selected' : '') + '>Generic JSON</option></select></div>' +
            '<div class="col-md-5"><input class="form-control form-control-sm" placeholder="https://discord.com/api/webhooks/..." value="' + escapeHtmlXtream(wh.url) + '" onchange="WEBHOOKS_DRAFT[' + idx + '].url=this.value"></div>' +
            '<div class="col-md-2 text-end">' +
            '<input type="checkbox" class="form-check-input me-2"' + (wh.enabled ? ' checked' : '') + ' onchange="WEBHOOKS_DRAFT[' + idx + '].enabled=this.checked">' +
            '<button class="btn btn-sm btn-outline-danger" onclick="WEBHOOKS_DRAFT.splice(' + idx + ',1);renderWebhooksModal();"><i class="fas fa-trash"></i></button>' +
            '</div>' +
            '</div>' +
            '</div>';
    }).join("");
    body.innerHTML =
        '<p class="small text-muted">Receive alerts when an Xtream provider expires, nears expiration, hits max connections, errors out, or recovers.</p>' +
            listHtml +
            '<button class="btn btn-sm btn-outline-info mt-2" onclick="addWebhookDraft()"><i class="fas fa-plus"></i> Add Webhook</button>';
    footer.innerHTML =
        '<button type="button" class="btn btn-secondary" data-bs-dismiss="modal">Cancel</button>' +
            '<button type="button" class="btn btn-primary" onclick="saveWebhooksDraft()">Save Webhooks</button>';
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
// Helper for mapping table badges
function formatMappingSourceBadge(ch) {
    var parts = [];
    var src = ch["x-mapping-source"] || "";
    if (src === "manual" || ch["x-mapping-locked"]) {
        parts.push('<span class="badge bg-warning text-dark ms-1" title="Manual override locked">Manual</span>');
    }
    else if (src === "epg_channel_id") {
        parts.push('<span class="badge bg-success ms-1">EPG ID</span>');
    }
    else if (src === "tvg_id") {
        parts.push('<span class="badge bg-info text-dark ms-1">TVG-ID</span>');
    }
    else if (src === "exact_name") {
        parts.push('<span class="badge bg-primary ms-1">Name</span>');
    }
    else if (src === "fuzzy") {
        var pct = Math.round((ch["x-mapping-confidence"] || 0) * 100);
        parts.push('<span class="badge bg-secondary ms-1">Fuzzy ' + pct + '%</span>');
    }
    if (ch["backup_streams"] && ch["backup_streams"].length > 0) {
        parts.push('<span class="badge bg-dark border border-info text-info ms-1" title="Automatic multi-provider failover">+' + ch["backup_streams"].length + ' failover</span>');
    }
    if (ch["xtream.tv.archive"] == 1) {
        parts.push('<span class="badge bg-dark border border-secondary ms-1" title="Catch-up available">Catch-up</span>');
    }
    return parts.join("");
}
