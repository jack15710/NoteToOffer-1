import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";

const BASE = "http://127.0.0.1:3100";
const API = "http://127.0.0.1:18081";
const OUT = "docs/screenshots";
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const page = await context.newPage();
const errors = [];
page.on("console", (m) => { if (m.type() === "error") errors.push(`console: ${m.text()}`); });
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("response", (r) => { if (r.status() >= 400) errors.push(`response ${r.status()}: ${r.url()}`); });

const auth = await (await fetch(`${API}/api/auth/device`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ device_id: "d".repeat(32), device: "web" }) })).json();
await page.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await page.evaluate(({ tokens, account }) => {
  localStorage.clear();
  localStorage.setItem("nto.tokens.v1", JSON.stringify(tokens));
  localStorage.setItem("nto.account.v1", JSON.stringify(account));
}, { tokens: auth.data.tokens, account: auth.data.account });

// Journal create
await page.goto(`${BASE}/journal/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Keep the receipts." }).waitFor({ timeout: 20000 });
const unique = `Web P1 QA entry ${Date.now()}`;
await page.locator("#journal-draft").fill(unique);
await page.getByRole("button", { name: "Add entry" }).click();
await page.getByText(unique, { exact: false }).first().waitFor({ timeout: 20000 });
await page.screenshot({ path: `${OUT}/p1-journal.png`, fullPage: false });
console.log("journal create ok");

// Coach via first Ask AVA link
const ask = page.getByRole("link", { name: /Ask AVA/i }).first();
if (await ask.count()) {
  await ask.click();
  await page.getByText("Source entry").waitFor({ timeout: 20000 });
  await page.screenshot({ path: `${OUT}/p1-coach.png`, fullPage: false });
  console.log("coach ok");
} else {
  console.log("coach link missing");
}

// Jobs
await page.goto(`${BASE}/jobs/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Roles ranked around your resume." }).waitFor({ timeout: 20000 });
await page.screenshot({ path: `${OUT}/p1-jobs.png`, fullPage: false });
console.log("jobs ok");

// Promo
await page.goto(`${BASE}/promo/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Share the tool. Earn credits." }).waitFor({ timeout: 20000 });
await page.screenshot({ path: `${OUT}/p1-promo.png`, fullPage: false });
console.log("promo ok");

// Interview
await page.goto(`${BASE}/interview/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Rehearse the conversation." }).waitFor({ timeout: 20000 });
await page.screenshot({ path: `${OUT}/p1-interview.png`, fullPage: false });
console.log("interview ok");
const bodyText = await page.locator("body").innerText();
console.log("text-only banner:", bodyText.includes("Text only"));
console.log("ERRORS", JSON.stringify(errors));
await browser.close();
