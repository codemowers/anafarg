// node ui/test_yaml.mjs — explorer ClusterChart YAML is block style.
import assert from "node:assert/strict";
globalThis.document = {};
const { toYAML, chartYAML, normalizeBreakdowns, breakdownLabels } = await import("./explore.js");
assert.equal(toYAML({ spec: { metric: { job: "kubelet", name: "m" }, aggregate: { op: "sum", by: ["namespace"] }, match: { mode: "no", container: "" }, stack: true } }),
  `spec:
  metric:
    job: kubelet
    name: m
  aggregate:
    op: sum
    by:
      - namespace
  match:
    mode: "no"
    container: ""
  stack: true
`);
assert.equal(toYAML({ metadata: { name: "123", namespace: "01" }, spec: { vars: { pod: ["123", "false", "api-1"] } } }),
  `metadata:
  name: "123"
  namespace: "01"
spec:
  vars:
    pod:
      - "123"
      - "false"
      - api-1
`);
const settings = { p: "Prometheus/monitoring/prometheus", vars: new Map([["channel", ["1", "2"]], ["namespace", ["radio"]]]), by: [], split: "channel", range: "6h" };
const repeated = chartYAML(settings, { job: "radio", name: "power_dbfs", type: "heatmap" });
assert.match(repeated, /kind: ClusterDashboard\n/);
assert.match(repeated, /repeat:\n\s+by: channel\n/);
assert.match(repeated, /label: channel\n\s+multi: true/);
assert.match(repeated, /match:\n\s+namespace: radio/);
assert.doesNotMatch(repeated, /^\s+channel:/m, "repeat binding must not also be pinned by the chart");
assert.deepEqual(settings.vars.get("channel"), ["1", "2"]);
assert.match(chartYAML({ ...settings, split: "" }, { job: "radio", name: "power_dbfs", type: "heatmap" }), /kind: ClusterChart\n/);
console.log("yaml checks passed");
const filtered = normalizeBreakdowns({ vars: new Map([["channel", ["1", "2"]]]), by: ["channel", "source"], split: "channel" });
assert.equal(filtered.split, "");
assert.deepEqual(filtered.by, ["source"]);
const labels = [{ name: "channel", values: ["1", "2"] }, { name: "source", values: ["a", "b"] }, { name: "constant", values: ["one"] }];
assert.deepEqual(breakdownLabels(labels, filtered.vars).map((l) => l.name), ["source"]);
assert.deepEqual(breakdownLabels(labels, new Map([["channel", ["1"]], ["source", ["a"]]])), []);

const topChart = chartYAML({ ...settings, split: "", top: "10" }, { job: "radio", name: "power_dbfs", type: "heatmap" });
assert.match(topChart, /count: 10/);
assert.doesNotMatch(topChart, /at: end/, "default Top ranking should not be serialized");
