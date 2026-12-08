"use strict";
const assert=require("node:assert/strict");
const fs=require("node:fs");
const {chromium}=require("playwright");
const base="http://127.0.0.1:18082";
async function main(){
 const browser=await chromium.launch(process.env.TB_CHROMIUM?{executablePath:process.env.TB_CHROMIUM}:{});
 const page=await browser.newPage();
 const errors=[];
 page.on("pageerror",e=>errors.push(e.message));
 const text=(id,expected)=>page.waitForFunction(([id,expected])=>document.getElementById(id)?.textContent.includes(expected),[id,expected]);
 try{
  await page.goto(base);
  await text("unlock-title","Create your local");
  await page.locator("#account-name").fill("luka-test");
  await page.locator("#token").fill("synthetic-local-password");
  await page.locator("#unlock-submit").click();
  await text("status","TeraBox verified");
  assert.equal(await page.locator("#password").isVisible(),false);
  assert.equal(await page.locator("#finish").isDisabled(),true);
  const [download]=await Promise.all([page.waitForEvent("download"),page.locator("#download-kit").click()]);
  assert.equal(download.suggestedFilename(),"terabeckup-recovery.json");
  const kit=JSON.parse(fs.readFileSync(await download.path(),"utf8"));
  assert.equal(kit.format,"terabeckup-recovery-v1");
  assert.match(kit.repository,/^rclone:terabox:TeraBeckup\/[a-f0-9]{32}$/);
  assert.match(kit.restic_password,/^[A-Za-z0-9_-]{43}$/);
  assert.notEqual(kit.restic_password,"synthetic-local-password");
  await page.locator("#kit-saved").check();
  await page.locator("#finish").click();
  await text("connection","Connected");
  assert.equal(await page.locator("#app").isVisible(),true);
  assert.equal(await page.locator("#login").isVisible(),false);
  assert.equal(await page.evaluate(()=>localStorage.length+sessionStorage.length),0);
  await page.reload();
  await text("connection","Connected");
  await page.locator("#logout").click();
  await text("login-title","Sign in");
  await page.locator("#account-name").fill("luka-test");
  await page.locator("#token").fill("synthetic-local-password");
  await page.locator("#login-form button").click();
  await text("connection","Connected");
  assert.deepEqual(errors,[]);
  console.log("PASS create account, export a separate recovery file, automatically open dashboard and preserve session across reload");
 }finally{await browser.close();}
}
main().catch(e=>{console.error(e.message);process.exitCode=1;});
