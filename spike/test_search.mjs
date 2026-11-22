import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
const html=readFileSync(new URL('./index.html',import.meta.url),'utf8');
const source=html.slice(html.indexOf('function combineSearchScores('),html.indexOf('function matchesType('));
const {fuzzyScore,metricSearchScore}=new Function(source+'return {fuzzyScore,metricSearchScore}')();
assert.ok(Number.isFinite(fuzzyScore('node_cpu_seconds_total','ndcp')));
assert.ok(Number.isFinite(fuzzyScore('process_resident_memory_bytes','prcmem')));
assert.equal(fuzzyScore('node_cpu_seconds_total','zzzz'),Infinity);
assert.ok(fuzzyScore('node_cpu_seconds_total','node_cpu')<fuzzyScore('node_cpu_seconds_total','ndcp'));
assert.ok(Number.isFinite(fuzzyScore('container_cpu_usage_seconds_total kubelet','cpu kube')));
assert.equal((html.match(/<input /g)||[]).length,1,'Use one search input');
assert.ok(html.includes('id="typeFilters"')&&html.includes('id="familyFilters"'));

const names=['node_cgroup_processes','node_cpu_seconds_total','cpu','xcpu','cpu_seconds','node_cpu'];
assert.deepEqual(names.sort((a,b)=>fuzzyScore(a,'cpu')-fuzzyScore(b,'cpu')),['cpu','cpu_seconds','xcpu','node_cpu','node_cpu_seconds_total','node_cgroup_processes']);
assert.ok(fuzzyScore('n_x_o_x_d_x_e node','nde')>fuzzyScore('node','nde'),'Tighter subsequences rank first');
assert.ok(fuzzyScore('n_______d_______e nde','nde')<fuzzyScore('n_d_e','nde'),'Contiguous matches beat scattered matches');
const metric=(name,title='',job='')=>({name,title,job});
assert.ok(metricSearchScore(metric('cpu'), 'cpu')<metricSearchScore(metric('other','cpu'),'cpu'),'Metric names win equal-quality metadata matches');
assert.ok(metricSearchScore(metric('cpu_seconds'), 'cpu')<metricSearchScore(metric('c_p_u'), 'cpu'));
assert.ok(Number.isFinite(metricSearchScore(metric('node_cpu_seconds_total','','kubelet'),'cpu kube')));
assert.equal(metricSearchScore(metric('abc','','def'),'adf'),Infinity,'Subsequences cannot cross fields');
console.log('Global fuzzy search ranking and filter checks passed');

const applySource=html.slice(html.indexOf('function applySearchFilters('),html.indexOf('function renderProviders('));
const events=[];
new Function('focusedMetric','shown','renderFilterChips','renderSearchResults','renderProviders',applySource+';applySearchFilters()')(null,24,()=>events.push('chips'),()=>events.push('global'),()=>events.push('providers'));
assert.deepEqual(events,['chips','global','providers'],'Filter changes must leave the current provider and search globally');
assert.ok(html.includes('id="allProviders"'));
