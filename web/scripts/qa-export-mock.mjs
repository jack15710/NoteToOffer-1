import { chromium } from "playwright-core";
const BASE = "http://127.0.0.1:3100";
const browser = await chromium.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true, args: ["--no-sandbox"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, acceptDownloads: true });
const page = await context.newPage();
const errors = [];
page.on("console", (m) => { if (m.type() === "error") errors.push(`console: ${m.text()}`); });
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
const account = { id: "acc_demo", username: "demo", email: "demo@example.com", email_verified: true, tier: "free", created_at: new Date().toISOString() };
let quotaRemaining = 0;
let submitBody = null;
let generateBody = null;
let exportPath = null;
await page.route("**/api/auth/me", (r) => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: account }) }));
await page.route("**/api/resume/generate/quota", (r) => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: { generate_remaining: quotaRemaining, tier: quotaRemaining ? "standard" : "free" } }) }));
await page.route("**/api/resume/reviews/demo-full/submit", async (r) => {
  submitBody = r.request().postDataJSON();
  await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: { submission_id: "sub_demo", approved_count: submitBody?.approved_revision_ids?.length || 0, needs_info_count: 0 } }) });
});
await page.route("**/api/resume/reviews/demo-full/generate", async (r) => {
  generateBody = r.request().postDataJSON();
  await r.fulfill({ status: 202, contentType: "application/json", body: JSON.stringify({ ok: true, data: { rewrite_id: "rw_demo", status: "queued", quota_counted: true } }) });
});
await page.route("**/api/resume/rewrites/rw_demo", async (r) => {
  await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: { rewrite_id: "rw_demo", status: "done", full_text: "demo" } }) });
});
await page.route(/\/api\/resume\/rewrites\/rw_demo\/export\?format=pdf$/, async (r) => {
  exportPath = r.request().url();
  await r.fulfill({ status: 200, contentType: "application/pdf", headers: { "Content-Disposition": 'attachment; filename="notetooffer-resume.pdf"' }, body: Buffer.from("%PDF-1.4\n%%EOF\n") });
});

await page.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await page.evaluate((acc) => {
  localStorage.clear();
  localStorage.setItem("nto.tokens.v1", JSON.stringify({ access_token: "demo-access", refresh_token: "demo-refresh" }));
  localStorage.setItem("nto.account.v1", JSON.stringify(acc));
}, account);
await page.goto(`${BASE}/review/?id=demo-full`, { waitUntil: "networkidle" });
await page.locator("h1").first().waitFor({ timeout: 20000 });
// Apply the first ready suggestion (P1summary has no placeholder).
const apply = page.getByRole("button", { name: "Apply", exact: true }).first();
if (await apply.isEnabled()) await apply.click();
await page.getByRole("button", { name: /Preview & export/i }).click();
await page.getByRole("button", { name: "Download PDF" }).click();
await page.getByText(/Web checkout is rolling out|Standard membership/i).waitFor({ timeout: 15000 });
await page.screenshot({ path: "docs/screenshots/export-paywall.png", fullPage: false });
console.log("free paywall ok");

// Paid path
quotaRemaining = 1;
await page.reload({ waitUntil: "networkidle" });
await page.locator("h1").first().waitFor({ timeout: 20000 });
await page.getByRole("button", { name: /Preview & export/i }).click();
const downloadPromise = page.waitForEvent("download", { timeout: 20000 });
await page.getByRole("button", { name: "Download PDF" }).click();
const download = await downloadPromise;
console.log("download", download.suggestedFilename());
console.log("submit", JSON.stringify(submitBody));
console.log("generate", JSON.stringify(generateBody));
console.log("export", exportPath);
console.log("ERRORS", JSON.stringify(errors));
if (!submitBody?.approved_revision_ids?.length) throw new Error("no approved revision ids");
if (!generateBody?.submission_id) throw new Error("no submission id");
if (!exportPath?.includes("format=pdf")) throw new Error("wrong export path");
await browser.close();
