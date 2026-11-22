import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

const html=readFileSync(new URL('./index.html',import.meta.url),'utf8');
const helpers=html.slice(html.indexOf('// Label presentation is separate'),html.indexOf('// End label presentation helpers.'));
const {displayLabels,seriesLabels,visibleFilterLabels}=new Function(helpers+'\nreturn {displayLabels,seriesLabels,visibleFilterLabels};')();
const nodeExporter={job:'monitoring/node-exporter',prefix:'node',sources:[]};
const rows=[
  {metric:{node:'node-1',instance:'10.0.0.1:9100',namespace:'kube-system',pod:'exporter-1',container:'exporter',endpoint:'web',cpu:'0',mode:'idle',cluster:'production'}},
  {metric:{node:'node-2',instance:'10.0.0.2:9100',namespace:'kube-system',pod:'exporter-2',container:'exporter',endpoint:'web',cpu:'1',mode:'idle',cluster:'production'}},
];
assert.deepEqual(seriesLabels(rows,nodeExporter),['node=node-1 · cpu=0','node=node-2 · cpu=1']);
assert.equal(rows[0].metric.instance,'10.0.0.1:9100','Presentation must preserve original labels');

const values={node:['node-1','node-2'],instance:['a','b'],namespace:['a','b'],pod:['x','y'],container:['exporter']};
assert.deepEqual(visibleFilterLabels(values,nodeExporter).map(([k])=>k),['node']);
assert.deepEqual(visibleFilterLabels(values,{job:'application'}).map(([k])=>k),['node','namespace','pod']);
assert.deepEqual(visibleFilterLabels({instance:['a','b'],namespace:['demo']},{job:'application'}).map(([k])=>k),['instance']);

assert.deepEqual(seriesLabels([{metric:{pod:'worker-a',namespace:'demo',container:'worker'}},{metric:{pod:'worker-b',namespace:'demo',container:'worker'}}],{job:'app'}),['pod=worker-a','pod=worker-b']);
assert.deepEqual(seriesLabels([{metric:{node:'node-1',cpu:'0'}}],nodeExporter),['value']);

const mapped=displayLabels({instance:'10.0.0.1:9100',pod:'exporter-1'}, {...nodeExporter,sources:[{instance:'10.0.0.1:9100',node:'node-1'}]});
assert.deepEqual(mapped,{node:'node-1'});
assert.equal(displayLabels({instance:'shared'}, {sources:[{instance:'shared',node:'a'},{instance:'shared',node:'b'}]}).instance,'shared','Ambiguous mappings must retain instance');

const duplicates=seriesLabels([{metric:{node:'node-1',pod:'exporter-a'}},{metric:{node:'node-1',pod:'exporter-b'}}],nodeExporter);
assert.equal(new Set(duplicates).size,2,'Hiding exporter labels must not merge series');

assert.deepEqual(displayLabels({namespace:'demo',pod:'api-1',container:'api',id:'/very/long/cgroup',container_id:'runtime-id'},{prefix:'container'}),{namespace:'demo',pod:'api-1',container:'api'});
assert.equal(displayLabels({id:'/sandbox/cgroup',pod:'api-1'},{prefix:'container'}).id,'/sandbox/cgroup','Keep cgroup identity without a named container');
console.log('Label presentation checks passed');
