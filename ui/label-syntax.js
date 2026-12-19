// Explicit chart syntax takes precedence over conservative SQL detection.
const keywords = new Set(`ALL ALTER AND ANY ARRAY AS ASC BEGIN BETWEEN BY CALL CASE CAST CHECK COLLATE COLUMN COMMIT CONFLICT CONSTRAINT CREATE CROSS CURRENT_DATE CURRENT_TIMESTAMP DATABASE DEFAULT DELETE DESC DISTINCT DO DROP ELSE END ESCAPE EXCEPT EXISTS EXPLAIN FALSE FETCH FILTER FIRST FOR FOREIGN FROM FULL FUNCTION GRANT GROUP HAVING ILIKE IN INDEX INNER INSERT INTERSECT INTO IS JOIN KEY LAST LATERAL LEFT LIKE LIMIT MATERIALIZED NATURAL NOT NULL NULLS OFFSET ON ONLY OR ORDER OUTER OVER PARTITION PRIMARY REFERENCES RECURSIVE RETURNING REVOKE RIGHT ROLLBACK ROW ROWS SCHEMA SELECT SET SHOW TABLE THEN TRUE TRUNCATE UNION UNIQUE UPDATE USING VACUUM VALUES VIEW WHEN WHERE WINDOW WITH`.split(/\s+/));

// A lossless lexer: concatenating the tokens recovers the original label.
// Tokens are inserted with textContent, including strings that resemble HTML.
export function sqlTokens(value) {
  const pattern = /(--[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|(?<dollar>\$(?:[a-zA-Z_][a-zA-Z0-9_]*)?\$)[\s\S]*?\k<dollar>|'(?:''|[^'])*(?:'|$)|"(?:""|[^"])*(?:"|$)|\$[0-9]+|\b[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?\b|\b[a-zA-Z_][a-zA-Z0-9_$]*\b)/g;
  const tokens = [];
  let end = 0;
  for (const match of value.matchAll(pattern)) {
    if (match.index > end) tokens.push({ text: value.slice(end, match.index) });
    const text = match[0];
    const kind = /^(--|\/\*)/.test(text) ? "comment" : /^\$[0-9]+$/.test(text) ? "parameter" : /^['$]/.test(text) ? "string" : text[0] === '"' ? "identifier" : /^[0-9]/.test(text) ? "number" : keywords.has(text.toUpperCase()) ? "keyword" : undefined;
    tokens.push({ text, kind });
    end = match.index + text.length;
  }
  if (end < value.length) tokens.push({ text: value.slice(end) });
  return tokens;
}

export function labelSyntax(value, name = "") {
  // Comments are evidence too: pgwatch commonly prefixes statements with one.
  const sql = /(?:^| · )(?:(?:query|sql|statement)\s*=\s*)?(?:\/\*|--|(?:select|insert|update|delete|with|explain|create|alter|drop|truncate|merge|call|begin|commit|rollback|grant|revoke|vacuum|show|set)\s+)/i;
  if (sql.test(value.trim()) || /^(query|sql|statement)$/i.test(name) && /\$\d+|;|\b(?:from|into|where|values)\b/i.test(value)) return "sql";
}

export function labelID(value) {
  let hash = 2166136261;
  for (const byte of new TextEncoder().encode(value)) hash = Math.imul(hash ^ byte, 16777619) >>> 0;
  return hash.toString(16).padStart(8, "0");
}

export function multilineLabel(value) {
  return value.length > 120 || /[\r\n]/.test(value) || !!labelSyntax(value);
}

export function labelPreview(value) {
  const line = value.replace(/\s+/g, " ");
  return line.length > 120 ? Array.from(line).slice(0, 108).join("") + "… #" + labelID(value) : line;
}

// Read-only, selectable and resizable. Raw text remains available for copying.
export function labelValue(value, syntax, name = "Label value") {
  syntax ||= labelSyntax(value, name);
  if (syntax !== "sql" && !multilineLabel(value)) {
    const span = document.createElement("span");
    span.textContent = value;
    return span;
  }
  const pre = document.createElement("pre");
  pre.className = "chart-label-code";
  pre.tabIndex = 0;
  pre.setAttribute("aria-label", name);
  const code = document.createElement("code");
  for (const token of syntax === "sql" ? sqlTokens(value) : [{ text: value }]) {
    const span = document.createElement("span");
    if (token.kind) span.className = "sql-" + token.kind;
    span.textContent = token.text;
    code.append(span);
  }
  pre.append(code);
  return pre;
}

export function labelHeading(group, syntax = {}) {
  const labels = Object.entries(group.labels || {});
  if (!labels.some(([name, value]) => (syntax[name] || labelSyntax(value, name)) === "sql" || multilineLabel(value))) {
    if (multilineLabel(group.title || "")) return labelValue(group.title, undefined, "Series label");
    const heading = document.createElement("h2");
    heading.textContent = group.title;
    return heading;
  }
  const block = document.createElement("div");
  for (const [name, value] of labels) {
    const heading = document.createElement("h2");
    const expanded = (syntax[name] || labelSyntax(value, name)) === "sql" || multilineLabel(value);
    heading.textContent = expanded ? name : name + "=" + value;
    block.append(heading);
    if (expanded) block.append(labelValue(value, syntax[name], name));
  }
  return block;
}

// Keep full labels accessible even when a chart is combined rather than split.
export function labelDetails(frames, syntax = {}) {
  const root = document.createElement("details");
  root.className = "x-more chart-label-details";
  const entries = new Map();
  const add = (name, value) => {
    if (typeof value !== "string" || !(syntax[name] || labelSyntax(value, name) || multilineLabel(value))) return;
    entries.set(JSON.stringify([name, value]), [name, value]);
  };
  for (const frame of frames.filter(Boolean)) {
    for (const row of [...(frame.lines || []), ...(frame.states?.rows || [])]) {
      for (const [name, value] of Object.entries(row.labels || {})) add(name, value);
    }
    for (const labels of frame.heatmap?.labelSets || []) for (const [name, value] of Object.entries(labels)) add(name, value);
    for (const row of frame.table?.rows || []) frame.table.columns.forEach((name, i) => add(name, row[i]));
    for (const row of frame.meters?.rows || []) (frame.meters.labels || []).forEach((name, i) => add(name, row.labels[i]));
  }
  root.labelSignature = JSON.stringify([syntax, [...entries.values()]]);
  root.hidden = !entries.size;
  const summary = document.createElement("summary");
  summary.textContent = `Full label text (${entries.size})`;
  root.append(summary);
  for (const [name, value] of entries.values()) {
    const heading = document.createElement("h3");
    heading.textContent = `${name} #${labelID(value)}`;
    const copy = document.createElement("button");
    copy.textContent = "Copy";
    copy.addEventListener("click", async () => {
      try { await navigator.clipboard.writeText(value); copy.textContent = "Copied"; }
      catch { copy.textContent = "Select text to copy"; }
    });
    root.append(heading, copy, labelValue(value, syntax[name], name));
  }
  return root;
}

// Polling must not collapse a reader's expanded query or reset its scroll.
export function updateLabelDetails(host, frames, syntax) {
  const next = labelDetails(frames, syntax);
  const previous = host.firstElementChild;
  if (previous?.labelSignature === next.labelSignature) return;
  next.open = previous?.open || false;
  host.replaceChildren(next);
}
