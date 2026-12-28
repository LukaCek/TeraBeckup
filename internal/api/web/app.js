"use strict";
const $=id=>document.getElementById(id);
let token="",generation=0,refreshing=false,timer=null,localMode=false;
const rateTracker=new BackupRateTracker();
let nasCoverage=null;
let emergencyRows=[],emergencyOrder=[],emergencyFresh=false,emergencyBusy=false;
const stateNames=new Set(["succeeded","failed","interrupted","running","queued","canceled","online","degraded","blocked","allowed"]);
function put(id,value){$(id).textContent=String(value);}
function status(value){const s=document.createElement("span");s.textContent=String(value);s.className="state";const k=String(value).toLowerCase();if(stateNames.has(k))s.classList.add(k);return s;}
function date(value){return Number.isFinite(value)&&value>0?new Date(value).toLocaleString():"—";}
function bytes(value){if(!Number.isFinite(value)||value<0)return "—";const units=["B","KiB","MiB","GiB","TiB"];let n=value,i=0;while(n>=1024&&i<units.length-1){n/=1024;i++;}return n.toFixed(i?1:0)+" "+units[i];}
function table(id,headers,rows,empty){
 const target=$(id);target.replaceChildren();
 if(!rows.length){const p=document.createElement("p");p.className="muted";p.textContent=empty;target.append(p);return;}
 const wrap=document.createElement("div");wrap.className="table-wrap";
 const t=document.createElement("table"),head=t.createTHead(),hr=head.insertRow();
 for(const h of headers){const th=document.createElement("th");th.scope="col";th.textContent=h;hr.append(th);}
 const body=t.createTBody();
 for(const row of rows){const tr=body.insertRow();for(const v of row){const cell=tr.insertCell();if(v instanceof Node)cell.append(v);else cell.textContent=String(v??"—");}}
 wrap.append(t);target.append(wrap);
}
async function request(path,secret=token,method="GET",body){
 const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),25000);
 try{
  const res=await fetch(path,{method,headers:{...(localMode?{}:{Authorization:"Bearer "+secret}),...(body===undefined?{}:{"Content-Type":"application/json"})},body:body===undefined?undefined:JSON.stringify(body),cache:"no-store",credentials:(localMode||path==="/v1/session")?"same-origin":"omit",redirect:"error",signal:controller.signal});
  if(!res.ok){const e=new Error(res.status===401?"Invalid or expired API token.":"Request failed (HTTP "+res.status+").");e.status=res.status;throw e;}
  return await res.json();
 }finally{clearTimeout(timeout);}
}
function duration(seconds){if(!Number.isFinite(seconds)||seconds<0)return "—";const s=Math.ceil(seconds);return s>=3600?Math.floor(s/3600)+"h "+Math.floor(s%3600/60)+"m":s>=60?Math.floor(s/60)+"m "+s%60+"s":s+"s";}
function progress(j){
 const div=document.createElement("div");
 if(j.spec.kind!=="backup"){div.textContent=j.state==="running"?"Working…":j.state;return div;}
 const p=j.progress||{},fraction=Math.max(0,Math.min(1,Number(p.fraction)||0));
 const known=Number.isFinite(p.total_bytes)&&p.total_bytes>0;
 const completed=j.state==="succeeded";
 div.textContent=(completed?"100%":known?Math.round(fraction*100)+"%":"Waiting for estimate")+" · "+bytes(p.bytes_done)+" / "+(known?bytes(p.total_bytes):"—");
 const bar=document.createElement("progress");bar.max=1;if(known||completed)bar.value=completed?1:fraction;bar.setAttribute("aria-label","Backup progress");div.append(bar);
 const m=rateTracker.metrics(j);
 const details=document.createElement("small");details.className="progress-details";
 details.textContent=(j.state==="running"?(m.rate===null?"Processing rate —":bytes(m.rate)+"/s processed")+" · ETA "+(m.eta===null?"—":duration(m.eta)):"")+((j.started_at_ms||j.finished_at_ms)?" · Elapsed "+duration(Math.max(0,((j.finished_at_ms||Date.now())-j.started_at_ms)/1000)):"");
 div.append(details);return div;
}
function renderJobs(id,jobs){
 table(id,["ID","Repository","Operation","State","Progress","Created","Result","Action"],jobs.map(j=>[j.id,j.spec.repository,j.spec.emergency_pool_guid?"Emergency · "+j.spec.source:j.spec.kind,status(j.state),progress(j),date(j.created_at_ms),[j.result_code,j.partial_snapshot_id?"Partial: "+j.partial_snapshot_id:"",j.read_errors?"Reported errors: "+j.read_errors:"",j.read_error_examples?.length?"Examples: "+j.read_error_examples.join(", "):"",j.spec.emergency_pool_guid&&j.snapshot_id?"Live snapshot: "+j.snapshot_id:""].filter(Boolean).join(" · ")||"—",cancelButton(j)]),"No jobs to display.");
}
function lock(message=""){
 resetEmergency();nasCoverage=null;$("nas-search").value="";$("nas-attention").checked=false;
 generation++;token="";refreshing=false;rateTracker.clear();put("last-refresh","Not connected.");clearControls();clearRestore();clearInterval(enrollTimer);enrollTimer=null;clearQR();put("enroll-status","Not checked.");$("enroll-start").disabled=true;$("enroll-cancel").disabled=true;clearInterval(timer);timer=null;
 $("app").hidden=true;$("login").hidden=false;$("logout").hidden=true;$("token").value="";
 put("connection","Disconnected");put("login-error",message);put("notice","");
 for(const id of ["active-jobs","jobs","repositories","blocks","schedules","nas-pools","nas-datasets","nas-pending"])$(id).replaceChildren();
 for(const id of ["repo-count","running-count","queued-count","block-count"])put(id,"—");
 put("last-backup","No data loaded.");put("nas-status","Not loaded.");
}
async function refresh(){
 if(!token||refreshing)return;const seq=generation;refreshing=true;
 try{
  const [repos,jobs,schedules,blocks]=await Promise.all(["repositories","jobs","schedules","blocks"].map(x=>request("/v1/"+x)));
  if(seq!==generation)return;
  rateTracker.update(jobs,Date.now());
  put("last-refresh","Updated "+new Date().toLocaleTimeString());
  renderControls(repos,schedules,blocks);
  updateRestoreRepos();
  watchCatalogJob(jobs);
  put("repo-count",repos.length);put("running-count",jobs.filter(j=>j.state==="running").length);put("queued-count",jobs.filter(j=>j.state==="queued").length);put("block-count",blocks.length);
  const last=jobs.find(j=>j.spec.kind==="backup"&&!j.spec.emergency_pool_guid&&j.state==="succeeded");put("last-backup",last?last.spec.repository+" · "+date(last.finished_at_ms):"No successful backup in recent history.");
  renderJobs("active-jobs",jobs.filter(j=>["running","queued"].includes(j.state)));renderJobs("jobs",jobs);
  table("repositories",["ID","Backend","Approved source roots","Restore root"],repos.map(r=>[r.id,r.backend,r.restore_only?"Restore only":r.source_roots.join(", "),r.restore_root]),"No configured repositories.");
  table("blocks",["Repository","Job","Reason","Since"],blocks.map(b=>[b.repository,b.job_id,b.reason,date(b.since_ms)]),"No repository recovery blocks.");
  table("schedules",["Schedule","Repository","Source","Interval","Next due","Status","Action"],schedules.map(s=>[s.id,s.repository,s.source,(s.interval_ms/60000)+" min",date(s.next_due_ms),s.enabled?"Enabled":"Disabled",editButton(s)]),"No configured schedules.");
  put("connection","Connected");put("notice","");
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else{rateTracker.clear();put("last-refresh","Stale — refresh failed");controlsFresh=false;updateActions();put("connection","Connection issue");put("notice","Refresh failed. Displayed information may be stale. "+e.message);}}}
 finally{if(seq===generation)refreshing=false;}
}
function renderCoverage(){
 if(nasCoverage===null)return;
 const query=$("nas-search").value.trim().toLowerCase();
 const needsAttention=$("nas-attention").checked;
 const visible=nasCoverage.filter(d=>d.dataset.toLowerCase().includes(query)&&
  (!needsAttention||(d.status!=="not_eligible"&&(d.status!=="selected"||d.evidence!=="restore_verified"||["failed","interrupted","canceled"].includes(d.latest_state)))));
  const coverageLabels={selected:"Included",selected_blocked:"Included · pool blocked",selected_unavailable:"Included · unavailable",not_selected:"Not included",not_eligible:"Not eligible"};
  const evidenceLabels={no_snapshot:"No recorded snapshot",recorded_only:"Recorded only · not checked",listed_in_catalog:"Seen in catalog · restore not checked",restore_verified:"Restore verified",missing_from_catalog:"Missing from newer catalog"};
  table("nas-datasets",["Dataset","Selection","Repository","Last attempt","Last recorded snapshot","Snapshot evidence"],visible.map(d=>[
   d.dataset,coverageLabels[d.status]||"Unknown",d.repository||"—",
   d.latest_state?[d.latest_state,d.latest_result].filter(Boolean).join(" · "):(d.repository?"No recorded attempt":"—"),
   d.last_snapshot?date(d.last_success_at_ms)+" · "+d.last_snapshot.slice(0,12):(d.repository?"No confirmed snapshot ID":"—"),
   [evidenceLabels[d.evidence]||"Unknown",d.catalog_at_ms?"Catalog "+date(d.catalog_at_ms):"",d.verified_restore_at_ms?"Restore "+date(d.verified_restore_at_ms):""].filter(Boolean).join(" · ")
  ]),nasCoverage.length?"No datasets match the filters.":"No datasets reported.");
}
async function inspectNAS(){
 if(!token)return;const seq=generation;$("nas-refresh").disabled=true;
 put("nas-status","Reading storage metadata…");
 try{
  const [r,pending]=await Promise.all([request("/v1/truenas"),request("/v1/truenas/pending")]);if(seq!==generation)return;
  put("nas-status",r.version+(r.supported?" · Supported target":" · Unsupported version"));
  table("nas-pools",["Pool","State","Free","Gate","Reason"],r.pools.map(p=>[p.name,status(p.status),bytes(p.free),status(p.health.allowed?"allowed":"blocked"),p.health.reason]),"No pools.");
  nasCoverage=r.coverage;renderCoverage();
  table("nas-pending",["Pending repository","Dataset","Snapshot"],pending.map(i=>[i.repository,i.dataset,i.name]),"No pending snapshot intents.");
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else{nasCoverage=null;for(const id of ["nas-pools","nas-datasets","nas-pending"])$(id).replaceChildren();put("nas-status",e.status===404?"TrueNAS mode is not configured.":"Storage information unavailable. "+e.message);}}}
 finally{$("nas-refresh").disabled=false;}
}
async function showDashboard(secret,seq){
 if(seq!==generation)return;
 token=secret;$("token").value="";$("login").hidden=true;$("app").hidden=false;$("logout").hidden=false;
 await refresh();
 if(token&&seq===generation){
  timer=setInterval(refresh,5000);
  if(approved.length===1&&approved[0].restore_only){
   document.querySelector('[data-view="restore"]').click();
   $("restore-repo").value=approved[0].id;
   await loadCatalog();
   if(seq===generation&&token&&(!catalog||!catalog.entries.length))$("catalog-refresh").click();
  }
 }
}
$("login-form").addEventListener("submit",async e=>{
 e.preventDefault();const secret=$("token").value;const seq=++generation;
 const button=e.currentTarget.querySelector("button");button.disabled=true;put("login-error","");
 try{
  if(localMode){
   await request("/v1/session/login","","POST",{username:$("account-name").value,password:secret});
   await showDashboard("session",seq);
  }else{
   await request("/v1/health",secret.trim());await showDashboard(secret.trim(),seq);
  }
 }catch(err){if(seq===generation)lock(localMode?"Sign in failed. Check your username and password.":err.message);}
 finally{button.disabled=false;}
});
$("logout").addEventListener("click",async()=>{
 if(localMode){try{await request("/v1/session/logout","","POST");}catch{put("notice","Sign out failed. Try again.");return;}}
 lock();
});
$("refresh").addEventListener("click",refresh);
$("nas-refresh").addEventListener("click",inspectNAS);
$("nas-search").addEventListener("input",renderCoverage);
$("nas-attention").addEventListener("change",renderCoverage);
for(const button of document.querySelectorAll("nav button"))button.addEventListener("click",()=>{
 for(const b of document.querySelectorAll("nav button")){b.removeAttribute("aria-current");$("view-"+b.dataset.view).hidden=true;}
 button.setAttribute("aria-current","page");$("view-"+button.dataset.view).hidden=false;
});

let enrollTimer=null,enrollBusy=false;
function clearQR(){const img=$("enroll-qr");img.hidden=true;img.removeAttribute("src");}
async function enrollment(action=""){
 if(!token||enrollBusy)return;
 const seq=generation;enrollBusy=true;
 try{
  const result=await request("/v1/enrollment"+(action?"/"+action:""),token,action?"POST":"GET");
  if(seq!==generation)return;
  const active=["starting","scan","verifying","canceling"].includes(result.state);
  $("enroll-start").disabled=active||result.state==="staged";$("enroll-cancel").disabled=!active;
  put("enroll-status",result.state==="staged"?"Login verified and staged. Existing account unchanged.":result.state==="scan"?"Scan and confirm in your TeraBox app.":result.state);
  if(result.state==="scan"&&/^[A-Za-z0-9+/=]+$/.test(result.qr_png||"")&&result.qr_png.length<350000){
   const img=$("enroll-qr");img.src="data:image/png;base64,"+result.qr_png;img.hidden=false;
  }else clearQR();
  clearInterval(enrollTimer);enrollTimer=active?setInterval(()=>enrollment(),2500):null;
 }catch(e){if(seq===generation){clearQR();clearInterval(enrollTimer);enrollTimer=null;$("enroll-start").disabled=true;$("enroll-cancel").disabled=true;if(e.status===401)lock(e.message);else put("enroll-status",e.status===404?"QR enrollment is disabled in service configuration.":e.message);}}
 finally{enrollBusy=false;}
}
$("enroll-start").addEventListener("click",()=>enrollment("start"));
$("enroll-cancel").addEventListener("click",()=>enrollment("cancel"));
$("enroll-refresh").addEventListener("click",()=>enrollment());
document.querySelector('[data-view="setup"]').addEventListener("click",()=>enrollment());

let approved=[],knownSchedules=[],blockedRepos=new Set(),editing="",writing=false,controlsFresh=false;
function localInput(ms){
 const d=new Date(ms),pad=n=>String(n).padStart(2,"0");
 return d.getFullYear()+"-"+pad(d.getMonth()+1)+"-"+pad(d.getDate())+"T"+pad(d.getHours())+":"+pad(d.getMinutes());
}
function options(id,values,preferred){
 const el=$(id),old=preferred??el.value;
 const current=Array.from(el.options,o=>o.value);
 if(current.length===values.length+1&&current[0]===""&&values.every((v,i)=>current[i+1]===v)){el.value=values.includes(old)?old:"";return;}
 el.replaceChildren();
 const placeholder=document.createElement("option");placeholder.value="";placeholder.textContent="Select…";el.append(placeholder);
 for(const value of values){const o=document.createElement("option");o.value=value;o.textContent=value;el.append(o);}
 el.value=values.includes(old)?old:"";
}
function sources(prefix,preferred){
 const repo=approved.find(r=>r.id===$(prefix+"-repo").value);
 options(prefix+"-source",repo?.source_roots||[],preferred);
 updateActions();
}
function updateActions(){
 updateRestoreActions();
 $("backup-submit").disabled=!token||writing||!controlsFresh||!$("backup-repo").value||!$("backup-source").value||blockedRepos.has($("backup-repo").value);
 $("schedule-submit").disabled=!token||writing||!controlsFresh||!$("schedule-repo").value||!$("schedule-source").value||($("schedule-enabled").checked&&blockedRepos.has($("schedule-repo").value));
}
function renderControls(repos,schedules,blocks){
 approved=repos;knownSchedules=schedules;blockedRepos=new Set(blocks.map(b=>b.repository));controlsFresh=true;
 for(const prefix of ["backup","schedule"]){options(prefix+"-repo",repos.filter(r=>!r.restore_only).map(r=>r.id));sources(prefix);}
 updateActions();
}
function clearControls(){
 approved=[];knownSchedules=[];blockedRepos=new Set();controlsFresh=false;
 for(const prefix of ["backup","schedule"]){options(prefix+"-repo",[]);options(prefix+"-source",[]);}
 resetSchedule();put("backup-message","");put("schedule-message","");updateActions();
}
function resetSchedule(){
 editing="";$("schedule-form").reset();$("schedule-id").readOnly=false;
 $("schedule-id").value="";$("schedule-interval").value="1440";$("schedule-due").value=localInput(Date.now()+3600000);
 $("schedule-enabled").checked=false;
 options("schedule-repo",approved.filter(r=>!r.restore_only).map(r=>r.id));sources("schedule");
 put("schedule-title","New schedule");put("schedule-message","");
}
function validSource(repository,source){return approved.some(r=>r.id===repository&&r.source_roots.includes(source));}
async function mutate(path,method,body,message,success){
 if(!token||writing)return false;
 const seq=generation;writing=true;updateActions();put(message,"Submitting…");
 try{
  const result=await request(path,token,method,body);
  if(seq!==generation)return false;
  put(message,success(result));await refresh();return seq===generation;
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else put(message,e.message+" Check job history before retrying; the request may have been accepted.");}return false;}
 finally{writing=false;updateActions();}
}
function cancelButton(j){
 if(!["queued","running"].includes(j.state)||j.cancel_requested)return "—";
 const b=document.createElement("button");b.type="button";b.textContent="Cancel";
 b.addEventListener("click",async()=>{
  if(writing||!controlsFresh||!confirm("Request cancellation of job #"+j.id+"? A running backup may require recovery before retrying."))return;
  b.disabled=true;await mutate("/v1/jobs/"+j.id+"/cancel","POST",undefined,"backup-message",()=>"Cancellation requested for job #"+j.id);b.disabled=false;
 });
 return b;
}
function editButton(s){
 const b=document.createElement("button");b.type="button";b.textContent="Edit";
 b.addEventListener("click",()=>{
  if(!controlsFresh||writing)return;
  editing=s.id;$("schedule-id").value=s.id;$("schedule-id").readOnly=true;
  options("schedule-repo",approved.map(r=>r.id),s.repository);sources("schedule",s.source);
  $("schedule-interval").value=s.interval_ms/60000;$("schedule-due").value=localInput(s.next_due_ms);$("schedule-enabled").checked=s.enabled;
  put("schedule-title","Edit "+s.id);put("schedule-message","Check the next run before saving. Existing queued jobs are unchanged.");updateActions();
  $("schedule-form").scrollIntoView({block:"nearest"});
 });return b;
}
for(const prefix of ["backup","schedule"]){
 $(prefix+"-repo").addEventListener("change",()=>sources(prefix));
 $(prefix+"-source").addEventListener("change",updateActions);
}
$("schedule-enabled").addEventListener("change",updateActions);
$("schedule-reset").addEventListener("click",resetSchedule);
$("backup-form").addEventListener("submit",async e=>{
 e.preventDefault();if(!controlsFresh||writing)return;
 const repository=$("backup-repo").value,source=$("backup-source").value;
 if(!validSource(repository,source)||blockedRepos.has(repository))return;
 if(!confirm("Queue a backup of "+source+" to repository "+repository+"?"))return;
 await mutate("/v1/jobs","POST",{repository,source,kind:"backup"},"backup-message",j=>"Job #"+j.id+" queued. Execution is subject to engine safety checks.");
});
$("schedule-form").addEventListener("submit",async e=>{
 e.preventDefault();if(!controlsFresh||writing)return;
 const id=$("schedule-id").value,repository=$("schedule-repo").value,source=$("schedule-source").value;
 const interval_ms=Number($("schedule-interval").value)*60000,next_due_ms=new Date($("schedule-due").value).getTime(),enabled=$("schedule-enabled").checked;
 if(!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(id)||!validSource(repository,source)||!Number.isSafeInteger(interval_ms)||interval_ms<60000||interval_ms>31536000000||!Number.isFinite(next_due_ms)||next_due_ms<=0){put("schedule-message","Invalid schedule.");return;}
 if(!editing&&knownSchedules.some(s=>s.id===id)){put("schedule-message","That name already exists. Select Edit on the existing schedule.");return;}
 if(editing&&editing!==id)return;
 if(enabled&&(blockedRepos.has(repository)||next_due_ms<=Date.now())){put("schedule-message","Choose an unblocked repository and a future run time before enabling.");return;}
 if(!confirm((editing?"Update ":"Create ")+id+(enabled?" and enable future backups?":" (disabled)?")))return;
 if(await mutate("/v1/schedules/"+encodeURIComponent(id),"PUT",{id,repository,source,interval_ms,next_due_ms,enabled},"schedule-message",()=>"Schedule saved.")){
  resetSchedule();put("schedule-message","Schedule "+id+" saved.");
 }
});
let catalog=null,catalogLoading=false,catalogRequest=0,catalogJob=null;
function clearRestore(){
 catalogRequest++;catalog=null;catalogJob=null;catalogLoading=false;options("restore-repo",[]);options("restore-snapshot",[]);
 $("catalog-rows").replaceChildren();$("restore-folder").value="";put("catalog-message","");put("restore-message","");put("restore-target","");
 updateRestoreActions();
}
function updateRestoreRepos(){
 const before=$("restore-repo").value;
 options("restore-repo",approved.map(r=>r.id));
 if(before!==$("restore-repo").value){catalog=null;catalogJob=null;catalogRequest++;catalogLoading=false;options("restore-snapshot",[]);$("catalog-rows").replaceChildren();put("catalog-message","");}
 updateRestoreActions();
}
function restoreTarget(){
 const repo=approved.find(r=>r.id===$("restore-repo").value),folder=$("restore-folder").value;
 return repo&&/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(folder)?repo.restore_root+"/"+folder:"";
}
function updateRestoreActions(){
 const repo=$("restore-repo").value,selected=$("restore-snapshot").value;
 const blocked=!token||writing||!controlsFresh||!repo||blockedRepos.has(repo);
 $("catalog-refresh").disabled=blocked||!!catalogJob||catalogLoading;
 $("catalog-load").disabled=!token||!repo||catalogLoading;
 const target=restoreTarget();put("restore-target",target?"Destination: "+target:"Enter a new folder name.");
 $("restore-submit").disabled=blocked||catalogLoading||!!catalogJob||!target||!catalog||catalog.repository!==repo||!catalog.entries.some(s=>s.id===selected);
}
async function loadCatalog(){
 const repo=$("restore-repo").value;
 if(!token||!repo)return;
 const seq=generation,req=++catalogRequest;catalogLoading=true;updateRestoreActions();
 try{
  const c=await request("/v1/repositories/"+encodeURIComponent(repo)+"/snapshots");
  if(seq!==generation||req!==catalogRequest||repo!==$("restore-repo").value)return;
  catalog=c;
  options("restore-snapshot",c.entries.map(x=>x.id));
  table("catalog-rows",["Snapshot ID","Created"],c.entries.map(s=>[s.id,new Date(s.time).toLocaleString()]),"No snapshots in last inventory.");
  put("catalog-message",c.captured_at_ms?"Last successful inventory: "+date(c.captured_at_ms):"No saved inventory. Queue a refresh first.");
 }catch(e){if(seq===generation&&req===catalogRequest){catalog=null;options("restore-snapshot",[]);$("catalog-rows").replaceChildren();if(e.status===401)lock(e.message);else put("catalog-message",e.message);}}
 finally{if(seq===generation&&req===catalogRequest){catalogLoading=false;updateRestoreActions();}}
}
function watchCatalogJob(jobs){
 if(!catalogJob)return;
 const j=jobs.find(x=>x.id===catalogJob.id);
 if(!j)return;
 if(j.state==="queued"||j.state==="running"){put("catalog-message","Inventory job #"+j.id+" "+j.state);return;}
 catalogJob=null;
 if(j.state==="succeeded"){void loadCatalog();}else{catalog=null;options("restore-snapshot",[]);$("catalog-rows").replaceChildren();put("catalog-message","Inventory failed or canceled. Refresh requires a healthy, unblocked repository.");}
 updateRestoreActions();
}
$("restore-repo").addEventListener("change",()=>{catalog=null;catalogJob=null;catalogRequest++;catalogLoading=false;options("restore-snapshot",[]);$("catalog-rows").replaceChildren();put("catalog-message","");put("restore-message","");void loadCatalog();updateRestoreActions();});
$("restore-snapshot").addEventListener("change",updateRestoreActions);
$("restore-folder").addEventListener("input",updateRestoreActions);
$("catalog-load").addEventListener("click",loadCatalog);
$("catalog-refresh").addEventListener("click",async()=>{
 const repository=$("restore-repo").value;if(!repository||writing||!controlsFresh||blockedRepos.has(repository)||catalogJob)return;
 await mutate("/v1/jobs","POST",{repository,kind:"catalog"},"catalog-message",j=>{if($("restore-repo").value===repository){catalogJob={id:j.id};catalog=null;options("restore-snapshot",[]);$("catalog-rows").replaceChildren();}return "Inventory job #"+j.id+" queued.";});
});
$("restore-form").addEventListener("submit",async e=>{
 e.preventDefault();const repository=$("restore-repo").value,snapshot=$("restore-snapshot").value,target=restoreTarget();
 if(writing||!controlsFresh||catalogLoading||catalogJob||blockedRepos.has(repository)||!target||!catalog||catalog.repository!==repository||!catalog.entries.some(s=>s.id===snapshot))return;
 if(!confirm("Restore snapshot "+snapshot+" into new folder "+target+"?"))return;
 await mutate("/v1/jobs","POST",{repository,kind:"restore",snapshot,target},"restore-message",j=>"Restore job #"+j.id+" queued. Check job history for the final outcome.");
});
updateRestoreActions();

resetSchedule();

(async function resumeLocalDashboard(){
 const button=$("login-form").querySelector("button");button.disabled=true;
 try{
  const state=await request("/v1/session","");
  localMode=true;
  $("account-name-field").hidden=false;$("account-name").required=true;
  $("token").autocomplete="current-password";$("token").minLength=16;
  put("login-title","Sign in");put("login-label","Local account password");
  put("login-description","Sign in to your local TeraBeckup account.");
  button.textContent="Sign in";$("logout").textContent="Sign out";
  if(state.authenticated)await showDashboard("session",++generation);
 }catch(e){if(localMode)lock(e.message);}
 finally{button.disabled=false;}
})();

function resetEmergency(){
 emergencyRows=[];emergencyOrder=[];emergencyFresh=false;
 $("emergency-repo").replaceChildren();$("emergency-datasets").replaceChildren();
 $("emergency-confirm").checked=false;$("emergency-submit").disabled=true;
 put("emergency-capacity","Free space not checked. The worker rechecks before every dataset.");put("emergency-status","Mode not checked.");put("emergency-order","");put("emergency-message","");
}
function renderEmergency(){
 const repo=$("emergency-repo").value;
 emergencyOrder=emergencyOrder.filter(id=>emergencyRows.some(x=>x.repository===repo&&x.dataset===id&&x.available));
 const target=$("emergency-datasets");target.replaceChildren();
 for(const row of emergencyRows.filter(x=>x.repository===repo)){
  const label=document.createElement("label");label.className="checkbox-label";
  const c=document.createElement("input");c.type="checkbox";c.disabled=!row.available||!emergencyFresh||emergencyBusy;
  c.checked=emergencyOrder.includes(row.dataset);
  c.addEventListener("change",()=>{if(c.checked)emergencyOrder.push(row.dataset);else emergencyOrder=emergencyOrder.filter(x=>x!==row.dataset);$("emergency-confirm").checked=false;renderEmergency();});
  label.append(c,document.createTextNode(row.dataset+" · "+bytes(row.used_bytes)+" · "+(row.available?row.pool_status:row.reason)));
  target.append(label);
 }
 put("emergency-order",emergencyOrder.length?"Rescue order: "+emergencyOrder.join(" → "):"No dataset selected.");
 $("emergency-submit").disabled=!token||!emergencyFresh||emergencyBusy||!repo||!emergencyOrder.length||!$("emergency-confirm").checked;
}
async function inspectEmergency(){
 if(!token||emergencyBusy)return;
 const seq=generation;resetEmergency();emergencyBusy=true;
 put("emergency-status","Reading storage metadata only…");
 try{
  const rows=await request("/v1/truenas/emergency");
  if(seq!==generation)return;
  emergencyRows=rows;emergencyFresh=true;
  const repos=[...new Set(rows.map(x=>x.repository))];
  options("emergency-repo",repos,repos.length===1?repos[0]:undefined);
  for(const opt of $("emergency-repo").options){const row=rows.find(x=>x.repository===opt.value);if(row?.backend)opt.textContent=opt.value+" ("+row.backend+")";}
  put("emergency-status","Emergency mode enabled; ordinary backups paused.");
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else put("emergency-status",e.status===404?"Emergency mode is not enabled.":"Unavailable: "+e.message);}}
 finally{emergencyBusy=false;if(seq===generation)renderEmergency();}
}
$("emergency-refresh").addEventListener("click",inspectEmergency);
$("emergency-capacity-check").addEventListener("click",async()=>{
 const repository=$("emergency-repo").value,seq=generation;if(!token||!repository)return;
 put("emergency-capacity","Checking destination metadata…");
 try{const x=await request("/v1/truenas/emergency/capacity?repository="+encodeURIComponent(repository));if(seq===generation&&repository===$("emergency-repo").value)put("emergency-capacity",(x.free_bytes/1024**3).toFixed(2)+" GiB free. Source estimates are not upload sizes.");}
 catch(e){if(seq===generation&&repository===$("emergency-repo").value)put("emergency-capacity","Free space unavailable; rescue will refuse to start if quota is unknown.");}
});
$("emergency-repo").addEventListener("change",()=>{put("emergency-capacity","Free space not checked. The worker rechecks before every dataset.");emergencyOrder=[];$("emergency-confirm").checked=false;renderEmergency();});
$("emergency-confirm").addEventListener("change",renderEmergency);
$("emergency-submit").addEventListener("click",async()=>{
 if(!token||!emergencyFresh||emergencyBusy||!$("emergency-confirm").checked||!emergencyOrder.length)return;
 const repository=$("emergency-repo").value,datasets=[...emergencyOrder],seq=generation;
 const backend=emergencyRows.find(x=>x.repository===repository)?.backend||"configured destination";
 if(!confirm("Start best-effort read-only rescue to "+repository+" ("+backend+") in this order? "+datasets.join(" → ")))return;
 emergencyBusy=true;renderEmergency();
 try{
  const jobs=await request("/v1/truenas/emergency",token,"POST",{repository,datasets,confirmed:true});
  if(seq!==generation)return;
  resetEmergency();put("emergency-message","Rescue queued: "+jobs.map(x=>"#"+x.id).join(", ")+". Track results in Jobs.");await refresh();
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else{emergencyFresh=false;put("emergency-message","Rescue was not confirmed. Refresh and check Jobs before submitting again. "+e.message);}}}
 finally{emergencyBusy=false;if(seq===generation)renderEmergency();}
});
