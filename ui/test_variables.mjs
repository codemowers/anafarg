import assert from "node:assert/strict";
import { DashboardView } from "./embed.js";

const required = { label: "instance", required: true };
const meta = { variables: [required, { label: "bucket" }], externalLabels: {} };
function view(vars = [], response = ["10", "2"]) {
  const calls = [];
  const v = {
    calls, state: { vars: new Map(vars) }, initialVariableValues: new Map(),
    opts: { base: "/dashboard", client: { get: async (path, params) => { calls.push({path, params}); return { values: response }; } },
      onState: () => { v.changedCount = (v.changedCount || 0) + 1; } },
    params: () => [...v.state.vars].flatMap(([k, vs]) => vs.map(value => ["var-" + k, value])),
  };
  return v;
}
const select = v => DashboardView.prototype.selectRequiredVariables.call(v, meta);
let v = view();
await select(v);
assert.deepEqual(v.state.vars.get("instance"), ["2"]);
assert.equal(v.calls.length, 1);
assert.equal(v.changedCount, 1);
assert.equal(v.state.vars.has("bucket"), false, "optional All remains valid");
v = view([["instance", ["chosen"]]]);
await select(v);
assert.deepEqual(v.state.vars.get("instance"), ["chosen"]);
assert.equal(v.calls.length, 0, "saved/default selection is preserved");
v = view(); v.opts.fixed = new Map([["instance", ["fixed"]]]);
await select(v);
assert.equal(v.calls.length, 0, "embedder selection is preserved");
v = view([], []); await select(v);
assert.equal(v.state.vars.has("instance"), false, "empty discovery never fabricates a selection");
v = view(); v.opts.client.get = async () => { throw Error("unavailable"); };
await select(v);
assert.equal(v.state.vars.has("instance"), false);
console.log("Required variable defaults: selection, preservation, optional filters, empty and failed discovery passed");

class Element {
  children = []; value = ""; disabled = false;
  setAttribute(name, value) { this[name] = value; }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; this.value = ""; }
}
globalThis.document = {createElement: () => new Element()};
v = view([], ["b", "a"]); v.controls = {}; v.changed = () => v.changedCount = (v.changedCount || 0) + 1;
let control = new Element();
await DashboardView.prototype.fillVariable.call(v, required, control);
assert.equal(control.value, "a");
assert.deepEqual(v.state.vars.get("instance"), ["a"]);
assert.equal(control.children.some(option => !option.value), false, "required control has no empty option");
assert.equal(v.changedCount, 1);
v = view([], []); v.controls = {}; control = new Element();
await DashboardView.prototype.fillVariable.call(v, required, control);
assert.equal(control.disabled, true);
assert.equal(control.children[0].textContent, "No available values");
v = view(); v.controls = {}; control = new Element();
await DashboardView.prototype.fillVariable.call(v, {label: "bucket"}, control);
assert.equal(control.value, "");
assert.equal(control.children[0].textContent, "All");
v = view(); v.destroyed = true; await select(v);
assert.equal(v.state.vars.has("instance"), false, "navigation cancels automatic selection");
console.log("Required selector options, automatic refresh, empty discovery and optional All checks passed");

const { Explorer } = await import('./explore.js');
Element.prototype.addEventListener = function(name, fn) { (this.events ||= {})[name] = fn; };
Element.prototype.isConnected = true;
const explorer = {
  s: {vars: new Map(), p: 'prom'}, params: () => [],
  client: {get: async () => ({labels: [{name: 'pod', values: ['a', 'b']}]})},
  set(state) { this.applied = state; },
};
const bar = Explorer.prototype.filters.call(explorer);
await new Promise(resolve => setTimeout(resolve, 0));
const labelControl = bar.children[1].children[1];
const valueControl = bar.children[2].children[1];
const addControl = bar.children[3];
assert.equal(labelControl.value, 'pod');
assert.equal(valueControl.value, 'a');
assert.equal(explorer.applied, undefined, 'opening Explore must not apply a filter');
addControl.events.click();
assert.deepEqual(explorer.applied.vars.get('pod'), ['a']);
console.log('Explore selects available choices and applies only on Add filter');
