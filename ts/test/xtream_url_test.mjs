import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { stripTypeScriptTypes } from "node:module";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const tsPath = path.resolve(__dirname, "..", "xtream_ts.ts");

function loadXtreamContext(extraGlobals = {}) {
  const tsSource = fs.readFileSync(tsPath, "utf8");
  const jsSource = stripTypeScriptTypes(tsSource);
  const ctx = vm.createContext({
    URL,
    URLSearchParams,
    decodeURIComponent,
    encodeURIComponent,
    parseInt,
    Math,
    Date,
    JSON,
    String,
    Object,
    Array,
    console,
    window: { location: { origin: "http://localhost:34400" } },
    SERVER: { settings: { files: { xtream: {} } } },
    getObjKeys: (o) => Object.keys(o || {}),
    showElement: () => {},
    Server: function () {
      this.request = () => {};
    },
    ...extraGlobals,
  });
  vm.runInContext(jsSource, ctx, { filename: "xtream_ts.ts" });
  return ctx;
}

test("parseXtreamLink extracts server, credentials, HLS format, and name from /playlist/ link", () => {
  const ctx = loadXtreamContext();
  assert.equal(typeof ctx.parseXtreamLink, "function");

  const parsed = JSON.parse(
    JSON.stringify(
      ctx.parseXtreamLink("http://domains.com/playlist/user/pass/m3u_plus?output=hls")
    )
  );
  assert.deepEqual(parsed, {
    serverUrl: "http://domains.com",
    username: "user",
    password: "pass",
    streamFormat: "m3u8",
    suggestedName: "domains.com",
  });
});

test("parseXtreamLink supports get.php query links, stream links, encoded credentials, basic auth, and plain base URLs", () => {
  const ctx = loadXtreamContext();
  const parse = (url) => JSON.parse(JSON.stringify(ctx.parseXtreamLink(url)));

  assert.deepEqual(
    parse("https://iptv.domains.com:8443/get.php?username=alice&password=p%40ss%21&type=m3u_plus&output=mpegts"),
    {
      serverUrl: "https://iptv.domains.com:8443",
      username: "alice",
      password: "p@ss!",
      streamFormat: "ts",
      suggestedName: "iptv.domains.com",
    }
  );

  assert.deepEqual(
    parse("http://line.provider.net:8080/live/myuser/mypass/470481.m3u8"),
    {
      serverUrl: "http://line.provider.net:8080",
      username: "myuser",
      password: "mypass",
      streamFormat: "m3u8",
      suggestedName: "line.provider.net",
    }
  );

  assert.deepEqual(
    parse("http://domains.com/panel/playlist/user%40mail.com/pa%2Fss/m3u_plus?output=ts"),
    {
      serverUrl: "http://domains.com/panel",
      username: "user@mail.com",
      password: "pa/ss",
      streamFormat: "ts",
      suggestedName: "domains.com",
    }
  );

  assert.deepEqual(
    parse("http://bob:sec%3Aret@tv.example.org:2095/player_api.php"),
    {
      serverUrl: "http://tv.example.org:2095",
      username: "bob",
      password: "sec:ret",
      suggestedName: "tv.example.org",
    }
  );

  assert.deepEqual(
    parse("http://domains.com:8080"),
    {
      serverUrl: "http://domains.com:8080",
      suggestedName: "domains.com",
    }
  );

  assert.deepEqual(
    parse('"http://domains.com/playlist/user/pass/m3u_plus?output=hls"'),
    {
      serverUrl: "http://domains.com",
      username: "user",
      password: "pass",
      streamFormat: "m3u8",
      suggestedName: "domains.com",
    }
  );
});

function createMockFormElements(initial = {}) {
  const elements = {};
  const ids = [
    "xc-quick-link",
    "xc-name",
    "xc-url",
    "xc-user",
    "xc-pass",
    "xc-format",
    "xc-test-status",
    "popup_header",
    "popup-custom",
    "popup_footer",
    "xc-cat-mode",
    "xc-categories-container",
  ];
  for (const id of ids) {
    elements[id] = {
      id,
      value: initial[id] !== undefined ? initial[id] : "",
      innerHTML: "",
      textContent: "",
      style: {},
    };
  }
  if (initial["xc-format"] === undefined) {
    elements["xc-format"].value = "ts";
  }
  return {
    elements,
    document: {
      getElementById: (id) => elements[id] || null,
    },
  };
}

test("applyXtreamLinkToForm populates provider fields from playlist URL, preserves custom name/format when omitted, and ignores plain server URLs", () => {
  const { elements, document } = createMockFormElements();
  const ctx = loadXtreamContext({ document });

  assert.equal(typeof ctx.applyXtreamLinkToForm, "function");

  // 1. Plain server URL without credentials should NOT trigger auto-fill or clobber fields
  elements["xc-user"].value = "existing-user";
  assert.equal(ctx.applyXtreamLinkToForm("http://domains.com:8080"), false);
  assert.equal(elements["xc-user"].value, "existing-user");
  assert.equal(elements["xc-name"].value, "");

  // 2. Full playlist link populates URL, user, pass, format (hls -> m3u8), and blank name
  const applied = ctx.applyXtreamLinkToForm(
    "http://domains.com/playlist/user/pass/m3u_plus?output=hls"
  );
  assert.equal(applied, true);
  assert.equal(elements["xc-url"].value, "http://domains.com");
  assert.equal(elements["xc-user"].value, "user");
  assert.equal(elements["xc-pass"].value, "pass");
  assert.equal(elements["xc-format"].value, "m3u8");
  assert.equal(elements["xc-name"].value, "domains.com");
  assert.match(elements["xc-test-status"].innerHTML, /Auto-filled/i);

  // 3. Subsequent link when user already set a custom Provider Name and URL omits output= keeps both
  elements["xc-name"].value = "My Main IPTV";
  const applied2 = ctx.applyXtreamLinkToForm(
    "http://backup.example.net:8080/player_api.php?username=u2&password=p2"
  );
  assert.equal(applied2, true);
  assert.equal(elements["xc-url"].value, "http://backup.example.net:8080");
  assert.equal(elements["xc-user"].value, "u2");
  assert.equal(elements["xc-pass"].value, "p2");
  assert.equal(elements["xc-format"].value, "m3u8"); // preserved since output= wasn't in link
  assert.equal(elements["xc-name"].value, "My Main IPTV"); // preserved since non-empty
});

test("openXtreamProviderModal renders quick-fill playlist link input and paste/change handlers", () => {
  const { elements, document } = createMockFormElements();
  const ctx = loadXtreamContext({ document });

  ctx.openXtreamProviderModal("");
  assert.match(elements["popup-custom"].innerHTML, /id="xc-quick-link"/);
  assert.match(elements["popup-custom"].innerHTML, /handleXtreamUrlPaste/);
});

test("compiled html/js/xtream_ts.js exposes matching parseXtreamLink behavior", () => {
  const jsPath = path.resolve(__dirname, "..", "..", "html", "js", "xtream_ts.js");
  const jsSource = fs.readFileSync(jsPath, "utf8");
  const ctx = vm.createContext({ URL, URLSearchParams, decodeURIComponent });
  vm.runInContext(jsSource, ctx, { filename: "xtream_ts.js" });

  const parsed = JSON.parse(
    JSON.stringify(
      ctx.parseXtreamLink("http://domains.com/playlist/user/pass/m3u_plus?output=hls")
    )
  );
  assert.deepEqual(parsed, {
    serverUrl: "http://domains.com",
    username: "user",
    password: "pass",
    streamFormat: "m3u8",
    suggestedName: "domains.com",
  });
});
