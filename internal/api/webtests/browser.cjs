"use strict";
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const {chromium}=require("playwright");
const root=process.env.TB_BROWSER_ROOT,base=process.env.TB_BROWSER_URL;
assert(root&&base==="http://127.0.0.1:18080","isolated fixture required");
const source=path.join(root,"source"),token=fs.readFileSync(path.join(root,"token"),"utf8").trim();
async function main(){
 const browser=await chromium.launch({headless:true});
 const page=await browser.newPage({viewport:{width:1280,height:800}});
 const errors=[];
 page.on("pageerror",e=>errors.push(e.message));
 page.on("dialog",d=>d.accept());
 const text=async(id,expected)=>page.waitForFunction(({id,expected})=>document.getElementById(id)?.textContent.includes(expected),{id,expected},{timeout:60000});
 const api=async(endpoint)=>{
  const response=await page.request.get(base+endpoint,{headers:{Authorization:"Bearer "+token}});
  assert.equal(response.status(),200);
  return response.json();
 };
 const job=async kind=>page.waitForFunction(kind=>[...document.querySelectorAll("#jobs tbody tr")].some(r=>r.cells[2]?.textContent===kind&&r.cells[3]?.textContent==="succeeded"),kind,{timeout:90000});
 const tab=async name=>page.locator('nav button[data-view="'+name+'"]').click();
 try{
  await page.goto(base);
  assert.equal((await page.request.get(base+"/v1/jobs")).status(),401);
  await page.locator("#token").fill("x".repeat(32));
  await page.locator("#login-form button").click();
  await text("login-error","Invalid or expired API token");
  await page.locator("#token").fill(token);
  await page.locator("#login-form button").click();
  await text("connection","Connected");
  await text("repo-count","1");
  assert.equal(await page.evaluate(()=>localStorage.length+sessionStorage.length),0);
  assert.equal(await page.locator("#token").inputValue(),"");
  console.log("PASS browser authentication");
  await tab("jobs");
  await page.locator("#backup-repo").selectOption("demo");
  await page.locator("#backup-source").selectOption(source);
  await page.locator("#backup-submit").click();
  await job("backup");
  console.log("PASS real backup from UI");
  await tab("schedules");
  await page.locator("#schedule-id").fill("browser-daily");
  await page.locator("#schedule-repo").selectOption("demo");
  await page.locator("#schedule-source").selectOption(source);
  assert.equal(await page.locator("#schedule-enabled").isChecked(),false);
  await page.locator("#schedule-submit").click();
  await text("schedule-message","saved");
  let schedules=await api("/v1/schedules");
  assert.equal(schedules.length,1);assert.equal(schedules[0].enabled,false);
  await page.locator("#schedules button").click();
  await page.locator("#schedule-interval").fill("720");
  await page.locator("#schedule-submit").click();
  await text("schedule-message","saved");
  schedules=await api("/v1/schedules");
  assert.equal(schedules[0].interval_ms,43200000);
  assert.equal(schedules[0].enabled,false);
  console.log("PASS schedule creation and editing");
  await tab("restore");
  await page.locator("#restore-repo").selectOption("demo");
  await text("catalog-message","No saved inventory");
  await page.locator("#catalog-refresh").click();
  await text("catalog-message","Last successful inventory");
  const catalog=await api("/v1/repositories/demo/snapshots");
  assert.equal(catalog.entries.length,1);
  await page.locator("#restore-snapshot").selectOption(catalog.entries[0].id);
  await page.locator("#restore-folder").fill("recovered");
  await page.locator("#restore-submit").click();
  await job("restore");
  assert.equal((await api("/v1/jobs")).find(j=>j.spec.kind==="restore").result_code,"restore_verified");
  assert.deepEqual(fs.readFileSync(path.join(root,"restore","recovered",source.slice(1),"note.txt")),fs.readFileSync(path.join(source,"note.txt")));
  const before=(await api("/v1/jobs")).length;
  await page.locator("#restore-submit").click();
  await text("restore-message","HTTP 400");
  assert.equal((await api("/v1/jobs")).length,before);
  console.log("PASS real catalog, byte-identical restore and existing-target rejection");
  await tab("jobs");
  await page.route("**/v1/jobs",r=>r.fulfill({status:503,contentType:"application/json",body:'{"error":"fixture"}'}));
  await page.locator("#refresh").click();
  await text("last-refresh","Stale");
  assert.equal(await page.locator("#backup-submit").isDisabled(),true);
  await page.unroute("**/v1/jobs");
  await page.locator("#refresh").click();
  await text("connection","Connected");
  const coverageFixture={version:"TrueNAS-25.10.6",supported:true,pools:[],coverage:[
   {dataset:"sample/parent",repository:"demo",status:"selected",latest_state:"failed",latest_result:"restic_failed",last_success_at_ms:1700000000000,last_snapshot:"a".repeat(64),evidence:"restore_verified",verified_restore_at_ms:1700000000001},
   {dataset:"sample/parent/child",status:"not_selected",evidence:"no_snapshot"},
   {dataset:"sample/vanished",repository:"demo",status:"selected",last_snapshot:"b".repeat(64),evidence:"missing_from_catalog",catalog_at_ms:1700000000002},
   {dataset:"sample/missing",repository:"other",status:"selected_unavailable"}
  ]};
  await page.route("**/v1/truenas",r=>r.fulfill({json:coverageFixture}));
  await page.route("**/v1/truenas/pending",r=>r.fulfill({json:[]}));
  await tab("storage");
  await page.locator("#nas-refresh").click();
  await text("nas-datasets","sample/parent/child");
  const coverageRow=dataset=>page.locator("#nas-datasets tbody tr").filter({has:page.getByRole("cell",{name:dataset,exact:true})});
  assert.match(await coverageRow("sample/parent").textContent(),/failed.*aaaaaaaaaaaa/);
  assert.match(await coverageRow("sample/parent").textContent(),/Restore verified/);
  assert.match(await coverageRow("sample/vanished").textContent(),/Missing from newer catalog/);
  assert.match(await coverageRow("sample/parent/child").textContent(),/Not included.*No recorded snapshot/);
  assert.match(await coverageRow("sample/missing").textContent(),/unavailable.*No confirmed snapshot ID/);
  await page.locator("#nas-search").fill("vanished");
  assert.equal(await page.locator("#nas-datasets tbody tr").count(),1);
  assert.match(await coverageRow("sample/vanished").textContent(),/Missing from newer catalog/);
  await page.locator("#nas-search").clear();
  await page.locator("#nas-attention").check();
  assert.match(await coverageRow("sample/parent").textContent(),/failed/);
  await page.unroute("**/v1/truenas");
  await page.unroute("**/v1/truenas/pending");
  await page.locator("#nas-refresh").click();
  await text("nas-status","TrueNAS mode is not configured");
  assert.equal(await page.locator("#nas-datasets").textContent(),"");
  console.log("PASS backup coverage display with synthetic NAS inventory and stale state clearing");
  await tab("emergency");
  await page.locator("#emergency-refresh").click();
  await text("emergency-status","Emergency mode is not enabled");
  let rescueRequest=null;
  await page.route("**/v1/truenas/emergency",r=>{
   if(r.request().method()==="POST"){
    rescueRequest=r.request().postDataJSON();return r.fulfill({status:202,json:[{id:101},{id:102}]});
   }
   return r.fulfill({json:[
    {repository:"demo",dataset:"tank/docs",available:true,pool_status:"DEGRADED",used_bytes:1024},
    {repository:"demo",dataset:"tank/photos",available:true,pool_status:"DEGRADED",used_bytes:2048},
    {repository:"demo",dataset:"tank/locked",available:false,reason:"emergency_dataset_unavailable"}
   ]});
  });
  await page.locator("#emergency-refresh").click();
  await text("emergency-status","Emergency mode enabled");
  await page.route("**/v1/truenas/emergency/capacity?repository=demo",r=>r.fulfill({json:{free_bytes:2147483648}}));
  await page.locator("#emergency-capacity-check").click();
  await text("emergency-capacity","2.00 GiB free");
  await page.unroute("**/v1/truenas/emergency/capacity?repository=demo");
  const checkboxes=page.locator("#emergency-datasets input");
  assert.equal(await checkboxes.nth(2).isDisabled(),true);
  await checkboxes.nth(1).check();await checkboxes.nth(0).check();
  await text("emergency-order","tank/photos → tank/docs");
  assert.equal(await page.locator("#emergency-submit").isDisabled(),true);
  await page.locator("#emergency-confirm").check();
  await page.locator("#emergency-submit").click();
  await text("emergency-message","Rescue queued: #101, #102");
  assert.deepEqual(rescueRequest,{repository:"demo",datasets:["tank/photos","tank/docs"],confirmed:true});
  await page.unroute("**/v1/truenas/emergency");
  console.log("PASS emergency UI explicit priority and confirmation (synthetic endpoint)");
  await tab("setup");
  await text("enroll-status","QR enrollment is disabled");
  await page.setViewportSize({width:390,height:844});
  await tab("overview");
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),true);
  await page.locator("#logout").click();
  assert.equal(await page.locator("#app").isVisible(),false);
  assert.equal(await page.locator("#login").isVisible(),true);
  assert.equal(await page.locator("#jobs").textContent(),"");
  assert.equal(await page.locator("#catalog-rows").textContent(),"");
  assert.deepEqual(errors,[]);
  console.log("PASS stale-state guard, disabled enrollment, mobile layout and lock");
 }finally{await browser.close();}
}
main().catch(e=>{console.error(e.message);process.exitCode=1;});
