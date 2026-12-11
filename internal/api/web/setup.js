"use strict";
const $=id=>document.getElementById(id);
let token="",timer=null,busy=false,configured=false,staged=false,localMode=false,firstAccount=false,qrActive=false;
const tell=message=>{$("status").textContent=message;};
function clearQR(){$("qr").hidden=true;$("qr").removeAttribute("src");}
async function request(path,method="GET",body,timeout=15000){
 const res=await fetch(path,{method,headers:{...(localMode?{}:{Authorization:"Bearer "+token}),
 ...(body?{"Content-Type":"application/json"}:{})},body:body?JSON.stringify(body):undefined,
 credentials:(localMode||path==="/v1/session")?"same-origin":"omit",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(timeout)});
 if(!res.ok)throw Object.assign(new Error("Request failed (HTTP "+res.status+")."),{status:res.status});
 return res.json();
}
function handle(error){
 if(error.status===401){
  token="";$("steps").hidden=true;$("unlock").hidden=false;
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
 for(const id of ["start","cancel","finish","password","confirm","setup-mode","existing-open","existing-refresh"])$(id).disabled=true;
 if(localMode)void openDashboard();else tell("Settings saved. No backup has run. Stop setup and start the backup engine with the generated engine.json.");
}
function applyChoice(){
 const mode=$("setup-mode").value;
 $("setup-mode").disabled=busy||qrActive||configured;
 $("start").disabled=busy||qrActive||staged||configured||(localMode&&!mode);
 $("existing-panel").hidden=!localMode||!staged||mode!=="restore"||configured;
}
async function advance(){
 if(!localMode||!staged||busy||configured)return;
 const mode=$("setup-mode").value;
 if(mode==="new")await saveSettings({});
 if(mode==="restore")await listExisting();
 if(!mode)tell("TeraBox verified. Choose what you would like to do.");
}
async function enrollment(action=""){
 if(!token||busy||configured)return;
 busy=true;clearTimeout(timer);
 try{
  const result=await request("/v1/enrollment"+(action?"/"+action:""),action?"POST":"GET");
  const active=["starting","scan","verifying","canceling"].includes(result.state);qrActive=active;
  staged=result.state==="staged";
  $("start").disabled=active||staged;$("cancel").disabled=!active;
  $("finish").disabled=!staged;
  clearQR();
  if(result.state==="scan"&&result.qr_png){
   $("qr").src="data:image/png;base64,"+result.qr_png;$("qr").hidden=false;
  }
  tell(({idle:"Start QR login to connect TeraBox.",scan:"Scan and confirm in your TeraBox app.",
   staged:localMode?"TeraBox verified.":"TeraBox verified. Choose and save your recovery password.",
   failed:"TeraBox verification failed. You can try again.",canceled_or_expired:"QR login canceled or expired."})[result.state]||"Waiting for TeraBox…");
  if(active)timer=setTimeout(()=>enrollment(),2500);
 }catch(e){clearQR();staged=false;qrActive=false;$("finish").disabled=true;handle(e);}
 finally{busy=false;applyChoice();}
 await advance();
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
 const confirmation=$("account-confirm").value;
 if(localMode&&firstAccount&&$("token").value!==confirmation){tell("Passwords do not match.");return;}
 if(localMode&&firstAccount&&!window.confirm("Save this original TeraBeckup password in Bitwarden or another password manager. It unlocks the backups you create, even if you later change your sign-in password. Without the original password, those backups cannot be recovered. Continue?"))return;
 $("account-confirm").value="";
 button.disabled=true;const secret=$("token").value;$("token").value="";
 try{
  if(localMode){
   await request("/v1/session/"+(firstAccount?"bootstrap":"login"),"POST",{username:$("account-name").value,password:secret,...(firstAccount?{confirmation}:{})});
   firstAccount=false;$("account-confirm-field").hidden=true;$("account-confirm").required=false;token="session";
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
$("setup-mode").addEventListener("change",()=>{applyChoice();void advance();});
async function saveSettings(payload){
 busy=true;$("finish").disabled=true;applyChoice();
 try{await request("/v1/setup","POST",payload);ready();}
 catch(e){
  try{if((await request("/v1/setup")).configured){ready();return;}}catch{}
  if(localMode){try{if((await request("/v1/session")).stage==="dashboard"){location.replace("/");return;}}catch{}}
  handle(e);
  if(localMode&&token){$("setup-mode").value="";tell("Setup did not finish. Select New backup to retry.");}
  $("finish").disabled=!token;
 }finally{busy=false;applyChoice();}
}
$("save").addEventListener("submit",async e=>{
 e.preventDefault();if(!token||busy||configured||!staged||localMode)return;
 const password=$("password").value;
 if(password!==$("confirm").value){tell("Passwords do not match.");return;}
 if(!/^[!-~]{16,256}$/.test(password)){tell("Use 16–256 printable ASCII characters without spaces.");return;}
 $("password").value="";$("confirm").value="";await saveSettings({password});
});
let manualFolder=false,progressTimer;
function useManualFolder(on){
 manualFolder=on;
 $("existing-select-field").hidden=on;$("existing-select").disabled=on;$("existing-select").required=!on;
 $("existing-manual-field").hidden=!on;$("existing-name").disabled=!on;$("existing-name").required=on;
 $("existing-manual").setAttribute("aria-expanded",String(on));
 $("existing-manual").textContent=on?"Choose from the list":"Enter folder name manually";
}
function showOpenProgress(message,slowMessage){
 clearTimeout(progressTimer);$("setup-progress").hidden=false;$("setup-progress-text").textContent=message;
 if(slowMessage)progressTimer=setTimeout(()=>$("setup-progress-text").textContent=slowMessage,8000);
}
function stopOpenProgress(){clearTimeout(progressTimer);$("setup-progress").hidden=true;}
$("existing-manual").addEventListener("click",()=>{if(!busy&&!configured)useManualFolder(!manualFolder);});
async function listExisting(){
 if(busy||configured||!staged||$("setup-mode").value!=="restore")return;
 busy=true;applyChoice();$("existing-refresh").disabled=true;$("existing-open").disabled=true;$("existing-manual").disabled=true;
 tell("Looking for your backups in TeraBox…");
 try{
  const names=await request("/v1/setup/existing-backups","GET",undefined,50000);
  const select=$("existing-select"),previous=select.value;
  select.replaceChildren(new Option("Select a backup…",""),...names.map(name=>new Option(name,name)));
  if(names.length===1)select.value=names[0];else if(names.includes(previous))select.value=previous;
  tell(names.length?"Choose a backup folder and enter its original password.":"No backups were listed. If you know the folder name, enter it manually.");
 }catch(e){if(e.status===401)handle(e);else tell("Could not list TeraBox folders. Retry or enter the original folder name.");}
 finally{busy=false;applyChoice();$("existing-refresh").disabled=false;$("existing-open").disabled=false;$("existing-manual").disabled=false;}
}
$("existing-refresh").addEventListener("click",()=>void listExisting());
$("existing-form").addEventListener("submit",async e=>{
 e.preventDefault();if(!localMode||busy||configured||!staged||$("setup-mode").value!=="restore")return;
 const name=$(manualFolder?"existing-name":"existing-select").value;
 const password=$("existing-password").value;$("existing-password").value="";
 busy=true;applyChoice();$("existing-open").disabled=true;$("existing-refresh").disabled=true;$("existing-manual").disabled=true;
 $("existing-form").setAttribute("aria-busy","true");tell("");
 showOpenProgress("Checking your password and opening the backup…","Still checking access with TeraBox. Keep this page open; no files are being restored yet.");
 function opened(){showOpenProgress("Backup opened. Starting the dashboard…");ready();}
 try{await request("/v1/setup/open-backup","POST",{name,password},85000);opened();}
 catch(e){
  try{if((await request("/v1/setup")).configured){opened();return;}}catch{}
  if(e.status===422)tell("Could not open this backup. Check the original password, folder and TeraBox account.");
  else handle(e);
 }finally{
  busy=false;applyChoice();$("existing-open").disabled=configured;$("existing-refresh").disabled=configured;$("existing-manual").disabled=configured;
  $("existing-form").removeAttribute("aria-busy");
  if(!configured)stopOpenProgress();
 }
});

(async function resumeLocalSetup(){
 $("unlock-submit").disabled=true;
 try{
  const state=await request("/v1/session");
  localMode=true;firstAccount=!state.configured;
  $("account-recovery-note").hidden=false;$("manual-recovery").hidden=true;
  $("save-panel").hidden=true;$("setup-choice").hidden=false;
  $("password").required=false;$("confirm").required=false;
  $("account-name-field").hidden=false;$("account-name").required=true;
  $("account-confirm-field").hidden=!firstAccount;$("account-confirm").required=firstAccount;
  $("token").autocomplete=firstAccount?"new-password":"current-password";
  $("token").minLength=16;$("token").maxLength=128;
  $("unlock-title").textContent=firstAccount?"1. Create your local administrator account":"1. Sign in to your local account";
  $("unlock-label").textContent="Local account password";
  $("unlock-submit").textContent=firstAccount?"Create account":"Sign in";
  if(state.authenticated){token="session";await showSetup();}
 }catch(e){if(localMode)handle(e);}
 finally{$("unlock-submit").disabled=false;}
})();
