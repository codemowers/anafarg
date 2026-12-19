// Anafarg application shell: dashboard list, dashboards, standalone charts
// and public/unlisted display pages. Rendering lives in embed.js.
import { prometheusQueryURL, Client, DashboardView, PanelView, PANEL_CSS, markerControl, timezoneControl, selectFrame, sortLabelValues } from "./embed.js";
import { renderBreadcrumbs } from "./navigation.js";
import { labelHeading, labelValue, labelPreview, multilineLabel, updateLabelDetails, labelSyntax as detectLabelSyntax } from "./label-syntax.js";
import { mountAlertList, mountAlertPage } from "./alerts.js";

const main = document.getElementById("main");
const sessionBox = document.getElementById("session");
const client = new Client("");
const navbar = document.querySelector(".bar");
const navMenu = document.getElementById("nav-menu");
document.addEventListener("pointerdown", (event) => {
  if (navMenu.open && !navMenu.contains(event.target)) navMenu.open = false;
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && navMenu.open) {
    navMenu.open = false;
    navMenu.querySelector("summary").focus();
    event.preventDefault();
  }
});
document.getElementById("timezone").append(timezoneControl());
new ResizeObserver(() => document.documentElement.style.setProperty("--navbar-height", navbar.offsetHeight + "px")).observe(navbar);
document.head.append(Object.assign(document.createElement("style"), { textContent: PANEL_CSS }));

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v);
  }
  for (const c of children) if (c != null) e.append(c);
  return e;
}

function login() {
  location.href = "/auth/login?return=" + encodeURIComponent(location.pathname + location.search);
}

function message(title, text, action) {
  main.replaceChildren(el("div", { class: "message" }, el("h2", { text: title }), el("p", { class: "muted", text }), action || null));
}

async function session() {
  try {
    const s = await client.get("/api/v1/session");
    if (s.mode === "anonymous") {
      sessionBox.replaceChildren(el("span", { class: "badge", text: "anonymous" }));
    } else if (s.authenticated) {
      const out = el("button", { text: "Sign out", onclick: async () => {
        await fetch("/auth/logout", { method: "POST", headers: { "X-CSRF-Token": s.csrf || "" } });
        location.href = "/";
      } });
      sessionBox.replaceChildren(el("span", { class: "session-name", text: s.name || s.user, title: s.name || s.user }), s.csrf ? out : null);
    } else {
      sessionBox.replaceChildren(el("button", { text: "Sign in", onclick: login }));
    }
    return s;
  } catch {
    return null;
  }
}

function stateFromURL() {
  const q = new URLSearchParams(location.search);
  const vars = new Map();
  for (const [k, v] of q) if (k.startsWith("var-")) vars.set(k.slice(4), [...(vars.get(k.slice(4)) || []), v]);
  return { range: q.get("range") || "", end: q.get("end") || "", dataset:q.get("dataset")||"", vars };
}

function stateToURL(state) {
  const q = new URLSearchParams();
  if (state.range) q.set("range", state.range);
  if (state.end) q.set("end", state.end);
  if (state.dataset) q.set("dataset",state.dataset);
  for (const [k, vs] of state.vars) for (const v of vs) q.append("var-" + k, v);
  // The alert list below the Alerts dashboard keeps its own filters.
  const current = new URLSearchParams(location.search);
  for (const k of ["q", "state", "problems"]) if (current.has(k)) q.set(k, current.get(k));
  const s = q.toString();
  history.replaceState(null, "", location.pathname + (s ? "?" + s : ""));
}

async function list(s) {
  renderBreadcrumbs("dashboards");
  try {
    const res = await client.get("/api/v1/dashboards");
    if (!res.dashboards.length) return message("No dashboards", "There are no ClusterDashboards you may view.");
    main.replaceChildren(el("div", { class: "page" }, el("div", { class: "list" }, ...res.dashboards.map((d) =>
      el("a", { class: "card" + (d.missingJobs?.length ? " unavailable" : ""), href: "/dashboards/" + encodeURIComponent(d.name) },
        el("h2", {}, d.title || d.name, d.shareable ? el("span", { class: "badge", text: "shareable" }) : null),
        el("p", { text: d.description || d.name }),
        d.missingJobs?.length ? el("p", { class: "dashboard-availability", text: "Missing jobs: " + d.missingJobs.map((job) => job || "(no job label)").join(", ") }) :
          d.availabilityError ? el("p", { class: "dashboard-availability", text: "Availability unknown", title: d.availabilityError }) : null)))));
  } catch (err) {
    if (err.status === 401) return message("Sign in", "Sign in to see your dashboards.", el("button", { text: "Sign in", onclick: login }));
    message("Unavailable", err.message);
  }
}

function dashboard(base, title) {
  const query = new URLSearchParams(location.search);
  const panel = query.get("panel");
  if (panel) {
    const path = base + "/panels/" + encodeURIComponent(panel);
    if (base.startsWith("/api/v1/")) {
      resourceNavigation("Chart", title);
      if (query.get("view") === "source") return resourceSource(path + "/source");
    }
    return chartDetail(path, title, true);
  }
  if (base.startsWith("/api/v1/")) {
    resourceNavigation("Dashboard", title);
    if (query.get("view") === "source") return resourceSource(base + "/source");
  }
  if (base === "/api/v1/dashboards/alerts") {
    const alert = new URLSearchParams(location.search).get("alert");
    if (alert) {
      const page = el("div", { class: "page explorer-page" });
      main.replaceChildren(page);
      mountAlertPage(page, client, base, alert, {
        timeHost: document.getElementById("time-window"),
        onName: (name) => {
          renderBreadcrumbs("dashboards", [{ label: "Alerts", href: "/dashboards/alerts" }, { label: name }]);
          document.title = name + " · Anafarg";
        },
      });
      return;
    }
  }
  renderBreadcrumbs("dashboards", [{ label: title }]);
  const view = new DashboardView({
    client, base, state: stateFromURL(),
    controlsHost: document.getElementById("dashboard-controls"),
    timeControlsHost: document.getElementById("time-window"),
    onState: stateToURL,
    onAuth: login,
  });
  main.replaceChildren(el("div", { class: "page" }, view.root));
  if (base === "/api/v1/dashboards/alerts") {
    const host = el("section", { class: "alert-inventory" });
    view.root.after(host);
    mountAlertList(host, client, base);
  }
  view.load().then(() => {
    if (view.meta) {
      document.title = view.meta.title + " · Anafarg";
      renderBreadcrumbs("dashboards", [{ label: view.meta.title }]);
    }
  });
}

function chart(name) {
  resourceNavigation("Chart");
  if (new URLSearchParams(location.search).get("view") === "source") return resourceSource("/api/v1/charts/" + encodeURIComponent(name) + "/source");
  return chartDetail("/api/v1/charts/" + encodeURIComponent(name), name, false);
}

function resourceNavigation(label, dashboardName) {
  const visual = new URL(location.href), source = new URL(location.href);
  visual.searchParams.delete("view"); source.searchParams.set("view", "source");
  const share = new URL("/links", location.origin);
  if (dashboardName) share.searchParams.set("dashboard", dashboardName);
  for (const [key, value] of visual.searchParams) {
    if (key === "range" || key.startsWith("var-")) share.searchParams.append(key, value);
  }
  const isSource = new URLSearchParams(location.search).get("view") === "source";
  document.getElementById("resource-nav").replaceChildren(
    el("a", { class: "navlink" + (!isSource ? " on" : ""), href: visual.pathname + visual.search, text: label }),
    el("a", { class: "navlink" + (isSource ? " on" : ""), href: source.pathname + source.search, text: "Source" }),
    dashboardName ? el("a", { class: "navlink", href: share.pathname + share.search, text: "Share" }) : null);
}

function shareSnippet(dashboards, selected, query, { toYAML, highlightYAML }) {
  const root = el("section", { class: "share-snippet source-page" });
  const dashboard = el("select", { "aria-label": "Dashboard to share" },
    ...dashboards.map((d) => el("option", { value: d.name, text: d.title || d.name })));
  dashboard.value = dashboards.some((d) => d.name === selected) ? selected : dashboards[0].name;
  const scope = el("select", { "aria-label": "Sharing scope" });
  const namespace = el("input", { value: query.get("var-namespace") || "my-namespace", required: "", pattern: "[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?", "aria-label": "Link namespace" });
  const name = el("input", { required: "", pattern: "[a-z0-9]([-a-z0-9.]*[a-z0-9])?", "aria-label": "Link name" });
  const access = el("select", { "aria-label": "Link access" },
    el("option", { value: "unlisted", text: "Unlisted · secret URL" }),
    el("option", { value: "public", text: "Public · named URL" }));
  const namespaceField = el("label", {}, "Namespace", namespace);
  const code = el("code");
  const commandCode = el("code");
  const note = el("p", { class: "muted" });
  let yaml = "";
  let command = "";
  const copyButton = (label, content) => {
    const button = el("button", { text: label, onclick: async () => {
      try {
        await navigator.clipboard.writeText(content());
        button.textContent = "Copied";
      } catch {
        button.textContent = "Select and copy the snippet below";
      }
      setTimeout(() => { button.textContent = label; }, 1600);
    } });
    return button;
  };
  const copy = copyButton("Copy YAML", () => yaml);
  const copyCommand = copyButton("Copy command", () => command);
  const update = () => {
    const namespaced = scope.value === "namespace";
    namespaceField.hidden = !namespaced;
    note.textContent = namespaced
      ? "Only series in this namespace are published. Charts reading node or cluster series show No access. Run the command below with kubectl configured for this cluster, then refresh Share to get the link."
      : "An administrator must create this link. It publishes all series selected by the dashboard. Run the command below with kubectl configured for this cluster, then refresh Share to get the link.";
    const vars = {};
    if (dashboard.value === selected) for (const [key, value] of query) {
      if (key.startsWith("var-") && value) (vars[key.slice(4)] ||= []).push(value);
    }
    if (namespaced) delete vars.namespace; // The namespace is the link's data boundary.
    const spec = { dashboardRef: { name: dashboard.value }, access: { mode: access.value } };
    if (!namespaced) spec.scope = { all: true };
    if (Object.keys(vars).length) spec.vars = vars;
    if (query.get("range")) spec.time = { range: query.get("range") };
    yaml = toYAML({ apiVersion: "anafarg.codemowers.io/v1alpha1", kind: namespaced ? "DashboardLink" : "ClusterDashboardLink",
      metadata: { name: name.value, ...(namespaced ? { namespace: namespace.value } : {}) }, spec });
    code.replaceChildren(...highlightYAML(yaml));
    let delimiter = "ANAFARG_LINK_YAML";
    while (yaml.includes(delimiter)) delimiter += "_";
    command = "kubectl create -f - <<'" + delimiter + "'\n" + yaml + delimiter + "\n";
    commandCode.textContent = command;
    copy.disabled = !name.checkValidity() || (namespaced && !namespace.checkValidity());
    copyCommand.disabled = copy.disabled;
  };
  const chooseDashboard = () => {
    const d = dashboards.find((d) => d.name === dashboard.value);
    scope.replaceChildren(...(d.shareable ? [el("option", { value: "namespace", text: "One namespace" })] : []),
      el("option", { value: "cluster", text: "All series · administrator" }));
    name.value = dashboard.value.slice(0, 56).replace(/[-.]$/, "") + "-share";
    update();
  };
  dashboard.addEventListener("change", chooseDashboard);
  for (const input of [scope, namespace, name, access]) input.addEventListener("input", update);
  root.append(el("div", { class: "head" }, el("h2", { text: "Share with YAML" }), copy),
    el("div", { class: "controls share-fields" }, el("label", {}, "Dashboard", dashboard), el("label", {}, "Scope", scope), namespaceField,
      el("label", {}, "Name", name), el("label", {}, "Access", access)),
    note, el("pre", { class: "x-yaml" }, code),
    el("div", { class: "head share-command-heading" }, el("h2", { text: "Create with kubectl" }), copyCommand),
    el("pre", { class: "x-yaml" }, commandCode));
  chooseDashboard();
  return root;
}

// links lists the dashboard links the viewer administers, with their URLs.
async function links() {
  const query = new URLSearchParams(location.search);
  const dashboard = query.get("dashboard") || "";
  renderBreadcrumbs("dashboards", [
    ...(dashboard ? [{ label: dashboard, href: "/dashboards/" + encodeURIComponent(dashboard) }] : []),
    { label: "Share" },
  ]);
  try {
    const [res, available, yaml] = await Promise.all([
      client.get("/api/v1/links" + (dashboard ? "?dashboard=" + encodeURIComponent(dashboard) : "")),
      client.get("/api/v1/dashboards"), import("./explore.js"),
    ]);
    const help = el("p", { class: "muted", text: "A link publishes a dashboard without sign-in. Create a DashboardLink in your namespace (only namespace series are shown; charts reading node or cluster series render No access) or, as an administrator, a ClusterDashboardLink. Deleting a link or changing spec.rotation revokes its URL." });
    const rows = res.links.map((l) => {
      const url = l.path ? new URL(l.path + "/", location.origin).href : "";
      const copy = url ? el("button", { text: "Copy", onclick: async () => {
        await navigator.clipboard.writeText(url); copy.textContent = "Copied";
        setTimeout(() => { copy.textContent = "Copy"; }, 1200);
      } }) : null;
      const scope = l.scope.all ? "all series" : "namespace " + l.scope.namespaces.join(", ");
      return el("div", { class: "card" },
        el("h2", {}, (l.namespace ? l.namespace + "/" : "") + l.name, el("span", { class: "badge", text: l.access })),
        el("p", { class: "muted", text: l.kind + " → " + l.dashboard + " · " + scope }),
        l.error ? el("p", { text: l.error }) : el("p", {}, el("a", { href: url, text: url }), " ", copy));
    });
    main.replaceChildren(el("div", { class: "page" }, help,
      available.dashboards.length ? shareSnippet(available.dashboards, dashboard, query, yaml) : null,
      el("h2", { text: "Existing links" }), rows.length ? el("div", { class: "list" }, ...rows) : el("p", { class: "muted", text: "No links yet." })));
  } catch (err) {
    if (err.status === 401) return login();
    message("Unavailable", err.message);
  }
}

async function resourceSource(path) {
  try {
    const params = [...new URLSearchParams(location.search)].filter(([key]) => key === "range" || key === "end" || key.startsWith("var-"));
    const data = await client.get(path, params);
    const { highlightYAML } = await import("./explore.js");
    const section = data.kind === "ClusterChart" ? "charts" : "dashboards";
    const visual = new URL(location.href); visual.searchParams.delete("view");
    renderBreadcrumbs(section, [{ label: data.name, href: visual.pathname + visual.search }, { label: "Source" }]);
    const copy = el("button", { text: "Copy YAML", onclick: async () => {
      await navigator.clipboard.writeText(data.yaml); copy.textContent = "Copied";
      setTimeout(() => { copy.textContent = "Copy YAML"; }, 1200);
    } });
    main.replaceChildren(el("div", { class: "page source-page" },
      el("div", { class: "head" }, el("h1", { text: data.kind + " source" }), copy),
      el("pre", { class: "x-yaml" }, el("code", {}, ...highlightYAML(data.yaml)))));
    document.title = data.name + " source · Anafarg";
  } catch (err) {
    if (err.status === 401) return login();
    message("Source unavailable", err.message);
  }
}

async function charts() {
  renderBreadcrumbs("charts");
  try {
    const { charts } = await client.get("/api/v1/charts");
    const filter = el("input", { type: "search", placeholder: "Filter charts…", "aria-label": "Filter charts" });
    const cards = el("div", { class: "list" });
    const render = () => {
      const query = filter.value.trim().toLowerCase();
      const matches = charts.filter((c) => [c.name, c.title, c.description].join(" ").toLowerCase().includes(query));
      cards.replaceChildren(...matches.map((c) => el("a", { class: "card", href: "/charts/" + encodeURIComponent(c.name) },
        el("h2", { text: c.title || c.name }), el("p", { text: c.description || c.name }))));
    };
    filter.addEventListener("input", render); render();
    main.replaceChildren(el("div", { class: "page" }, el("div", { class: "head" }, el("h1", { text: "Charts" }), filter), cards));
  } catch (err) {
    if (err.status === 401) return login();
    message("Charts unavailable", err.message);
  }
}

function chartDetail(path, title, fromDashboard) {
  const back = new URL(location.href);
  back.searchParams.delete("panel"); back.searchParams.delete("split"); back.searchParams.delete("filter");
  let dashboardTitle = title;
  let chartTitle = fromDashboard ? "Chart" : title;
  const breadcrumb = (nextTitle) => {
    chartTitle = nextTitle;
    renderBreadcrumbs(fromDashboard ? "dashboards" : "charts", [
      ...(fromDashboard ? [{ label: dashboardTitle, href: back.pathname + back.search }] : []),
      { label: chartTitle },
    ]);
  };
  breadcrumb(chartTitle);
  if (fromDashboard) client.get(path.slice(0, path.lastIndexOf("/panels/")) + "/meta").then((meta) => { dashboardTitle = meta.title; breadcrumb(chartTitle); }).catch(() => {});
  const state = stateFromURL();
  let recording=null;
  const query = new URLSearchParams(location.search);
  let split = query.get("split") || "auto";
  let stackBy = query.get("stack-by") || "";
  let stateLabel = query.get("filter-label") || "", stateValue = query.get("filter-value") || "";
  const groupHost = el("div", { class: "chart-groups" });
  const fullLabels = el("div");
  const labelPreviewHost = el("div", { class: "chart-label-preview", hidden: true });
  let groupPanels = [];
  const updateURL = () => {
    const url = new URL(location.href);
    url.searchParams.set("range", state.range);
    if (state.end) url.searchParams.set("end", state.end); else url.searchParams.delete("end");
    if(state.dataset)url.searchParams.set("dataset",state.dataset);
    if (split === "auto") url.searchParams.delete("split"); else url.searchParams.set("split", split);
    if (stackBy) url.searchParams.set("stack-by",stackBy); else url.searchParams.delete("stack-by");
    if (filter.value) url.searchParams.set("filter", filter.value); else url.searchParams.delete("filter");
    for (const [key,value] of [["filter-label",stateLabel],["filter-value",stateValue]]) {
      if (value) url.searchParams.set(key,value); else url.searchParams.delete(key);
    }
    history.replaceState(null, "", url);
  };
  const params = () => {
    const out = [["split", split]];
    if(state.range)out.push(["range",state.range]);
    if(state.dataset)out.push(["dataset",state.dataset]);
    if (stackBy) out.push(["stack-by",stackBy]);
    if (filter.value) out.push(["filter", filter.value]);
    if (stateLabel && stateValue) out.push(["filter-label",stateLabel],["filter-value",stateValue]);
    if (state.end) out.push(["end", state.end]);
    for (const [k, vs] of state.vars) for (const v of vs) out.push(["var-" + k, v]);
    return out;
  };
  const status = el("span", { class: "muted chart-detail-status" });
  const help = el("p", { class: "muted chart-detail-help", hidden: true });
  const expressions = el("section", { class: "x-source chart-expressions", hidden: true });
  const filter = el("input", { type: "search", placeholder: "Filter charts and labels", value: query.get("filter") || "", "aria-label": "Filter charts and labels" });
  const labelSelect = el("select", { "aria-label": "Filter state rows by label", onchange: () => {
    stateLabel = labelSelect.value; stateValue = ""; updateURL(); view.load();
  } });
  const valueSelect = el("select", { "aria-label": "Label value to show", onchange: () => {
    stateValue = valueSelect.value; updateURL(); view.load();
  } });
  labelSelect.hidden = valueSelect.hidden = true;
  const groupSelect = el("select", { "aria-label": "Split charts by label", onchange: () => {
    split = groupSelect.value; updateURL(); view.load();
  } });
  const stackSelect = el("select", { "aria-label": "Stack series by label", onchange: () => {
    stackBy = stackSelect.value; split = "none"; updateURL(); view.load();
  } });
  stackSelect.hidden = true;
  let filterTimer;
  filter.addEventListener("input", () => {
    clearTimeout(filterTimer);
    filterTimer = setTimeout(() => { updateURL(); view.load(); }, 250);
  });
  const view = new PanelView({
    client, path, height: Math.max(420, Math.min(900, innerHeight-210)), title, onAuth: login, params,
    onData: ({ frame, details, labelSyntax }) => {
      if(frame.recording){
        recording=frame.recording;state.dataset=recording.dataset;
        if(!state.range)state.range=Math.max(1,frame.end-frame.start)+'ms';
        if(!state.end)state.end=new Date(frame.end).toISOString();
        if(![...range.options].some(o=>o.value===state.range))range.append(el('option',{value:state.range,text:'Selected recording interval'}));
        range.value=state.range;fullRecording.hidden=false;updateURL();
      } else if(!state.range){state.range='1h';range.value=state.range;}
      filter.hidden=groupSelect.hidden=Boolean(frame.geo);

      help.textContent = frame.description || "";
      help.hidden = !help.textContent;
      const groups = details?.groups || [];
      updateLabelDetails(fullLabels, [frame, ...groups.map(group => group.frame)], labelSyntax);
      const queries = [...new Map([...(frame.queries || []), ...groups.flatMap((group) => group.frame?.queries || [])].map((query) => [query.expr, query])).values()];
      expressions.hidden = !queries.length;
      expressions.replaceChildren(el("h2", { text: "PromQL" }), ...queries.map((query) => {
        const code = el("code", { text: query.expr });
        const href = prometheusQueryURL(frame.prometheusExternalURL, [query.expr], state.range, frame.end);
        return el("div", { class: "x-query" }, el("p", { class: "muted", text: query.title }),
          el("pre", { class: "x-yaml chart-query-expression" }, href ? el("a", { href, target: "_blank", rel: "noopener noreferrer", title: "Open this query in Prometheus", class: "chart-query-link" }, code) : code));
      }));
      const filters = details?.filters || [];
      labelSelect.hidden = valueSelect.hidden = !filters.length;
      labelSelect.replaceChildren(el("option", { value: "", text: "Filter by label" }), ...filters.map((f) => el("option", { value: f.label, text: f.title })));
      labelSelect.value = stateLabel;
      const values = filters.find((f) => f.label === stateLabel)?.values || [];
      valueSelect.replaceChildren(el("option", { value: "", text: "All values" }), ...sortLabelValues([...new Set([...values, ...(stateValue ? [stateValue] : [])])]).map((value) => el("option", { value, text: labelPreview(value) })));
      valueSelect.value = stateValue;
      valueSelect.disabled = !stateLabel;
      const stackLabels = details?.stackLabels || [];
      stackSelect.hidden = !stackLabels.length;
      stackSelect.replaceChildren(el("option",{value:"",text:"Chart default stacking"}), ...stackLabels.filter((label)=>label.count>1).map((label)=>el("option",{value:label.name,text:"Stack by "+label.name+" ("+label.count+")"})));
      stackSelect.value = stackBy;
      labelPreviewHost.hidden = !stateValue || !(labelSyntax?.[stateLabel] || detectLabelSyntax(stateValue, stateLabel) || multilineLabel(stateValue));
      labelPreviewHost.replaceChildren(...(labelPreviewHost.hidden ? [] : [labelValue(stateValue, labelSyntax?.[stateLabel], stateLabel)]));
      const selected = details?.split || [];
      const automatic = details?.suggested || [];
      const options = [el("option", { value: "auto", text: "Automatic" + (automatic.length ? " · " + automatic.join(" + ") : " · combined chart") }),
        el("option", { value: "none", text: "Combined chart" })];
      if (automatic.length > 1) options.push(el("option", { value: automatic.join(","), text: "Split by " + automatic.join(" + ") }));
      for (const label of (details?.labels || []).filter((label)=>label.count>1)) options.push(el("option", { value: label.name, text: "Split by " + label.name + " (" + label.count + ")" }));
      if (split !== "auto" && split !== "none" && !options.some((o) => o.value === split)) options.push(el("option", { value: split, text: "Split by " + split.replaceAll(",", " + ") }));
      groupSelect.replaceChildren(...options);
      groupSelect.value = split;
      for (const panel of groupPanels) panel.destroy();
      groupPanels = [];
      groupHost.replaceChildren();
      for (const group of details?.groups || []) {
        const panel = new PanelView({ client, path, params: () => [], static: true, height: group.height, title: group.title });
        groupHost.append(el("section", { class: "chart-group" }, labelHeading(group, labelSyntax), panel.root));
        panel.show({ ...group, frame: group.frame || selectFrame(frame,group) });
        groupPanels.push(panel);
      }
      view.root.classList.toggle("chart-overview-grouped", groupPanels.length > 0);
      view.root.style.height = (details?.height || view.opts.height) + "px";
      if (details?.moreGroups) groupHost.append(el("p", { class: "muted", text: details.moreGroups + " more groups. Filter above or choose another split to examine them." }));
      breadcrumb(frame.title);
      document.title = frame.title + " · Anafarg";
      const count = frame.geo?.tracks?.length || frame.lines?.length || frame.meters?.rows?.length || frame.states?.rows?.length || frame.table?.rows?.length || 0;
      status.textContent = count + " series" + (selected.length ? " · " + (details?.groups?.length || 0) + " charts by " + selected.join(" + ") : "") + (frame.limited ? " · " + frame.limited : "") + (frame.warnings?.length ? " · " + frame.warnings.join(" · ") : "");
    },
  });
  const host = document.getElementById("dashboard-controls");
  const range = el("select", { "aria-label": "Time range", onchange: () => {
    state.range = range.value; state.end = recording?new Date(recording.end).toISOString():"";
    updateURL(); view.load();
  } }, ...["15m", "1h", "3h", "6h", "12h", "24h", "7d", "30d", "90d"].map((value) => el("option", { value, text: "Last " + value })));
  if (![...range.options].some((o) => o.value === state.range)) range.append(el("option", { value: state.range, text: state.range }));
  range.value = state.range||'1h';
  const fullRecording=el('button',{text:'Full recording',hidden:true,onclick:()=>{
    if(!recording)return;
    state.range=Math.max(1,recording.end-recording.start)+'ms';state.end=new Date(recording.end).toISOString();updateURL();view.load();
  }});
  host.hidden = false; host.replaceChildren(markerControl(client));
  document.getElementById("time-window").replaceChildren(range,fullRecording);
  main.replaceChildren(el("div", { class: "page chart-detail-page" }, help,
    el("div", { class: "chart-data-controls" }, filter, labelSelect, valueSelect, groupSelect, stackSelect, status), labelPreviewHost, view.root, groupHost, fullLabels, expressions));
  view.load();
  let resize;
  new ResizeObserver(() => { clearTimeout(resize); resize = setTimeout(() => {
    if (view.width && Math.abs(view.root.clientWidth-view.width) > 24) view.load();
  }, 250); }).observe(view.root);
  setInterval(() => !recording && !document.hidden && view.load(), 30000);
}

async function explore() {
  renderBreadcrumbs("explore");
  const { Explorer } = await import("./explore.js");
  const page = document.createElement("div");
  page.className = "page explorer-page";
  main.replaceChildren(page);
  await new Explorer(page, client, login, document.getElementById("dashboard-controls"), document.getElementById("time-window")).start();
}

async function route() {
  const path = location.pathname;
  let m;
  if ((m = /^\/public\/([^/]+)\/([^/]+)\/$/.exec(path))) {
    sessionBox.replaceChildren(el("span", { class: "badge", text: "public" }));
    return dashboard("/public/" + m[1] + "/" + m[2], decodeURIComponent(m[2]));
  }
  if ((m = /^\/d\/([^/]+)\/$/.exec(path))) {
    sessionBox.replaceChildren();
    return dashboard("/d/" + m[1], "Display");
  }
  const s = await session();
  if (s && s.mode !== "anonymous" && !s.authenticated) return login();
  if ((m = /^\/dashboards\/([^/]+)$/.exec(path))) return dashboard("/api/v1/dashboards/" + m[1], decodeURIComponent(m[1]));
  if ((m = /^\/charts\/([^/]+)$/.exec(path))) return chart(decodeURIComponent(m[1]));
  if (path === "/charts") return charts();
  if (path === "/links") return links();
  if (path === "/explore") return explore();
  return list(s);
}

route();
