// Speedtest window: Test, History, Schedule, Metrics. State comes from
// GET api/state (every 2 s, every 0.5 s during a test); changes are POSTs.
(function () {
  "use strict";

  var ICONS = {
    logo: "M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0",
    test: "M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0",
    history: "M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5M12 7v5l3 2",
    schedule: "M8 2v4M16 2v4M3 10h18M5 4h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z",
    metrics: "M22 12h-4l-3 9L9 3l-3 9H2",
    down: "M12 4v14M6 12l6 6 6-6",
    up: "M12 20V6M6 12l6-6 6 6",
    tick: "M5 12l5 5 9-10",
    cross: "M6 6l12 12M18 6L6 18",
    play: "M8 5l11 7-11 7z",
    dot: "M12 12h.01",
    file: "M12 4v12M7 11l5 5 5-5M5 20h14",
    copy: "M9 9h11v11H9zM5 15H4V4h11v1",
    renew: "M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"
  };
  var PAGES = [
    { id: "test", label: "Test" },
    { id: "history", label: "History" },
    { id: "schedule", label: "Schedule" },
    { id: "metrics", label: "Metrics" }
  ];
  var NAMES = { cloudflare: "Cloudflare", iperf3: "iperf3", both: "Both" };
  var EVERY = { 30: "30 min", 60: "1 h", 180: "3 h", 360: "6 h", 720: "12 h", 1440: "24 h" };
  var LOST = "Connection to Speedtest lost. Retrying…";
  var WARNINGS = {
    config_reset: "Settings were unreadable and have been reset. A copy was kept as config.json.bad.",
    data_fallback: "The Speedtest shared folder was not found. Results are stored in the app folder for now."
  };
  var SLOW = "Less than half the usual download speed";
  var ARC = "M60.4 239.6A127 127 0 1 1 239.6 239.6";

  var app = document.getElementById("app");
  var narrow = window.matchMedia ? window.matchMedia("(max-width: 820.98px)") : { matches: false }; // one column, see app.css
  var status = document.getElementById("status");
  var state = null, lastJSON = "", timer = null;
  var changes = 0, queue = Promise.resolve(); // POSTs, one at a time
  var ui = {
    provider: null, server: null, error: "", busy: false, said: null, schedServer: null, scale: 1000,
    histProvider: "all", histDays: 30, history: null, historyKey: "", historyError: false, misses: 0, lastResultID: 0,
    preview: "", copied: "", confirm: "", confirmTimer: null,
    list: null, custom: "" // server field: its open list ({ id, at }), the one being typed in
  };

  // ---------- Helpers ----------
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }
  function icon(name, size, width) {
    return '<svg width="' + (size || 18) + '" height="' + (size || 18) + '" viewBox="0 0 24 24" fill="none" ' +
      'stroke="currentColor" stroke-width="' + (width || 1.8) + '" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      '<path d="' + ICONS[name] + '"></path></svg>';
  }
  function mbps(bps) {
    var v = bps / 1e6;
    return v >= 10 ? v.toFixed(1) : v.toFixed(2);
  }
  function mean(bps) { return bps >= 100e6 ? (bps / 1e6).toFixed(0) : mbps(bps); }
  function ms(v) { return v >= 10 ? v.toFixed(0) : v.toFixed(1); }
  function pad(n) { return (n < 10 ? "0" : "") + n; }
  function hhmm(d) { return pad(d.getHours()) + ":" + pad(d.getMinutes()); }
  var MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  function day(d) { return MONTHS[d.getMonth()] + " " + d.getDate(); }
  function date(iso) { var d = new Date(iso); return day(d) + " · " + hhmm(d); }
  function isToday(iso) { return new Date(iso).toDateString() === new Date().toDateString(); }
  function when(iso) { return isToday(iso) ? "Today " + hhmm(new Date(iso)) : date(iso); }
  function short(iso) { return isToday(iso) ? hhmm(new Date(iso)) : date(iso); }
  function inMin(iso) {
    var m = Math.round((new Date(iso).getTime() - Date.now()) / 60000);
    if (m < 1) return "now";
    if (m < 60) return "in " + m + " min";
    var h = Math.floor(m / 60);
    return "in " + h + " h" + (m % 60 ? " " + (m % 60) + " min" : "");
  }
  function agoS(iso) {
    var s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
    if (s < 60) return s + " s ago";
    if (s < 3600) return Math.floor(s / 60) + " min ago";
    if (s < 86400) return Math.floor(s / 3600) + " h ago";
    return Math.floor(s / 86400) + " d ago";
  }
  // A control is enabled (true), not available (false) or on hold for a moment
  // ("wait": a test or a request in progress). On hold, it keeps the focus.
  function dis(on) { return on === "wait" ? ' aria-disabled="true"' : on ? "" : " disabled"; }
  function can(free) { return state.canEdit && (free ? true : "wait"); }
  function seg(action, items, current, label, cls, enabled) {
    return '<div class="seg' + (cls ? " " + cls : "") + '" role="group" aria-label="' + esc(label) + '">' +
      items.map(function (it) {
        return '<button type="button" data-action="' + action + '" data-v="' + esc(it[0]) + '" aria-pressed="' +
          (String(it[0]) === String(current)) + '"' + dis(enabled === undefined || enabled) + ">" + esc(it[1]) + "</button>";
      }).join("") + "</div>";
  }
  function sw(action, on, label, enabled) {
    return '<button type="button" class="switch" role="switch" aria-checked="' + !!on + '" aria-label="' + esc(label) +
      '" data-action="' + action + '"' + dis(enabled) + "></button>";
  }

  // serverField is a dropdown of the preset servers. Its last entry, Custom
  // server, turns it into a text field that keeps the list at hand. id is the
  // data-action of the field: "server" or "schedserver".
  var CUSTOM = "Custom server…";
  function typed(id, value) { return ui.custom === id || state.iperfPresets.indexOf(value) < 0; }
  function serverField(id, value, enabled) {
    if (enabled !== true && ui.list && ui.list.id === id) ui.list = null; // a test has started
    var open = ui.list && ui.list.id === id, own = typed(id, value);
    var combo = ' role="combobox" aria-label="iperf3 server" aria-haspopup="listbox" aria-expanded="' + !!open + '" data-combo="' + id + '"' +
      (open ? ' aria-controls="servers" aria-activedescendant="server' + ui.list.at + '"' : "") + dis(enabled);
    return '<div class="combo' + (open ? " open" : "") + '" data-key="combo-' + id + '">' + (own
      ? '<input class="input" data-action="' + id + '" placeholder="host:port" autocomplete="off" spellcheck="false" value="' + esc(value) + '"' +
        combo + (enabled === "wait" ? " readonly" : "") + '><button type="button" class="arrow" tabindex="-1" aria-label="Show servers" data-action="list" data-v="' + id + '"' + dis(enabled) + "></button>"
      : '<button type="button" class="select" title="' + esc(value) + '" data-action="list" data-v="' + id + '"' + combo + '><span class="cut">' + esc(value) + "</span></button>") +
      (open ? '<ul class="list" id="servers" role="listbox" aria-label="iperf3 server">' + state.iperfPresets.concat(CUSTOM).map(function (s, i, all) {
        var last = i === all.length - 1, on = last ? own : !own && s === value;
        return '<li class="opt' + (i === ui.list.at ? " at" : "") + (last ? " last" : "") + '" id="server' + i + '" role="option" aria-selected="' + on +
          '" data-action="option" data-v="' + i + '"><span class="grow">' + esc(s) + "</span>" + (on ? icon("tick", 14, 2.4) : "") + "</li>";
      }).join("") + "</ul>" : "") + "</div>";
  }
  function combo(id) { return document.querySelector('[data-combo="' + id + '"]'); }
  function openList(id) {
    var i = state.iperfPresets.indexOf(combo(id).value || combo(id).textContent);
    ui.list = { id: id, at: i < 0 || ui.custom === id ? state.iperfPresets.length : i };
    render();
    combo(id).focus();
    if (window.matchMedia && window.matchMedia("(max-width: 1099.98px)").matches) document.getElementById("servers").scrollIntoView({ block: "nearest" });
  }
  function closeList() { if (ui.list) { ui.list = null; render(); } }
  function choose(i) {
    var id = ui.list.id, v = state.iperfPresets[i];
    ui.list = null;
    ui.custom = v === undefined ? id : "";
    if (v !== undefined && id === "server") ui.server = v;
    else if (v !== undefined) { ui.schedServer = v; sched({ iperfServer: v }); }
    render();
    combo(id).focus();
    if (v === undefined) combo(id).select();
  }

  // failure explains a failed test: where (phase), a few words (short) and a
  // sentence. Results of 1.0.0 only have the raw error, "phase: message".
  var CODES = [
    ["server_busy", /busy/i], ["host_not_found", /no such host|lookup /i], ["refused", /refused/i],
    ["http_refused", /HTTP \d{3}/], ["no_network", /unreachable|no route/i], ["timeout", /timeout|timed out|deadline/i],
    ["no_data", /no data/i]
  ];
  function failure(r) {
    var raw = String(r.error), code = r.code, at = r.server || "this address", http = /HTTP (\d{3})/.exec(raw);
    if (!code || code === "internal") CODES.some(function (c) { if (c[1].test(raw)) code = c[0]; return !!code; });
    // Cloudflare has no address to correct: its name not found means no network.
    if (code === "host_not_found" && r.provider === "cloudflare") code = "no_network";
    var t = {
      no_network: ["No network", "The NAS could not reach the test server. Check its internet connection."],
      host_not_found: ["Server not found", 'Server "' + at.replace(/^\[(.*)\].*$|^([^:]*):[\d-]+$/, "$1$2") + '" not found. Check the address.'],
      refused: r.provider === "cloudflare" ? ["Connection refused", "Cloudflare refused the connection. Try again later."]
        : ["Connection refused", "No iperf3 server answered at " + at + ". Is iperf3 -s running?"],
      server_busy: ["Server busy", "This iperf3 server is busy. Try again in a few minutes or choose another server."],
      timeout: ["No answer", "The test server did not answer in time. Try again later."],
      http_refused: ["Refused", "Cloudflare refused the test" + (http ? " (HTTP " + http[1] + ")" : "") + ". Try again later."],
      no_data: ["No data", "The test server sent no data. Try again later."],
      bad_server: ["Unexpected answer", "This server did not answer like an iperf3 server. Check the address or try another server."]
    }[code] || ["Test failed", "The test failed: " + raw.replace(/^(ping|download|upload): /, "")];
    return { phase: r.phase || raw.split(":")[0], short: t[0], text: t[1] };
  }

  // Data moved by a test: 10 s each way at the speeds of the last good result.
  function perRun(provider) {
    var r = [state.last[provider]].concat(state.recent).filter(function (r) { return r && r.provider === provider && !r.error && r.down; })[0];
    return r ? (r.down + r.up) * 10 / 8 : 0;
  }
  function size(bytes) {
    var gb = bytes / 1e9;
    return gb >= 10 ? Math.round(gb) + " GB" : gb >= 0.95 ? +gb.toFixed(1) + " GB" : Math.max(1, +(gb * 1000).toPrecision(2)) + " MB";
  }
  // perDay: all the slots of a day outside the quiet hours. A provider never
  // tested counts like the other one, or like a 1 Gbps line.
  function perDay(s) {
    var runs = 0, a = perRun("cloudflare"), b = perRun("iperf3"), guess = 2.5e9;
    for (var min = 0; min < 1440; min += s.every) {
      var h = Math.floor(min / 60), from = s.quietFrom, to = s.quietTo;
      if (!s.quietOn || from === to || !(from < to ? h >= from && h < to : h >= from || h < to)) runs++;
    }
    var known = s.provider === "both" ? a || b : s.provider === "iperf3" ? b : a;
    var one = !known ? guess * (s.provider === "both" ? 2 : 1) : s.provider === "both" ? (a || b) + (b || a) : known;
    return "Up to " + size(one * Math.max(1, runs)) + " a day" + (known ? "" : " at 1 Gbps");
  }

  // Theme: follow FygoOS (same origin through the gateway), else the browser.
  function applyTheme() {
    var dark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
    try {
      if (window.parent !== window) dark = window.parent.document.body.getAttribute("theme-mode") === "dark";
    } catch (e) { /* not in a FygoOS window */ }
    document.documentElement.classList.toggle("dark", dark);
  }
  function watchTheme() {
    applyTheme();
    try {
      if (window.parent !== window) {
        new MutationObserver(applyTheme).observe(window.parent.document.body, { attributes: true, attributeFilter: ["theme-mode"] });
        return;
      }
    } catch (e) { /* not in a FygoOS window */ }
    if (window.matchMedia) window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", applyTheme);
  }

  // ---------- Server ----------
  function api(path, body) {
    var opts = body === undefined ? { cache: "no-store" } : {
      method: "POST", cache: "no-store",
      headers: { "Content-Type": "application/json", "X-Requested-With": "speedtest" },
      body: JSON.stringify(body)
    };
    return fetch("api/" + path, opts).catch(function () { throw new Error("Speedtest did not answer. Try again."); }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (data) {
        if (!r.ok) throw new Error(data.error || "Request failed.");
        return data;
      });
    });
  }
  function setState(s) {
    state = s;
    if (ui.provider === null) ui.provider = s.config.provider;
    if (ui.server === null) ui.server = s.config.iperfServer;
    // A finished test: reload the history.
    var newest = 0;
    Object.keys(s.last).forEach(function (k) { newest = Math.max(newest, s.last[k].id); });
    if (newest !== ui.lastResultID) { ui.lastResultID = newest; ui.historyKey = ""; }
  }
  function refresh() {
    var n = changes;
    return api("state").then(function (s) {
      var json = JSON.stringify(s), lost = ui.misses > 2;
      ui.misses = 0;
      if (n !== changes) return; // older than the last change
      if (json !== lastJSON || lost) { lastJSON = json; setState(s); render(); }
    }).catch(function () { // keep the last state
      if (++ui.misses === 3) render();
    }).then(schedule);
  }
  function schedule() {
    clearTimeout(timer);
    timer = setTimeout(refresh, state && state.live.running ? 500 : 2000);
  }
  // change sends a POST and shows the new state. Changes made in a row (a field
  // left by a click on a button) go one after the other: body may be a function,
  // called when its turn comes. Tests are not queued twice.
  function change(path, body) {
    var test = path !== "settings";
    if (test && ui.busy) return Promise.resolve();
    if (test) { ui.busy = true; render(); }
    queue = queue.then(function () {
      changes++; ui.error = "";
      return api(path, typeof body === "function" ? body() : body);
    }).then(function (s) {
      ui.schedServer = null; lastJSON = JSON.stringify(s); setState(s);
    }).catch(function (e) { ui.error = e.message; }).then(function () {
      changes++;
      if (test) ui.busy = false;
      render(!!ui.error);
      if (test && ui.error) refresh(); else schedule(); // a test may have started all the same
    });
    return queue;
  }
  function settings(body) { return change("settings", body); }
  function loadHistory() {
    var key = ui.histDays + ":" + ui.lastResultID;
    if (key === ui.historyKey) return;
    ui.historyKey = key;
    // Not retried by itself on an error: Try again does.
    api("history?days=" + ui.histDays).then(function (list) { if (key === ui.historyKey) done(list, false); })
      .catch(function () { if (key === ui.historyKey) done(null, true); });
    function done(list, failed) {
      var a = document.activeElement, retry = a && a.getAttribute("data-action") === "retry";
      ui.history = list; ui.historyError = failed; render();
      if (retry && !failed) document.querySelector(".tablecard").focus(); // the button is gone
    }
  }
  function loadPreview() {
    if (!state || !state.canEdit) return;
    fetch("api/metrics-preview", { cache: "no-store" }).then(function (r) { return r.ok ? r.text() : ""; })
      .then(function (t) { if (t !== ui.preview) { ui.preview = t; render(); } }).catch(function () {});
  }

  function page() {
    var h = location.hash.replace("#", "");
    return PAGES.some(function (p) { return p.id === h; }) ? h : "test";
  }

  // ---------- Shell ----------
  // render draws the page. reset: also put back the saved value of a list in use.
  function render(reset) {
    if (!state) {
      if (ui.misses > 2) app.innerHTML = '<div class="empty lost" role="alert">' + LOST + "</div>";
      return;
    }
    var p = page();
    if (p === "history") loadHistory();
    var moves = follow();
    var body = { test: testPage, history: historyPage, schedule: schedulePage, metrics: metricsPage }[p]();
    var t = document.createElement("template");
    t.innerHTML = side(p) + '<div class="main" data-key="' + p + '">' + body + "</div>";
    sync(app, t.content, reset);
    if (p === "history") drawChart();
    if (moves) animate();
    announce();
  }

  // sync makes the children of "to" look like those of "from" and keeps the
  // nodes: focus, scroll position and clicks in progress survive an update.
  // Nodes are paired in order, by data-key, id or first class; they never move.
  function sync(to, from, reset) {
    var left = {}, at = to.firstChild;
    function drop() { var n = at; at = at.nextSibling; left[nodeKey(n)]--; to.removeChild(n); }
    for (var c = at; c; c = c.nextSibling) left[nodeKey(c)] = (left[nodeKey(c)] || 0) + 1;
    Array.prototype.slice.call(from.childNodes).forEach(function (n) {
      var key = nodeKey(n);
      if (!left[key]) { to.insertBefore(n, at); return; }
      while (nodeKey(at) !== key) drop();
      var old = at;
      at = at.nextSibling; left[key]--;
      syncNode(old, n, reset);
    });
    while (at) drop();
  }
  function nodeKey(n) {
    if (n.nodeType !== 1) return n.nodeName;
    return n.nodeName + ":" + (n.getAttribute("data-key") || n.id || (n.getAttribute("class") || "").split(" ")[0]);
  }
  function syncNode(old, n, reset) {
    if (n.nodeType !== 1) { if (old.data !== n.data) old.data = n.data; return; }
    if (n.id === "chart") { old.setAttribute("aria-label", n.getAttribute("aria-label")); return; } // see drawChart
    var i, a;
    for (i = old.attributes.length - 1; i >= 0; i--) if (!n.hasAttribute(old.attributes[i].name)) old.removeAttribute(old.attributes[i].name);
    for (i = 0; i < n.attributes.length; i++) { a = n.attributes[i]; if (old.getAttribute(a.name) !== a.value) old.setAttribute(a.name, a.value); }
    sync(old, n, reset);
    if ((n.tagName === "INPUT" || n.tagName === "SELECT") && old.value !== n.value &&
      (old !== document.activeElement || (reset && n.tagName === "SELECT"))) old.value = n.value;
  }

  // announce tells screen readers about a new phase, not about every number.
  function announce() {
    var l = state.live, now = l.running ? l.provider + ":" + l.phase : "";
    if (now === ui.said) return;
    var first = ui.said === null, text = "";
    ui.said = now;
    if (l.running) text = NAMES[l.provider] + " test: " + l.phase;
    else if (!first) text = l.stopped ? "Test stopped, not saved" : l.partial && l.partial.error ? "Test failed. " + failure(l.partial).text : "Test finished";
    if (text) status.textContent = text;
  }
  function side(current) {
    var s = state.config.schedule, next = state.nextRun;
    var tip = s.on && next ? "Next auto run " + hhmm(new Date(next)) : "Auto runs off";
    return '<nav class="side" aria-label="Sections"><div class="logo">' +
      '<svg width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" role="img" aria-label="Speedtest"><path d="' +
      ICONS.logo + '"></path></svg></div>' +
      PAGES.map(function (p) {
        return '<a href="#' + p.id + '" aria-label="' + p.label + '" title="' + p.label + '"' +
          (p.id === current ? ' aria-current="page"' : "") + ">" + icon(p.id, 20) + "</a>";
      }).join("") +
      '<div class="grow"></div><span class="dot' + (s.on && next ? " on" : "") + '" role="img" aria-label="' + esc(tip) +
      '" title="' + esc(tip) + '"><span></span></span></nav>';
  }
  function top(title, right) {
    return '<header class="top"><h1>' + title + '</h1><div class="grow"></div>' +
      (state.canEdit ? "" : '<span class="chip">View only</span>') + (right || "") + "</header>";
  }
  // content is the body of a page, under the messages that apply to all pages.
  function content(body) {
    var list = [];
    if (ui.misses > 2) return '<div class="content"><div class="notices"><div class="notice bad" role="alert">' + LOST + "</div></div>" + body + "</div>";
    if (ui.error) list.push(["bad", ui.error]);
    (state.warnings || []).forEach(function (w) { if (WARNINGS[w]) list.push(["warn", WARNINGS[w]]); });
    if (!state.canEdit) list.push(["info", "View only. To run tests or change settings, open Speedtest from the FygoOS desktop as an admin."]);
    return '<div class="content">' + (list.length ? '<div class="notices' + (list.length > 1 ? " many" : "") + '">' + list.map(function (n) {
      return '<div class="notice ' + n[0] + '" data-key="' + esc(n[1]) + '"' + (n[0] === "bad" ? ' role="alert"' : "") + ">" + esc(n[1]) + "</div>";
    }).join("") + "</div>" : "") + body + "</div>";
  }

  // ---------- Test ----------
  // No margin: a 1 Gbps line, at 950 Mbps for a moment, stays on the 1 Gbps dial.
  function niceScale(v) {
    var steps = [100, 250, 500, 1000, 2500, 5000, 10000, 25000, 100000];
    for (var i = 0; i < steps.length; i++) if (v <= steps[i]) return steps[i];
    return steps[steps.length - 1];
  }
  // series: which test of an automatic run is in progress, "" for a single test.
  function series(live) {
    return live.total > 1 ? "Test " + live.index + " of " + live.total + " · " + NAMES[live.provider] : "";
  }
  // The gauge moves towards the last rate of the server on every frame, instead
  // of jumping at each answer. Between download and upload it pauses: the
  // download result stays (HOLD), falls to zero (FALL), then the label says
  // Upload for a moment (REST) before the upload moves. Only the display waits:
  // the test goes on meanwhile. rate and pct are what is on screen.
  var HOLD = 450, FALL = 350, REST = 200;
  var EASE = 250, FAST = 60; // ms to cover 63 % of the way: to a new rate, in the pause and at the end
  var still = window.matchMedia ? window.matchMedia("(prefers-reduced-motion: reduce)") : { matches: false };
  var gauge = { test: "", phase: "", since: 0, paused: false, elapsed: 0, rate: 0, pct: 0, up: false, last: 0, frame: 0 };
  // follow moves the gauge to where it is now and tells whether it still moves.
  function follow() {
    var g = gauge, live = state.live, now = performance.now(), dt = g.frame ? now - g.last : 0;
    var test = live.running ? live.provider + ":" + (live.index || 0) : "", phase = live.running ? live.phase : "";
    var pause = -1; // ms since the pause started
    g.last = now;
    if (test && test === g.test && phase === "upload" && (g.phase === "download" || g.since)) {
      if (!g.since) g.since = now;
      pause = now - g.since;
      if (pause < HOLD + FALL) phase = "download";
      else if (pause >= HOLD + FALL + REST) { g.since = 0; pause = -1; }
    } else g.since = 0;
    var moving = phase === "download" || phase === "upload";
    if (g.test !== test || g.phase !== phase) {
      g.test = test; g.phase = phase;
      if (moving) { g.rate = g.pct = 0; g.up = phase === "upload"; }
    }
    g.paused = pause >= 0;
    if (!g.paused || phase === "upload") g.elapsed = live.elapsed;
    var target = !moving || pause >= HOLD ? 0 : pause >= 0 ? live.partial.down : live.rate;
    if (moving && target / 1e6 > ui.scale) ui.scale = niceScale(target / 1e6);
    var pct = Math.min(100, target / 1e4 / ui.scale);
    var k = still.matches || page() !== "test" ? 1 : 1 - Math.exp(-dt / (target && pause < 0 ? EASE : FAST));
    g.rate += (target - g.rate) * k;
    g.pct += (pct - g.pct) * k;
    if (target ? Math.abs(g.pct - pct) < 0.05 && Math.abs(g.rate - target) <= target / 1e4 : g.pct < 0.5) { g.rate = target; g.pct = pct; }
    return pause >= 0 || g.rate !== target || g.pct !== pct;
  }
  // animate draws the frames between two renders, while something moves.
  function animate() {
    if (gauge.frame || page() !== "test") return;
    gauge.frame = requestAnimationFrame(function () {
      var phase = gauge.phase, more = follow();
      gauge.frame = 0;
      if (gauge.phase !== phase) { render(); return; }
      var arc = document.getElementById("arc");
      if (!arc) return;
      arc.setAttribute("stroke-dasharray", dash());
      arc.setAttribute("visibility", gauge.pct ? "visible" : "hidden");
      if (phase === "download" || phase === "upload") {
        document.getElementById("rate").textContent = mbps(gauge.rate);
        var card = document.getElementById("live");
        if (card) card.textContent = mbps(gauge.rate);
      }
      if (more) animate();
    });
  }
  function dash() { return gauge.pct.toFixed(2) + " 200"; }

  function testPage() {
    var live = state.live, running = live.running, p = running ? live.provider : ui.provider;
    // Stopped: the values measured so far stay, though they are not saved.
    var part = live.partial || {}, stopped = !running && live.stopped && (live.provider || part.provider) === p;
    var last = state.last[p], shown = running || stopped ? part : (last || null);
    var phase = running ? gauge.phase : "done"; // the live one, but for the pause
    var order = ["ping", "download", "upload"], at = order.indexOf(phase);
    var measured = shown ? [shown.ping, shown.down, shown.up] : [];

    // Steps: done / now / failed / waiting. A failed test names its phase
    // ("download: …").
    var failedAt = !running && !stopped && shown && shown.error ? order.indexOf(failure(shown).phase) : -1;
    var steps = order.map(function (s, i) {
      var st = "";
      if (stopped) st = measured[i] && i !== order.indexOf(part.phase) ? "ok" : "";
      else if (running) st = i < at ? "ok" : i === at ? "now" : "";
      else if (shown && shown.error) st = i === failedAt ? "bad" : measured[i] ? "ok" : "";
      else if (shown) st = "ok";
      var ic = st === "ok" ? "tick" : st === "now" ? "play" : st === "bad" ? "cross" : "dot";
      return '<span class="chip ' + st + '">' + icon(ic, 12, 2.6) + s.charAt(0).toUpperCase() + s.slice(1) + "</span>";
    }).join("");
    var status;
    if (running) status = phase.charAt(0).toUpperCase() + phase.slice(1) + " · " + Math.floor(gauge.elapsed) + " s";
    else if (stopped) status = "Stopped · not saved";
    else if (shown && shown.error) status = '<span class="bad">Failed · ' + short(shown.time) + "</span>";
    else if (shown) status = "Done · " + short(shown.time);
    else status = "Ready";

    var note = running ? series(live) : "";
    note = note ? '<div class="note muted">' + esc(note) + "</div>"
      : !running && !stopped && shown && shown.error ? '<div class="note bad" title="' + esc(failure(shown).text + " (" + shown.error + ")") + '">' + esc(failure(shown).text) + "</div>" : "";

    // Gauge: the live rate during download/upload, else how the test ended. The
    // results are in the cards.
    var moving = phase === "download" || phase === "upload";
    var name = phase === "upload" ? "Upload" : phase === "ping" ? "Ping" : "Download";
    var end = running || !shown ? "" : stopped ? "Stopped" : shown.error ? "Failed" : "Done";
    if (!running) ui.scale = niceScale(Math.max(shown && (stopped || !shown.error) ? shown.down / 1e6 : 0, 100));
    var big = end || (moving ? mbps(gauge.rate) : "—");
    var color = gauge.up ? "var(--up)" : "var(--accent)";
    var scale = ui.scale >= 1000 ? ui.scale / 1000 + " Gbps" : ui.scale + " Mbps";

    var edit = can(!ui.busy), free = can(!ui.busy && !running);
    var server = p === "iperf3"
      ? serverField("server", ui.server, free)
      : '<button type="button" class="btn" disabled title="Nearest Cloudflare site" style="min-width:150px">Auto</button>';
    var controls = '<div class="controls">' +
      seg("provider", [["cloudflare", "Cloudflare"], ["iperf3", "iperf3"]], p, "Provider", "lg", free) +
      server + '<div class="grow"></div>' +
      (running
        ? '<button type="button" class="btn primary" data-action="stop" style="min-width:120px"' + dis(edit) + ">Stop</button>"
        : '<button type="button" class="btn primary" data-action="start" style="min-width:120px"' + dis(edit) + ">Start</button>") +
      '<div class="usage">Uses your full line for about 20 s. ' + (perRun(p) ? "About " + size(perRun(p)) + " per run." : "About 2.5 GB at 1 Gbps.") + "</div></div>";

    var dial = '<div class="gauge"><svg width="300" height="262" viewBox="0 0 300 262" role="img" aria-label="' +
      esc(end || (moving ? name + " " + big + " Mbps" : name)) + '"><path d="' + ARC + '" fill="none" stroke="var(--track)" stroke-width="16" stroke-linecap="round"></path>' +
      '<path id="arc" d="' + ARC + '" fill="none" stroke="' + color + '" stroke-width="16" stroke-linecap="round" pathLength="100" stroke-dasharray="' +
      dash() + '" visibility="' + (gauge.pct ? "visible" : "hidden") + '"></path></svg><div class="val' + (end ? " end" : "") + '"><div class="big num" id="rate">' + big + "</div>" +
      (end ? "" : '<div class="muted unit">' + (name === "Ping" ? "Ping" : "Mbps · " + name) + "</div>") + "</div>" +
      '<span class="scale num from">0</span><span class="scale num to">' + scale + "</span></div>";

    function stat(kind, label, v, unit) {
      var has = v !== null && v !== undefined && v !== 0;
      return '<section class="card stat"><span class="tint ' + kind + '">' + icon(kind, 22, 2) + "</span><div>" +
        '<div class="lbl">' + label + '</div><div><span class="v num' + (has ? "" : " wait") + '"' + (label.toLowerCase() === moved ? ' id="live"' : "") + ">" + (has ? v : "—") +
        '</span><span class="u">' + unit + "</span></div></div></section>";
    }
    var d = shown || {}, site = (running ? live.server : d.server) || "";
    if (site && p === "cloudflare") site = "Cloudflare · " + site;
    var downV = d.down ? mbps(d.down) : null, upV = d.up ? mbps(d.up) : null;
    // The card of the direction in progress follows the gauge.
    var moved = moving && !gauge.paused && live.rate ? phase : "";
    if (moved === "download") downV = mbps(gauge.rate);
    if (moved === "upload") upV = mbps(gauge.rate);
    var stats = '<div class="stats">' + stat("down", "Download", downV, "Mbps") + stat("up", "Upload", upV, "Mbps") +
      '<section class="card stat pingcard"><div class="pair"><span class="tint ping">' + icon("metrics", 22, 2) +
      '</span><div><div class="lbl">Ping</div><div><span class="v num' + (d.ping ? "" : " wait") + '">' + (d.ping ? ms(d.ping) : "—") +
      '</span><span class="u">ms</span></div></div></div><div><div class="lbl">Jitter</div><div><span class="v num' + (d.ping ? "" : " wait") + '">' +
      (d.ping ? ms(d.jitter) : "—") + '</span><span class="u">ms</span></div></div></section>' +
      '<section class="card isp"><div><span class="muted">ISP</span><b title="' + esc(d.isp) + '">' + esc(d.isp || "—") +
      '</b></div><div><span class="muted">Public IP</span><b class="num" title="' + esc(d.ip) + '">' + esc(d.ip || "—") +
      '</b></div><div style="min-width:0"><span class="muted">Server</span><b title="' + esc(site) + '">' +
      esc(site || "—") + "</b></div></section></div>";

    return top("Speed test") + content('<div class="test"><section class="card gaugecard">' +
      '<div class="steps">' + steps + '<div class="grow"></div><span class="num small muted">' + status + "</span></div>" + note +
      '<div class="grow"></div>' + dial + '<div class="grow"></div>' + controls + "</section>" + stats + "</div>");
  }

  // ---------- History ----------
  function filtered() {
    return (ui.history || []).filter(function (r) { return ui.histProvider === "all" || r.provider === ui.histProvider; });
  }
  // The roles of the table are written out: on a narrow screen its parts are not
  // displayed as a table, which would remove them.
  function historyPage() {
    var list = filtered(), ok = list.filter(function (r) { return !r.error; });
    function avg(f) { return ok.length ? ok.reduce(function (s, r) { return s + f(r); }, 0) / ok.length : 0; }
    function kpi(label, v, unit) {
      return '<section class="card kpi"><div class="lbl">' + label + '</div><div><span class="v num">' + v +
        '</span><span class="u">' + unit + "</span></div></section>";
    }
    var kpis = '<div class="kpis">' +
      kpi("Avg down", ok.length ? mean(avg(function (r) { return r.down; })) : "—", "Mbps") +
      kpi("Avg up", ok.length ? mean(avg(function (r) { return r.up; })) : "—", "Mbps") +
      kpi("Avg ping", ok.length ? ms(avg(function (r) { return r.ping; })) : "—", "ms") +
      kpi("Tests", ui.history ? list.length : "—", "") + "</div>";
    var chart = '<section class="card chartcard"><div class="legend"><span><i></i>Download</span><span><i class="up"></i>Upload</span>' +
      '<div class="grow"></div><span>Mbps</span></div><svg class="chart" id="chart" role="img" aria-label="Download and upload over the last ' +
      ui.histDays + ' days"></svg></section>';
    var low = slow();
    var rows = list.slice().reverse().map(function (r) {
      var fail = !!r.error;
      return '<tr role="row"' + (fail ? ' class="fail"' : "") + ' data-key="' + esc(r.id) + '"><td role="cell" class="num">' + esc(date(r.time)) +
        '</td><td role="cell">' + esc(NAMES[r.provider] || r.provider) + '</td><td role="cell" class="srv" title="' +
        esc(r.server) + '">' + esc(r.server || "—") + "</td>" +
        (fail
          ? '<td role="cell" class="r bad" title="' + esc(failure(r).text) + '"><b>Failed</b><span class="why">' + esc(failure(r).short) +
            '</span></td><td role="cell" class="r muted">—</td><td role="cell" class="r muted">—</td>'
          : '<td role="cell" class="r num' + (low[r.id] ? ' bad" title="' + SLOW : "") + '"><b>' + mbps(r.down) + "</b>" + (low[r.id] ? '<span class="why">Slow</span>' : "") +
            '</td><td role="cell" class="r num"><b>' + mbps(r.up) + '</b></td><td role="cell" class="r num">' + ms(r.ping) + " ms</td>") +
        '<td role="cell" class="muted">' + (r.trigger === "auto" ? "Auto" : "Manual") + "</td></tr>";
    }).join("");
    var never = !Object.keys(state.last).length;
    var none = never ? "No tests yet." + (state.canEdit ? " Run your first test." : "")
      : "No " + (ui.histProvider === "all" ? "" : NAMES[ui.histProvider] + " ") + "tests in the last " + ui.histDays + " days.";
    var table = '<section class="card tablecard" tabindex="0" aria-label="Tests">' + (ui.historyError
      ? '<div class="empty" role="alert">Could not load the history.<button type="button" class="btn" data-action="retry"' +
        (ui.historyKey ? "" : ' aria-disabled="true"') + ">Try again</button></div>"
      : ui.history === null ? "" : list.length
      ? '<table role="table"><thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col" style="width:20%">Date</th><th role="columnheader" scope="col" style="width:12%">Provider</th><th role="columnheader" scope="col" style="width:22%">Server</th>' +
        '<th role="columnheader" scope="col" class="r" style="width:13%">Down</th><th role="columnheader" scope="col" class="r" style="width:13%">Up</th><th role="columnheader" scope="col" class="r" style="width:10%">Ping</th>' +
        '<th role="columnheader" scope="col" style="width:10%">Run</th></tr></thead><tbody role="rowgroup">' + rows + "</tbody></table>"
      : '<div class="empty">' + none + "</div>") + "</section>";
    var right = seg("histprovider", [["all", "All"], ["cloudflare", "Cloudflare"], ["iperf3", "iperf3"]], ui.histProvider, "Provider") +
      seg("histdays", [[7, "7d"], [30, "30d"], [90, "90d"]], ui.histDays, "Range") +
      '<a class="btn" href="api/export.csv?days=' + ui.histDays + '" download>' + icon("file", 16, 2) + "CSV</a>";
    return top("History", right) + content(kpis + chart + table);
  }
  // slow lists (by id) the tests under half the median download of their
  // provider over the period, from 5 tests on.
  function slow() {
    var ids = {};
    ["cloudflare", "iperf3"].forEach(function (p) {
      var ok = (ui.history || []).filter(function (r) { return r.provider === p && !r.error; });
      if (ok.length < 5) return;
      var v = ok.map(function (r) { return r.down; }).sort(function (a, b) { return a - b; });
      var median = (v[(v.length - 1) >> 1] + v[v.length >> 1]) / 2;
      ok.forEach(function (r) { if (r.down < median / 2) ids[r.id] = true; });
    });
    return ids;
  }
  function drawChart() {
    var svg = document.getElementById("chart");
    if (!svg) return;
    var box = svg.getBoundingClientRect(), W = Math.max(240, Math.round(box.width)), H = Math.max(140, Math.round(box.height));
    var L = 48, R = 6, T = 10, B = H - 30;
    // One curve per provider: a line between two providers would mean nothing.
    var now = Date.now(), from = now - ui.histDays * 86400000;
    var list = filtered(), ok = list.filter(function (r) { return !r.error; });
    var max = 0;
    ok.forEach(function (r) { max = Math.max(max, r.down / 1e6, r.up / 1e6); });
    // Four round steps above the highest value.
    var steps = [2.5, 5, 10, 25, 50, 100, 125, 250, 300, 400, 500, 750, 1000, 1250, 2500, 5000, 10000, 25000], step = steps[steps.length - 1];
    for (var k = 0; k < steps.length; k++) if (steps[k] * 4 >= max * 1.05) { step = steps[k]; break; }
    var top = step * 4;
    function X(t) { return L + (W - R - L) * (new Date(t).getTime() - from) / (now - from); }
    function Y(v) { return B - (B - T) * Math.min(v / 1e6, top) / top; }
    function at(r, v) { return X(r.time).toFixed(1) + " " + Y(v).toFixed(1); }
    var out = [];
    for (var i = 0; i <= 4; i++) {
      var y = T + (B - T) * i / 4, v = top * (4 - i) / 4;
      out.push('<path d="M' + L + " " + y + "H" + W + '" stroke="var(--line)" stroke-width="1"></path>');
      out.push('<text x="' + (L - 8) + '" y="' + (y + 4) + '" text-anchor="end">' + v + "</text>");
    }
    out.push('<path d="M' + L + " " + B + "H" + W + '" stroke="var(--muted)" stroke-width="1"></path>');
    for (i = 0; i <= 4; i++) {
      var t = from + (now - from) * i / 4, x = L + (W - L) * i / 4;
      out.push('<path d="M' + x + " " + B + "v4" + '" stroke="var(--muted)" stroke-width="1"></path>');
      out.push('<text x="' + x + '" y="' + (H - 10) + '" text-anchor="' + (i === 0 ? "start" : i === 4 ? "end" : "middle") + '">' + day(new Date(t)) + "</text>");
    }
    var curves = ["cloudflare", "iperf3"].map(function (p) { return ok.filter(function (r) { return r.provider === p; }); })
      .filter(function (c) { return c.length; });
    curves.forEach(function (c) {
      function line(k) { return "M" + c.map(function (r) { return at(r, r[k]); }).join("L"); }
      if (c.length > 1) {
        if (curves.length === 1) out.push('<path d="' + line("down") + "L" + at(c[c.length - 1], 0) + "L" + at(c[0], 0) + 'Z" fill="var(--area)"></path>');
        out.push('<path d="' + line("down") + '" fill="none" stroke="var(--accent)" stroke-width="2" stroke-linejoin="round"></path>');
        out.push('<path d="' + line("up") + '" fill="none" stroke="var(--up)" stroke-width="2" stroke-dasharray="6 4" stroke-linejoin="round"></path>');
      }
      // A curve of one test is only its two points.
      if (c.length > 1 && ok.length > 30) return;
      c.forEach(function (r) {
        [["down", "--accent"], ["up", "--up"]].forEach(function (k) {
          out.push('<circle cx="' + X(r.time).toFixed(1) + '" cy="' + Y(r[k[0]]).toFixed(1) + '" r="2.5" fill="var(' + k[1] + ')"><title>' +
            esc(when(r.time) + ", " + NAMES[r.provider] + ": " + mbps(r[k[0]]) + " Mbps") + "</title></circle>");
        });
      });
    });
    var low = slow();
    ok.forEach(function (r) {
      if (!low[r.id]) return;
      var x = X(r.time), end = x > W - 60;
      out.push('<circle cx="' + x.toFixed(1) + '" cy="' + Y(r.down).toFixed(1) + '" r="4" fill="var(--card)" stroke="var(--bad)" stroke-width="2"><title>' + SLOW + "</title></circle>");
      out.push('<text class="low" x="' + (x + (end ? -9 : 9)).toFixed(1) + '" y="' + (Y(r.down) + 4).toFixed(1) + '" text-anchor="' + (end ? "end" : "start") + '">' + Math.round(r.down / 1e6) + "</text>");
    });
    list.forEach(function (r) {
      if (r.error) out.push('<circle cx="' + X(r.time).toFixed(1) + '" cy="' + B + '" r="4" fill="var(--card)" stroke="var(--bad)" stroke-width="2"><title>' + esc(failure(r).text) + "</title></circle>");
    });
    svg.setAttribute("viewBox", "0 0 " + W + " " + H);
    svg.innerHTML = out.join("");
  }

  // ---------- Schedule ----------
  function schedulePage() {
    var c = state.config, s = c.schedule, edit = state.canEdit;
    var hours = [];
    for (var h = 0; h < 24; h++) hours.push(h);
    function hourSelect(action, v) {
      return '<select class="select num" data-action="' + action + '" aria-label="' + (action === "quietfrom" ? "From" : "To") + '"' + dis(edit && s.quietOn) + ">" +
        hours.map(function (x) { return '<option value="' + x + '"' + (x === v ? " selected" : "") + ">" + pad(x) + ":00</option>"; }).join("") + "</select>";
    }
    var keep = '<select class="select" data-action="keep" aria-label="Keep history"' + dis(edit) + ">" +
      state.keepOptions.map(function (d) {
        return '<option value="' + d + '"' + (d === c.keepDays ? " selected" : "") + ">" + (d ? d + " days" : "Forever") + "</option>";
      }).join("") + "</select>";
    var form = '<section data-key="form" class="card form' + (s.on ? "" : " off") + '">' +
      '<div class="row"><span class="k">Every</span>' + seg("every", state.intervals.map(function (m) { return [m, EVERY[m] || m + " min"]; }), s.every, "Interval", "", edit) + "</div>" +
      '<div class="row"><span class="k">Provider</span>' + seg("schedprovider", [["cloudflare", "Cloudflare"], ["iperf3", "iperf3"], ["both", "Both"]], s.provider, "Provider", "", edit) + "</div>" +
      '<div class="row"><span class="k">iperf3 server</span>' + serverField("schedserver", ui.schedServer === null ? s.iperfServer || c.iperfServer : ui.schedServer, edit) + "</div>" +
      '<div class="row"><span class="k">Quiet hours</span>' + sw("quiet", s.quietOn, "Quiet hours", edit) + hourSelect("quietfrom", s.quietFrom) +
        '<span class="muted">–</span>' + hourSelect("quietto", s.quietTo) + "</div>" +
      '<div class="row"><span class="k">Data</span><span class="num">' + perDay(s) + "</span></div>" +
      '<div class="row keep"><span class="k">Keep</span>' + keep + "</div></section>";
    var next = state.nextRun ? new Date(state.nextRun) : null;
    var live = state.live, now = live.running
      ? (series(live) || NAMES[live.provider]) + " · " + live.phase.charAt(0).toUpperCase() + live.phase.slice(1) + " · " + Math.floor(live.elapsed) + " s" : "";
    var nextCard = '<section data-key="next" class="card next"><div class="lbl">Next run</div><div style="display:flex;align-items:baseline;gap:10px;margin-top:4px">' +
      '<span class="v num">' + (s.on && next ? hhmm(next) : "Off") + '</span><span class="muted num" style="font-weight:500">' +
      (s.on && next ? (next.toDateString() === new Date().toDateString() ? "" : day(next) + " · ") + inMin(state.nextRun) + " · " + NAMES[s.provider] : "") +
      '</span></div><div class="grow"></div><div class="line"><button type="button" class="btn" data-action="runnow"' + dis(can(!ui.busy && !live.running)) + '>Run now</button><span class="small muted num cut" title="' + esc(now) + '">' + esc(now) + "</span></div></section>";
    var runs = state.recent.map(function (r) {
      var fail = !!r.error;
      return '<li><span class="when num">' + esc(when(r.time)) + '</span><span class="grow num" style="font-weight:500' + (fail ? ";color:var(--muted)" : "") + '"' +
        (fail ? ' title="' + esc(NAMES[r.provider] + ". " + failure(r).text) + '"' : "") + ">" + (fail ? esc(failure(r).short) : mbps(r.down) + " / " + mbps(r.up) + " Mbps") +
        '</span><span class="muted">' + (r.trigger === "auto" ? "Auto" : "Manual") + '</span><span class="chip sm ' + (fail ? "bad" : "ok") + '">' + icon(fail ? "cross" : "tick", 11, 2.8) + (fail ? "Failed" : "OK") + "</span></li>";
    }).join("");
    var runsCard = '<section data-key="runs" class="card runs"><div class="lbl">Last runs</div>' +
      (runs ? "<ul>" + runs + "</ul>" : '<div class="empty small">No tests yet</div>') + "</section>";
    return top("Schedule", '<span style="font-weight:500">Auto runs</span>' + sw("auto", s.on, "Auto runs", edit)) +
      content('<div class="two">' + (narrow.matches ? nextCard + form + runsCard : form + '<div class="col">' + nextCard + runsCard + "</div>") + "</div>");
  }

  // ---------- Metrics ----------
  function metricsPage() {
    var m = state.config.metrics, edit = state.canEdit, token = m.token !== "";
    var texts = copyTexts(), url = texts.url;
    var scrape = state.scrape
      ? '<span class="okdot"></span><span class="num">Last scrape ' + agoS(state.scrape.time) + " · " + esc(state.scrape.from) + "</span>"
      : '<span class="okdot idle"></span><span>No scrape yet</span>';
    var endpoint = '<section class="card endpoint"><div class="line"><span class="lbl grow">Endpoint</span><span class="chip sm' +
      (state.external ? " ok" : "") + '">' + (state.external ? "Network" : "NAS only") + "</span></div>" +
      '<div class="line"><span class="field mono" title="' + esc(url) + '">' + esc(url) + "</span>" +
      copyBtn("url", "Copy URL") + "</div>" +
      '<div class="line"><span class="k">Auth</span>' + seg("auth", [["none", ui.confirm === "none" ? "Delete token?" : "None"], ["token", "Token"]], token ? "token" : "none", "Auth", "", edit) + "</div>" +
      (token ? '<div class="line"><span class="k">Token</span><span class="field mono" style="letter-spacing:.12em">••••••••••••••••</span>' +
        copyBtn("token", "Copy token", !state.canEdit) +
        (ui.confirm === "newtoken"
          ? '<button type="button" class="btn" data-action="newtoken">Replace token?</button>'
          : '<button type="button" class="btn icon" data-action="newtoken" aria-label="New token" title="New token"' + dis(edit) + ">" + icon("renew", 16, 2) + "</button>") +
        "</div>" : "") +
      '<div class="line small muted">' + scrape + "</div></section>";
    var ymlCard = '<section class="card codecard"><div class="line"><span class="lbl file grow">prometheus.yml</span>' +
      '<button type="button" class="btn sm" data-action="copy" data-copy="yml">' + (ui.copied === "yml" ? "Copied" : "Copy") + "</button></div>" +
      '<pre class="mono">' + esc(texts.shown) + "</pre></section>";
    var preview = esc(ui.preview || "").replace(/^(#.*)$/gm, '<span class="c">$1</span>');
    var previewCard = '<section class="card codecard"><div class="lbl">Preview</div><pre class="mono">' +
      (preview || '<span class="c"># Open from the FygoOS desktop to see the preview.</span>') + "</pre></section>";
    return top("Metrics", '<span class="mono" style="font-weight:600;font-size:14px">/metrics</span>' + sw("metrics", m.on, "/metrics endpoint", edit)) +
      content('<div class="two metrics' + (m.on ? "" : " off") + '">' +
      '<div class="mcol">' + endpoint + ymlCard + "</div>" + previewCard + "</div>");
  }
  // copyTexts: what each copy button copies, and the prometheus.yml block as
  // shown, without the token. A "NAS only" port answers on 127.0.0.1 only.
  function copyTexts() {
    var m = state.config.metrics, host = (state.external ? location.hostname : "127.0.0.1") + ":" + (state.port || "PORT");
    function yml(token) {
      return "- job_name: speedtest\n  scrape_interval: 5m\n" +
        (m.token ? "  authorization:\n    credentials: " + token + "\n" : "") +
        "  static_configs:\n    - targets: ['" + host + "']";
    }
    return { url: "http://" + host + "/metrics", token: m.token, yml: yml(state.canEdit ? m.token : "TOKEN"),
      shown: yml(state.canEdit ? "••••••••••••••••" : "TOKEN") };
  }
  // confirmed is true on the second press of the same button within 5 s. A
  // double-click (detail > 1) counts once.
  function confirmed(what, e) {
    clearTimeout(ui.confirmTimer);
    if (ui.confirm === what && e.detail < 2) { ui.confirm = ""; return true; }
    ui.confirm = what;
    ui.confirmTimer = setTimeout(function () { ui.confirm = ""; render(); }, 5000);
    render();
    return false;
  }
  function copyBtn(key, label, disabled) {
    return '<button type="button" class="btn icon" data-action="copy" data-copy="' + key + '" aria-label="' + label +
      '" title="' + (ui.copied === key ? "Copied" : label) + '"' + dis(!disabled) + ">" + icon(ui.copied === key ? "tick" : "copy", 16, 2) + "</button>";
  }
  function copy(key, text) {
    function done() { ui.copied = key; render(); setTimeout(function () { ui.copied = ""; render(); }, 1500); }
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done, fallback);
    } else fallback();
    function fallback() {
      var t = document.createElement("textarea");
      t.value = text; t.setAttribute("readonly", ""); t.style.position = "fixed"; t.style.opacity = "0";
      var a = document.activeElement;
      document.body.appendChild(t); t.select();
      try { document.execCommand("copy"); done(); } catch (e) { /* nothing to do */ }
      document.body.removeChild(t);
      if (a) a.focus();
    }
  }

  // ---------- Events ----------
  function sched(patch) {
    return settings(function () { return { schedule: Object.assign({}, state.config.schedule, patch) }; });
  }
  function pageChanged() {
    ui.error = ""; ui.schedServer = null; ui.confirm = ""; ui.list = null; ui.custom = "";
    if (page() === "metrics") loadPreview();
    render();
  }
  // Another page takes the place of the current one in the browser history: the
  // back button of the FygoOS mobile app leaves the app, not the page. The
  // browser is not asked to navigate: the webview of that app could reload.
  app.addEventListener("click", function (e) {
    var a = e.target.closest(".side a");
    if (!a || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return; // new tab or window
    e.preventDefault();
    var href = a.getAttribute("href");
    if (href === location.hash) return;
    history.replaceState(null, "", href); // no hashchange event
    pageChanged();
  });
  app.addEventListener("click", function (e) {
    var el = e.target.closest("[data-action]");
    if (!el || el.disabled || el.getAttribute("aria-disabled") === "true") return;
    var a = el.getAttribute("data-action"), v = el.getAttribute("data-v");
    switch (a) {
      case "list": if (ui.list) closeList(); else openList(v); break;
      case "option": choose(+v); break;
      case "provider": ui.provider = v; ui.error = ""; render(); break;
      case "start":
        ui.scale = 100;
        change("run", { provider: ui.provider, server: ui.provider === "iperf3" ? ui.server : "" });
        break;
      case "stop":
        // The second click of a double-click on Start lands here (detail > 1).
        // One click has detail 1, the keyboard 0.
        if (e.detail < 2) change("stop", {});
        break;
      case "histprovider": ui.histProvider = v; render(); break;
      case "histdays": ui.histDays = +v; ui.history = null; ui.historyError = false; render(); break;
      case "retry": ui.historyKey = ""; render(); break;
      case "auto": sched({ on: !state.config.schedule.on }); break;
      case "every": sched({ every: +v }); break;
      case "schedprovider": sched({ provider: v }); break;
      case "quiet": sched({ quietOn: !state.config.schedule.quietOn }); break;
      case "runnow": change("run-schedule", {}); break;
      case "metrics": settings({ metricsOn: !state.config.metrics.on }).then(loadPreview); break;
      case "auth":
        if (v === "none" && state.config.metrics.token && !confirmed("none", e)) break;
        settings({ metricsAuth: v });
        break;
      case "newtoken": if (confirmed("newtoken", e)) settings({ newToken: true }); break;
      case "copy": copy(el.getAttribute("data-copy"), copyTexts()[el.getAttribute("data-copy")]); break;
    }
  });
  app.addEventListener("input", function (e) {
    var a = e.target.getAttribute("data-action");
    if (a !== "server" && a !== "schedserver") return;
    if (a === "server") ui.server = e.target.value; else ui.schedServer = e.target.value;
    ui.custom = a; // still a text field when what is typed becomes a preset
    closeList();
  });
  // Keys of the server field. The focus stays on it: the list only shows where
  // the arrows are (aria-activedescendant).
  app.addEventListener("keydown", function (e) {
    var id = e.target.getAttribute("data-combo"), k = e.key, last = state ? state.iperfPresets.length : 0, input = e.target.tagName === "INPUT";
    if (!id || e.isComposing || e.target.getAttribute("aria-disabled") === "true") return;
    var press = k === "Enter" || (k === " " && !input), move = k === "ArrowDown" || k === "ArrowUp";
    if (!ui.list) {
      if (!move && (input || !press)) return;
      openList(id);
    } else if (press) choose(ui.list.at);
    else if (k === "Escape") closeList();
    else if (move || (!input && (k === "Home" || k === "End"))) {
      ui.list.at = k === "Home" ? 0 : k === "End" ? last : Math.min(last, Math.max(0, ui.list.at + (k === "ArrowDown" ? 1 : -1)));
      render();
    } else return;
    e.preventDefault();
  });
  // Firefox clicks a button when Space is released, whatever keydown did.
  app.addEventListener("keyup", function (e) { if (e.key === " " && e.target.matches("button[data-combo]")) e.preventDefault(); });
  app.addEventListener("mousedown", function (e) { if (e.target.closest(".list, .arrow")) e.preventDefault(); }); // keep the focus
  app.addEventListener("mouseover", function (e) {
    var o = e.target.closest(".opt");
    if (o && ui.list && ui.list.at !== +o.getAttribute("data-v")) { ui.list.at = +o.getAttribute("data-v"); render(); }
  });
  document.addEventListener("pointerdown", function (e) { if (!e.target.closest(".combo.open")) closeList(); });
  app.addEventListener("focusout", function (e) {
    var id = e.target.getAttribute("data-combo");
    if (!id || !e.target.isConnected || (e.relatedTarget && e.relatedTarget.closest(".combo") === e.target.closest(".combo"))) return;
    // Later: a change of the same field is handled first, and never inside render.
    setTimeout(function () {
      if (document.activeElement && document.activeElement.getAttribute("data-combo") === id && document.hasFocus()) return;
      if (ui.list && ui.list.id === id) ui.list = null;
      if (ui.custom === id) ui.custom = "";
      render();
    });
  });
  app.addEventListener("change", function (e) {
    var a = e.target.getAttribute("data-action"), v = e.target.value;
    if (a === "quietfrom") sched({ quietFrom: +v });
    else if (a === "quietto") sched({ quietTo: +v });
    else if (a === "keep") settings({ keepDays: +v });
    else if (a === "schedserver") sched({ iperfServer: v });
  });
  window.addEventListener("hashchange", pageChanged); // the address was edited
  if (narrow.addEventListener) narrow.addEventListener("change", function () { render(); }); // the order of the cards of Schedule
  window.addEventListener("resize", function () { if (state) drawChart(); });
  setInterval(function () { if (page() === "metrics") loadPreview(); }, 10000);

  watchTheme();
  refresh().then(function () { if (page() === "metrics") loadPreview(); });
})();
