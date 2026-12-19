import { labelValue, labelPreview, multilineLabel, updateLabelDetails, labelHeading } from "./label-syntax.js";
import { renderModes, seriesRoles } from "./chart-schema.js";
// Metric explorer: every discovered family of every job you may read,
// with default charts, label filters, aggregation, and the ClusterChart YAML
// that reproduces the current view.
import { instanceLink, PanelView, ApiError, formatValue, duration, ageDuration, markerControl, sortLabelValues } from "./embed.js";
import { renderBreadcrumbs } from "./navigation.js";

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children) if (c != null) e.append(c);
  return e;
}

const TYPES = { line: "Gauge", rate: "Counter", heatmap: "Histogram", state: "State", info: "Info", unsupported: "Unsupported" };

export function normalizeBreakdowns(s) {
  s.by = s.by.filter((label) => !s.vars.get(label)?.length);
  if (s.vars.get(s.split)?.length) s.split = "";
  return s;
}

export function breakdownLabels(labels, vars) {
  return labels.filter((label) => label.name !== "le" && label.values.length > 1 && !vars.get(label.name)?.length);
}

function state() {
  const q = new URLSearchParams(location.search);
  const vars = new Map();
  for (const [k, v] of q) if (k.startsWith("var-")) vars.set(k.slice(4), [...(vars.get(k.slice(4)) || []), v]);
  return normalizeBreakdowns({ p: q.get("p") || "", dataset:q.get("dataset")||"", namespace: q.get("namespace") || "", monitor: q.get("monitor") || "", job: q.get("job") || "", family: q.get("family") || "", q: q.get("q") || "", exact: q.get("exact") === "1",
    types: (q.get("type") || "").split(",").filter(Boolean), prefixes: (q.get("prefix") || "").split(",").filter(Boolean),
    timeAxis: q.get("time-axis") || "", render: q.get("render") || "", durationValues: q.get("duration-values") || "1", view: q.get("view") || "", quantile: q.get("quantile") || "", split: q.get("split") || "",
    agg: q.get("agg") || "", by: (q.get("by") || "").split(",").filter(Boolean), top: q.get("top") || "",
    range: q.get("range") || "1h", end: q.get("end") || "", vars });
}

function push(s, replace = false) {
  const q = new URLSearchParams();
  if (s.p) q.set("p", s.p);
 if(s.dataset)q.set("dataset",s.dataset);
  if (s.namespace) q.set("namespace", s.namespace);
  if (s.monitor) q.set("monitor", s.monitor);
  if (s.q) q.set("q", s.q);
  if (s.q && s.exact) q.set("exact", "1");
  if (s.types.length) q.set("type", s.types.join(","));
  if (s.prefixes.length) q.set("prefix", s.prefixes.join(","));
  if (s.job) q.set("job", s.job);
  if (s.family) q.set("family", s.family);
  if (s.render) q.set("render", s.render);
  if (s.timeAxis) q.set("time-axis", s.timeAxis);
  if (s.render === "duration") q.set("duration-values", s.durationValues || "1");
  if (s.view) q.set("view", s.view);
  if (s.split) q.set("split", s.split);
  if (s.view === "quantile" && s.quantile) q.set("quantile", s.quantile);
  if (s.agg) q.set("agg", s.agg);
  if (s.by.length) q.set("by", s.by.join(","));
  if (s.top) q.set("top", s.top);
  if (s.range && s.range !== "1h") q.set("range", s.range);
  if (s.end) q.set("end", s.end);
  for (const [k, vs] of s.vars) for (const v of vs) q.append("var-" + k, v);
  const url = "/explore" + (q.toString() ? "?" + q : "");
  if (replace) history.replaceState(null, "", url); else history.pushState(null, "", url);
}

// A raw series name matches its family, including histogram and summary
// component series and counter samples.
export function exactMetricName(family, query) {
  const name = query.trim();
  return name === family.name || ["_bucket", "_sum", "_count", "_total"].some((suffix) => name === family.name + suffix);
}

// Each search token must match within one field.
function combineSearchScores(scores){
  if(!scores.length)return 0;
  if(scores.some(score=>!Number.isFinite(score)))return Infinity;
  return Math.max(...scores.map(score=>Math.floor(score/1e6)))*1e6+scores.reduce((sum,score)=>sum+score%1e6,0)/scores.length;
}
export function fuzzyScore(text,query){
  text=text.toLowerCase();
  const scores=query.toLowerCase().trim().split(/\s+/).filter(Boolean).map(token=>{
    if(text===token)return 0;
    const direct=text.indexOf(token);
    if(direct>=0)return (direct===0?1:2)*1e6+Math.min(direct,1000)+Math.min(text.length-token.length,1000)/1001;
    // Try each starting position so an early loose match cannot hide a tighter one.
    let best=Infinity;
    for(let start=text.indexOf(token[0]);start>=0;start=text.indexOf(token[0],start+1)){
      let end=start;
      for(let i=1;i<token.length;i++){end=text.indexOf(token[i],end+1);if(end<0)break}
      if(end<0)continue;
      const gaps=end-start+1-token.length;
      const boundary=start===0||/[^a-z0-9]/.test(text[start-1]);
      best=Math.min(best,gaps*10+start+(boundary?0:5));
    }
    return Number.isFinite(best)?3e6+Math.min(best,9000):Infinity;
  });
  return combineSearchScores(scores);
}
export function metricSearchScore(metric,query){
  const fields=[metric.name,metric.title,metric.job,metric.help,metric.reason,...(metric.images||[])];
  return combineSearchScores(query.trim().split(/\s+/).filter(Boolean).map(token=>
    Math.min(...fields.map((field,index)=>fuzzyScore(field||'',token)+(index===0?0:10000)))
  ));
}

const PREFIXES = ["rest_client", "node", "container", "machine", "kube", "kubelet", "apiserver", "etcd", "go", "process", "prometheus", "promhttp", "coredns", "cilium", "envoy", "nginx", "redis", "redpanda", "loki"];
function metricPrefix(f) { return PREFIXES.find((prefix) => f.name.startsWith(prefix + "_")) || "application"; }

function yamlValue(v) {
  return /^[A-Za-z0-9_./-]+$/.test(v) && !/^(y|n|yes|no|on|off|true|false|null|~)$/i.test(v) && !/^(?:[+-]?(?:[0-9]|\.[0-9])|[-+]?\.inf$|\.nan$)/i.test(v) ? v : JSON.stringify(v);
}

// Block-style YAML for plain objects, arrays and scalars.
export function toYAML(value, indent = "") {
  if (Array.isArray(value)) {
    return value.map((v) => {
      if (v !== null && typeof v === "object") {
        const inner = toYAML(v, indent + "  ").replace(/^\s+/, "");
        return indent + "- " + inner;
      }
      return indent + "- " + yamlValue(String(v)) + "\n";
    }).join("");
  }
  let out = "";
  for (const [k, v] of Object.entries(value)) {
    if (v === undefined) continue;
    if (v !== null && typeof v === "object" && (Array.isArray(v) ? v.length : Object.keys(v).length)) {
      out += indent + k + ":\n" + toYAML(v, indent + "  ");
    } else if (typeof v === "boolean" || typeof v === "number") {
      out += indent + k + ": " + v + "\n";
    } else {
      out += indent + k + ": " + yamlValue(String(v)) + "\n";
    }
  }
  return out;
}

export function chartYAML(s, family) {
  const [kind, namespace, name] = s.p.split("/");
  const spec = {
    title: family.title || family.name,
    ...(kind==="Prometheus"?{prometheusRef:{namespace,name}}:{dataSourceRef:{kind, ...(kind==="ClusterDataSource"?{}:{namespace}),name}}),
 ...(s.dataset?{dataset:s.dataset}:{}),
    metric: { job: family.job, name: family.name, type: family.type },
  };
  if (s.vars.size) {
    spec.match = {};
    for (const [k, vs] of s.vars) spec.match[k] = vs.length === 1 ? vs[0] : { in: vs };
  }
  if (s.agg) spec.aggregate = s.by.length ? { op: s.agg, by: s.by } : { op: s.agg };
  if (s.top) spec.top = { count: Number(s.top) };
  if (s.render && s.render !== "auto") spec.render = s.render;
  if (s.render === "duration") spec.duration = { values: (s.durationValues || "1").split(",").map(v => ({ value: Number(v.trim()), label: v.trim() })) };
  if (s.view) spec.view = s.view;
  if (s.timeAxis) spec.timeAxis = s.timeAxis;
  if (s.view === "quantile") spec.quantile = Number(s.quantile);
  const chart = {
    apiVersion: "anafarg.codemowers.io/v1alpha1", kind: "ClusterChart",
    metadata: { name: family.name.replace(/[^a-z0-9]+/gi, "-").toLowerCase().replace(/^-|-$/g, "").slice(0, 63) }, spec,
  };
  if (!s.split) return toYAML(chart);
  const inline = { ...spec };
  delete inline.prometheusRef;delete inline.dataSourceRef;delete inline.dataset;
  if (inline.match) {
    inline.match = { ...inline.match };
    delete inline.match[s.split];
    if (!Object.keys(inline.match).length) delete inline.match;
  }
  const selected = s.vars.get(s.split) || [];
  return toYAML({ apiVersion: chart.apiVersion, kind: "ClusterDashboard", metadata: chart.metadata,
    spec: { title: spec.title, prometheusRef: spec.prometheusRef, dataSourceRef:spec.dataSourceRef, dataset:spec.dataset,time: { range: s.range || "1h" },
      ...(selected.length ? { variables: [{ label: s.split, multi: true, values: selected, default: selected }] } : {}),
      layout: { stack: [{ id: "split", repeat: { by: s.split, columns: 2, source: spec.metric, stack: [{ id: "metric", chart: inline }] } }] } } });
}

// Minimal YAML highlighter: keys (also inside flow maps), quoted strings,
// numbers, booleans/null, comments and punctuation. Builds text nodes, so
// nothing is parsed as HTML.
const YAML_TOKEN = /(#.*$)|("(?:[^"\\]|\\.)*"|'[^']*')|([A-Za-z_][\w.\/-]*)(?=:(?:\s|$))|([{}\[\],:]|^\s*-(?=\s))|(-?\d+(?:\.\d+)?(?![\w.\/-]))|\b(true|false|null|~)\b|([^\s{}\[\],:#"']+)|(\s+)/gm;
const YAML_CLASS = ["", "y-comment", "y-string", "y-key", "y-punct", "y-number", "y-bool", "y-value", ""];

export function highlightYAML(text) {
  const out = [];
  const refs = new Map([...text.matchAll(/^([ \t]*(?:-[ \t]+)?chartRef:[ \t]*)(?:"([^"]+)"|'([^']+)'|([^\s#]+))/gm)]
    .map((m) => [m.index + m[1].length, m[2] || m[3] || m[4]]));
  for (const m of text.matchAll(YAML_TOKEN)) {
    const group = m.findIndex((g, i) => i > 0 && g !== undefined);
    const cls = YAML_CLASS[group];
    const ref = refs.get(m.index);
    out.push(ref ? el("a", { class: cls, href: "/charts/" + encodeURIComponent(ref) + "?view=source", text: m[0] }) : cls ? el("span", { class: cls, text: m[0] }) : document.createTextNode(m[0]));
  }
  return out;
}

export class Explorer {
  constructor(root, client, onAuth, controlsHost = null, timeControlsHost = null) {
    this.controlsHost = controlsHost;
    this.timeControlsHost = timeControlsHost;
    this.root = root;
    this.client = client;
    this.onAuth = onAuth;
    this.s = state();
    this.shown = 24;
    this.previewModes = new Map();
    this.timer = setInterval(() => {
      if (!document.hidden && !this.catalog?.archive) for (const view of this.views || []) if (view.visible || (view === this.splitParent && this.splitViews?.some((v) => v.visible))) view.load();
    }, 15000);
    addEventListener("popstate", () => { this.s = state(); this.shown = 24; this.render(); });
  }

  async start() {
    try {
      const list = await this.client.get("/api/v1/sources");
      this.proms = list.sources.map((r) => (r.kind||"Prometheus")+"/"+(r.namespace||"_")+"/"+r.name);
      if (!this.s.p) this.s.p = list.default || this.proms[0] || "";
      await this.loadCatalog();
    } catch (err) {
      if (err.status === 401) return this.onAuth(err);
      this.root.replaceChildren(el("div", { class: "message" }, el("h2", { text: "Unavailable" }), el("p", { class: "muted", text: err.message }),
        el("button", { text: "Retry discovery", onclick: () => this.start() })));
      return;
    }
    this.render();
  }

  async loadCatalog(refresh = false) {
    const catalogParams=refresh?[["refresh","1"]]:[];if(this.s.dataset)catalogParams.push(["dataset",this.s.dataset]);
 const catalog=await this.client.get(`/api/v1/sources/${this.s.p}/catalog`,catalogParams);
    if (!catalog || !Array.isArray(catalog.jobs)) throw new Error("Discovery returned an invalid catalog. Please retry.");
    const families = catalog.jobs.flatMap((job) => job.families || []);
    this.catalog = catalog;
    this.datasets=catalog.datasets||[];
    if(this.catalog.archive && !this.s.end) this.selectDataset(this.s.dataset,false);
    this.families = families;
    const monitors = new Map();
    const kinds = { serviceMonitor: "ServiceMonitor", podMonitor: "PodMonitor", probe: "Probe", scrapeConfig: "ScrapeConfig" };
    for (const job of catalog.jobs) for (const key of job.monitors || []) {
      const [kind, namespace, name] = key.split("/");
      if (!kinds[kind] || !namespace || !name) continue;
      if (!monitors.has(key)) monitors.set(key, { key, kind: kinds[kind], namespace, name, jobs: [] });
      monitors.get(key).jobs.push(job);
    }
    this.monitors = [...monitors.values()].sort((a, b) => a.namespace.localeCompare(b.namespace) || a.name.localeCompare(b.name) || a.kind.localeCompare(b.kind));
    if (!this.s.monitor && this.s.job) {
      const owners = this.monitors.filter((m) => m.jobs.some((j) => j.name === this.s.job));
      if (owners.length === 1) { this.s.monitor = owners[0].key; this.s.namespace = owners[0].namespace; }
    }
  }

  sourceJobs() {
    return this.catalog.jobs.filter((job) => {
      if (this.s.monitor) return (job.monitors || []).includes(this.s.monitor);
      if (this.s.namespace === "-") return !job.monitors?.length;
      return !this.s.namespace || (job.monitors || []).some((key) => key.split("/")[1] === this.s.namespace);
    });
  }

  monitorNavigation(matchingJobs, constrained) {
    const nav = el("nav", { "aria-label": "Monitors" });
    const link = (text, count, active, patch, title = "") => el("a", { href: "#", class: active ? "on" : "", title,
      onclick: (e) => { e.preventDefault(); this.set({ family: "", q: "", ...patch }); } }, el("span", { text }), el("small", { text: String(count) }));
    const monitors = this.monitors.filter((m) => (!this.s.namespace || m.namespace === this.s.namespace) && (!constrained || m.jobs.some((j) => matchingJobs.has(j.name))));
    nav.append(link("All monitors", monitors.length, !this.s.monitor && !this.s.job, { monitor: "", job: "" }));
    let namespace;
    for (const m of monitors) {
      if (!this.s.namespace && namespace !== m.namespace) { nav.append(el("div", { class: "x-monitor-namespace", text: m.namespace })); namespace = m.namespace; }
      nav.append(link(m.kind + " / " + m.name, m.jobs.reduce((n, j) => n + (j.families?.length || 0), 0), this.s.monitor === m.key,
        { namespace: m.namespace, monitor: m.key, job: m.jobs.length === 1 ? m.jobs[0].name : "" }, m.key));
    }
    const unattributed = this.catalog.jobs.filter((j) => !j.monitors?.length && (!constrained || matchingJobs.has(j.name)));
    if ((!this.s.namespace || this.s.namespace === "-") && unattributed.length) {
      nav.append(el("div", { class: "x-monitor-namespace", text: "Unattributed" }));
      for (const job of unattributed) nav.append(link(job.name, job.families?.length || 0, this.s.job === job.name,
        { namespace: "-", monitor: "", job: job.name }));
    }
    return nav;
  }

  set(patch, replace = false) {
    const resetsView = "job" in patch || "family" in patch;
    if (!(Object.keys(patch).length === 1 && "range" in patch)) this.shown = 24;
    Object.assign(this.s, patch);
    if (resetsView && !("vars" in patch)) {
      this.s.vars = "job" in patch ? new Map() : this.s.vars;
      if ("job" in patch || "family" in patch) {
        for (const [key, value] of Object.entries({ agg: "", by: [], top: "", render: "", view: "", quantile: "", split: "" })) if (!(key in patch)) this.s[key] = value;
      }
    }
    normalizeBreakdowns(this.s);
    if(this.catalog?.archive && ("vars" in patch || "job" in patch)) this.selectDataset(this.s.dataset,false);
    push(this.s, replace);
    this.render();
  }

  selectDataset(selection="",update=true){
    const id=typeof selection==="string"?selection:selection?.id||"";
    const selected=this.datasets.filter(d=>(!id||d.id===id)&&[...this.s.vars].every(([key,values])=>!values.length||((!d.label_names||d.label_names.includes(key)||values.includes(""))&&(!(key in d.labels)||values.includes(d.labels[key])))));
    this.s.dataset=id;
    if(selected.length){this.s.end=new Date(Math.max(...selected.map(d=>d.end_ms))).toISOString();this.s.range=Math.max(1,Math.max(...selected.map(d=>d.end_ms))-Math.min(...selected.map(d=>d.start_ms)))+"ms";}
    if(update)push(this.s);
  }
  params(extra = []) {
    const out = [["job", this.s.job], ["range", this.s.range], ...extra];
    if (this.s.end) out.push(["end", this.s.end]);
 if(this.s.dataset)out.push(["dataset",this.s.dataset]);
    for (const [k, vs] of this.s.vars) for (const v of vs) out.push(["var-" + k, v]);
    return out;
  }

  render() {
    if (!this.catalog) return;
    const routeKey = JSON.stringify([this.s.p, this.s.namespace, this.s.monitor, this.s.job, this.s.family, this.s.q, this.s.exact, this.s.types, this.s.prefixes]);
    const scroll = this.routeKey === routeKey ? this.root.querySelector(".x-main")?.scrollTop || 0 : 0;
    this.routeKey = routeKey;
    const focusedSearch = this.root.querySelector(".x-search") === document.activeElement;
    const selection = focusedSearch ? document.activeElement.selectionStart : null;
    this.onLabels = null;
    this.views?.forEach((v) => v.destroy());
    this.splitViews?.forEach((v) => v.destroy());
    this.splitViews = [];
    this.splitParent = null;
    this.views = [];
    const jobs = this.catalog.jobs || [];
    const search = el("input", { type: "search", placeholder: "Search metrics, jobs, help…", value: this.s.q, class: "x-search",
      oninput: () => { clearTimeout(this.t); this.t = setTimeout(() => this.set({ q: search.value, job: "", family: "", vars: this.s.vars }, true), 200); } });
    const promSelect = this.proms.length > 1 ? el("select", { onchange: async () => {
      this.s.p = promSelect.value;this.s.dataset="";this.s.end=""; this.s.namespace = ""; this.s.monitor = ""; this.s.job = "";
      try { await this.loadCatalog(); this.set({ family: "", q: "" }); } catch (err) { this.root.prepend(el("p", { class: "status stale", text: err.message })); }
    } },
      ...this.proms.map((p) => el("option", { value: p, text: p, selected: p === this.s.p }))) : el("div", { class: "muted x-prom", text: this.s.p });
    const datasetSelect=this.s.dataset?el("div",{},el("span",{text:this.datasets.find(d=>d.id===this.s.dataset)?.filename||"Pinned recording"}),el("button",{text:"All recordings",onclick:async()=>{this.selectDataset("");await this.loadCatalog();this.render()}})):null;
    const matches = this.searchMatches();
    const matchingJobs = new Set(matches.map((f) => f.job));
    const constrained = this.s.q.trim() || this.s.types.length || this.s.prefixes.length;
    const namespaces = [...new Set(this.monitors.map((m) => m.namespace))].sort();
    const namespaceSelect = el("select", { "aria-label": "Monitor namespace", onchange: (e) => this.set({ namespace: e.target.value, monitor: "", job: "", family: "" }) },
      el("option", { value: "", text: "All namespaces" }),
      ...namespaces.map((namespace) => el("option", { value: namespace, text: namespace })),
      jobs.some((j) => !j.monitors?.length) ? el("option", { value: "-", text: "Unattributed" }) : null);
    namespaceSelect.value = this.s.namespace;
    const fuzzy = el("label", { class: "x-fuzzy" }, el("input", { type: "checkbox", checked: !this.s.exact,
      onchange: (e) => this.set({ exact: !e.target.checked, job: "", family: "", vars: this.s.vars }, true) }), "Fuzzy match");
    const side = el("aside", { class: "x-side" }, promSelect, datasetSelect, namespaceSelect, search, fuzzy,
      el("button", { text: "Refresh discovery", onclick: async (e) => {
        const button = e.currentTarget; button.disabled = true;
        try { await this.loadCatalog(true); this.render(); } catch (err) { button.textContent = err.message; button.disabled = false; }
      } }),
      this.filterChips(),
      el("div", { class: "muted x-count", text: `${this.datasets?.length?this.datasets.length+" recordings":this.monitors.length+" monitors"} · ${this.families.length} families` }),
      this.monitorNavigation(matchingJobs, constrained));
    const trail = [];
    if (this.s.namespace) trail.push({ label: this.s.namespace === "-" ? "Unattributed" : this.s.namespace, href: "#",
      onClick: (e) => { e.preventDefault(); this.set({ monitor: "", job: "", family: "" }); } });
    const monitor = this.monitors.find((m) => m.key === this.s.monitor);
    if (monitor) trail.push({ label: monitor.kind + " / " + monitor.name, href: "#",
      onClick: (e) => { e.preventDefault(); this.set({ family: "" }); } });
    else if (this.s.job) trail.push({ label: this.s.job, href: "#",
      onClick: (e) => { e.preventDefault(); this.set({ family: "" }); } });
    if (this.s.family) {
      const family = this.families.find((f) => f.job === this.s.job && f.name === this.s.family);
      trail.push({ label: family?.title || this.s.family.replaceAll("_", " ") });
    }
    renderBreadcrumbs("explore", trail, (e) => { e.preventDefault(); this.set({ namespace: "", monitor: "", job: "", family: "", q: "" }); });
    let main;
    if (this.s.job && this.s.family) main = this.familyView();
    else if (this.s.q.trim() || !this.s.job) main = this.searchView(matches);
    else main = this.jobView();
    if (this.controlsHost) {
      this.controlsHost.hidden = false;
      this.markerButton ||= markerControl(this.client);
      this.controlsHost.replaceChildren(this.markerButton);
      if (this.timeControlsHost) this.timeControlsHost.replaceChildren(this.rangeControl());
      else this.controlsHost.prepend(this.rangeControl());
    }
    this.root.replaceChildren(el("div", { class: "x" }, side, el("section", { class: "x-main" }, main)));
    this.root.querySelector(".x-main").scrollTop = scroll;
    if (focusedSearch) { search.focus({ preventScroll: true }); if (selection != null) search.setSelectionRange(selection, selection); }
    if (this.catalog.warnings?.length) this.root.querySelector(".x-main").prepend(el("p", { class: "status stale", text: this.catalog.warnings.join(" · ") }));
  }

  filterChips() {
    const row = (label, key, options) => {
      const selected = this.s[key];
      return el("div", { class: "x-chips" }, el("span", { class: "muted", text: label }),
        el("button", { class: !selected.length ? "on" : "", "aria-pressed": String(!selected.length), text: "All", onclick: () => this.set({ [key]: [], job: "", family: "", vars: this.s.vars }) }),
        ...options.map(([value, text]) => el("button", { text, class: selected.includes(value) ? "on" : "", "aria-pressed": String(selected.includes(value)), onclick: () =>
          this.set({ [key]: selected.includes(value) ? selected.filter((item) => item !== value) : [...selected, value], job: "", family: "", vars: this.s.vars }) })));
    };
    return el("div", {}, row("Type", "types", Object.entries(TYPES)), row("Family", "prefixes", [...new Set(this.families.map(metricPrefix))].sort().map((prefix) => [prefix, prefix === "application" ? "other" : prefix + "_"])));
  }

  searchMatches() {
    const jobs = new Set(this.sourceJobs().map((j) => j.name));
    return this.families.filter((f) => jobs.has(f.job) && (!this.s.types.length || this.s.types.includes(f.type)) && (!this.s.prefixes.length || this.s.prefixes.includes(metricPrefix(f))))
      .map((f) => [this.s.exact && this.s.q.trim() ? (exactMetricName(f, this.s.q) ? 0 : Infinity) : metricSearchScore(f, this.s.q), f]).filter(([rank]) => Number.isFinite(rank))
      .sort((a, b) => a[0] - b[0] || a[1].name.localeCompare(b[1].name) || a[1].job.localeCompare(b[1].job)).map(([, f]) => f);
  }

  rangeControl() {
    if(this.catalog?.archive) return el("div",{class:"controls"},el("button",{text:"Show all matching data",onclick:()=>{this.selectDataset(this.s.dataset);this.render()}}));
    const ranges = ["15m", "1h", "3h", "6h", "12h", "24h", "7d", "30d", "90d"];
    const select = el("select", { "aria-label": "Time range", onchange: (e) => this.set({ range: e.target.value, end: this.catalog?.archive?this.s.end:"" }, true) },
      ...[...new Set([...ranges, this.s.range])].map((r) => el("option", { value: r, text: (this.s.end && r === this.s.range ? "Selected " : "Last ") + (/^\d+ms$/.test(r)?duration(Number(r.slice(0,-2))/1000):r), selected: r === this.s.range })));
    return el("div", { class: "controls" }, select, this.s.end ? el("button", { text: this.catalog?.archive?"Full selection":"Back to live", title: "Selected window ends " + this.s.end,
      onclick: () => {if(this.catalog?.archive){this.selectDataset(this.s.dataset);this.render()}else this.set({ range:this.liveRange||"1h",end:"" })} }) : null);
  }

  selectTime(start, end) {
    if (!this.s.end) this.liveRange = this.s.range;
    this.set({ range: Math.max(this.catalog?.archive?1:15000,Math.round(end-start))+"ms", end: new Date(Math.round(end)).toISOString() });
  }

  queryOptions(s) {
 const out=[];
    if (s.agg) out.push(["agg", s.agg], ["by", s.by.join(",")]);
    if (s.top) out.push(["top", s.top]);
    if (s.timeAxis) out.push(["time-axis", s.timeAxis]);
    if (s.split) out.push(["split", s.split]);
    if (s.render && s.render !== "auto") out.push(["render", s.render]);
    if (s.render === "duration") out.push(["duration-values", s.durationValues || "1"]);
    if (s.view) out.push(["view", s.view]);
    if (s.view === "quantile" && s.quantile) out.push(["quantile", s.quantile]);
    return out;
  }

  modeControls(family, s, change) {
    const label = (title, options, value, onChange) => el("label", {}, title, el("select", { "aria-label": title + " for " + family.name, title, onchange: (e) => onChange(e.target.value) },
      ...options.map(([key, text]) => el("option", { value: key, text, selected: key === value }))));
    const histogram = family.type === "heatmap", info = family.type === "info", state = family.type === "state";
    const heuristic = histogram ? (s.view === "mean" || s.view === "quantile" ? "Line" : "Heatmap") : info ? "Table" : state ? "State timeline" : family.activity ? "Active intervals" : family.runtime ? "Runtime epochs" : "Line";
    const renderOptions = [["", "Auto · " + heuristic]];
    for (const mode of renderModes) {
      if ((mode.name === "duration" && family.timestamp) || mode.meters || mode.geo || (mode.timestamp && !family.timestamp) || (mode.families && !mode.families.includes(family.type))) continue;
      const text = mode.name === "runtime" && family.activity ? "Active intervals" : mode.name === "line" ? (histogram && !s.view ? "Bucket lines" : family.runtime || family.activity ? "Age line" : mode.label) : mode.name === "area" && histogram && !s.view ? "Stacked buckets" : mode.label;
      renderOptions.push([mode.name,text]);
    }
    const data = el("fieldset", { class: "x-query-controls" }, el("legend", { text: "Data" }));
    const display = el("fieldset", { class: "x-display-controls" }, el("legend", { text: "Display" }),
      label("Render", renderOptions, s.render === "auto" ? "" : s.render,
        (render) => {
         change(render === "countdown" ? { render, view: "", quantile: "", agg: "", by: [] } : (render === "heatmap" || render === "duration") ? { render, view: "", quantile: "" } : { render });}));
    if (!info) display.append(label("Time labels", [["", "Timestamps"], ["relative", "Time ago"]], s.timeAxis || "", (timeAxis) => change({ timeAxis })));
    if (s.render === "duration") display.append(el("label", {}, "Match values", el("input", { value: s.durationValues || "1", placeholder: "0,1", "aria-label": "Gauge values to show as durations", onchange: (e) => change({ durationValues: e.target.value }) })));
    if (histogram) {
      const value = s.view === "quantile" ? "quantile:" + s.quantile : s.view || "";
      const choices = [["", "Histogram distribution"], ...(family.meanAvailable ? [["mean", "Average (sum / count)"]] : []), ...[0.5, 0.9, 0.95, 0.99].map((q) => ["quantile:" + q, "p" + q * 100])];
      if (s.view === "quantile" && !choices.some(([key]) => key === value)) choices.push([value, "p" + Number(s.quantile) * 100]);
      data.append(label("Statistic", choices, value, (stat) => {
        const quantile = stat.startsWith("quantile:") ? stat.slice(9) : "";
        change({ view: quantile ? "quantile" : stat, quantile, ...(stat && s.render === "heatmap" ? { render: "" } : {}) });
      }));
    } else if (family.type === "rate") {
      data.append(label("Counter", [["", "Rate per second"], ["cumulative", "Cumulative total"]], s.view, (view) => change({ view })));
    }
    if (!info) {
      const options = histogram || state ? [["", "Pool observations"], ["sum", "Sum by labels"]] : [["", "Separate series"], ["avg", "Average across series"], ["min", "Minimum across series"], ["max", "Maximum across series"], ["sum", "Sum across series"], ["count", "Count series"]];
      if (state) { options[0] = ["", "Separate entities"]; options[1] = ["max", "Deduplicate entities"]; }
      data.append(label("Aggregate", options, s.agg, (agg) => change({ agg, by: agg ? s.by : [], ...(agg && (family.runtime || family.activity) && (!s.render || s.render === "auto" || s.render === "runtime" || s.render === "table") ? { render: "line" } : {}) })));
    }
    data.hidden = info;
    return el("div", { class: "x-mode-controls" }, data, display);
  }

  prometheusLink(expr, text) {
    const base = this.catalog?.prometheusExternalURL;
    if (!base) return null;
    const url = new URL(base.replace(/\/$/, "") + "/query");
    if (expr) {
      url.searchParams.set("g0.expr", expr);
      url.searchParams.set("g0.tab", "graph");
      url.searchParams.set("g0.range_input", this.s.range);
    }
    return el("a", { href: url.href, target: "_blank", rel: "noopener noreferrer", text, title: "Open in Prometheus" });
  }

  metricHeading(f, open, value, tag = "h2") {
    const title = f.title || f.name.replaceAll("_", " ");
    const heading = el(tag, { class: "x-metric-heading" },
      open ? el("a", { href: "#", title: f.name, text: title, onclick: (e) => { e.preventDefault(); open(); } }) : el("span", { title: f.name, text: title }),
      el("span", { class: "x-metric-type", text: TYPES[f.type] || f.type }));
    if (f.type === "heatmap") heading.append(el("span", { class: "x-histogram-warning", hidden: true, text: "⚠", tabindex: "0", role: "img" }));
    if (value) heading.append(value);
    return heading;
  }

  metricValue(data, node) {
    const f = data.frame, lines = f.lines || [];
    const points = lines.length === 1 ? lines[0].points : [];
    const point = points?.findLast((p) => Number.isFinite(p.v));
    node.textContent = point ? (f.age ? ageDuration(point.v) + " ago" : formatValue(seriesRoles[lines[0].role]?.mirror ? Math.abs(point.v) : point.v, f.unit, f.perSecond, f.timestamp)) : "";
  }

  histogramWarning(data, heading) {
    const icon = heading.querySelector(".x-histogram-warning"), h = data.frame.heatmap;
    if (!icon) return;
    const rows = (h?.bounds?.length || 0) + (h?.overflow ? 1 : 0);
    icon.hidden = !h || !(h.originalBuckets > rows);
    if (!icon.hidden) icon.title = icon.ariaLabel = `${h.originalBuckets} native histogram buckets merged into ${rows} display rows; observation counts preserved.`;
  }

  preview(f) {
    const key = this.s.p + "\0" + f.job + "\0" + f.name;
    const draft = { ...this.s, agg: "", by: [], top: "", render: "", view: "", quantile: "", split: "", ...this.previewModes.get(key) };
    const open = () => this.set({ q: "", job: f.job, family: f.name, agg: draft.agg, by: draft.by, top: draft.top, render: draft.render, view: draft.view, quantile: draft.quantile, split: draft.split });
    const external = this.prometheusLink("", "↗");
    const value = el("span", { class: "x-metric-value" });
    const heading = this.metricHeading(f, open, value);
    if (external) heading.append(external);
    const card = el("article", { class: "x-preview" }, heading,
      f.detail ? el("p", { class: "muted x-preview-help", text: f.detail, title: f.help || f.detail }) : null,
      this.s.job !== f.job ? el("p", { class: "muted", text: f.job }) : null);
    if (f.type === "unsupported") {
      card.append(el("p", { class: "status stale", text: f.reason || "No automatic chart available." }));
    } else {
      const note = el("p", { class: "status" });
      const panel = this.panel(f, 220, () => this.queryOptions({ ...draft, split: "" }), (data) => {
        this.metricValue(data, value);
        this.histogramWarning(data, heading);
        note.textContent = [...(data.frame.warnings || []), data.frame.limited || "", data.frame.scoped ? "Namespace scope" : "", data.frame.stale ? "stale" : ""].filter(Boolean).join(" · ");
        if (external && data.queries?.length) external.href = this.prometheusLink(data.queries[0], "").href;
      });
      card.append(panel, note);
    }
    return card;
  }

  searchView(matches) {
    const monitor = this.monitors.find((m) => m.key === this.s.monitor);
    const grid = el("div", { class: "x-previews" }, ...matches.slice(0, this.shown).map((f) => this.preview(f)));
    const count = el("p", { class: "muted", text: `${matches.length} matches · showing ${Math.min(matches.length, this.shown)}` });
    const more = el("button", { class: "x-more", text: "Load more charts", hidden: this.shown >= matches.length, onclick: () => {
      const from = this.shown;
      this.shown += 24;
      for (const f of matches.slice(from, this.shown)) grid.append(this.preview(f));
      count.textContent = `${matches.length} matches · showing ${Math.min(matches.length, this.shown)}`;
      more.hidden = this.shown >= matches.length;
    } });
    return el("div", {}, el("h1", { class: "x-h", text: this.s.q.trim() ? `Matches for “${this.s.q.trim()}”` : monitor ? monitor.kind + " / " + monitor.name : this.s.namespace && this.s.namespace !== "-" ? this.s.namespace + " metrics" : "All metrics" }),
      monitor ? el("details", { class: "x-more" }, el("summary", { text: "Scrape jobs" }),
        ...monitor.jobs.map((job) => el("p", { class: "muted" }, el("code", { text: job.name }), " · ", `${job.targets || 0} targets`))) : null,
      count, grid, !matches.length ? el("p", { class: "muted", text: "No matching metrics. Try a shorter search or clear the filters." }) : null, more);
  }

  filters(family) {
    const bar = el("fieldset", { class: "x-filter-controls" }, el("legend", { text: "Filters" }));
    const labels = el("select", { "aria-label": "Filter label" });
    const values = el("select", { "aria-label": "Filter value", disabled: true });
    const add = el("button", { text: "Add filter", disabled: true, onclick: () => {
      if (labels.value && values.value) update(labels.value, values.value);
    } });
    const active = el("div", { class: "x-active-filters" });
    const update = (name, value, remove = false) => {
      const vars = new Map(this.s.vars);
      const selected = vars.get(name) || [];
      const next = remove ? selected.filter((v) => v !== value) : [...new Set([...selected, value])];
      if (next.length) vars.set(name, next); else vars.delete(name);
      this.filterLabel = name;
      this.set({ vars }, true);
    };
    for (const [name, selected] of this.s.vars) for (const value of selected) {
      if (name === "instance") active.append(el("span", { class: "x-instance-filter" }, "instance=", instanceLink(value),
        el("button", { text: "×", "aria-label": "Remove filter instance=" + value, onclick: () => update(name, value, true) })));
      else if (multilineLabel(value)) active.append(el("details", { class: "x-label-value" },
        el("summary", { text: name + "=" + labelPreview(value) }), labelValue(value, undefined, name),
        el("button", { text: "Remove filter", onclick: () => update(name, value, true) })));
      else active.append(el("button", { text: name + "=" + value + " ×", title: "Remove filter " + name + "=" + value,
        onclick: () => update(name, value, true) }));
    }
    if (this.s.vars.size) active.append(el("button", { text: "Clear filters", onclick: () => this.set({ vars: new Map() }, true) }));
    bar.append(el("label", {}, "Label", labels), el("label", {}, "Value", values), add, active);
    const extra = family ? [["family", family]] : [];
    this.client.get(`/api/v1/sources/${this.s.p}/explore/labels`, this.params(extra)).then((res) => {
      if (!bar.isConnected) return;
      this.labels = (res.labels || []).filter((l) => l.name !== "le");
      labels.replaceChildren(...this.labels.map((l) => el("option", { value: l.name, text: l.name })));
      labels.value = this.labels.some((l) => l.name === this.filterLabel) ? this.filterLabel : this.labels[0]?.name || "";
      labels.disabled = !this.labels.length;
      if (labels.disabled) labels.append(el("option", { value: "", text: "No available labels" }));
      const choose = () => {
        this.filterLabel = labels.value;
        const label = this.labels.find((l) => l.name === labels.value);
        const available = sortLabelValues(label?.values || []).filter(value => value && !(this.s.vars.get(labels.value) || []).includes(value));
        values.replaceChildren(...available.map(value => el("option", { value, text: labelPreview(value) })));
        values.value = available[0] || "";
        values.disabled = add.disabled = !available.length;
        values.title = label?.more ? "First 300 values" : "";
        if (values.disabled) values.append(el("option", { value: "", text: "No available values" }));
      };
      labels.addEventListener("change", choose);
      choose();
      this.onLabels?.(this.labels);
    }).catch((err) => bar.append(el("span", { class: "status stale", text: err.message })));
    return bar;
  }

  diagnostics(family) {
    const queries = el("div");
    const labels = el("pre", { class: "x-yaml" });
    const note = el("p", { class: "status" });
    return {
      root: el("section", { class: "x-source" },
        el("h2", { text: "PromQL" }), el("p", { class: "muted" }, "Metric: ", el("code", { text: family.name })),
        el("p", { class: "muted", text: family.basis || family.reason || "" }), note, queries,
        el("details", { class: "x-more" }, el("summary", { text: "Series labels" }), labels)),
      update: (data) => {
        const f = data.frame;
        note.textContent = [...(f.warnings || []), f.limited || "", f.stale ? "stale" : ""].filter(Boolean).join(" · ");
        queries.replaceChildren(...(data.queries || []).map((expr, i) => {
          const code = el("code");
          const tokens = data.queryTokens?.[i];
          if (tokens) for (const token of tokens) code.append(token.class ? el("span", { class: "p-" + token.class, text: token.text }) : document.createTextNode(token.text));
          else code.textContent = expr;
          return el("div", { class: "x-query" }, this.prometheusLink(expr, "Open in Prometheus ↗"), el("pre", { class: "x-yaml" }, code));
        }));
        labels.textContent = JSON.stringify((f.lines || f.states?.rows || []).map((row) => row.labels).filter(Boolean), null, 2);
      },
    };
  }

  panel(family, height, extra = [], onData = null) {
    // Capture the source and filters; a queued chart must not follow later navigation.
    const params = [["job", family.job], ["range", this.s.range], ["family", family.name], ["header", "0"]];
    if (this.s.end) params.push(["end", this.s.end]);
 if(this.s.dataset)params.push(["dataset",this.s.dataset]);
    for (const [key, values] of this.s.vars) for (const value of values) params.push(["var-" + key, value]);
    const view = new PanelView({ client: this.client, path: `/api/v1/sources/${this.s.p}/explore`, height, title: "",
      params: () => [...params, ...(typeof extra === "function" ? extra() : extra)], onAuth: this.onAuth, onData,
      onSelect: (start, end) => this.selectTime(start, end) });
    this.views.push(view);
    return view.autoload();
  }

  jobView() {
    const job = (this.catalog.jobs || []).find((j) => j.name === this.s.job);
    const monitor = this.monitors.find((m) => m.key === this.s.monitor);
    if (!job) return el("div", { class: "message" }, el("h2", { text: "No such job" }), el("p", { class: "muted", text: "It is not discovered, or you may not read its monitors." }));
    const fams = (job.families || []).filter((f) => (!this.s.types.length || this.s.types.includes(f.type)) && (!this.s.prefixes.length || this.s.prefixes.includes(metricPrefix(f))));
    // The exporter's own metrics first; runtime plumbing last.
    const generic = (n) => /^(go|process|promhttp|scrape|up$)/.test(n) ? 1 : 0;
    const charted = fams.filter((f) => f.type !== "unsupported")
      .sort((a, b) => generic(a.name) - generic(b.name) || a.name.localeCompare(b.name));
    const unsupported = fams.filter((f) => f.type === "unsupported");
    const grid = el("div", { class: "x-previews" }, ...charted.slice(0, this.shown).map((f) => this.preview(f)));
    const more = el("button", { class: "x-more", text: "Load more charts", hidden: this.shown >= charted.length, onclick: () => {
      const from = this.shown; this.shown += 24;
      for (const f of charted.slice(from, this.shown)) grid.append(this.preview(f));
      more.hidden = this.shown >= charted.length;
    } });
    const interval = job.scrapeInterval ? Math.round(job.scrapeInterval / 1e9) + "s" : "unknown";
    return el("div", {},
      el("h1", { class: "x-h", text: monitor ? monitor.kind + " / " + monitor.name : job.name }),
      el("p", { class: "muted" }, el("code", { text: job.name }), " · ", this.prometheusLink("{job=" + JSON.stringify(job.name) + "}", "Prometheus ↗"), " · ", this.catalog.archive?"Archived samples · ":`${job.targets || 0} targets · scrape ${interval} · `,
        job.monitors?.length ? job.monitors.join(", ") : "no monitor",
        job.tenantLabel ? el("span", { class: "badge", text: "tenant: " + job.tenantLabel }) : null),
      el("div", { class: "x-explore-controls" }, this.filters()),
      grid, more,
      unsupported.length ? el("details", { class: "x-more" }, el("summary", { text: `${unsupported.length} unsupported families` }),
        el("table", { class: "x-table" }, ...unsupported.map((f) => el("tr", {}, el("td", { text: f.name }), el("td", { class: "muted", text: f.reason || "" }))))) : null);
  }

  familyView() {
    const family = this.families.find((f) => f.job === this.s.job && f.name === this.s.family);
    if (!family) return el("div", { class: "message" }, el("h2", { text: "No such metric" }));
    const source = chartYAML(this.s, family);
    const yaml = el("pre", { class: "x-yaml" }, el("code", {}, ...highlightYAML(source)));
    const copy = el("button", { text: "Copy YAML", onclick: async () => { await navigator.clipboard.writeText(source); copy.textContent = "Copied"; setTimeout(() => (copy.textContent = "Copy YAML"), 1200); } });
    const change = (patch) => {
      const settings = { ...this.s, ...patch };
      this.previewModes.set(this.s.p + "\0" + family.job + "\0" + family.name, Object.fromEntries(["agg", "by", "top", "render", "view", "quantile", "split", "durationValues"].map((key) => [key, settings[key]])));
      this.set(patch, true);
    };
    const modes = this.modeControls(family, this.s, change);
    const split = el("select", { "aria-label": "Split charts by label", disabled: true, onchange: () => change({ split: split.value }) },
      el("option", { value: "", text: "Combined chart" }),
      this.s.split ? el("option", { value: this.s.split, text: this.s.split, selected: true }) : null);
    const stack = el("select", { "aria-label": "Stack series by label", onchange: () => {
      change(stack.value ? { agg: "sum", by: [stack.value], render: "area", split: "" } : { agg: "", by: [], render: "", split: "" });
    } });
    const by = el("details", { class: "x-label-picker", hidden: !this.s.agg, open: this.keepLabelsOpen });
    by.addEventListener("toggle", () => { if (by.isConnected) this.keepLabelsOpen = by.open; });
    const bySummary = el("summary", { text: "Keep labels: " + (this.s.by.join(", ") || "none") });
    const byChoices = el("div");
    by.append(bySummary, byChoices);
    this.onLabels = (labels) => {
      const available = breakdownLabels(labels, this.s.vars).map((l) => l.name);
      const kept = this.s.by.filter((label) => available.includes(label));
      const selected = available.includes(this.s.split) ? this.s.split : "";
      if (selected !== this.s.split || kept.length !== this.s.by.length) {
        change({ split: selected, by: kept });
        return;
      }
      const stackedBy = this.s.render === "area" && this.s.agg === "sum" && this.s.by.length === 1 ? this.s.by[0] : "";
      stack.disabled = !available.length;
      stack.replaceChildren(el("option", { value: "", text: "Separate series" }), ...available.map((name) => el("option", { value: name, text: "Stack by " + name, selected: name === stackedBy })));
      split.disabled = !available.length;
      by.hidden = !this.s.agg || !available.length;
      split.title = available.length ? "One chart for each label value" : "No unfiltered labels with multiple values remain";
      split.replaceChildren(el("option", { value: "", text: available.length ? "Combined chart" : "No labels to split" }),
        ...available.map((name) => el("option", { value: name, text: "Split by " + name, selected: name === this.s.split })));
      byChoices.replaceChildren(...available.map((name) => el("label", {}, el("input", { type: "checkbox", checked: this.s.by.includes(name),
        onchange: (e) => { this.keepLabelsOpen = true; change({ by: e.target.checked ? [...this.s.by, name] : this.s.by.filter((x) => x !== name) }); } }), name)));
    };
    modes.querySelector(".x-query-controls").append(by);
    const numeric = family.type === "line" || family.type === "rate" || (family.type === "heatmap" && !!this.s.view);
    if (numeric) {
      const top = el("input", { type: "number", min: 1, max: 100, step: 1, value: this.s.top, placeholder: "All series", class: "x-top", onchange: () => {
        if (top.value && !top.checkValidity()) return top.reportValidity();
        change({ top: top.value });
      } });
      modes.querySelector(".x-query-controls").append(el("label", {}, "Top series", top));
    }
    modes.querySelector(".x-display-controls").append(el("label", {}, "Split charts", split));
    if (family.type === "line" || family.type === "rate") modes.querySelector(".x-display-controls").append(el("label", {}, "Stack series", stack));
    const diagnostic = this.diagnostics(family);
    const fullLabels = el("div");
    const value = el("span", { class: "x-metric-value" });
    const heading = this.metricHeading(family, null, value, "h1");
    const firstTitle = el("div", { class: "x-split-title", hidden: true });
    const groups = el("div", { class: "x-split-groups" });
    const note = el("p", { class: "status" });
    const big = this.panel(family, 380, this.queryOptions(this.s), (data) => {
      this.metricValue(data, value); this.histogramWarning(data, heading);
      this.splitViews.forEach((v) => v.destroy()); this.splitViews = [];
      groups.replaceChildren();
      firstTitle.hidden = !data.groups?.length;
      firstTitle.replaceChildren(...(data.groups?.length ? [labelHeading({ title: data.groups[0].frame.title, labels: data.groups[0].labels })] : []));
      note.textContent = data.moreGroups ? data.moreGroups + " more groups. Narrow the label filters to show them." : "";
      const all = data.groups || [data];
      updateLabelDetails(fullLabels, all.map(group => group.frame));
      diagnostic.update({ ...data, queries: all.flatMap((g) => g.queries || []), queryTokens: all.flatMap((g) => g.queryTokens || []) });
      for (const group of all.slice(1)) {
        const panel = new PanelView({ client: this.client, static: true, height: 380, onSelect: (start, end) => this.selectTime(start, end) });
        panel.io = new IntersectionObserver((entries) => { for (const entry of entries) panel.visible = entry.isIntersecting; });
        panel.io.observe(panel.root);
        this.splitViews.push(panel);
        groups.append(el("section", {}, labelHeading({ title: group.frame.title, labels: group.labels }), panel.root));
        panel.show(group);
      }
    });
    this.splitParent = this.views.at(-1);
    return el("div", {}, heading,
      family.detail ? el("p", { class: "muted", text: family.detail }) : null,
      el("div", { class: "x-explore-controls" }, this.filters(family.name), modes),
      el("div", { class: "x-split-charts" }, el("section", {}, firstTitle, big), groups), note,
      fullLabels, diagnostic.root,
      el("details", { class: "x-more x-yaml-box x-source" }, el("summary", { text: this.s.split ? "Export repeated dashboard YAML" : "Export chart YAML" }),
        el("div", { class: "controls" }, copy), yaml));
  }

}

export { ApiError };
