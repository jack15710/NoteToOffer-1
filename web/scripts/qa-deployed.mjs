import { chromium } from "playwright-core";
const BASE = "https://notetooffer-web.pages.dev";
const browser = await chromium.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const page = await context.newPage();
const errors = [];
page.on("console", (m) => { if (m.type() === "error") errors.push(`console: ${m.text()}`); });
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("response", (r) => { if (r.status() >= 400) errors.push(`response ${r.status()}: ${r.url()}`); });

await page.goto(`${BASE}/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: /Know what to fix/i }).waitFor({ timeout: 30000 });
const bg = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
console.log("home bg", bg);
await page.screenshot({ path: "docs/screenshots/deployed-home.png", fullPage: false });

await page.goto(`${BASE}/ats-resume-checker`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: /Free ATS resume checker/i }).waitFor({ timeout: 30000 });
const h1 = await page.locator("h1").first().innerText();
console.log("tool h1", h1);
await page.screenshot({ path: "docs/screenshots/deployed-ats-checker.png", fullPage: false });

await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: /Welcome back/i }).waitFor({ timeout: 30000 });
await page.screenshot({ path: "docs/screenshots/deployed-login.png", fullPage: false });

console.log("ERRORS", JSON.stringify(errors));
await browser.close();
