"use strict";
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const {chromium}=require("playwright");

(async()=>{
 const browser=await chromium.launch(process.env.TB_CHROMIUM?{executablePath:process.env.TB_CHROMIUM}:{});
 const page=await browser.newPage();
 const errors=[];
 page.on("pageerror",e=>errors.push(e.message));
 const text=(id,expected)=>page.waitForFunction(([id,want])=>document.getElementById(id)?.textContent.includes(want),[id,expected],{timeout:50000});
 try{
  await page.goto("http://127.0.0.1:18084");
  await text("unlock-title","Create your local");
  await page.locator("#account-name").fill("test-recovery");
  await page.locator("#token").fill("different-new-account-password");
  await page.locator("#account-confirm").fill("different-new-account-password");
  page.once("dialog",dialog=>dialog.accept());
  await page.locator("#unlock-submit").click();
  await page.locator("#setup-mode").selectOption("restore");
  await text("status","Choose a backup folder");
  const folder=await page.locator("#existing-select").inputValue();
  assert.match(folder,/^account-v1-[0-9a-f]{32}$/);
  assert.equal(await page.locator("#existing-name").isVisible(),false);
  await page.locator("#existing-manual").click();
  assert.equal(await page.locator("#existing-select").isVisible(),false);
  await page.locator("#existing-name").fill(folder);
  await page.route("**/v1/setup/open-backup",async route=>{
   await new Promise(resolve=>setTimeout(resolve,750));await route.continue();
  });
  await page.locator("#existing-password").fill("different-new-account-password");
  await page.locator("#existing-open").click();
  await text("setup-progress-text","Checking your password");
  await text("status","Could not open this backup");
  assert.equal(await page.locator("#setup-progress").isVisible(),false);
  await page.locator("#existing-manual").click();
  assert.equal(await page.locator("#existing-select").inputValue(),folder);
  const root=process.env.TB_WEB_RECOVERY_ROOT;
  assert.equal(fs.existsSync(path.join(root,"state","engine.json")),false);
  await page.locator("#existing-password").fill("Original recovery fixture password");
  await page.locator("#existing-open").click();
  await text("connection","Connected");
  await page.locator("#view-restore").waitFor();
  await page.waitForFunction(()=>document.querySelectorAll("#restore-snapshot option").length===2,undefined,{timeout:50000});
  const snapshots=await page.locator("#restore-snapshot option").all();
  await page.locator("#restore-snapshot").selectOption(await snapshots[1].getAttribute("value"));
  await page.locator("#restore-folder").fill("recovered-from-web");
  page.once("dialog",d=>d.accept());
  await page.locator("#restore-submit").click();
  await text("restore-message","queued");
  await page.locator('[data-view="jobs"]').click();
  await page.waitForFunction(()=>Array.from(document.querySelectorAll("#jobs tr")).some(r=>/restore.*succeeded/i.test(r.innerText)),undefined,{timeout:50000});
  assert.equal(fs.readFileSync(path.join(root,"restore","recovered-from-web",root.replace(/^\//,""),"fixture","proof.txt"),"utf8"),"Web recovery proof\n");
  const result=await page.evaluate(async()=>Promise.all(["init","backup","prune"].map(async kind=>{
   const r=await fetch("/v1/jobs",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({repository:"backup",kind,...(kind==="backup"?{source:"/tmp"}:{})})});
   return r.status;
  })));
  assert.deepEqual(result,[400,400,400]);
  assert.deepEqual(errors,[]);
  console.log("PASS browser recovery: wrong password rejected, existing snapshot recovered byte-for-byte, mutations blocked");
 }finally{await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1;});
