"use strict";
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const {chromium}=require("playwright");
const root=process.env.TB_SETUP_ROOT;
const base="http://127.0.0.1:18081";
const token=fs.readFileSync(path.join(root,"token"),"utf8").trim();
async function main(){
 const browser=await chromium.launch(process.env.TB_CHROMIUM?{executablePath:process.env.TB_CHROMIUM}:{});
 const page=await browser.newPage({viewport:{width:390,height:844}});
 const errors=[];
 page.on("pageerror",e=>errors.push(e.message));
 const notice=expected=>page.waitForFunction(expected=>document.querySelector("#status").textContent.includes(expected),expected);
 const unlock=async value=>{await page.locator("#token").fill(value);await page.locator("#unlock button").click();};
 const password="TEST-wizard-recovery-123";
 try{
  await page.goto(base);
  await unlock("wrong-token-for-fixture-only-123");
  await notice("Invalid API token");
  await unlock(token);
  await notice("TeraBox verified");
  assert.equal(await page.locator("#source").textContent(),path.join(root,"source"));
  await page.locator("#password").fill(password);
  await page.locator("#confirm").fill("different-test-password");
  await page.locator("#finish").click();
  await notice("Passwords do not match");
  await page.locator("#confirm").fill(password);
  await page.locator("#finish").click();
  await notice("Settings saved. No backup has run.");
  assert.equal(await page.locator("#password").inputValue(),"");
  assert.equal(await page.evaluate(()=>localStorage.length+sessionStorage.length),0);
  const state=path.join(root,"state");
  const cfg=JSON.parse(fs.readFileSync(path.join(state,"engine.json"),"utf8"));
  assert.deepEqual(cfg.repositories[0].source_roots,[path.join(root,"source")]);
  assert.equal(fs.readFileSync(cfg.repositories[0].password_file,"utf8"),password+"\n");
  assert.equal(fs.existsSync(path.join(state,"jobs.sqlite")),false);
  assert.equal((await page.request.post(base+"/v1/jobs",{headers:{Authorization:"Bearer "+token},data:{kind:"backup"}})).status(),404);
  await page.reload();await unlock(token);await notice("Settings saved.");
  assert.equal(await page.locator("#finish").isDisabled(),true);
  assert.deepEqual(errors,[]);
  console.log("PASS setup in Chromium: authentication, matching password, config generation, reload and no job routes");
 }finally{await browser.close();}
}
main().catch(e=>{console.error(e.message);process.exitCode=1;});
