const {test}=require("node:test");
const assert=require("node:assert/strict");
const {BackupRateTracker}=require("../web/progress.js");
const j=(done,total,state="running")=>({id:1,state,spec:{kind:"backup"},progress:{bytes_done:done,total_bytes:total}});
test("rate is processed bytes per second and ETA uses remaining source bytes",()=>{
 const t=new BackupRateTracker();t.update([j(0,1000)],1000);assert.deepEqual(t.metrics(j(0,1000)),{rate:null,eta:null});
 t.update([j(250,1000)],6000);assert.deepEqual(t.metrics(j(250,1000)),{rate:50,eta:15});
 t.update([j(250,1000)],11000);assert.deepEqual(t.metrics(j(250,1000)),{rate:0,eta:null});
 t.update([j(400,0)],16000);assert.deepEqual(t.metrics(j(400,0)),{rate:30,eta:null});
 t.update([j(1,1000)],21000);assert.deepEqual(t.metrics(j(1,1000)),{rate:null,eta:null});
 t.update([j(10,1000)],50000);assert.deepEqual(t.metrics(j(10,1000)),{rate:null,eta:null});
 t.update([j(1000,1000,"succeeded")],55000);assert.deepEqual(t.metrics(j(1000,1000,"succeeded")),{rate:null,eta:null});
 t.clear();assert.deepEqual(t.metrics(j(10,1000)),{rate:null,eta:null});
});
