"use strict";
// Source processing rate, not network throughput. No file names or credentials.
class BackupRateTracker {
 constructor(){this.samples=new Map();}
 clear(){this.samples.clear();}
 update(jobs,now){
  const next=new Map();
  for(const j of jobs){
   if(j.state!=="running"||j.spec.kind!=="backup")continue;
   const done=j.progress?.bytes_done,total=j.progress?.total_bytes;
   if(!Number.isFinite(done)||done<0||!Number.isFinite(total)||total<0)continue;
   const prev=this.samples.get(j.id);
   let rate=null;
   if(prev&&now>prev.now&&now-prev.now<=20000&&done>=prev.done){
    rate=(done-prev.done)*1000/(now-prev.now);
   }
   next.set(j.id,{done,total,now,rate});
  }
  this.samples=next;
 }
 metrics(j){
  const v=this.samples.get(j.id);
  if(j.state!=="running"||!v)return {rate:null,eta:null};
  return {rate:v.rate,eta:v.rate>0&&v.total>v.done?(v.total-v.done)/v.rate:null};
 }
}
if(typeof module!=="undefined")module.exports={BackupRateTracker};
