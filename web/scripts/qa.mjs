import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";

const BASE = process.env.BASE || "http://127.0.0.1:3100";
const API = process.env.API || "http://127.0.0.1:18081";
const OUT = process.env.SHOTS || "docs/screenshots";
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch({
  executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});

const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
const page = await context.newPage();
const errors = [];
page.on("console", (msg) => { if (msg.type() === "error") errors.push(`console: ${msg.text()}`); });
page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));

async function shot(name) {
  await page.screenshot({ path: `${OUT}/${name}.png`, fullPage: false });
  console.log("shot", name);
}

// 1. landing
await page.goto(`${BASE}/`, { waitUntil: "networkidle" });
await shot("landing-desktop");
console.log("landing title:", await page.title());

// 2. quick check
await page.goto(`${BASE}/ats-resume-checker/`, { waitUntil: "networkidle" });
await page.getByRole("textbox", { name: "Resume text" }).fill(`Alex Chen
San Francisco, CA | alex.chen@example.com | (415) 555-0123

EXPERIENCE
Software Engineer, Acme Corp (2021 - 2024)
- Built payment reconciliation service processing 50,000 transactions daily, reducing failures from 2% to 0.5%
- Led migration of reporting pipeline to Python and SQL, cutting runtime by 40%
- Partnered with product and design teams to launch three customer-facing features

EDUCATION
B.S. Computer Science, University of California (2017 - 2021)

SKILLS
Python, SQL, JavaScript, React, AWS, Docker, data analysis`);
const jdToggle = page.getByRole("checkbox");
if (await jdToggle.count()) {
  // The JD toggle is the only checkbox on the page.
  await jdToggle.first().check();
  await page.getByRole("textbox", { name: "Job description" }).fill("We are hiring a Senior Software Engineer. Python, SQL, AWS, stakeholder management, A/B testing, leadership, AI/ML.");
}
await page.getByRole("button", { name: /Run the free check/i }).click();
await page.getByText("Your anonymous screening").waitFor({ timeout: 20000 });
await shot("quick-check-result");
const scoreText = await page.locator("text=Overall").count();
console.log("quick check result visible");

// 3. auth via device account for demo editor
const deviceId = "a".repeat(32);
const authRes = await fetch(`${API}/api/auth/device`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ device_id: deviceId, device: "web" }) });
const auth = await authRes.json();
if (!auth?.data?.tokens) throw new Error("device auth failed: " + JSON.stringify(auth));
await page.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await page.evaluate(({ tokens, account }) => {
  localStorage.clear();
  localStorage.setItem("nto.tokens.v1", JSON.stringify(tokens));
  localStorage.setItem("nto.account.v1", JSON.stringify(account));
}, { tokens: auth.data.tokens, account: auth.data.account });

// 4. login/register screenshots (fresh context: no auth)
const anon = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const anonPage = await anon.newPage();
await anonPage.goto(`${BASE}/login/`, { waitUntil: "networkidle" });
await anonPage.screenshot({ path: `${OUT}/login.png`, fullPage: false });
await anonPage.goto(`${BASE}/register/`, { waitUntil: "networkidle" });
await anonPage.screenshot({ path: `${OUT}/register.png`, fullPage: false });
await anonPage.goto(`${BASE}/pricing/`, { waitUntil: "networkidle" });
await anonPage.screenshot({ path: `${OUT}/pricing.png`, fullPage: false });
await anon.close();

// 4b. account page
await page.goto(`${BASE}/account/`, { waitUntil: "networkidle" });
await page.getByText("Your account.").waitFor({ timeout: 15000 });
await page.screenshot({ path: `${OUT}/account.png`, fullPage: false });

// 5. demo editor
await page.goto(`${BASE}/review/?id=demo-full`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Resume blocks" }).waitFor({ timeout: 20000 });
await shot("editor-desktop");

// placeholder gate: apply E002
const card = page.locator("article").filter({ hasText: "The outcome is strong" }).first();
await card.getByRole("button", { name: "Apply" }).click();
await page.getByText("Facts to confirm").waitFor({ timeout: 5000 });
const exportBtn = page.getByRole("button", { name: /placeholder.*block export/i }).first();
console.log("export blocked button count:", await exportBtn.count());
await page.getByLabel("Value for [CONFIRM: hours per week]").fill("6");
await page.getByRole("button", { name: "Fill" }).first().click();
await page.waitForTimeout(800);
const exportReady = page.getByRole("button", { name: /Preview & export/i }).first();
console.log("export ready count:", await exportReady.count());
await shot("editor-after-placeholder");

// undo
await page.getByRole("button", { name: "Undo" }).first().click();
await page.waitForTimeout(300);
console.log("undo clicked");

// 6. report demo
await page.goto(`${BASE}/report/?id=demo-full`, { waitUntil: "networkidle" });
await page.getByText("What the panel found").waitFor({ timeout: 20000 });
await shot("report-desktop");

// 7. direction gate (mock multiple)
await page.goto(`${BASE}/app/`, { waitUntil: "networkidle" });
await page.route("**/api/resume/direction-check", async (route) => {
  await route.fulfill({
    status: 200,
    contentType: "application/json",
    body: JSON.stringify({ ok: true, data: { kind: "multiple", directions: [
      { raw: "software engineer", normalized_title: "Software Engineer", level: "mid", confidence: "high" },
      { raw: "product manager", normalized_title: "Product Manager", level: "mid", confidence: "high" },
    ], needs_choice: true, normalized_title: "", note: "Two distinct occupations were detected." } }),
  });
});
await page.getByLabel("Resume text").fill("Alex Chen\nSan Francisco, CA | alex.chen@example.com | (415) 555-0123\n\nEXPERIENCE\nSoftware Engineer, Acme Corp (2021 - 2024)\n- Built payment reconciliation service processing 50,000 transactions daily, reducing failures from 2% to 0.5%\n\nEDUCATION\nB.S. Computer Science, University of California\n\nSKILLS\nPython, SQL, AWS");
await page.getByLabel("Target role").fill("software engineer or product manager");
await page.getByRole("button", { name: "Check direction" }).click();
await page.getByText("More than one direction was detected").waitFor({ timeout: 10000 });
const startBtn = page.getByRole("button", { name: /Start full review/i });
console.log("start disabled before choice:", await startBtn.isDisabled());
await page.getByRole("radio").first().check();
await page.getByRole("button", { name: /Use the selected direction/i }).click();
await page.getByText(/Direction confirmed:/).waitFor({ timeout: 5000 });
console.log("start disabled after choice:", await startBtn.isDisabled());
await shot("direction-gate");

// 7b. full wizard submit: similarity confirmation → mocked review id → demo editor
let createCalls = 0;
await page.route("**/api/resume/reviews", async (route) => {
  if (route.request().method() !== "POST") return route.continue();
  createCalls += 1;
  if (createCalls === 1) {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ ok: true, data: { requires_confirmation: true, message: "This resume is very similar to a review you already ran.", similar_to: { review_id: "rv_old" } } }),
    });
  } else {
    await route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({ ok: true, data: { review_id: "demo-created", status: "queued", estimated_seconds: 480 } }),
    });
  }
});
await startBtn.click();
await page.getByRole("heading", { name: "A similar review already exists" }).waitFor({ timeout: 15000 });
await page.getByRole("button", { name: "Run anyway" }).click();
await page.waitForURL(/\/review\/?\?id=demo-created/, { timeout: 30000 });
await page.getByRole("heading", { name: "Resume blocks" }).waitFor({ timeout: 20000 });
console.log("wizard submit + similarity confirmation reached editor");
await shot("wizard-submit-editor");

// 8. mobile screenshots
const mobile = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
const mp = await mobile.newPage();
await mp.goto(`${BASE}/`, { waitUntil: "networkidle" });
await mp.screenshot({ path: `${OUT}/landing-mobile.png`, fullPage: false });
await mp.goto(`${BASE}/ats-resume-checker/`, { waitUntil: "networkidle" });
await mp.screenshot({ path: `${OUT}/ats-resume-checker-mobile.png`, fullPage: false });
await mp.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await mp.evaluate(({ tokens, account }) => {
  localStorage.setItem("nto.tokens.v1", JSON.stringify(tokens));
  localStorage.setItem("nto.account.v1", JSON.stringify(account));
}, { tokens: auth.data.tokens, account: auth.data.account });
await mp.goto(`${BASE}/review/?id=demo-full`, { waitUntil: "networkidle" });
await mp.getByText("Resume blocks").waitFor({ timeout: 20000 });
await mp.screenshot({ path: `${OUT}/editor-mobile.png`, fullPage: false });

console.log("ERRORS:", JSON.stringify(errors, null, 2));
await browser.close();
