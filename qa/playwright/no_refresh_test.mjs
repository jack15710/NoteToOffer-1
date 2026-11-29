import { chromium } from 'playwright';
const BASE='http://127.0.0.1:18090', TOKEN='testtok';
const browser = await chromium.launch({ channel: 'chrome', headless: true });
const ctx = await browser.newContext({ viewport:{width:1280,height:900}, extraHTTPHeaders:{ Authorization:'Bearer '+TOKEN }});
const page = await ctx.newPage();
await page.goto(BASE+'/admin/platform/ai', {waitUntil:'networkidle'});
await page.evaluate(()=>{ window.__ppMarker='no-reload'; window.scrollTo(0, 320); });
const before = await page.evaluate(()=>({y:window.scrollY, marker:window.__ppMarker, url:location.href}));
// 1) 正常保存：改第一行 temperature
const row = page.locator('.pp-card table tr').nth(1);
await row.locator('input[name=temperature]').fill('0.55');
await row.locator('button.pp-btn').first().click();
await page.waitForTimeout(1400);
const after = await page.evaluate(()=>({y:window.scrollY, marker:window.__ppMarker, url:location.href}));
const toast = await page.locator('#ppToast').innerText().catch(()=> '');
const tempVal = await page.locator('.pp-card table tr').nth(1).locator('input[name=temperature]').inputValue();
console.log('SAVE | url same:', before.url===after.url, '| no reload:', after.marker==='no-reload', '| y:', before.y,'->',after.y, '| toast:', JSON.stringify(toast.slice(0,80)), '| temp:', tempVal);
// 2) 错误用法：Key 填到 api_key_env
const row2 = page.locator('.pp-card table tr').nth(1);
await row2.locator('input[name=api_key_env]').fill('sk-live-TESTONLY0000000000000000.deadbeef0000000000000000000000');
await row2.locator('button.pp-btn').first().click();
await page.waitForTimeout(1400);
const toast2 = await page.locator('#ppToast').innerText().catch(()=> '');
const after2 = await page.evaluate(()=>({marker:window.__ppMarker, url:location.href}));
console.log('BAD ENV | no reload:', after2.marker==='no-reload', '| toast:', JSON.stringify(toast2.slice(0,120)));
await page.screenshot({path:'/tmp/admin_ai_after.png', fullPage:false});
await browser.close();
