import { chromium } from "playwright-core";
const BASE = "http://127.0.0.1:3100";
const API = "http://127.0.0.1:18081";
const browser = await chromium.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true, args: ["--no-sandbox"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
const page = await context.newPage();
const errors = [];
page.on("console", (m) => { if (m.type() === "error") errors.push(m.text()); });
page.on("pageerror", (e) => errors.push(e.message));

const auth = await (await fetch(`${API}/api/auth/device`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ device_id: "c".repeat(32), device: "web" }) })).json();
await page.goto(`${BASE}/`, { waitUntil: "domcontentloaded" });
await page.evaluate(({ tokens, account }) => {
  localStorage.clear();
  localStorage.setItem("nto.tokens.v1", JSON.stringify(tokens));
  localStorage.setItem("nto.account.v1", JSON.stringify(account));
}, { tokens: auth.data.tokens, account: auth.data.account });
await page.goto(`${BASE}/review/?id=demo-full`, { waitUntil: "networkidle" });
await page.getByRole("heading", { name: "Resume blocks" }).waitFor({ timeout: 20000 });

// keyboard shortcuts
await page.keyboard.press("Meta+Enter");
await page.getByRole("heading", { name: "Watermarked preview" }).waitFor({ timeout: 5000 });
await page.keyboard.press("Escape");
await page.waitForTimeout(300);
await page.keyboard.press("Meta+s");
await page.getByText("Saved locally.").waitFor({ timeout: 5000 });
console.log("shortcuts ok");

// column resize
const grid = page.locator("div.overflow-hidden.rounded-card").first();
const before = await grid.getAttribute("style");
const handle = page.getByRole("separator", { name: "Resize suggestions panel" });
const box = await handle.boundingBox();
if (!box) throw new Error("resizer not found");
await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
await page.mouse.down();
await page.mouse.move(box.x + 80, box.y + box.height / 2, { steps: 5 });
await page.mouse.up();
await page.waitForTimeout(200);
const after = await grid.getAttribute("style");
console.log("grid before", before, "after", after, "changed", before !== after);

// history drawer
await page.getByRole("button", { name: "History" }).click();
await page.getByRole("heading", { name: "Edit history" }).waitFor({ timeout: 5000 });
await page.screenshot({ path: "docs/screenshots/editor-history.png", fullPage: false });
await page.getByRole("button", { name: "Close", exact: true }).last().click();

// apply a suggestion then check history entry
const card = page.locator("article").filter({ hasText: "The summary is generic" }).first();
await card.getByRole("button", { name: "Apply", exact: true }).click();
await page.waitForTimeout(400);
await page.getByRole("button", { name: "History" }).click();
await page.getByText("Applied E001").waitFor({ timeout: 5000 });
console.log("history entry ok");
await page.screenshot({ path: "docs/screenshots/editor-history-applied.png", fullPage: false });
await page.getByRole("button", { name: "Close", exact: true }).last().click();
await page.screenshot({ path: "docs/screenshots/editor-desktop.png", fullPage: false });
console.log("ERRORS", JSON.stringify(errors));
await browser.close();
