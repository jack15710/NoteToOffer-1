import { chromium } from 'playwright';
const B='http://127.0.0.1:18105', T='ft';
const br=await chromium.launch({channel:'chrome',headless:true});
const ctx=await br.newContext({viewport:{width:1400,height:900},extraHTTPHeaders:{Authorization:'Bearer '+T}});
const p=await ctx.newPage();
p.on('pageerror', e=>console.log('PAGE ERR:', String(e).slice(0,160)));
p.on('request', r=>{ if(r.url().includes('/admin/platform/ai/models/')) console.log('REQ', r.method(), r.url().replace(B,'')); });
await p.goto(B+'/admin/platform/ai',{waitUntil:'networkidle'});
// 模拟 Safari 把表格里的 <form> 丢掉：删掉所有 tr 内外的 form
await p.evaluate(()=>{ document.querySelectorAll('form').forEach(f=>f.remove()); });
const name=p.locator('input[name=name][value="智谱 · GLM-5.3-Flash"]').first();
const row=name.locator('xpath=ancestor::tr');
await row.locator('input[name=api_key]').fill('sk-noform-test-1111111111111111');
await row.locator('button.pp-btn').first().click();
await p.waitForTimeout(1500);
console.log('TOAST:', JSON.stringify(await p.locator('#ppToast').innerText().catch(()=> '')));
await br.close();
