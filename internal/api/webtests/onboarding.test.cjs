"use strict";
const assert=require("node:assert/strict");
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
  await page.locator("#account-confirm").fill("synthetic-wrong-password");
  await page.locator("#unlock-submit").click();
  await text("status","Passwords do not match");
  await page.locator("#account-confirm").fill("synthetic-local-password");
  const dismissed=page.waitForEvent("dialog").then(async dialog=>{
   assert.match(dialog.message(),/original TeraBeckup password/);await dialog.dismiss();
  });
  await Promise.all([dismissed,page.locator("#unlock-submit").click()]);
  assert.equal(await page.locator("#account-confirm").isVisible(),true);
  page.once("dialog",dialog=>dialog.accept());
  await page.locator("#unlock-submit").click();
  await page.locator("#setup-mode").waitFor();
  assert.equal(await page.locator("#password").isVisible(),false);
  assert.match(await page.locator("#account-recovery-note").textContent(),/do not need a second password/);
  assert.equal(await page.locator("#finish").isVisible(),false);
  await page.locator("#setup-mode").selectOption("new");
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
  console.log("PASS create account, finish setup, automatically open dashboard and preserve session across reload");
 }finally{await browser.close();}
}
main().catch(e=>{console.error(e.message);process.exitCode=1;});
