"use strict";
const $=id=>document.getElementById(id);
let token="",generation=0,refreshing=false,timer=null;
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
async function request(path,secret=token,method="GET"){
 const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),25000);
 try{
  const res=await fetch(path,{method,headers:{Authorization:"Bearer "+secret},cache:"no-store",credentials:"omit",redirect:"error",signal:controller.signal});
  if(!res.ok){const e=new Error(res.status===401?"Invalid or expired API token.":"Request failed (HTTP "+res.status+").");e.status=res.status;throw e;}
  return await res.json();
 }finally{clearTimeout(timeout);}
}
function progress(j){
 const div=document.createElement("div");
 if(j.spec.kind!=="backup"){div.textContent="—";return div;}
 const p=j.progress||{},fraction=Math.max(0,Math.min(1,Number(p.fraction)||0));
 div.textContent=Math.round(fraction*100)+"% · "+bytes(p.bytes_done)+" / "+bytes(p.total_bytes);
 const bar=document.createElement("progress");bar.max=1;bar.value=fraction;bar.setAttribute("aria-label","Backup progress");div.append(bar);return div;
}
function renderJobs(id,jobs){
 table(id,["ID","Repository","Operation","State","Progress","Created","Result"],jobs.map(j=>[j.id,j.spec.repository,j.spec.kind,status(j.state),progress(j),date(j.created_at_ms),j.result_code||"—"]),"No jobs to display.");
}
function lock(message=""){
 generation++;token="";refreshing=false;clearInterval(enrollTimer);enrollTimer=null;clearQR();put("enroll-status","Not checked.");$("enroll-start").disabled=true;$("enroll-cancel").disabled=true;clearInterval(timer);timer=null;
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
  put("repo-count",repos.length);put("running-count",jobs.filter(j=>j.state==="running").length);put("queued-count",jobs.filter(j=>j.state==="queued").length);put("block-count",blocks.length);
  const last=jobs.find(j=>j.spec.kind==="backup"&&j.state==="succeeded");put("last-backup",last?last.spec.repository+" · "+date(last.finished_at_ms):"No successful backup in recent history.");
  renderJobs("active-jobs",jobs.filter(j=>["running","queued"].includes(j.state)));renderJobs("jobs",jobs);
  table("repositories",["ID","Backend","Approved source roots","Restore root"],repos.map(r=>[r.id,r.backend,r.source_roots.join(", "),r.restore_root]),"No configured repositories.");
  table("blocks",["Repository","Job","Reason","Since"],blocks.map(b=>[b.repository,b.job_id,b.reason,date(b.since_ms)]),"No repository recovery blocks.");
  table("schedules",["Schedule","Repository","Source","Interval","Next due","Status"],schedules.map(s=>[s.id,s.repository,s.source,(s.interval_ms/60000)+" min",date(s.next_due_ms),s.enabled?"Enabled":"Disabled"]),"No configured schedules.");
  put("connection","Connected");put("notice","");
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else{put("connection","Connection issue");put("notice","Refresh failed. Displayed information may be stale. "+e.message);}}}
 finally{if(seq===generation)refreshing=false;}
}
async function inspectNAS(){
 if(!token)return;const seq=generation;$("nas-refresh").disabled=true;
 put("nas-status","Reading storage metadata…");
 try{
  const [r,pending]=await Promise.all([request("/v1/truenas"),request("/v1/truenas/pending")]);if(seq!==generation)return;
  put("nas-status",r.version+(r.supported?" · Supported target":" · Unsupported version"));
  table("nas-pools",["Pool","State","Free","Gate","Reason"],r.pools.map(p=>[p.name,status(p.status),bytes(p.free),status(p.health.allowed?"allowed":"blocked"),p.health.reason]),"No pools.");
  table("nas-datasets",["Dataset","Type","Eligible","Selected repository"],r.datasets.map(d=>[d.id,d.type,d.eligible?"Yes":"No",d.selected_repository||"—"]),"No datasets.");
  table("nas-pending",["Pending repository","Dataset","Snapshot"],pending.map(i=>[i.repository,i.dataset,i.name]),"No pending snapshot intents.");
 }catch(e){if(seq===generation){if(e.status===401)lock(e.message);else{for(const id of ["nas-pools","nas-datasets","nas-pending"])$(id).replaceChildren();put("nas-status",e.status===404?"TrueNAS mode is not configured.":"Storage information unavailable. "+e.message);}}}
 finally{$("nas-refresh").disabled=false;}
}
$("login-form").addEventListener("submit",async e=>{
 e.preventDefault();const secret=$("token").value.trim();const seq=++generation;const button=e.currentTarget.querySelector("button");button.disabled=true;put("login-error","");
 try{await request("/v1/health",secret);if(seq!==generation)return;token=secret;$("token").value="";$("login").hidden=true;$("app").hidden=false;$("logout").hidden=false;await refresh();if(token&&seq===generation)timer=setInterval(refresh,5000);}
 catch(err){if(seq===generation)lock(err.message);}
 finally{button.disabled=false;}
});
$("logout").addEventListener("click",()=>lock());
$("refresh").addEventListener("click",refresh);
$("nas-refresh").addEventListener("click",inspectNAS);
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
