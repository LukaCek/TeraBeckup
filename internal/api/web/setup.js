"use strict";
const $=id=>document.getElementById(id);
let token="",timer=null,busy=false,configured=false,staged=false,localMode=false,firstAccount=false,kitDownloaded=false;
const tell=message=>{$("status").textContent=message;};
function recoveryControls(){
 $("download-kit").disabled=!localMode||!staged||busy||configured;
 $("kit-saved").disabled=!localMode||!staged||!kitDownloaded||configured;
 $("finish").disabled=!staged||busy||configured||(localMode&&(!kitDownloaded||!$("kit-saved").checked));
}
function clearQR(){$("qr").hidden=true;$("qr").removeAttribute("src");}
async function request(path,method="GET",body){
 const res=await fetch(path,{method,headers:{...(localMode?{}:{Authorization:"Bearer "+token}),
 ...(body?{"Content-Type":"application/json"}:{})},body:body?JSON.stringify(body):undefined,
 credentials:(localMode||path==="/v1/session")?"same-origin":"omit",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(15000)});
 if(!res.ok)throw Object.assign(new Error("Request failed (HTTP "+res.status+")."),{status:res.status});
 return res.json();
}
function handle(error){
 if(error.status===401){
  token="";kitDownloaded=false;$("kit-saved").checked=false;recoveryControls();$("steps").hidden=true;$("unlock").hidden=false;
  $("password").value="";$("confirm").value="";
  tell(localMode?"Sign in again or check your username and password.":"Invalid API token.");return;
 }
 tell(error.message);
}
async function openDashboard(){
 tell("Settings saved. Opening your dashboard…");
 for(let i=0;i<30;i++){
  try{
   const state=await request("/v1/session");
   if(state.stage==="dashboard"){location.replace("/");return;}
  }catch{}
  await new Promise(resolve=>setTimeout(resolve,1000));
 }
 tell("Settings saved. The dashboard is starting. Refresh this page in a moment.");
}
function ready(){
 configured=true;clearQR();
 for(const id of ["start","cancel","finish","password","confirm","download-kit","kit-saved"])$(id).disabled=true;
 if(localMode)void openDashboard();else tell("Settings saved. No backup has run. Stop setup and start the backup engine with the generated engine.json.");
}
async function enrollment(action=""){
 if(!token||busy||configured)return;
 busy=true;clearTimeout(timer);
 try{
  const result=await request("/v1/enrollment"+(action?"/"+action:""),action?"POST":"GET");
  const active=["starting","scan","verifying","canceling"].includes(result.state);
  staged=result.state==="staged";
  $("start").disabled=active||staged;$("cancel").disabled=!active;

  clearQR();
  if(result.state==="scan"&&result.qr_png){
   $("qr").src="data:image/png;base64,"+result.qr_png;$("qr").hidden=false;
  }
  tell(({idle:"Start QR login to connect TeraBox.",scan:"Scan and confirm in your TeraBox app.",
   staged:localMode?"TeraBox verified. Download your recovery file.":"TeraBox verified. Choose and save your recovery password.",
   failed:"TeraBox verification failed. You can try again.",canceled_or_expired:"QR login canceled or expired."})[result.state]||"Waiting for TeraBox…");
  if(active)timer=setTimeout(()=>enrollment(),2500);
 }catch(e){clearQR();$("finish").disabled=true;$("start").disabled=false;handle(e);}
 finally{busy=false;recoveryControls();}
}
async function showSetup(){
 const state=await request("/v1/setup");
 $("source").textContent=state.source;$("restore").textContent=state.restore_root;
 $("steps").hidden=false;$("unlock").hidden=true;
 if(state.configured)ready();else await enrollment();
}
$("unlock").addEventListener("submit",async e=>{
 e.preventDefault();
 if(!localMode&&!window.isSecureContext){tell("Use HTTPS or a local loopback connection for setup.");return;}
 const button=e.currentTarget.querySelector("button");
 button.disabled=true;const secret=$("token").value;$("token").value="";
 try{
  if(localMode){
   await request("/v1/session/"+(firstAccount?"bootstrap":"login"),"POST",{username:$("account-name").value,password:secret});
   firstAccount=false;token="session";
  }else token=secret.trim();
  await showSetup();
 }catch(e){
  if(localMode&&e.status===400)tell("Use a username of 2–40 letters, numbers, dots, underscores or dashes, and a password of 16–128 characters.");
  else handle(e);
 }
 finally{button.disabled=false;}
});
$("start").addEventListener("click",()=>enrollment("start"));
$("cancel").addEventListener("click",()=>enrollment("cancel"));
$("kit-saved").addEventListener("change",recoveryControls);
$("download-kit").addEventListener("click",async()=>{
 if(!localMode||!token||!staged||busy||configured)return;
 busy=true;recoveryControls();
 try{
  const kit=await request("/v1/setup/recovery-kit","POST",{});
  if(kit.format!=="terabeckup-recovery-v1")throw Error("Recovery file format is not supported.");
  const url=URL.createObjectURL(new Blob([JSON.stringify(kit,null,2)+"\n"],{type:"application/json"}));
  const link=document.createElement("a");link.href=url;link.download="terabeckup-recovery.json";
  document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(url),1500);
  kitDownloaded=true;
  tell("Save your recovery file somewhere private outside the NAS, then confirm below.");
 }catch(e){handle(e);}
 finally{busy=false;recoveryControls();}
});
$("save").addEventListener("submit",async e=>{
 e.preventDefault();if(!token||busy||configured||!staged)return;
 let payload;
 if(localMode){
  if(!kitDownloaded||!$("kit-saved").checked)return;
  payload={confirm_recovery_saved:true};
 }else{
  const password=$("password").value;
  if(password!==$("confirm").value){tell("Passwords do not match.");return;}
  if(!/^[!-~]{16,256}$/.test(password)){tell("Use 16–256 printable ASCII characters without spaces.");return;}
  payload={password};$("password").value="";$("confirm").value="";
 }
 busy=true;recoveryControls();
 try{await request("/v1/setup","POST",payload);ready();}
 catch(e){
  try{if((await request("/v1/setup")).configured){ready();return;}}catch{}
  if(localMode){try{if((await request("/v1/session")).stage==="dashboard"){location.replace("/");return;}}catch{}}
  handle(e);
 }finally{busy=false;recoveryControls();}
});

(async function resumeLocalSetup(){
 $("unlock-submit").disabled=true;
 try{
  const state=await request("/v1/session");
  localMode=true;firstAccount=!state.configured;
  $("generated-recovery").hidden=false;$("manual-recovery").hidden=true;
  $("password").required=false;$("confirm").required=false;
  recoveryControls();
  $("account-name-field").hidden=false;$("account-name").required=true;
  $("token").autocomplete=firstAccount?"new-password":"current-password";
  $("token").minLength=16;$("token").maxLength=128;
  $("unlock-title").textContent=firstAccount?"1. Create your local administrator account":"1. Sign in to your local account";
  $("unlock-label").textContent="Local account password";
  $("unlock-submit").textContent=firstAccount?"Create account":"Sign in";
  if(state.authenticated){token="session";await showSetup();}
 }catch(e){if(localMode)handle(e);}
 finally{$("unlock-submit").disabled=false;}
})();
