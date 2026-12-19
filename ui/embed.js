import {GeoView} from "./geo-map.js";
import { seriesRoles } from "./chart-schema.js";
// Anafarg browser library: panel and dashboard views with hover, and the
// <anafarg-chart> / <anafarg-dashboard> custom elements for embedders such as
// Driftmower. No dependencies, no build step. Charts arrive as server-rendered
// SVG (the same renderer draws anafarg-fb wall screens); this
// file adds layout, refresh, controls and hover on top.

// ---------- formatting (mirrors internal/units) ----------

function number(n) {
  return new Intl.NumberFormat("en-US", { maximumSignificantDigits: 3, useGrouping: false }).format(n);
}

function infinity(v) { return v < 0 ? "−∞" : "∞"; }

function compact(n) {
  if (!Number.isFinite(n)) return infinity(n);
  const a = Math.abs(n);
  for (const [f, p] of [[1e18, "E"], [1e15, "P"], [1e12, "T"], [1e9, "G"], [1e6, "M"], [1e3, "k"]]) if (a >= f) return number(n / f) + p;
  return number(n);
}

const TIME_UNITS = { seconds: 1, second: 1, s: 1, milliseconds: 1e-3, microseconds: 1e-6, nanoseconds: 1e-9, minutes: 60, hours: 3600, days: 86400, years: 365 * 86400 };
const SYMBOLS = { hertz: "Hz", celsius: "°C", kelvin: "K", volts: "V", amperes: "A", watts: "W", joules: "J", meters: "m", grams: "g",metre:"m",degree:"°",pascal:"Pa",pascals:"Pa",degrees:"°",metre_per_second:"m/s",meters_per_second:"m/s",metre_per_second_squared:"m/s²",meters_per_second_squared:"m/s²" };

export function duration(seconds) {
  if (Number.isNaN(seconds)) return "—";
  if (!Number.isFinite(seconds)) return infinity(seconds);
  if (Math.abs(seconds) < 0.05e-9) return "0s";
  const sign = seconds < 0 ? "-" : "", value = Math.abs(seconds);
  const scales = [[365 * 86400, "y"], [86400, "d"], [3600, "h"], [60, "m"], [1, "s"], [1e-3, "ms"], [1e-6, "µs"], [1e-9, "ns"]];
  let index = scales.findIndex(([f]) => value >= f);
  if (index < 0) index = scales.length - 1;
  if (value < 60) {
    const [factor, symbol] = scales[index];
    const decimals = value / factor >= 100 ? 0 : 1, precision = 10 ** decimals;
    const rounded = Math.round(value / factor * precision) / precision;
    if (index > 0 && rounded * factor >= scales[index - 1][0] * (1 - 4 * Number.EPSILON)) return sign + "1" + scales[index - 1][1];
    return sign + rounded.toFixed(decimals).replace(/\.0$/, "") + symbol;
  }
  const quantum = scales[Math.min(index + 1, scales.length - 1)][0];
  const rounded = Math.round(value / quantum) * quantum;
  // Re-select after rounding to avoid labels such as 59m 60s.
  index = scales.findIndex(([f]) => rounded >= f * (1 - 4 * Number.EPSILON));
  if (index < 0) return "0s";
  const [factor, symbol] = scales[index];
  const major = Math.floor(rounded / factor + 1e-10);
  const next = scales[index + 1];
  const minor = next ? Math.round((rounded - major * factor) / next[0]) : 0;
  return sign + major + symbol + (minor > 0 ? " " + minor + next[1] : "");
}

// Seconds since an event; milliseconds are noise past ten seconds.
export function ageDuration(s) {
  return duration(Math.abs(s) >= 10 ? Math.round(s) : s);
}

// Preserve textual choices; sort an entirely numeric label domain by value.
export function sortLabelValues(values) {
  const out = [...values];
  const numeric = /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i;
  if (out.length && out.every((value) => numeric.test(value) && Number.isFinite(Number(value)))) {
    out.sort((a, b) => Number(a) - Number(b) || a.localeCompare(b));
  }
  return out;
}

export function formatValue(v, unit = "", perSecond = false, timestamp = false, now = Date.now() / 1000) {
  if (v == null || Number.isNaN(v)) return "—";
  if (timestamp) {
    if (!Number.isFinite(v)) return "—";
    const d = v - now;
    if (Math.abs(d) < 1) return "just now";
    return d > 0 ? "in " + ageDuration(d) : ageDuration(-d) + " ago";
  }
  const sfx = perSecond ? "/s" : "";
  if (["bytes", "byte", "B", "bits", "bit"].includes(unit)) {
    const syms = unit === "bits" || unit === "bit" ? ["bit", "Kibit", "Mibit", "Gibit", "Tibit", "Pibit", "Eibit"] : ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"];
    if (!Number.isFinite(v)) return infinity(v);
    const i = v !== 0 ? Math.min(syms.length - 1, Math.max(0, Math.floor(Math.log2(Math.abs(v)) / 10))) : 0;
    return number(v / 1024 ** i) + " " + syms[i] + sfx;
  }
  if (unit in TIME_UNITS) {
    const text = duration(v * TIME_UNITS[unit]);
    return (perSecond && text.includes(" ") ? "(" + text + ")" : text) + sfx;
  }
  if (unit === "ratio" || unit === "percent") {
    if (!Number.isFinite(v)) return infinity(v);
    return number(unit === "ratio" ? v * 100 : v) + " %" + sfx;
  }
  if (unit === "cores") {
    if (!Number.isFinite(v)) return infinity(v);
    return Math.abs(v) < 1 && v !== 0 ? number(v * 1000) + "m" : number(v) + " cores";
  }
  // Infinity has no magnitude, so a unit adds nothing.
  if (!Number.isFinite(v)) return infinity(v);
  if (!unit || unit === "count" || unit === "observations") return compact(v) + sfx;
  return compact(v) + " " + (SYMBOLS[unit] || unit) + sfx;
}

let timeZoneMode = "local";
try { if (localStorage.getItem("anafarg.timezone") === "utc") timeZoneMode = "utc"; } catch { /* use local time */ }

export function timeZone() {
  return timeZoneMode === "utc" ? "UTC" : Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

export function timezoneControl() {
  const select = el("select", { "aria-label": "Display timezone", title: "Timezone for chart axes and timestamps", onchange: () => {
    timeZoneMode = select.value;
    try { localStorage.setItem("anafarg.timezone", timeZoneMode); } catch { /* keep the choice in memory */ }
    dispatchEvent(new Event("anafarg-timezone"));
  } }, el("option", { value: "local", text: "Local time" }), el("option", { value: "utc", text: "UTC" }));
  select.value = timeZoneMode;
  addEventListener("storage", (event) => {
    if (event.key !== "anafarg.timezone" && event.key !== null) return;
    timeZoneMode = event.newValue === "utc" ? "utc" : "local";
    select.value = timeZoneMode;
    dispatchEvent(new Event("anafarg-timezone"));
  });
  return select;
}

// Exact time for timestamp tooltips, with the selected display timezone.
export function exactTime(epochSeconds) {
  const d = new Date(epochSeconds * 1000);
  if (!Number.isFinite(d.getTime())) return "Timestamp outside supported date range";
  return timeZoneMode === "utc" ? d.toISOString() : formatTime(d.getTime()) + " · " + d.toISOString();
}

function formatTime(ms) {
  const d = new Date(ms);
  if (timeZoneMode === "utc") return d.toISOString().slice(0,19).replace("T", " ") + " UTC";
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k === "style" && typeof v === "object") Object.assign(e.style, v);
    else e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children) if (c != null) e.append(c);
  return e;
}

// ---------- HTTP ----------

export class ApiError extends Error {
  constructor(status, kind, message) { super(message); this.status = status; this.kind = kind; }
}

export class Client {
  // origin: Anafarg URL ("" for same origin). getToken: optional async
  // function returning a bearer access token for Anafarg's audience.
  constructor(origin = "", getToken = null) {
    this.origin = origin.replace(/\/$/, "");
    this.getToken = getToken;
    this.active = 0;
    this.queue = [];
  }
  async slot() {
    if (this.active < 6) { this.active++; return; }
    await new Promise((resolve) => this.queue.push(resolve));
    this.active++;
  }
  release() { this.active--; const next = this.queue.shift(); if (next) next(); }
  async get(path, params, signal) {
    const url = new URL(this.origin + path, location.href);
    if (params) for (const [k, v] of params) url.searchParams.append(k, v);
    const headers = {};
    if (this.getToken) {
      const token = await this.getToken();
      if (token) headers.Authorization = "Bearer " + token;
    }
    await this.slot();
    try {
      const res = await fetch(url, { headers, signal, credentials: this.origin ? "include" : "same-origin" });
      let body = null;
      try { body = await res.json(); } catch { /* non-JSON */ }
      if (!res.ok) {
        const e = body && body.error || {};
        throw new ApiError(res.status, e.kind || "error", e.message || `HTTP ${res.status}`);
      }
      if (body === null) {
        if (res.redirected) throw new ApiError(401, "unauthenticated", "Sign in again to continue.");
        throw new ApiError(502, "response", "The server returned an empty or invalid JSON response. Please retry.");
      }
      return body;
    } finally {
      this.release();
    }
  }
}

// ---------- styles shared by the app and shadow roots ----------

export const PANEL_CSS = `
.anafarg-panel { position: relative; min-width: 0; border-radius: 14px; }
.anafarg-detail { position:absolute;right:12px;top:10px;z-index:3;font:16px Inter,sans-serif;padding:0 4px;background:var(--panel,#fff);color:var(--muted,#4b5563); }
.anafarg-panel.selectable { touch-action: pan-y; user-select: none; }
.anafarg-panel > svg text, .anafarg-panel .note, .anafarg-tip { user-select: text; cursor: text; }
.anafarg-markers { position: absolute; inset: 0; pointer-events: none; z-index: 2; }
.anafarg-marker { position: absolute; pointer-events: none; border-left: 2px solid var(--accent, #1e3a8a); }
.anafarg-selection { position: absolute; pointer-events: none; background: var(--accent, #1e3a8a); opacity: .2; display: none; }
.anafarg-triage .anafarg-row > .anafarg-panel { flex: 1 1 100% !important; min-width: 0 !important; }
.anafarg-panel > svg { display: block; width: 100%; height: 100%; }
.anafarg-panel .series { transition: opacity .12s; }
.anafarg-panel.dim .series:not(.hot) { opacity: .28; }
.anafarg-panel .skeleton { position: absolute; inset: 0; }
.anafarg-panel .skeleton::after { content: attr(data-title); position: absolute; left: 14px; top: 13px; font: 500 13px Inter, ui-sans-serif, system-ui, sans-serif; color: var(--muted, #4b5563); }
.anafarg-panel .note { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: safe center; gap: 6px; padding: 24px; text-align: center; overflow: auto; overflow-wrap: anywhere; color: var(--muted, #4b5563); font: 13px Inter, ui-sans-serif, system-ui, sans-serif; }
/* Division lines in the gaps form one connected grid, inset only where
   they meet the dashboard edges or a heading (see DashboardView.dividers). */
.anafarg-dash .anafarg-body { position: relative; }
.anafarg-dash .anafarg-divider { position: absolute; background: var(--border, #c3ccd7); pointer-events: none; }
.anafarg-panel .note b { color: var(--text, #202936); font-weight: 500; }
.anafarg-panel .note.forbidden b { color: var(--muted, #4b5563); }
.anafarg-panel .note.error b { color: var(--danger, #e7000b); }
.anafarg-cross { position: absolute; width: 1px; pointer-events: none; background: var(--muted, #4b5563); opacity: .45; display: none; }
.anafarg-tip { position: absolute; z-index: 10; pointer-events: auto; display: none; min-width: 160px; max-width: 360px; padding: 8px 10px; border-radius: 8px; font: 12px/1.5 Inter, ui-sans-serif, system-ui, sans-serif; color: var(--text, #202936); background: var(--panel, #fff); border: 1px solid var(--border, #c3ccd7); box-shadow: 0 6px 24px rgba(0,0,0,.14); }
.anafarg-tip .t { color: var(--muted, #4b5563); margin-bottom: 4px; }
.anafarg-tip .r { display: flex; gap: 8px; align-items: center; white-space: nowrap; }
.anafarg-tip .r i { width: 8px; height: 8px; border-radius: 2px; flex: none; }
.anafarg-tip .r span { overflow: hidden; text-overflow: ellipsis; flex: 1; }
.anafarg-tip .r b { font-weight: 500; max-width: 260px; white-space: normal; overflow-wrap: anywhere; text-align: right; }
.anafarg-dash .anafarg-row { display: flex; flex-wrap: wrap; gap: 16px; margin-bottom: 16px; }
.anafarg-dash .anafarg-stack { display: flex; flex-direction: column; gap: 16px; }
.anafarg-dash .anafarg-stack > .anafarg-row { margin-bottom: 0; }
.anafarg-dash .anafarg-stack > h2.anafarg-heading { box-sizing: border-box; height: 30px; margin: 0 0 -16px; padding: 6px 2px 0; }
.anafarg-dash h2.anafarg-heading { font: 500 15px Inter, ui-sans-serif, system-ui, sans-serif; margin: 8px 2px 10px; color: var(--text, #202936); }
`;

function theme() {
  const forced = document.documentElement.dataset.theme;
  if (forced) return forced;
  return matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

// ---------- panel ----------

const COLLAPSED_HEIGHT = 40;
const MARKER_COLORS = ["var(--accent, #1e3a8a)", "#a463f2", "#e8a33d", "#e5484d", "#2fb990"];

// Markers are browser state, scoped to the Anafarg origin, shared by all
// panels and retained across dashboard/explorer navigation and reloads.
const markerStores = new Map();
function timeMarkers(client) {
  const scope = client.origin || location.origin;
  if (markerStores.has(scope)) return markerStores.get(scope);
  const key = "anafarg.time-markers.v1:" + scope;
  const listeners = new Set();
  let markers = [];
  const sanitize = (value) => {
    const out = [];
    for (const item of (Array.isArray(value) ? value : []).slice(-5)) {
      if (!Number.isFinite(item?.time) || item.time <= 0 || out.some((m) => m.time === item.time)) continue;
      const color = MARKER_COLORS.includes(item.color) && !out.some((m) => m.color === item.color) ? item.color : MARKER_COLORS.find((c) => !out.some((m) => m.color === c));
      out.push({ time: Math.round(item.time), color });
    }
    return out;
  };
  try { markers = sanitize(JSON.parse(localStorage.getItem(key))); } catch { /* storage may be unavailable */ }
  const publish = (next, save = true) => {
    markers = sanitize(next);
    if (save) try { localStorage.setItem(key, JSON.stringify(markers)); } catch { /* retain in memory */ }
    for (const listener of listeners) listener(markers);
  };
  const store = {
    get markers() { return markers; },
    subscribe(listener) { listeners.add(listener); listener(markers); return () => listeners.delete(listener); },
    toggle(time) {
      if (time == null) return publish([]);
      if (!Number.isFinite(time)) return;
      time = Math.round(time);
      if (markers.some((m) => m.time === time)) return publish(markers.filter((m) => m.time !== time));
      const next = markers.slice(-4);
      publish([...next, { time, color: MARKER_COLORS.find((c) => !next.some((m) => m.color === c)) }]);
    },
  };
  addEventListener("storage", (event) => {
    if (event.key !== key && event.key !== null) return;
    try { publish(JSON.parse(event.newValue), false); } catch { /* ignore invalid external data */ }
  });
  markerStores.set(scope, store);
  return store;
}

export function markerControl(client) {
  const store = timeMarkers(client);
  const button = el("button", { "aria-label": "Clear all time markers", title: "Clear all time markers (Escape)", onclick: () => store.toggle(null) });
  button.destroy = store.subscribe((markers) => {
    button.hidden = !markers.length;
    button.textContent = markers.length ? "Clear markers (" + markers.length + ")" : "";
  });
  return button;
}

export function selectFrame(frame, group) {
  const out = { ...frame, title: group.title, display: group.display, history: undefined };
  const indices = group.entities;
  if (frame.meters) out.meters = { ...frame.meters, rows: indices.map((i) => frame.meters.rows[i]) };
  else if (frame.table) out.table = { ...frame.table, rows: indices.map((i) => frame.table.rows[i]) };
  else if (frame.states) out.states = { ...frame.states, rows: indices.map((i) => frame.states.rows[i]) };
  else out.lines = indices.map((i) => frame.lines[i]);
  return out;
}

// Preserve the actual expressions and chart window when opening Prometheus.
export function prometheusQueryURL(base, expressions, range, end) {
  if (!base || !expressions?.length) return "";
  try {
    const url = new URL(base);
    if (!["http:", "https:"].includes(url.protocol)) return "";
    url.pathname = url.pathname.replace(/\/$/, "") + "/query";
    url.search = ""; url.hash = "";
    for (const [i, expression] of expressions.entries()) {
      url.searchParams.set("g" + i + ".expr", expression);
      url.searchParams.set("g" + i + ".tab", "graph");
      if (range) url.searchParams.set("g" + i + ".range_input", range);
      if (end) url.searchParams.set("g" + i + ".end_input", new Date(end).toISOString());
    }
    return url.href;
  } catch { return ""; }
}

// Instance labels are navigation to exporters, never executable URL schemes.
export function instanceLink(value, urls = {}, text = value) {
  const raw = urls?.[value] || value;
  try {
    if (!raw || /[\s]/.test(raw)) throw new Error("Invalid instance URL");
    const url = new URL(raw.includes("://") ? raw : "http://" + raw);
    if (!["http:", "https:"].includes(url.protocol) || !url.hostname || url.username || url.password) throw new Error("Invalid exporter URL");
    return el("a", { href: url.href, target: "_blank", rel: "noopener noreferrer", text, title: "Open exporter " + value, style: { textDecoration: "underline" } });
  } catch { return el("span", { text }); }
}

export class PanelView {
  // opts: client, path (panel JSON path), params() -> [[k,v]], height, title,
  // theme(), onAuth(err)
  constructor(opts) {
    this.opts = opts;
    this.root = el("div", { class: "anafarg-panel", style: { height: (opts.height || 280) + "px" } });
    this.root.append(el("div", { class: "skeleton", "data-title": opts.title || "" }));
    this.cross = el("div", { class: "anafarg-cross" });
    this.tip = el("div", { class: "anafarg-tip" });
    this.selection = el("div", { class: "anafarg-selection" });
    this.markerLayer = el("div", { class: "anafarg-markers" });
    this.markers = [];
    this.root.append(this.cross, this.tip, this.selection, this.markerLayer);
    this.markerStore = timeMarkers(opts.client);
    this.unsubscribeMarkers = this.markerStore.subscribe((markers) => this.setMarkers(markers));
    this.onTimezone = () => { this.unhover(); if (this.data && !opts.static && this.root.isConnected) this.load(); };
    addEventListener("anafarg-timezone", this.onTimezone);
    addEventListener("anafarg-theme", this.onTimezone);
    if (opts.onSelect || opts.markers !== false) {
      this.root.classList.add("selectable");
      this.root.addEventListener("pointerdown", (e) => this.beginSelection(e));
      this.root.addEventListener("pointermove", (e) => this.moveSelection(e));
      this.root.addEventListener("pointerup", (e) => this.endSelection(e));
      this.root.addEventListener("pointercancel", () => this.cancelSelection());
      this.root.addEventListener("lostpointercapture", () => this.cancelSelection());
      this.root.addEventListener("keydown", (e) => { if (e.key === "Escape") { this.cancelSelection(); this.markTime(null); } });
    }
    this.data = null;
    this.root.addEventListener("mousemove", (e) => { if (!this.tip.contains(e.target)) this.hover(e); });
    this.root.addEventListener("mouseleave", () => this.unhover());
    if (opts.detailURL) {
      const link = el("a", { class: "anafarg-detail", href: opts.detailURL(), text: "↗", title: "Open chart details", "aria-label": "Open chart details" });
      link.addEventListener("pointerdown", (e) => e.stopPropagation());
      link.addEventListener("click", () => { link.href = opts.detailURL(); });
      this.root.append(link);
      this.root.addEventListener("click", (e) => {
        if (e.target.closest("a")) return;
        if (!getSelection()?.isCollapsed) return;
        const p = this.plotPoint(e);
        if (p && p.x >= p.g.x && p.x <= p.g.x+p.g.w && p.y >= p.g.y && p.y <= p.g.y+p.g.h) return;
        // Titles, legends and overflow counts open the full panel. Plot
        // clicks remain available for synchronized time markers.
        if (e.target.closest("svg")) location.href = opts.detailURL();
      });
    }
    this.width = 0;
  }

  async load() {
    if (this.drag) return;
    const width = Math.round(this.root.clientWidth);
    if (width < 50) return;
    this.width = width;
    this.abort?.abort();
    this.abort = new AbortController();
    const params = [...this.opts.params(), ["w", String(width)], ["h", String(this.opts.height || 280)], ["theme", (this.opts.theme || theme)()], ["tz", timeZone()]];
    try {
      const data = await this.opts.client.get(this.opts.path, params, this.abort.signal);
      this.show(data);
      return data.frame;
    } catch (err) {
      if (err.name === "AbortError") return;
      if (err.status === 401 && this.opts.onAuth) this.opts.onAuth(err);
      this.note(err.kind === "forbidden" ? "No access" : err.status === 401 ? "Sign-in required" : "Unavailable", err.message, err.kind === "forbidden" || err.status === 401 ? "forbidden" : "error");
      return { error: err };
    }
  }

  show(data) {
    if (this.drag) return;
    if (data.frame?.error) {
      const error = data.frame.error;
      const titles = { forbidden: "No access", config: "Chart configuration error", upstream: "Prometheus unavailable", limit: "Too much data", scope: "Not in this cluster", unavailable: "Unavailable", input: "Choose a value" };
      this.note(titles[error.kind] || "Unavailable", error.message, error.kind === "forbidden" ? "forbidden" : "error");
      this.data = data;
 this.geoView?.destroy();this.geoView=null;
      this.opts.onData?.(data);
      return;
    }
    if (data.frame?.display) {
      const lines = new Map((data.frame.lines || []).map((line) => [line.key,line]));
      data.frame.history = data.frame.display.map((item) => item.line || lines.get(item.key)).filter(Boolean);
    }
    // A panel that matched no series collapses to its title line (like the
    // server layout, layout.CollapsedHeight) and expands when data appears.
    const empty = !!data.frame?.noMatch && !data.frame?.error && !data.frame?.noData;
    if (empty !== !!this.collapsed) {
      this.collapsed = empty;
      if (empty) this.expandedHeight = this.opts.height || 280;
      this.opts.height = empty ? COLLAPSED_HEIGHT : (this.expandedHeight || this.baseHeight || 280);
      this.root.style.height = this.opts.height + "px";
      if (!this.opts.static) queueMicrotask(() => this.load()); // redraw at the new height
    }
    if(data.frame?.geo){
      this.root.querySelector(":scope > svg, :scope > .skeleton, :scope > .note")?.remove();
      if(!this.geoView)this.geoView=new GeoView(this.root,{onMark:t=>this.markTime(t),formatTime});
      this.geoView.setData(data.frame.geo);this.geoView.setMarkers(this.markers||[]);this.data=data;this.opts.onData?.(data);return;
    }
    this.geoView?.destroy();this.geoView=null;
    const tpl = document.createElement("template");
    tpl.innerHTML = data.svg;
    const svg = tpl.content.firstElementChild;
    this.root.querySelector(":scope > svg, :scope > .skeleton, :scope > .note")?.replaceWith(svg);
    this.root.querySelectorAll(":scope > svg").forEach((s) => s !== svg && s.remove());
    this.data = data;
    this.drawMarkers();
    this.opts.onData?.(data);
  }

  note(title, message, kind) {
    const n = el("div", { class: "note " + kind }, el("b", { text: title }), el("span", { text: message }));
    this.root.querySelector(":scope > svg, :scope > .skeleton, :scope > .note")?.replaceWith(n);
    this.data = null;
    this.drawMarkers();
  }

  // Load once near the viewport and redraw when the width changes: the SVG is
  // drawn for one width, so stretching it would rescale its text.
  autoload() {
    this.io = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        this.visible = entry.isIntersecting;
        if (entry.isIntersecting && !this.loaded) { this.loaded = true; this.load(); }
      }
    }, { rootMargin: "300px" });
    this.io.observe(this.root);
    let pending;
    this.ro = new ResizeObserver(() => {
      clearTimeout(pending);
      pending = setTimeout(() => { if (this.visible && this.width && Math.abs(this.root.clientWidth - this.width) > 24) this.load(); }, 200);
    });
    this.ro.observe(this.root);
    return this.root;
  }

  destroy() {
 this.geoView?.destroy();
    removeEventListener("anafarg-timezone", this.onTimezone);
    removeEventListener("anafarg-theme", this.onTimezone);
    this.unsubscribeMarkers?.();
    this.abort?.abort();
    this.io?.disconnect();
    this.ro?.disconnect();
  }

  markTime(time) {
    if (this.opts.onMark) this.opts.onMark(time);
    else this.markerStore.toggle(time);
  }

  setMarkers(markers) {
    this.markers = markers || [];
 this.geoView?.setMarkers(this.markers);
    this.drawMarkers();
  }

  drawMarkers() {
    this.markerLayer.replaceChildren();
    const g = this.data?.geometry;
    const svg = this.root.querySelector(":scope > svg");
    if (!g?.w || !svg || g.end <= g.start) return;
    const r = svg.getBoundingClientRect(), box = svg.viewBox.baseVal;
    const sx = r.width / box.width, sy = r.height / box.height;
    for (const marker of this.markers) {
      if (marker.time < g.start || marker.time > g.end) continue;
      this.markerLayer.append(el("div", { class: "anafarg-marker", style: {
        left: (g.x + (marker.time - g.start) / (g.end - g.start) * g.w) * sx + "px",
        top: g.y * sy + "px", height: g.h * sy + "px", borderLeftColor: marker.color,
      } }));
    }
  }

  plotPoint(e) {
    const g = this.data?.geometry;
    const svg = this.root.querySelector(":scope > svg");
    if (!g?.w || !svg) return null;
    const r = svg.getBoundingClientRect(), box = svg.viewBox.baseVal;
    const sx = r.width / box.width, sy = r.height / box.height;
    const x = (e.clientX - r.left) / sx, y = (e.clientY - r.top) / sy;
    return { g, x, y, sx, sy };
  }

  beginSelection(e) {
    if (e.button !== 0 || !e.isPrimary || e.target.closest("a, text, .note, .anafarg-tip")) return;
    const p = this.plotPoint(e);
    if (!p || p.x < p.g.x || p.x > p.g.x + p.g.w || p.y < p.g.y || p.y > p.g.y + p.g.h) return;
    this.drag = { ...p, pointer: e.pointerId, from: p.x, to: p.x };
    this.root.setPointerCapture(e.pointerId);
    this.root.tabIndex = -1;
    this.root.focus({ preventScroll: true });
    this.unhover();
  }

  moveSelection(e) {
    if (!this.drag || e.pointerId !== this.drag.pointer) return;
    const p = this.plotPoint(e);
    if (!p) return this.cancelSelection();
    const d = this.drag;
    d.to = Math.max(d.g.x, Math.min(d.g.x + d.g.w, p.x));
    Object.assign(this.selection.style, { display: "block", left: Math.min(d.from, d.to) * d.sx + "px",
      width: Math.abs(d.to - d.from) * d.sx + "px", top: d.g.y * d.sy + "px", height: d.g.h * d.sy + "px" });
  }

  endSelection(e) {
    if (!this.drag || e.pointerId !== this.drag.pointer) return;
    this.moveSelection(e);
    const d = this.drag;
    this.cancelSelection();
    if (!d) return;
    const time = (x) => d.g.start + (x - d.g.x) / d.g.w * (d.g.end - d.g.start);
    if (Math.abs(d.to - d.from) * d.sx < 6) {
      const at = time(d.to);
      let existing = null, distance = 8;
      for (const marker of this.markers) {
        const pixels = Math.abs(marker.time - at) / (d.g.end - d.g.start) * d.g.w * d.sx;
        if (pixels < distance) { existing = marker; distance = pixels; }
      }
      this.markTime(existing ? existing.time : Math.round(at));
      return;
    }
    this.opts.onSelect?.(time(Math.min(d.from, d.to)), time(Math.max(d.from, d.to)));
  }

  cancelSelection() {
    const d = this.drag;
    this.drag = null;
    this.selection.style.display = "none";
    if (d && this.root.hasPointerCapture(d.pointer)) this.root.releasePointerCapture(d.pointer);
  }

  unhover() {
    this.cross.style.display = this.tip.style.display = "none";
    this.root.classList.remove("dim");
    this.root.querySelectorAll(".series.hot").forEach((g) => g.classList.remove("hot"));
  }

  hover(e) {
    if (this.drag) return;
    const d = this.data;
    if (!d || !d.geometry || !d.geometry.w) return this.unhover();
    const g = d.geometry, f = d.frame;
    const svg = this.root.querySelector(":scope > svg");
    const r = svg.getBoundingClientRect();
    const sx = r.width / svg.viewBox.baseVal.width;
    const x = (e.clientX - r.left) / sx, y = (e.clientY - r.top) / sx;
    if (x < g.x || x > g.x + g.w || y < g.y - 4 || y > g.y + g.h + 4) return this.unhover();
    const t = g.start + (x - g.x) / g.w * (g.end - g.start);
    const rows = [];
    let title = formatTime(t);
    if (f.lines) {
      let snapped = null;
      for (const line of f.history || f.lines) {
        if (seriesRoles[line.role]?.reference && (f.referenceView === "strip" || (f.referenceView === "adaptive" && !g.references?.includes(line.key)))) continue;
        const p = nearest(line.points, t, f.step);
        if (!p) continue;
        snapped ??= p.t;
        rows.push({ color: line.color, name: line.name, value: p.v, key: line.key, labels: line.labels,
          text: seriesRoles[line.role]?.mirror ? formatValue(Math.abs(p.v), f.unit, f.perSecond) : undefined });
      }
      if (snapped != null) title = formatTime(snapped);
      rows.sort((a, b) => b.value - a.value);
      // Emphasize the series closest to the pointer.
      const yv = g.yMin + (g.y + g.h - y) / g.h * (g.yMax - g.yMin);
      let hot = null, best = Infinity;
      for (const row of rows) { const dist = Math.abs(row.value - yv); if (dist < best) { best = dist; hot = row.key; } }
      this.root.querySelectorAll(".series").forEach((s) => s.classList.toggle("hot", s.dataset.key === hot));
      this.root.classList.toggle("dim", rows.length > 1 && hot != null);
      for (const row of rows) row.hot = row.key === hot;
    } else if (f.states) {
      const n = g.rows || f.states.rows.length, rowH = g.h / n;
      const i = Math.floor((y - g.y) / rowH);
      const row = f.states.rows[i];
      if (!row) return this.unhover();
      const seg = row.segments.find((s) => s.from <= t && t < s.to);
      const color = seg?.color || (f.states.defs?.find((d) => seg && d.name === seg.state) || {}).color || "#9498a0";
      if (seg?.since) {
        title = row.name;
        rows.push({ color, name: f.states.runtime ? "Uptime" : "Duration", text: duration((seg.to - seg.since) / 1000) });
        rows.push({ color: "transparent", name: "Since", text: formatTime(seg.since) });
        rows.push({ color: "transparent", name: "At cursor", text: duration((t - seg.since) / 1000) });
        if (seg.epoch) {
          const epoch = seg.epoch;
          rows.push({ color: "transparent", name: "Pod", text: epoch.pod });
          if (epoch.uid) rows.push({ color: "transparent", name: "Pod UID", text: epoch.uid });
          if (epoch.created) rows.push({ color: "transparent", name: "Pod created", text: formatTime(epoch.created) });
          if (epoch.node) rows.push({ color: "transparent", name: "Node", text: epoch.node });
          if (epoch.replicaSet) rows.push({ color: "transparent", name: "ReplicaSet", text: epoch.replicaSet });
        }
        if (seg.to < f.end) rows.push({ color: "transparent", name: "Observed until", text: formatTime(seg.to) });
      } else {
        rows.push({ color, name: row.name, labels: row.labels, text: seg ? seg.state : "no sample" });
        if (seg) {
          rows.push({ color: "transparent", name: "Observed since", text: formatTime(seg.from) });
          rows.push({ color: "transparent", name: "Duration", text: duration((seg.to - seg.from) / 1000) });
        }
      }
    } else if (f.heatmap) {
      const h = f.heatmap, nb = h.bounds.length + (h.overflow ? 1 : 0);
      const b = Math.floor((g.y + g.h - y) / (g.h / nb));
      const ti = h.times.findIndex((tt) => tt >= t);
      if (b < 0 || b >= nb || ti < 0) return this.unhover();
      const lo = b === 0 ? (h.underflow ? -Infinity : h.lower) : h.bounds[b - 1], hi = b < h.bounds.length ? h.bounds[b] : Infinity;
      const range = formatValue(lo, h.boundUnit) + " … " + formatValue(hi, h.boundUnit);
      const rate = t < h.times[ti] - f.step ? -1 : h.rates[ti][b];
      title = formatTime(h.times[ti]);
      rows.push({ color: "transparent", name: range, text: rate < 0 ? "no sample" : formatValue(rate, "", true) });
    }
    if (!rows.length) return this.unhover();
    const px = g.x * sx;
    this.cross.style.display = "block";
    this.cross.style.left = (x * sx) + "px";
    this.cross.style.top = (g.y * sx) + "px";
    this.cross.style.height = (g.h * sx) + "px";
    this.tip.replaceChildren(el("div", { class: "t", text: title }), ...rows.slice(0, 14).map((row) =>
      el("div", { class: "r" }, el("i", { style: { background: row.color } }), (row.labels?.instance && row.name.includes(row.labels.instance) ? instanceLink(row.labels.instance, f.instanceURLs, row.name) : el("span", { text: row.name, style: row.hot ? { fontWeight: 500 } : {} })),
        el("b", { text: row.text ?? (f.age ? ageDuration(row.value) + " ago" : formatValue(row.value, f.unit, f.perSecond, f.timestamp)), title: f.timestamp && row.value != null ? exactTime(row.value) : null }))));
    const detail = rows.find((row) => row.hot) || rows[0];
    if (f.joinKeys?.length && detail.labels) {
      this.tip.append(el("div", { class: "t", text: detail.name, style: { marginTop: "6px" } }));
      for (const key of f.joinKeys) {
        const value = detail.labels[key];
        if (value) this.tip.append(el("div", { class: "r" }, el("span", { text: key }), (key === "instance" ? instanceLink(value, f.instanceURLs) : el("b", { text: value }))));
      }
    }
    if (f.timestamp && rows.length === 1 && rows[0].value != null) this.tip.append(el("div", { class: "t", text: exactTime(rows[0].value) }));
    if (rows.length > 14) this.tip.append(el("div", { class: "t", text: `+${rows.length - 14} more` }));
    this.tip.style.display = "block";
    const tw = this.tip.offsetWidth, cw = this.root.clientWidth;
    let left = x * sx + 14;
    if (left + tw > cw) left = Math.max(px, x * sx - tw - 14);
    this.tip.style.left = left + "px";
    this.tip.style.top = Math.max(0, y * sx - 10) + "px";
  }
}

function nearest(points, t, step) {
  if (!points || !points.length) return null;
  let lo = 0, hi = points.length - 1;
  while (lo < hi) { const mid = (lo + hi) >> 1; if (points[mid].t < t) lo = mid + 1; else hi = mid; }
  let best = points[lo];
  if (lo > 0 && Math.abs(points[lo - 1].t - t) < Math.abs(best.t - t)) best = points[lo - 1];
  return Math.abs(best.t - t) <= Math.max(step, 1) ? best : null;
}

// ---------- dashboard ----------

const RANGES = ["15m", "1h", "3h", "6h", "12h", "24h", "7d", "30d", "90d"];

export class DashboardView {
  // opts: client, base, fixed (Map label -> values, hidden), state ({range,
  // vars}), onState(state), onAuth(err), showHeader, theme()
  constructor(opts) {
    this.opts = opts;
    this.root = el("div", { class: "anafarg-dash" });
    this.panels = new Map();
    this.markerStore = timeMarkers(opts.client);
    this.unsubscribeMarkers = this.markerStore.subscribe((markers) => { this.markers = markers; });
    this.visible = new Set();
    this.state = { range: opts.state?.range || "", end: validEnd(opts.state?.end), vars: new Map(opts.state?.vars || []) };
    this.status = el("span", { class: "status" });
    this.onTimezone = () => {
      if (this.state.end && this.selectedTime) this.selectedTime.textContent = formatTime(Date.parse(this.state.end) - parseDuration(this.state.range)*1000) + " – " + formatTime(Date.parse(this.state.end));
    };
    addEventListener("anafarg-timezone", this.onTimezone);
  }

  params() {
    const out = [];
    if (this.state.range) out.push(["range", this.state.range]);
    if (this.state.end) out.push(["end", this.state.end], ["triage", "true"]);
 if(this.state.dataset)out.push(["dataset",this.state.dataset]);
    const vars = new Map([...this.state.vars, ...(this.opts.fixed || [])]);
    for (const [k, vs] of vars) for (const v of [].concat(vs)) if (v) out.push(["var-" + k, v]);
    return out;
  }

  async load() {
    const { client, base } = this.opts;
    try {
      this.meta = await client.get(base + "/meta", this.params());
    } catch (err) {
      if (err.status === 401 && this.opts.onAuth) return this.opts.onAuth(err);
      this.root.replaceChildren(el("div", { class: "message" }, el("h2", { text: err.kind === "forbidden" ? "No access" : "Unavailable" }), el("p", { class: "muted", text: err.message })));
      return;
    }
    const m = this.meta;
    if (!this.state.range) this.state.range = m.time.range;
 if(m.time.finite){this.state.dataset=m.time.dataset;if(!this.state.end)this.state.end=m.time.end;}
    for (const v of m.variables) if (!this.state.vars.has(v.label) && v.default) this.state.vars.set(v.label, v.default);
    await this.selectRequiredVariables(m);
    if (this.destroyed) return;
    this.build();
    this.refreshAll();
    const every = Math.max(5, parseDuration(m.time.updateInterval) || 30) * 1000;
    clearInterval(this.timer);
    if(!m.time.finite)this.timer=setInterval(()=>{if(!document.hidden)this.refreshAll(true)},every);
    document.addEventListener("visibilitychange", () => { if (!document.hidden) this.refreshAll(true); });
  }

  destroy() {
    this.destroyed = true;
    removeEventListener("anafarg-timezone", this.onTimezone);
    this.unsubscribeMarkers?.();
    this.markerButton?.destroy?.();
    for (const { view } of this.panels.values()) view.destroy();
    clearInterval(this.timer);
    this.metaAbort?.abort();
    this.io?.disconnect();
    this.ro?.disconnect();
    if (this.onResize) removeEventListener("resize", this.onResize);
  }

  // fit (dashboard scroll: false) scales every panel's height by one factor
  // so the dashboard fills the viewport below its header; gaps and headings
  // keep their size, like the server's fill layout.
  fit(reload = false) {
    if (!this.body || this.state.end) return;
    for (const p of this.panels.values()) if (!p.view.collapsed) p.view.root.style.height = p.view.baseHeight + "px";
    const natural = this.body.offsetHeight;
    for (const p of this.panels.values()) if (!p.view.collapsed) p.view.root.style.height = "0px";
    const fixed = this.body.offsetHeight;
    for (const p of this.panels.values()) if (!p.view.collapsed) p.view.root.style.height = p.view.baseHeight + "px";
    const rowTotal = natural - fixed;
    const viewport = document.documentElement.clientHeight || innerHeight;
    const avail = viewport - this.body.getBoundingClientRect().top - 16;
    if (rowTotal <= 0 || avail - fixed < 100) return;
    const f = (avail - fixed) / rowTotal;
    for (const [id, p] of this.panels) {
      if (p.view.collapsed) continue;
      const h = Math.max(100, Math.round(p.view.baseHeight * f));
      const changed = Math.abs(h - (p.view.opts.height || 0)) > 4;
      p.view.opts.height = h;
      p.view.root.style.height = h + "px";
      if (changed && reload && this.visible.has(id)) this.refresh(id);
    }
    this.dividers();
  }

  // dividers draws the lines between panels like the server renderer: a
  // horizontal line between consecutive panel lines and vertical lines
  // between neighbours that run on to meet them. Rows wrap, so visual lines
  // are found from the panels' positions.
  dividers() {
    const body = this.body;
    if (!body) return;
    for (const d of body.querySelectorAll(":scope > .anafarg-divider")) d.remove();
    const origin = body.getBoundingClientRect();
    const boxes = [...body.querySelectorAll(".anafarg-panel, .anafarg-heading")].map((p) => {
      const b = p.getBoundingClientRect();
      return { x: b.left - origin.left, y: b.top - origin.top, w: b.width, h: b.height, heading: p.classList.contains("anafarg-heading") };
    });
    const inset = 12, half = 8, epsilon = 2;
    const add = (x, y, w, h) => body.append(el("div", { class: "anafarg-divider", style: `left:${x}px;top:${y}px;width:${w}px;height:${h}px` }));
    // Compare neighbouring rectangles, so separators never cross another
    // group's charts or heading when stacks have different heights.
    for (const a of boxes) for (const b of boxes) {
      if (a.heading || b.heading) continue;
      if (Math.abs(b.x - (a.x + a.w) - 16) < epsilon) {
        const top = Math.max(a.y, b.y), bottom = Math.min(a.y + a.h, b.y + b.h);
        if (bottom > top) add(b.x - half, top + inset, 1, Math.max(0, bottom - top - 2*inset));
      }
      if (Math.abs(b.y - (a.y + a.h) - 16) < epsilon) {
        const left = Math.max(a.x, b.x), right = Math.min(a.x + a.w, b.x + b.w);
        if (right > left) add(left + inset, b.y - half, Math.max(0, right - left - 2*inset), 1);
      }
    }
  }

  build() {
    for (const { view } of this.panels.values()) view.destroy();
    this.panels.clear();
    this.visible.clear();
    const m = this.meta;
    const controls = el("div", { class: "controls" });
    this.controls = controls;
    for (const v of m.variables) {
      // Fixed by the embedder or a link, or an external label with a single value.
      if (v.pinned || this.opts.fixed?.has(v.label) || (m.externalLabels && v.label in m.externalLabels)) continue;
      const select = el("select", { "aria-label": v.title || v.label, onchange: () => {
        const val = select.value;
        select.title = val;
        if (val) this.state.vars.set(v.label, [val]); else this.state.vars.delete(v.label);
        this.changed();
      } });
      const cur = [].concat(this.state.vars.get(v.label) || [])[0];
      if (!v.required) select.append(el("option", { value: "", text: "All" }));
      else if (!cur) {
        select.append(el("option", { value: "", text: "Loading…" }));
        select.disabled = true;
      }
      if (cur) select.append(el("option", { value: cur, text: cur, selected: true }));
      select.title = cur || "";
      // Load before opening: native popups size themselves from current options.
      this.fillVariable(v, select);
      controls.append(el("label", {}, v.title || v.label, select));
    }
    const range = el("select", { "aria-label": "Time range", onchange: () => { this.state.range = range.value;this.state.end=m.time.finite?m.time.end:""; this.updateSelection(); this.changed(); } });
    for (const r of new Set([...RANGES, this.state.range])) range.append(el("option", { value: r, text: "Last " + r, selected: r === this.state.range }));
    this.rangeSelect = range;
    this.selectedTime = el("span", { class: "status" });
    this.liveButton = el("button", { text:m.time.finite?"Full recording":"Back to live",onclick:()=>{
 this.state.end=m.time.finite?m.time.end:"";
      this.state.range = m.time.finite?m.time.range:(this.liveRange||m.time.range);
      this.updateSelection();
      this.changed();
    } });
    this.markerButton?.destroy?.();
    this.markerButton = markerControl(this.opts.client);
    controls.append(this.selectedTime, this.liveButton, this.markerButton, this.status);
    if (this.opts.timeControlsHost) this.opts.timeControlsHost.replaceChildren(range);
    else controls.append(range);
    if (this.opts.controlsHost) {
      this.opts.controlsHost.hidden = false;
      this.opts.controlsHost.replaceChildren(controls);
      controls.style.margin = "0";
    }
    const children = [];
    if (this.opts.showHeader !== false) {
      children.push(el("div", { class: "head" }, el("div", {}, el("h1", { text: m.title }), m.description ? el("p", { text: m.description }) : null), this.opts.controlsHost ? null : controls));
    } else {
      if (!this.opts.controlsHost) children.push(el("div", { class: "head" }, controls));
    }
    const body = el("div", { class: "anafarg-body" });
    for (const item of m.layout) body.append(this.item(item, m));
    children.push(body);
    this.root.replaceChildren(...children);
    this.body = body;
    this.updateSelection();
    requestAnimationFrame(() => this.dividers());
    if (m.scroll === false) {
      this.fit();
      // Fit again once the header and web fonts have their final size.
      requestAnimationFrame(() => this.fit(true));
      document.fonts?.ready.then(() => this.fit(true));
      let pendingFit;
      if (this.onResize) removeEventListener("resize", this.onResize);
      this.onResize = () => { clearTimeout(pendingFit); pendingFit = setTimeout(() => this.fit(true), 200); };
      addEventListener("resize", this.onResize);
    }

    this.io?.disconnect();
    this.io = new IntersectionObserver((entries) => {
      for (const e of entries) {
        const id = e.target.dataset.panel;
        if (e.isIntersecting) {
          this.visible.add(id);
          const p = this.panels.get(id);
          if (p && !p.loaded) this.refresh(id);
        } else this.visible.delete(id);
      }
    }, { rootMargin: "200px" });
    this.ro?.disconnect();
    let pending;
    this.ro = new ResizeObserver((entries) => {
      for (const entry of entries) this.panels.get(entry.target.dataset.panel)?.view.drawMarkers();
      cancelAnimationFrame(this.dividerFrame);
      this.dividerFrame = requestAnimationFrame(() => this.dividers());
      clearTimeout(pending);
      pending = setTimeout(() => {
        for (const [id, p] of this.panels) if (p.view.width && Math.abs(p.view.root.clientWidth - p.view.width) > 24 && this.visible.has(id)) this.refresh(id);
      }, 250);
    });
    for (const p of this.panels.values()) { this.io.observe(p.view.root); this.ro.observe(p.view.root); }
  }

  item(it, m) {
    if (it.heading) return el("h2", { class: "anafarg-heading", text: it.heading });
    if (it.row) {
      const row = el("div", { class: "anafarg-row" });
      for (const child of flatten(it.row.children)) {
        if (child.stack) {
          const group = el("section", { class: "anafarg-stack" });
          const weight = child.weight || 1;
          Object.assign(group.style, { flex: `${weight} ${weight} 0px`, minWidth: `min(${m.defaults.minWidthEm}em, 100%)` });
          for (const item of child.stack) group.append(this.item({ ...item, weight: (item.weight || 1) * (it.weight || 1) }, m));
          row.append(group);
        } else row.append(this.leaf(child, m, true, it.weight || 1));
      }
      return row;
    }
    const row = el("div", { class: "anafarg-row" });
    row.append(this.leaf(it, m, false, it.weight || 1));
    return row;
  }

  leaf(it, m, inRow, verticalWeight = 1) {
    const height = Math.round((it.height || m.defaults.height) * verticalWeight);
    const view = new PanelView({
      client: this.opts.client, path: this.opts.base + "/panels/" + encodeURIComponent(it.id),
      params: () => this.params(), height, title: m.titles[it.id], onAuth: this.opts.onAuth, theme: this.opts.theme,
      onSelect: (start, end) => this.selectTime(start, end),
      onMark: (time) => this.markTime(time),
      detailURL: () => {
        const path = this.opts.base.replace(/^\/api\/v1/, "").replace(/^(\/(?:public\/[^/]+|d)\/[^/]+)$/, "$1/");
        const url = new URL(path, this.opts.client.origin || location.origin);
        url.search = new URLSearchParams([...this.params(), ["panel", it.id]]).toString();
        return url.href;
      },
    });
    view.setMarkers(this.markers);
    view.root.dataset.panel = it.id;
    view.baseHeight = height;
    const weight = inRow ? (it.weight || 1) : 1;
    Object.assign(view.root.style, inRow ? { flex: `${weight} ${weight} 0px`, minWidth: `min(${m.defaults.minWidthEm}em, 100%)` } : { flex: "1 1 100%" });
    this.panels.set(it.id, { view, loaded: false });
    return view.root;
  }

  async selectRequiredVariables(meta) {
    this.initialVariableValues = new Map();
    let changed = false;
    for (const v of meta.variables) {
      if (!v.required || v.pinned || this.opts.fixed?.has(v.label) ||
          (meta.externalLabels && v.label in meta.externalLabels) ||
          [].concat(this.state.vars.get(v.label) || []).some(Boolean)) continue;
      try {
        const params = this.params().filter(([key]) => key !== "var-" + v.label);
        const res = await this.opts.client.get(this.opts.base + "/variables/" + encodeURIComponent(v.label), params);
        if (this.destroyed) return;
        const values = sortLabelValues([...new Set(res.values.filter(Boolean))].sort());
        this.initialVariableValues.set(v.label, values);
        if (values.length) {
          this.state.vars.set(v.label, [values[0]]);
          changed = true;
        }
      } catch { /* the selector reports unavailable values and can retry */ }
    }
    if (changed) this.opts.onState?.(this.state);
  }

  async fillVariable(v, select) {
    const controls = this.controls;
    try {
      const params = this.params().filter(([k]) => k !== "var-" + v.label);
      const cached = this.initialVariableValues?.get(v.label);
      this.initialVariableValues?.delete(v.label);
      const values = cached || (await this.opts.client.get(this.opts.base + "/variables/" + encodeURIComponent(v.label), params)).values;
      if (this.controls !== controls) return;
      const cur = select.value;
      const choices = sortLabelValues([...new Set([...values, ...(cur ? [cur] : [])].filter(Boolean))].sort());
      select.replaceChildren();
      if (!v.required) select.append(el("option", { value: "", text: "All" }));
      for (const val of choices) select.append(el("option", { value: val, text: val }));
      select.value = cur || (v.required ? choices[0] || "" : "");
      select.disabled = v.required && !choices.length;
      if (select.disabled) select.append(el("option", { value: "", text: "No available values" }));
      select.title = select.value;
      if (v.required && !cur && select.value) {
        this.state.vars.set(v.label, [select.value]);
        this.changed();
      }
    } catch {
      if (this.controls !== controls || select.value) return;
      if (v.required) {
        select.replaceChildren(el("option", { value: "", text: "Values unavailable" }));
        select.disabled = true;
      }
    }
  }

  markTime(time) { this.markerStore.toggle(time); }

  selectTime(start, end) {
    // Match the minimum query step; very short brushes still show one interval.
    const seconds = Math.max((this.meta?.time.finite ? .001 : 15),(end-start)/1000);
    if (!this.state.end) this.liveRange = this.state.range;
    this.state.range = seconds + "s";
    this.state.end = new Date(Math.round(end)).toISOString();
    this.updateSelection();
    this.changed();
  }

  updateSelection() {
    const selected = !!this.state.end;
    this.root.classList.toggle("anafarg-triage", selected);
    this.liveButton.hidden = this.selectedTime.hidden = !selected;
    this.rangeSelect.hidden = selected;
    this.selectedTime.textContent = selected ? formatTime(Date.parse(this.state.end) - parseDuration(this.state.range) * 1000) + " – " + formatTime(Date.parse(this.state.end)) : "";
    if (!selected) this.rangeSelect.value = this.state.range;
    for (const { view } of this.panels.values()) {
      if (!view.collapsed) {
        view.opts.height = view.baseHeight;
        view.root.style.height = view.baseHeight + "px";
      }
    }
    requestAnimationFrame(() => {
      if (this.meta.scroll === false) this.fit(true);
      this.dividers();
    });
  }

  changed() {
    this.opts.onState?.(this.state);
    this.refreshAll();
  }

  async refresh(id) {
    const p = this.panels.get(id);
    if (!p) return;
    p.loaded = true;
    const frame = await p.view.load();
    if (frame?.stale) this.stale = true;
    return frame;
  }

  async refreshAll(onlyVisible = false) {
    if (this.meta.dynamicLayout) {
      this.metaAbort?.abort();
      const controller = this.metaAbort = new AbortController();
      try {
        const meta = await this.opts.client.get(this.opts.base + "/meta", this.params(), controller.signal);
        if (controller.signal.aborted) return;
        if (JSON.stringify([meta.layout, meta.titles]) !== JSON.stringify([this.meta.layout, this.meta.titles])) {
          this.meta = meta;
          this.build();
        }
      } catch (err) {
        if (err.name === "AbortError") return;
        if (err.status === 401 && this.opts.onAuth) this.opts.onAuth(err);
        this.status.textContent = "Layout update failed: " + err.message;
        this.status.classList.add("stale");
        return;
      }
    }
    this.stale = false;
    const ids = [...this.panels.keys()].filter((id) => this.visible.has(id) || !onlyVisible);
    for (const [id, p] of this.panels) if (!this.visible.has(id)) p.loaded = false;
    await Promise.all(ids.filter((id) => this.visible.has(id)).map((id) => this.refresh(id)));
    const now = new Date();
    this.status.textContent = (this.stale ? "stale · " : "") + "updated " + now.toLocaleTimeString();
    this.status.classList.toggle("stale", this.stale);
  }
}

function validEnd(end) {
  return end && Number.isFinite(Date.parse(end)) ? new Date(end).toISOString() : "";
}

function flatten(children) {
  const out = [];
  for (const c of children) if (c.row) out.push(...flatten(c.row.children)); else if (c.id || c.stack) out.push(c);
  return out;
}

export function parseDuration(s) {
  const m = /^(\d+(?:\.\d+)?)(ms|s|m|h|d)$/.exec(s || "");
  if (!m) return 0;
  return Number(m[1]) * { ms:.001,s:1,m:60,h:3600,d:86400 }[m[2]];
}

function parseVars(s) {
  const out = new Map();
  for (const [k, v] of new URLSearchParams(s || "")) out.set(k, [...(out.get(k) || []), v]);
  return out;
}

// ---------- custom elements ----------

const HOST_CSS = `:host { display: block; font: 14px/1.45 Inter, ui-sans-serif, system-ui, sans-serif; color: var(--text, inherit); }
.controls { display: flex; flex-wrap: wrap; gap: 8px 12px; align-items: center; margin: 0 0 12px; }
.controls label { display: flex; gap: 6px; align-items: center; color: var(--muted, #4b5563); font-size: 13px; }
button, select { font: inherit; color: inherit; background: var(--panel, #fff); border: 1px solid var(--input, #a6b2c1); border-radius: 8px; min-height: 32px; padding: 4px 10px; }
.status { font-size: 12px; color: var(--muted, #4b5563); } .status.stale { color: var(--warning, #8a6508); }
.message { padding: 16px; text-align: center; color: var(--muted, #4b5563); }
h1 { font-size: 18px; font-weight: 500; margin: 0; } .head p { margin: 0; color: var(--muted, #4b5563); }
.head { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 8px 24px; }
` + PANEL_CSS;

// Self-hosted fonts also work when the custom elements run on another page.
let fontsLoaded = false;
function loadComponentFonts() {
 if (fontsLoaded || typeof FontFace === "undefined" || !document.fonts) return;
 fontsLoaded = true;
 for (const [weight, file] of [["400","regular"],["500","medium"],["600","semibold"]]) {
  const url = new URL("../static/fonts/inter-4.1-" + file + ".ttf", import.meta.url);
  const face = new FontFace("Inter", 'url("' + url.href + '")', { weight, style: "normal" });
  document.fonts.add(face);
  face.load().catch(() => {});
 }
}

class AnafargBase extends (typeof HTMLElement !== "undefined" ? HTMLElement : class {}) {
  static get observedAttributes() { return ["src", "name", "vars", "range", "height", "theme"]; }
  constructor() {
    super();
    loadComponentFonts();
    this.attachShadow({ mode: "open" });
    this.shadowRoot.append(el("style", { text: HOST_CSS }));
  }
  // Embedders set getToken (async function) or token to send a bearer
  // access token for Anafarg's audience; setting either re-renders.
  set token(v) { this._token = v; if (this.isConnected) this.render(); }
  set getToken(fn) { this._getToken = fn; if (this.isConnected) this.render(); }
  get getToken() { return this._getToken; }
  get client() {
    return new Client(this.getAttribute("src") || "", this._getToken || (this._token ? async () => this._token : null));
  }
  themeFn() { return () => this.getAttribute("theme") || theme(); }
  connectedCallback() { this.render(); }
  attributeChangedCallback() { if (this.isConnected) this.render(); }
}

class AnafargChart extends AnafargBase {
  render() {
    const name = this.getAttribute("name");
    if (!name) return;
    const vars = parseVars(this.getAttribute("vars"));
    const params = () => {
      const out = [];
      if (this.getAttribute("range")) out.push(["range", this.getAttribute("range")]);
      for (const [k, vs] of vars) for (const v of vs) out.push(["var-" + k, v]);
      return out;
    };
    this.view?.root.remove();
    this.view = new PanelView({ client: this.client, path: "/api/v1/charts/" + encodeURIComponent(name), params, height: Number(this.getAttribute("height")) || 280, theme: this.themeFn() });
    this.shadowRoot.append(this.view.root);
    requestAnimationFrame(() => this.view.load());
    clearInterval(this.timer);
    this.timer = setInterval(() => !document.hidden && this.view.load(), 30000);
  }
  disconnectedCallback() { clearInterval(this.timer); }
}

class AnafargDashboard extends AnafargBase {
  render() {
    const name = this.getAttribute("name");
    if (!name) return;
    this.view?.destroy();
    this.view?.root.remove();
    this.view = new DashboardView({
      client: this.client, base: "/api/v1/dashboards/" + encodeURIComponent(name),
      fixed: parseVars(this.getAttribute("vars")), state: { range: this.getAttribute("range") || "" },
      showHeader: !this.hasAttribute("hide-title"), theme: this.themeFn(),
    });
    this.shadowRoot.append(this.view.root);
    this.view.load();
  }
  disconnectedCallback() { this.view?.destroy(); }
}

if (typeof customElements !== "undefined") {
  if (!customElements.get("anafarg-chart")) customElements.define("anafarg-chart", AnafargChart);
  if (!customElements.get("anafarg-dashboard")) customElements.define("anafarg-dashboard", AnafargDashboard);
}
