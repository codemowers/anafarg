import {createTrajectoryMap,loadMapLibrary} from './map/trajectory-map.js';

// Adapter only: navigation, altitude projection and track rendering remain in
// the shared planner component. Frames supply generic labeled entity tracks.
export class GeoView {
 constructor(host,{onMark=()=>{},formatTime=t=>new Date(t).toISOString()}={}){
  this.host=host;this.onMark=onMark;this.formatTime=formatTime;
  this.root=document.createElement('section');this.root.className='anafarg-geo';
  this.root.style.cssText='position:relative;width:100%;height:100%;min-height:240px;background:#eef2f6';
  this.canvas=document.createElement('div');this.canvas.style.cssText='position:absolute;inset:0';
  this.controls=document.createElement('div');this.controls.style.cssText='position:absolute;left:8px;top:8px;z-index:2;display:flex;gap:4px;align-items:center;padding:5px;background:var(--panel,#fff);border-radius:5px;max-width:85%';
  const button=(name,action)=>{const b=document.createElement('button');b.type='button';b.textContent=name;b.addEventListener('click',action);this.controls.append(b);return b};
  this.flat=button('2D',()=>this.perspective(false));this.elevated=button('3D',()=>this.perspective(true));button('Fit',()=>this.refresh(true));
  this.note=document.createElement('span');this.note.style.cssText='font-size:12px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap';this.controls.append(this.note);
  this.legend=document.createElement('div');this.legend.style.cssText='position:absolute;left:8px;bottom:8px;z-index:2;display:flex;flex-wrap:wrap;gap:8px;padding:5px;background:var(--panel,#fff);border-radius:5px;font-size:12px;max-width:70%';
  this.root.append(this.canvas,this.controls,this.legend);host.append(this.root);
  for(const type of ['pointerdown','mousedown','touchstart','click'])this.root.addEventListener(type,e=>e.stopPropagation());
  this.ready=this.initialize();
 }
 async initialize(){
  if(!document.querySelector('link[data-anafarg-map]')){const link=document.createElement('link');link.rel='stylesheet';link.href='/static/map/maplibre-gl.css';link.dataset.anafargMap='true';document.head.append(link)}
  await loadMapLibrary({url:'/static/map/maplibre-gl.js'});
  if(this.destroyed)return;
  this.map=createTrajectoryMap({container:this.canvas,prefix:'anafarg-geo',perspective:false});
  this.map.map.on('click',e=>{
   let closest=null,distance=30;
   for(const track of this.data?.tracks||[])for(const p of track.points){const q=this.map.map.project([p.lng,p.lat]);const d=Math.hypot(q.x-e.point.x,q.y-e.point.y);if(d<distance){closest=p;distance=d}}
   if(closest){this.onMark(closest.t);this.note.textContent=this.formatTime(closest.t)}
  });
  this.refresh(true);
 }
 setData(data){const changed=this.data?.tracks?.map(t=>JSON.stringify(t.labels)).join()!==data.tracks.map(t=>JSON.stringify(t.labels)).join();this.data=data;this.ready.then(()=>this.refresh(changed)).catch(e=>{this.note.textContent=e.message})}
 perspective(value){this.mode=Boolean(value&&this.data?.hasAltitude);this.flat.setAttribute('aria-pressed',String(!this.mode));this.elevated.setAttribute('aria-pressed',String(this.mode));this.elevated.disabled=!this.data?.hasAltitude;this.map?.setPerspective(this.mode);this.refresh(false)}
 refresh(fit=false){
  if(!this.map||!this.data)return;
  if(this.mode==null)this.mode=this.data.perspective;
  this.elevated.disabled=!this.data.hasAltitude;
  this.flat.setAttribute('aria-pressed',String(!this.mode));this.elevated.setAttribute('aria-pressed',String(this.mode));
  const trajectories=this.data.tracks.map(track=>{
   const chunks=[];let points=[];
   const flush=()=>{if(points.length)chunks.push({stage:track.labels[this.data.colorBy]||'unknown',color:track.color,trajectory:points});points=[]};
   for(const p of track.points){if(p.break)flush();if(this.mode&&!Number.isFinite(p.altitude_m)){flush();continue};points.push({...p,altitude_m:p.altitude_m??0,time_s:p.t/1000})}flush();return {stages:chunks};
  });
  this.map.setPerspective(this.mode,{animate:false});this.map.setTrajectories(trajectories,{fit});this.map.resize();
  this.legend.replaceChildren();const seen=new Set();for(const track of this.data.tracks){const value=track.labels[this.data.colorBy]||track.name;if(seen.has(value))continue;seen.add(value);const item=document.createElement('span');item.textContent=value;item.title=track.name;item.style.cssText='border-left:4px solid '+track.color+';padding-left:4px';this.legend.append(item);if(seen.size>=20)break}
  this.note.textContent=this.data.tracks.length?`${this.data.tracks.length} labeled tracks · click a position to mark its time`:'No paired positions for this interval';
  this.setMarkers(this.markers||[]);
 }
 setMarkers(markers){
  this.markers=markers;
  if(!this.map||!this.data)return;
  const features=[];
  for(const marker of markers){const stamp=typeof marker==='number'?marker:marker.time??marker.t;
   for(const track of this.data.tracks){let p=null;for(const point of track.points)if(!p||Math.abs(point.t-stamp)<Math.abs(p.t-stamp))p=point;if(p&&Math.abs(p.t-stamp)<=this.data.maxGapMs)features.push({type:'Feature',properties:{kind:'cursor'},geometry:{type:'Point',coordinates:[p.lng,p.lat]}})}
  }
  this.map.setMarkers({type:'FeatureCollection',features});
 }
 destroy(){this.destroyed=true;this.map?.destroy();this.root.remove()}
}
