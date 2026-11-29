import { chromium } from "playwright-core";

const BASE = "http://127.0.0.1:3100";
const API = "http://127.0.0.1:18081";
const OUT = "docs/screenshots";
const browser = await chromium.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const page = await context.newPage();
const errors = [];
page.on("console", (m) => { if (m.type() === "error") errors.push(`console: ${m.text()}`); });
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("response", (r) => { if (r.status() >= 400) errors.push(`response ${r.status()}: ${r.url()}`); });

const auth = await (await fetch(`${API}/api/auth/device`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ device_id: "f".repeat(32), device: "web" }) })).json();
await page.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await page.evaluate(({ tokens, account }) => {
  localStorage.clear();
  localStorage.setItem("nto.tokens.v1", JSON.stringify(tokens));
  localStorage.setItem("nto.account.v1", JSON.stringify(account));
}, { tokens: auth.data.tokens, account: auth.data.account });

// --- interview: mock create/session/answer/finish ---
let createBody = null;
await page.route("**/api/interview/sessions", async (route) => {
  if (route.request().method() !== "POST") return route.continue();
  createBody = route.request().postDataJSON();
  await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: {
    session: { id: "iv_demo", mode: "quick", type: "mini", state: "asking", q_total: 4, q_index: 0, remaining_sec: 180, round: "quick", seat_name: "Ruth · Gatekeeper" },
    first: { qid: "q1", question: "Tell me about a project you owned end to end.", intent: "ownership" },
  } }) });
});
await page.route("**/api/interview/sessions/iv_demo", async (route) => {
  await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: {
    session: { id: "iv_demo", mode: "quick", type: "mini", state: "asking", q_total: 4, q_index: 0, remaining_sec: 170, round: "quick", seat_name: "Ruth · Gatekeeper" },
    progress: { answered: 0, total: 4 },
    question: { qid: "q1", question: "Tell me about a project you owned end to end.", intent: "ownership" },
  } }) });
});
await page.route("**/api/interview/sessions/iv_demo/answer", async (route) => {
  await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: {
    session_id: "iv_demo", answered_qid: "q1", next: "question",
    question: { qid: "q2", question: "What did you measure, and what changed?", intent: "impact" },
    progress: { answered: 1, total: 4 },
  } }) });
});
await page.route("**/api/interview/sessions/iv_demo/finish", async (route) => {
  await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: {
    rubric: "rubric_v1", verdict: "Strong signal", score: 78, score_display: 78,
    summary: "Ownership is clear; add one more measured outcome.",
    dimensions: [{ dim: "ownership", name: "Ownership", level: "strong", score: 82 }],
    pressure_index: { level: "low" },
    answers: [{ qid: "q1", question: "Tell me about a project you owned end to end.", answer: "I led the reconciliation rebuild.", score: 80, comment: "Concrete ownership." }],
    generated_at: new Date().toISOString(),
  } }) });
});

await page.goto(`${BASE}/interview/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Rehearse the conversation." }).waitFor({ timeout: 20000 });
await page.getByRole("button", { name: /Start quick interview/i }).click();
await page.waitForURL(/\/interview\/session\/?\?id=iv_demo/, { timeout: 20000 });
await page.getByLabel("Your answer").fill("I owned the reconciliation rebuild end to end and ran the rollout.");
await page.getByRole("button", { name: "Submit answer" }).click();
await page.getByText("What did you measure, and what changed?").waitFor({ timeout: 15000 });
await page.getByRole("button", { name: /Finish & report/i }).click();
await page.getByText("Strong signal").waitFor({ timeout: 15000 });
await page.screenshot({ path: `${OUT}/p1-interview-report.png`, fullPage: false });
console.log("interview create body:", JSON.stringify(createBody));
console.log("interview flow ok");
if (createBody?.text_only !== true) throw new Error("text_only missing");
if ("audio_b64" in (createBody || {})) throw new Error("audio_b64 sent");

// --- promo: compression + mocked claim ---
let claimRequests = 0;
await page.route("**/api/promo/claim/post", async (route) => {
  claimRequests += 1;
  await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true, data: { ok: true, status: "queued", claim_id: "pc_qa_demo" } }) });
});
await page.goto(`${BASE}/promo/`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Share the tool. Earn credits." }).waitFor({ timeout: 20000 });
await page.locator('input[type="file"]').setInputFiles("docs/screenshots/p1-jobs.png");
await page.locator('img[alt="Screenshot 1"]').waitFor({ timeout: 20000 });
const dims = await page.locator('img[alt="Screenshot 1"]').evaluate((img) => ({ w: img.naturalWidth, h: img.naturalHeight }));
console.log("compressed image dimensions:", dims);
await page.getByRole("button", { name: /Submit for review/i }).click();
await page.getByText(/Claim pc_qa_demo submitted/i).waitFor({ timeout: 15000 });
await page.screenshot({ path: `${OUT}/p1-promo-claim.png`, fullPage: false });
console.log("promo claim ok, requests:", claimRequests);
if (dims.w > 1600 || dims.h > 1600) throw new Error("image not compressed to <=1600px");

console.log("ERRORS", JSON.stringify(errors));
await browser.close();
