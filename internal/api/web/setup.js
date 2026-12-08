"use strict";
const $=id=>document.getElementById(id);
let token="",timer=null,busy=false,configured=false,staged=false;
const tell=message=>{$("status").textContent=message;};
function clearQR(){$("qr").hidden=true;$("qr").removeAttribute("src");}
async function request(path,method="GET",body){
 const res=await fetch(path,{method,headers:{Authorization:"Bearer "+token,
 ...(body?{"Content-Type":"application/json"}:{})},body:body?JSON.stringify(body):undefined,
 credentials:"omit",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(15000)});
 if(!res.ok)throw Object.assign(new Error("Request failed (HTTP "+res.status+")."),{status:res.status});
 return res.json();
}
function handle(error){
 if(error.status===401){
  token="";$("steps").hidden=true;$("unlock").hidden=false;
  $("password").value="";$("confirm").value="";
  tell("Invalid API token.");return;
 }
 tell(error.message);
}
function ready(){
 configured=true;clearQR();
 for(const id of ["start","cancel","finish","password","confirm"])$(id).disabled=true;
 tell("Settings saved. No backup has run. Stop setup and start the backup engine with the generated engine.json.");
}
async function enrollment(action=""){
 if(!token||busy||configured)return;
 busy=true;clearTimeout(timer);
 try{
  const result=await request("/v1/enrollment"+(action?"/"+action:""),action?"POST":"GET");
  const active=["starting","scan","verifying","canceling"].includes(result.state);
  staged=result.state==="staged";
  $("start").disabled=active||staged;$("cancel").disabled=!active;
  $("finish").disabled=!staged;
  clearQR();
  if(result.state==="scan"&&result.qr_png){
   $("qr").src="data:image/png;base64,"+result.qr_png;$("qr").hidden=false;
  }
  tell(({idle:"Start QR login to connect TeraBox.",scan:"Scan and confirm in your TeraBox app.",
   staged:"TeraBox verified. Choose and save your recovery password.",
   failed:"TeraBox verification failed. You can try again.",canceled_or_expired:"QR login canceled or expired."})[result.state]||"Waiting for TeraBox…");
  if(active)timer=setTimeout(()=>enrollment(),2500);
 }catch(e){clearQR();$("finish").disabled=true;$("start").disabled=false;handle(e);}
 finally{busy=false;}
}
$("unlock").addEventListener("submit",async e=>{
 e.preventDefault();
 if(!window.isSecureContext){tell("Use HTTPS or a local loopback connection for setup.");return;}
 const button=e.currentTarget.querySelector("button");
 button.disabled=true;token=$("token").value.trim();$("token").value="";
 try{
  const state=await request("/v1/setup");
  $("source").textContent=state.source;$("restore").textContent=state.restore_root;
  $("steps").hidden=false;$("unlock").hidden=true;
  if(state.configured)ready();else await enrollment();
 }catch(e){handle(e);}
 finally{button.disabled=false;}
});
$("start").addEventListener("click",()=>enrollment("start"));
$("cancel").addEventListener("click",()=>enrollment("cancel"));
$("save").addEventListener("submit",async e=>{
 e.preventDefault();if(!token||busy||configured||!staged)return;
 const password=$("password").value;
 if(password!==$("confirm").value){tell("Passwords do not match.");return;}
 if(!/^[!-~]{16,256}$/.test(password)){tell("Use 16–256 printable ASCII characters without spaces.");return;}
 busy=true;$("finish").disabled=true;$("password").value="";$("confirm").value="";
 try{await request("/v1/setup","POST",{password});ready();}
 catch(e){
  try{if((await request("/v1/setup")).configured){ready();return;}}catch{}
  handle(e);$("finish").disabled=!token;
 }finally{busy=false;}
});
