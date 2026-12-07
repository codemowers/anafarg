import { PanelView, duration, exactTime, formatValue, instanceLink } from "./embed.js";

// Alert inventory from loaded rules: the dashboard list and an Explore-style
// alert page. Loaded rules supply inactive names and evaluation diagnostics.
function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs)) {
    if (value == null || value === false) continue;
    if (key === 'text') node.textContent = value;
    else if (key.startsWith('on')) node.addEventListener(key.slice(2), value);
    else node.setAttribute(key, value === true ? '' : value);
  }
  node.append(...children.flat(Infinity).filter(c => c != null && c !== false && c !== ''));
  return node;
}

// replaceChildren neither flattens arrays nor skips empty parts.
function fill(node, ...children) {
  node.replaceChildren(...children.flat(Infinity).filter(c => c != null && c !== false && c !== ''));
}

const STATES = ['firing', 'pending', 'inactive'];
const stateLabels = { firing: 'Firing', pending: 'Pending', inactive: 'Not firing' };
const severityRank = { critical: 0, warning: 1, info: 2 };
const seconds = t => new Date(t).getTime() / 1000;
const isTime = t => t && !String(t).startsWith('0001-') && Number.isFinite(seconds(t));
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

function ago(t) {
  if (!isTime(t)) return 'unknown';
  return el('time', { datetime: t, title: exactTime(seconds(t)), text: formatValue(seconds(t), '', false, true) });
}
function activeFor(t) {
  if (!isTime(t)) return '';
  return el('time', { datetime: t, title: 'Active since ' + exactTime(seconds(t)), text: duration(Math.max(0, Math.round(Date.now() / 1000 - seconds(t)))) });
}
// Rule annotations are unexpanded templates; elide placeholders for prose.
function prose(text) {
  return String(text || '').replace(/\{\{[^}]*\}\}/g, '…').replace(/\s+/g, ' ').trim();
}
function link(text) {
  return /^https?:\/\/\S+$/.test(text) ? el('a', { href: text, target: '_blank', rel: 'noopener noreferrer', text }) : text;
}

const instancesOf = rules => rules.flatMap(r => r.alerts || []);
function stateOf(rules) {
  const all = instancesOf(rules);
  for (const state of ['firing', 'pending']) if (all.some(a => a.state === state) || rules.some(r => r.state === state)) return state;
  return 'inactive';
}
function severities(rules) {
  return [...new Set(rules.map(r => r.labels?.severity || 'no severity'))].sort((a, b) => (severityRank[a] ?? 3) - (severityRank[b] ?? 3) || a.localeCompare(b));
}
const urgency = rules => Math.min(...rules.map(r => severityRank[r.labels?.severity] ?? 3));
function problems(rules) {
  const inputs = rules.flatMap(r => r.inputs || []);
  return {
    missing: inputs.filter(i => i.status === 'missing').length,
    unknown: inputs.filter(i => i.status === 'unknown').length,
    errors: rules.filter(r => r.health === 'err' || r.lastError).length,
  };
}
const hasProblem = rules => { const p = problems(rules); return p.missing > 0 || p.errors > 0; };
function problemText(rules) {
  const p = problems(rules);
  return [p.errors ? 'evaluation error' : '', p.missing ? plural(p.missing, 'input') + ' missing' : ''].filter(Boolean).join(' · ');
}
// Instance annotations are expanded per instance; prefer them when they agree.
function annotations(rules) {
  const all = instancesOf(rules);
  if (all.length && all.every(a => JSON.stringify(a.annotations || {}) === JSON.stringify(all[0].annotations || {}))) return all[0].annotations || {};
  return rules[0]?.annotations || {};
}
function counts(rules) {
  const all = instancesOf(rules);
  const firing = all.filter(a => a.state === 'firing').length, pending = all.filter(a => a.state === 'pending').length;
  return [firing ? firing + ' firing' : '', pending ? pending + ' pending' : ''].filter(Boolean).join(' · ');
}
function oldest(rules) {
  return instancesOf(rules).map(a => a.activeAt).filter(isTime).sort()[0];
}
function byName(rules) {
  const map = new Map();
  for (const rule of rules) {
    if (!map.has(rule.name)) map.set(rule.name, []);
    map.get(rule.name).push(rule);
  }
  return [...map].sort((a, b) => urgency(a[1]) - urgency(b[1]) || a[0].localeCompare(b[0]));
}
function matches(key, rules, q) {
  q = q.trim().toLowerCase();
  if (!q) return true;
  const text = [key, prose(annotations(rules).summary), ...severities(rules), ...instancesOf(rules).flatMap(a => Object.values(a.labels || {}))].join('\n').toLowerCase();
  return q.split(/\s+/).every(word => text.includes(word));
}
function alertURL(name) {
  const url = new URL(location.href);
  for (const k of ['q', 'state', 'problems', 'panel']) url.searchParams.delete(k);
  url.searchParams.set('alert', name);
  return url.pathname + url.search;
}

// Search and filters, kept in the URL so Back restores them.
function filters(onChange) {
  const query = new URLSearchParams(location.search);
  const f = { q: query.get('q') || '', state: STATES.includes(query.get('state')) ? query.get('state') : '', problems: query.get('problems') === '1' };
  const search = el('input', { type: 'search', class: 'x-search', placeholder: 'Search alerts, summaries, labels…', 'aria-label': 'Search alerts', value: f.q });
  search.addEventListener('input', () => { f.q = search.value; changed(); });
  const chips = el('div');
  function changed() {
    const url = new URL(location.href);
    for (const [k, v] of [['q', f.q.trim()], ['state', f.state], ['problems', f.problems ? '1' : '']]) v ? url.searchParams.set(k, v) : url.searchParams.delete(k);
    history.replaceState(history.state, '', url);
    onChange();
  }
  function renderChips(groups) {
    const n = state => groups.filter(([, r]) => stateOf(r) === state).length;
    const chip = (text, on, click) => el('button', { type: 'button', class: on ? 'on' : null, 'aria-pressed': String(on), text, onclick: click });
    fill(chips,
      el('div', { class: 'x-chips' }, el('span', { class: 'muted', text: 'State' }),
        chip('All', !f.state, () => { f.state = ''; changed(); }),
        STATES.map(s => chip(`${stateLabels[s]} ${n(s)}`, f.state === s, () => { f.state = f.state === s ? '' : s; changed(); }))),
      el('div', { class: 'x-chips' }, el('span', { class: 'muted', text: 'Checks' }),
        chip('All', !f.problems, () => { f.problems = false; changed(); }),
        chip(`Missing inputs or errors ${groups.filter(([, r]) => hasProblem(r)).length}`, f.problems, () => { f.problems = !f.problems; changed(); })));
  }
  const keep = ([key, rules]) => (!f.state || stateOf(rules) === f.state) && (!f.problems || hasProblem(rules)) && matches(key, rules, f.q);
  return { f, search, chips, renderChips, keep };
}

function poll(host, load) {
  load();
  // Refresh current states without leaking a timer when the host is removed.
  const timer = setInterval(() => { if (!host.isConnected) clearInterval(timer); else if (!document.hidden) load(); }, 60000);
}

// Dashboard section: a plain list like Explore's metric list.
export function mountAlertList(host, client, base) {
  let data = null;
  const status = el('span', { class: 'status' });
  const summary = el('p', { class: 'muted' });
  const body = el('div');
  const ui = filters(render);
  host.append(
    el('div', { class: 'alert-list-head' }, el('h2', { text: 'Alert rules' }), status),
    summary, el('div', { class: 'alert-list-filters' }, ui.search, ui.chips), body);

  function row(key, rules) {
    const note = prose(annotations(rules).summary);
    const problem = problemText(rules);
    const since = oldest(rules);
    return el('a', { href: alertURL(key), class: 'alert-item' },
      el('b', { text: key }),
      el('span', { class: 'alert-item-meta' }, counts(rules), since ? [' · ', activeFor(since)] : null),
      el('span', { class: 'alert-item-severity', text: severities(rules).join(', ') }),
      note || problem ? el('small', {}, note ? el('span', { class: 'muted', text: note }) : null,
        problem ? el('span', { class: 'alert-warn', text: (note ? ' · ' : '') + '⚠ ' + problem }) : null) : null);
  }
  function render() {
    if (!data) return;
    const groups = byName(data.rules);
    const n = state => groups.filter(([, r]) => stateOf(r) === state).length;
    summary.textContent = data.rules.length ? `${n('firing')} firing · ${n('pending')} pending · ${n('inactive')} not firing. Current state; the time window above does not apply.` : 'No alerting rules are loaded.';
    ui.renderChips(groups);
    const wasOpen = body.querySelector('details.alert-group')?.open;
    const sections = [];
    for (const state of STATES) {
      const shown = groups.filter(g => stateOf(g[1]) === state && ui.keep(g));
      if (!shown.length) continue;
      const title = `${stateLabels[state]} · ${shown.length}`;
      const list = el('div', { class: 'x-list' }, shown.map(([key, rules]) => row(key, rules)));
      // Inactive rules are reference material; keep them folded unless asked for.
      if (state === 'inactive' && ui.f.state !== 'inactive' && !ui.f.q.trim() && !ui.f.problems) {
        sections.push(el('details', { class: 'x-more alert-group', open: wasOpen }, el('summary', { text: title }), list));
      } else sections.push(el('section', { class: 'alert-group' }, el('h3', { class: 'alert-group-title', text: title }), list));
    }
    if (!sections.length && data.rules.length) sections.push(el('p', { class: 'muted', text: 'No matching alerts.' }));
    body.replaceChildren(...sections);
  }
  poll(host, async () => {
    try {
      data = await client.get(base + '/alerts');
      status.replaceChildren('Checked ', ago(data.at));
      status.classList.remove('stale');
      render();
    } catch (error) {
      // Namespace-scoped viewers keep the charts; the inventory is not theirs to see.
      if (error.status === 403) { host.remove(); return; }
      status.textContent = (data ? 'Refresh failed: ' : '') + error.message;
      status.classList.add('stale');
    }
  });
}

// Alert page: Explore's layout, with every alert name in the sidebar.
export function mountAlertPage(page, client, base, name, { onName, timeHost } = {}) {
  let all = null, detail = null, views = [];
  const nav = el('nav', { 'aria-label': 'Alerts' });
  const count = el('div', { class: 'muted x-count' });
  const main = el('section', { class: 'x-main' });
  const ui = filters(renderNav);
  page.replaceChildren(el('div', { class: 'x' },
    el('aside', { class: 'x-side' }, el('div', { class: 'muted x-prom', text: 'Loaded alerting rules' }), ui.search, ui.chips, count, nav), main));

  const current = new URLSearchParams(location.search).get('range') || '6h';
  const ranges = [...new Set(['1h', '6h', '24h', '7d', '30d', current])];
  const range = el('select', { 'aria-label': 'Time range', onchange: () => {
    const url = new URL(location.href); url.searchParams.set('range', range.value); url.searchParams.delete('end');
    history.replaceState(history.state, '', url); renderHistory();
  } }, ranges.map(r => el('option', { value: r, text: 'Last ' + r, selected: r === current })));
  timeHost?.replaceChildren(el('div', { class: 'controls' }, range));

  function renderNav() {
    if (!all) return;
    const groups = byName(all.rules);
    ui.renderChips(groups);
    const shown = groups.filter(ui.keep);
    count.textContent = `${shown.length} of ${groups.length} alert names`;
    const scroll = nav.scrollTop;
    nav.replaceChildren();
    for (const state of STATES) {
      const items = shown.filter(([, r]) => stateOf(r) === state);
      if (!items.length) continue;
      nav.append(el('div', { class: 'x-monitor-namespace', text: stateLabels[state] }));
      for (const [key, rules] of items) {
        const n = instancesOf(rules).filter(a => a.state !== 'inactive').length;
        nav.append(el('a', { href: alertURL(key), class: key === name ? 'on' : null, title: key,
          onclick: event => { if (event.metaKey || event.ctrlKey || event.shiftKey || event.button) return; event.preventDefault(); select(key, true); } },
          el('span', { text: key }), el('small', { class: hasProblem(rules) ? 'alert-warn' : null, title: problemText(rules) || null, text: (hasProblem(rules) ? '⚠ ' : '') + (n || '') })));
      }
    }
    nav.scrollTop = scroll;
  }

  function select(key, push) {
    name = key;
    if (push) history.pushState(null, '', alertURL(key));
    onName?.(key);
    detail = null;
    destroyViews();
    fill(main, el('h1', { class: 'x-h', text: key }), el('p', { class: 'muted', text: 'Loading…' }));
    main.scrollTop = 0;
    renderNav();
    loadDetail();
  }

  function destroyViews() {
    views.forEach(v => v.destroy?.());
    views = [];
  }
  // One row per instance, labelled with its active duration: the per-label
  // breakdown of this alert. The current instance count sizes the chart.
  function renderHistory() {
    const box = main.querySelector('.alert-history');
    if (!box || !detail?.rules.length) return;
    destroyViews();
    box.replaceChildren();
    const query = new URLSearchParams(location.search);
    const params = [['var-alertname', name], ['range', query.get('range') || '6h']];
    if (query.get('end')) params.push(['end', query.get('end')]);
    const rows = Math.max(1, instancesOf(detail.rules).length);
    const view = new PanelView({ client, path: '/api/v1/charts/alerts-active-durations', height: Math.min(720, 120 + 28 * rows), params: () => params });
    views.push(view);
    box.append(view.autoload());
  }

  function ruleSections(rule, many) {
    const p = problems([rule]);
    const order = { missing: 0, unknown: 1, present: 2, intentional: 3 };
    const statusText = { missing: '! missing', present: 'present', unknown: 'unknown', intentional: 'absence expected' };
    const inputs = (rule.inputs || []).slice().sort((a, b) => (order[a.status] ?? 1) - (order[b.status] ?? 1));
    const metricLink = input => {
      const query = new URLSearchParams({ p: detail.prometheus });
      if (input.job) { query.set('job', input.job); query.set('family', input.metric); }
      else { query.set('q', input.metric); query.set('exact', '1'); }
      return el('a', { href: '/explore?' + query, text: input.metric, title: 'Explore ' + input.metric });
    };
    const notes = rule.annotations || {};
    const row = (k, ...v) => el('tr', {}, el('td', { class: 'muted alert-nowrap', text: k }), el('td', {}, ...v));
    const suffix = many ? ` · ${rule.group} · ${rule.labels?.severity || 'no severity'}` : '';
    return [
      el('section', { class: 'alert-section' }, el('h2', { class: 'x-split-title', text: 'Rule' + suffix }),
        el('pre', { class: 'x-yaml' }, el('code', { text: rule.query })),
        el('table', { class: 'x-table' },
          row('group', rule.group),
          row('pending period', rule.duration ? duration(rule.duration) : 'none, fires on first match'),
          row('evaluation', rule.health === 'ok' ? 'healthy' : rule.health || 'unknown', ' · last ', ago(rule.lastEvaluation)),
          rule.lastError ? row('error', el('span', { class: 'alert-warn', text: rule.lastError })) : null,
          Object.keys(rule.labels || {}).sort().map(k => row(k, k === "instance" ? instanceLink(rule.labels[k]) : rule.labels[k])),
          Object.keys(notes).sort().map(k => row(k, el('span', { class: 'alert-pre-line' }, link(notes[k])))))),
      el('section', { class: 'alert-section' },
        el('h2', { class: 'x-split-title' }, p.missing ? el('span', { class: 'alert-missing', title: plural(p.missing, 'input') + ' without samples', text: '!' }) : null,
          (p.missing ? `Input samples · ${p.missing} missing` : p.unknown ? `Input samples · ${p.unknown} unchecked` : 'Input samples · all present') + suffix),
        el('p', { class: 'muted alert-note', text: 'Whether each selector currently returns samples. Missing inputs can be intentional for optional exporters; presence does not prove joins or thresholds are correct.' }),
        el('table', { class: 'x-table' }, inputs.map(input => el('tr', {},
          el('td', { class: (input.status === 'missing' ? 'alert-warn' : 'muted') + ' alert-nowrap', text: statusText[input.status] || input.status }),
          el('td', {}, input.metric ? metricLink(input) : null,
            input.selector && input.selector !== input.metric ? el('div', { class: 'muted alert-selector', text: input.selector }) : null,
            input.reason ? el('div', { class: 'muted', text: input.reason }) : null))))),
    ];
  }

  // A refresh keeps the history chart instead of reloading it.
  function renderDetail(refresh) {
    const rules = detail.rules;
    if (!rules.length) {
      destroyViews();
      fill(main, el('h1', { class: 'x-h', text: name }), el('p', { class: 'muted', text: 'No alerting rule with this name is loaded.' }));
      return;
    }
    const keptHistory = refresh ? main.querySelector('.alert-history') : null;
    const state = stateOf(rules), notes = annotations(rules);
    // Differing instance summaries are listed per instance instead.
    const agreed = !instancesOf(rules).length || notes === instancesOf(rules)[0].annotations;
    const links = Object.keys(notes).filter(k => !['summary', 'description'].includes(k) && /^https?:\/\//.test(notes[k]));
    const problem = problemText(rules);
    fill(main,
      el('h1', { class: 'x-h' }, el('span', { class: 'alert-name', text: name }), el('span', { class: 'x-metric-type' }, el('span', { class: 'alert-dot alert-dot-' + state }), stateLabels[state] + ' · ' + severities(rules).join(', '))),
      notes.summary && agreed ? el('p', { class: 'alert-lead', text: prose(notes.summary) }) : null,
      notes.description && prose(notes.description) !== prose(notes.summary) ? el('p', { class: 'muted alert-lead alert-clamp', title: 'Show all', text: prose(notes.description), onclick: e => e.currentTarget.classList.remove('alert-clamp') }) : null,
      links.length ? el('p', { class: 'alert-links' }, links.map(k => el('a', { href: notes[k], target: '_blank', rel: 'noopener noreferrer', text: k.replace(/_url$/, '').replace(/_/g, ' ') + ' ↗' }))) : null,
      problem ? el('p', { class: 'alert-warn' }, '⚠ ' + problem[0].toUpperCase() + problem.slice(1) + ', see input samples below.') : null,
      rules.map(rule => ruleSections(rule, rules.length > 1)),
      // Instances last: the longest and most volatile part.
      el('h2', { class: 'x-split-title', text: counts(rules) ? counts(rules) + ' instances' : 'Instances' }),
      keptHistory || el('div', { class: 'alert-history' }),
      el('p', { class: 'status' }, 'Checked ', ago(detail.at), ' · updates every minute'));
    if (!keptHistory) renderHistory();
  }

  async function loadDetail() {
    const key = name;
    try {
      const data = await client.get(base + '/alerts?alertname=' + encodeURIComponent(key));
      if (key !== name) return;
      const refresh = !!detail;
      detail = data;
      renderDetail(refresh);
    } catch (error) {
      if (key === name && !detail) fill(main, el('h1', { class: 'x-h', text: key }), el('p', { class: 'status stale', text: error.message }));
    }
  }

  addEventListener('popstate', () => {
    if (!page.isConnected) return;
    const next = new URLSearchParams(location.search).get('alert');
    if (next) select(next, false); else location.reload();
  });
  onName?.(name);
  fill(main, el('h1', { class: 'x-h', text: name }), el('p', { class: 'muted', text: 'Loading…' }));
  poll(page, async () => {
    loadDetail();
    try { all = await client.get(base + '/alerts'); renderNav(); }
    catch (error) { count.textContent = error.message; }
  });
}
