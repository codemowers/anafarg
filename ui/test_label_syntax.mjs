import assert from "node:assert/strict";
import { sqlTokens, labelValue, labelHeading, labelPreview, labelSyntax, labelID, labelDetails } from "./label-syntax.js";
class Element {
  children = []; textContent = "";
  constructor(tag) { this.tag = tag; }
  addEventListener() {}
  append(...children) { this.children.push(...children); }
  setAttribute(name, value) { this[name] = value; }
}
globalThis.document = { createElement: tag => new Element(tag) };
const flatten = node => node.textContent + node.children.map(flatten).join("");
const sql = `WITH a AS (SELECT $1, 'select ''quoted'' <script>' AS "column" -- FROM hidden
FROM public.t WHERE n >= 1.5) SELECT * FROM a;`;
for (const value of [sql, "select $$ FROM x $$", "select $tag$ WHERE $tag$", "SELECT '<img onerror=alert(1)>'", "SELECT 'unfinished", "/* unfinished", "", "spaces; plain text"]) {
  const tokens = sqlTokens(value);
  assert.equal(tokens.map(t => t.text).join(""), value);
}
assert(sqlTokens(sql).some(t => t.kind === "keyword" && t.text === "WITH"));
assert(sqlTokens(sql).some(t => t.kind === "parameter" && t.text === "$1"));
assert(sqlTokens(sql).some(t => t.kind === "comment" && t.text === "-- FROM hidden"));
assert(sqlTokens("SELECT $tag$ FROM $other$ WHERE $tag$").some(t => t.kind === "string" && t.text === "$tag$ FROM $other$ WHERE $tag$"));
const code = labelValue(sql, "sql", "query");
assert.equal(code.tag, "pre");
assert.equal(code["aria-label"], "query");
assert.equal(flatten(code), sql);
assert.equal(code.children[0].tag, "code");
assert(code.children[0].children.every(n => n.tag === "span"), "SQL cannot become HTML");
assert.equal(labelValue("select a from b").tag, "pre", "automatic SQL detection");
assert.equal(labelValue("a".repeat(200)).tag, "pre", "long plain labels get a code area too");
assert.equal(labelHeading({ title: "original", labels: { name: "ordinary" } }).textContent, "original");
assert.equal(flatten(labelHeading({ title: "query=" + sql, labels: { query: sql } }, { query: "sql" })), "query" + sql);
assert(labelPreview(sql).length <= 120);
console.log("label syntax checks passed");

for (const value of ["/* pgwatch generate */ insert into realm values ($1, $2)", "-- query\nSELECT 1", "insert into realm avlues ($1, $2)", "  UPDATE t SET n = $1"]) {
  assert.equal(labelSyntax(value), "sql");
  assert.equal(flatten(labelValue(value)), value);
  assert.equal(labelValue(value).tag, "pre");
}
for (const value of ["selected", "insert_count", "database is healthy", "query latency"]) assert.equal(labelSyntax(value), undefined);
assert.equal(labelSyntax("something ($1)", "query"), "sql");
assert.equal(labelID("hello"), "4f9f2cab");
const longA = "/* pgwatch generate */ SELECT " + "column, ".repeat(100) + "a";
const longB = longA.slice(0, -1) + "b";
assert.notEqual(labelPreview(longA), labelPreview(longB));
const details = labelDetails([{lines: [{labels: {query: longA}}, {labels: {query: longA}}]}]);
assert.equal(details.children[0].textContent, "Full label text (1)");
assert(flatten(details).includes(longA));
assert.equal(labelDetails([{lines: [{labels: {pod: "postgres-0"}}]}]).hidden, true);
console.log("automatic SQL and full-label checks passed");
