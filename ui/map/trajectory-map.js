import { createTrajectory3DLayer } from './trajectory3d.js';

const empty = () => ({ type: 'FeatureCollection', features: [] });
const palette = { '--trajectory-shadow':'#071426', '--marker':'#22c55e', '--surface':'#ffffff' };

// Trajectories use {stages:[{stage,trajectory:[
// {lat,lng,altitude_m,time_s?}]}]}. Missing positions and telemetry gaps split
// tracks; no position or path is interpolated across them.
export function splitTrajectories(trajectories, maxGap = 30) {
  return trajectories.map(trajectory => ({ ...trajectory, stages: (trajectory.stages || []).flatMap(stage => {
    const chunks = []; let chunk = [];
    const flush = () => { if (chunk.length > 1) chunks.push({ ...stage, trajectory: chunk }); chunk = []; };
    for (const point of stage.trajectory || []) {
      if (![point.lat,point.lng,point.altitude_m].every(value => typeof value === 'number' && Number.isFinite(value)) || Math.abs(point.lat)>90 || Math.abs(point.lng)>180) { flush(); continue; }
      const previous = chunk.at(-1);
      if (previous && (Math.abs(point.lng-previous.lng)>180 || (Number.isFinite(point.time_s) && Number.isFinite(previous.time_s) && point.time_s-previous.time_s>maxGap))) flush();
      chunk.push(point);
    }
    flush(); return chunks;
  }) }));
}
export function trajectoryLineFeatures(trajectories) {
  return { type:'FeatureCollection', features: trajectories.flatMap((trajectory,index) => (trajectory.stages || []).map(stage => ({
    type:'Feature', properties:{stage:stage.stage,color:stage.color||'#0e9384',opacity:1,trajectoryIndex:index},
    geometry:{type:'LineString',coordinates:stage.trajectory.map(p=>[p.lng,p.lat,p.altitude_m])},
  }))) };
}

export function createTrajectoryMap({ container, prefix = 'trajectory', center = [24.9,58.9], zoom = 5, perspective = true, color = key => palette[key] } = {}) {
  const paintColor = key => color(key) || palette[key];
  const map = new maplibregl.Map({ container, center, zoom, pitch:perspective?60:0, bearing:perspective?-20:0,
    minZoom:2,maxZoom:16,attributionControl:false,
    // Identify the embedding site without disclosing paths or query strings.
    // Set this on tile requests too, including requests made by map workers.
    transformRequest:url=>({url,...(url.startsWith('https://tile.openstreetmap.org/')?{referrerPolicy:'strict-origin'}:{})}),
    style:{version:8,sources:{osm:{type:'raster',tiles:['https://tile.openstreetmap.org/{z}/{x}/{y}.png'],tileSize:256,attribution:'&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors'}},layers:[{id:'osm',type:'raster',source:'osm'}]},
  });
  map.addControl(new maplibregl.NavigationControl({showCompass:true}),'bottom-right');
  map.addControl(new maplibregl.AttributionControl({compact:true}),'bottom-right');
  map.addControl(new maplibregl.ScaleControl({maxWidth:120,unit:'metric'}),'bottom-right');
  const source = `${prefix}-lines`, markerSource = `${prefix}-points`;
  const altitude = createTrajectory3DLayer({id:`${prefix}-altitude-3d`});
  altitude.setVisible(perspective);
  let ready = false, lines = empty(), markers = empty(), trajectories = [], pendingFit = false;
  function update() {
    if (!ready) return;
    map.getSource(source).setData(lines);
    map.getSource(markerSource).setData(markers);
    altitude.setTrajectories(trajectories);
  }
  map.on('load', () => {
    map.addSource(source,{type:'geojson',data:lines,lineMetrics:true});
    map.addSource(markerSource,{type:'geojson',data:markers});
    map.addLayer({id:`${prefix}-shadow`,type:'line',source,paint:{'line-color':paintColor('--trajectory-shadow'),'line-width':7,'line-blur':.5,'line-opacity':['coalesce',['get','opacity'],1]}});
    map.addLayer({id:`${prefix}-labels`,type:'line',source,paint:{'line-color':['get','color'],'line-width':4,'line-opacity':['coalesce',['get','opacity'],1]}});
    map.addLayer({id:source,type:'line',source,paint:{'line-color':'rgba(0,0,0,.01)','line-width':12}});
    map.addLayer({id:markerSource,type:'circle',source:markerSource,paint:{'circle-radius':7,'circle-color':paintColor('--marker'),'circle-stroke-color':paintColor('--surface'),'circle-stroke-width':2}});
    map.addLayer(altitude); ready = true; update(); if (pendingFit) fit();
  });
  function fit() {
    if (!ready) {pendingFit=true;return;}
    pendingFit=false;
    const coordinates = trajectories.flatMap(f=>(f.stages||[]).flatMap(s=>s.trajectory.map(p=>[p.lng,p.lat])));
    coordinates.push(...markers.features.filter(feature=>feature.geometry?.type==='Point').map(feature=>feature.geometry.coordinates.slice(0,2)));
    if (!coordinates.length) return;
    const bounds = new maplibregl.LngLatBounds(); coordinates.forEach(p=>bounds.extend(p));
    map.fitBounds(bounds,{padding:50,maxZoom:perspective?8:12,pitch:perspective?60:0,bearing:perspective?-20:0,duration:500});
  }
  return {
    map,
    setTrajectories(value,{lines:customLines,markers:customMarkers,fit:fitView=false}={}) {
      trajectories=splitTrajectories(value); lines=customLines||trajectoryLineFeatures(trajectories); markers=customMarkers||empty(); update(); if(fitView)fit();
    },
    setPerspective(value,{animate=true}={}) {perspective=Boolean(value);altitude.setVisible(perspective);if(animate)map.easeTo({pitch:perspective?60:0,bearing:perspective?-20:0,duration:500});},
    setMarkers(value) {markers=value; if(ready)map.getSource(markerSource).setData(markers);},
    resize() {map.resize();},
    destroy() {map.remove();},
  };
}

let libraryPromise;
export function loadMapLibrary({url='/assets/vendor/maplibre-gl.js'}={}) {
  if (globalThis.maplibregl) return Promise.resolve();
  if (!libraryPromise) libraryPromise = new Promise((resolve,reject) => {
    const script = document.createElement('script'); script.src=url;
    script.onload=resolve;script.onerror=()=>{libraryPromise=null;script.remove();reject(new Error('Could not load map renderer.'));};
    document.head.append(script);
  });
  return libraryPromise;
}
