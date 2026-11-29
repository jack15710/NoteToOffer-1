import { chromium } from 'playwright';
const BASE = process.env.BASE_URL ?? 'http://127.0.0.1:18080';
const TOKEN = process.env.ADMIN_TOKEN ?? '';
const OUT = process.env.OUT ?? '/tmp/pp-shots';
import fs from 'fs';
fs.mkdirSync(OUT, { recursive: true });
const pages = [
  ['overview', '/admin/os/overview'],
  ['content', '/admin/content'],
  ['plans', '/admin/os/plans'],
  ['tasks', '/admin/os/tasks'],
  ['product_skus', '/admin/product/skus'],
  ['product_journey', '/admin/product/journey'],
  ['product_templates', '/admin/product/templates'],
  ['platform_ai', '/admin/platform/ai'],
  ['platform_prompts', '/admin/platform/prompts'],
  ['platform_flow', '/admin/platform/flow?line=student'],
  ['platform_channels', '/admin/platform/channels'],
  ['platform_sources', '/admin/platform/sources'],
  ['platform_compliance', '/admin/platform/compliance'],
  ['data', '/admin/data'],
  ['system_team', '/admin/system/team'],
  ['system_releases', '/admin/system/releases'],
  ['system_tenants', '/admin/system/tenants'],
  ['system_archive', '/admin/system/archive'],
];
const browser = await chromium.launch({ channel: 'chrome', headless: true });
const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, extraHTTPHeaders: { Authorization: 'Bearer ' + TOKEN } });
const page = await ctx.newPage();
for (const [name, path] of pages) {
  try {
    await page.goto(BASE + path, { waitUntil: 'networkidle', timeout: 30000 });
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${OUT}/admin_${name}.png`, fullPage: true });
    console.log('OK', name, page.url());
  } catch (e) {
    console.log('FAIL', name, String(e).slice(0, 120));
  }
}
await browser.close();
