# PivotPath v3.14.1 Delivery Report (Blocking Fixes & Metric Unification)

> Reconciliation basis: "PivotPath Requirements v3.14.1 — Blocking Fixes & Metric Unification (with v3.15 preview)" (Batches A-E, 23 release-gate items / Batch F, 6 discretionary items / Batch G, 4 forbidden items).
> Worktree: `pivotpath-v3.14.1-full-mac/` (copied from the all-green v3.14.0-hotfix4 tree, including hotfixes 1-4).
> Regression gate: **54-assertion regression all green + 50 new assertions all green** (requirement floor: 18) + swift_lint 35 Swift + 26 shell all green + go vet clean + go test green.
> Server changed → **darwin/arm64 rebuilt** (`onekey/pivotpath-server-darwin-arm64`, fingerprint v3.14.1).

---

## 0. Summary

| Batch | Items | Status |
|---|---|---|
| A Blocking | 7 | ✅ all done |
| B Money semantics | 4 | ✅ all done |
| C Metric unification | 4 | ✅ all done |
| D Flow closure | 6 | ✅ all done (D1 extended from "two spots" to three, see §4) |
| E Contract hardening | 2 | ✅ all done (suite caught 2 legacy contract defects, fixed in-flight) |
| F Takeaway candidates | 6 | Took 2 (F3/F5) · Deferred 4 (F1/F2/F4/F6, reasons in §6) |
| G v3.15 features | 4 | ⛔ Zero implementation (red-line grep re-scan clean, §7) |

## 1. Batch A — Blocking (7/7 ✅)

- **A1** `BuyBox` empty struct (`AppState.swift`) — envelope `ok` lives outside `data`; the old `let ok: Bool` turned every successful purchase into a BAD_ENVELOPE error. Verified by contract assertion E2-3 (PurchaseResult 6 keys).
- **A2** `ensureDigState` now refreshes unconditionally (+ latestDig fallback fetch).
- **A3** `finishReported` writes the terminal box back to `app.digState`.
- **A4** `needsDigGuard` honors `latestDig` (reported report present → pass).
- **A5** Plan-detail sheet now wrapped in `NavigationStack` — the "Start a live session with this JD" button is no longer dead.
- **A6** Version-history three exits tier-gated for free accounts: history strips `full_text` on resume_1/2 rows (original/user_import untouched), row export → 403 ENTITLEMENT_MISSING, cross-version diff returns stats only (`DiffResult.Blocks` now `omitempty` — no null key sent to free tier).
- **A7** Purchase anti-abuse: same-account-same-SKU 60s dedupe window returning the first receipt with `already_owned=true`; founding slot consumed only on first-ever subscription (renewals keep locked_price, no extra slot); 10 purchases/hour rate limit → 429 RATE_LIMITED (dedupe hits don't count).

Bug 3 (80→80) disappears with A2-A4 as the requirement predicted; its two display quirks are covered by C3/C4.

## 2. Batch B — Money Semantics (4/4 ✅)

- **B1** sprint_pack consumable: buying while seats unused → 409 ALREADY_OWNED, no purchase row; buy-after-exhaustion re-stacks seats. Engineering decision: the rejection check sits **before** the dedupe window and rate limit — otherwise the same state answers 200 inside the 60s window and 409 outside (inconsistent semantics); rejections don't consume rate-limit budget.
- **B2** Sold-out founding switches to the real price ¥89.7/quarter: `res.Price = StandardQuarterly()`, purchases row stores the same amount, and the iOS paywall price line now leads with the restore price ("¥89.7/季（≈ ¥29.9/月）· founding 名额已满") instead of the misleading ¥29.7.
- **B3** Failed digs refund the free quota: the dig_free ledger row is deleted on failure (idempotent, no-op for paid digs).
- **B4** "Restore purchases" real fork: refresh entitlements → paid shows receipt; still-free shows an honest "no purchases to restore" with an email-binding hint. Dead `restored` state var removed.

## 3. Batch C — Metric Unification (4/4 ✅)

- **C1** `DigReport` decodes `scores_display` + unified accessors `resumeDisplay/abilityDisplay` (integer) and `resumeDisplay1/abilityDisplay1` (1 decimal) — server value first, client mirror fallback.
- **C2** Growth tab's four raw-score spots switched to the unified accessors **plus a server-side change**: `/api/growth/reverify` now emits `scores_display` with the same formula as the dig report (`Round1(Smooth(raw,5,sm))`) — the forked score exit had no display track until now.
- **C3** Both captions floor the confirmed bonus (0.9 shows as +0, never rounds up to +1) and use the smoothed baseline.
- **C4** Checkup page score bar shows 1 decimal (aligned with the 1+1 score bar style).

## 4. Batch D — Flow Closure (6/6 ✅)

- **D1** Three real restarts (requirement named two): ① dig failure card POSTs an empty-payload start → server `restartLatestFailed` reuses the failed dig's inputs, no second quota charge (a NOT-NULL constraint on `error` silently broke the UPDATE — fixed to `error=''`); ② 1+1 failure card POSTs oneplus1 for a new job; ③ interview report error state gets a "Regenerate report" button (POST finish is idempotent + reload) — the room page's comment claimed this retry existed; it didn't.
- **D2** `AppState.resetScopedState()` clears tier/latestDig/digState/paywall/draft-gate plus deep-link residues (`pendingTab`/`pendingInterviewLaunch`); login success and signOut share the list.
- **D3** `scoresSnap` gains the `ability` key (report's snap.A0) — re-digging a pasted 1+1 resume no longer zeroes the ability score.
- **D4** Tail CTA copy → honest "去开一场模拟面试 →" and it sets `pendingInterviewLaunch` alongside the tab switch. Deviation note: the requirement suggested consuming the flag in `InterviewHomeView.onAppear`; we reuse the existing `InterviewTabView.onReceive` hub consumer (A0 rule 5's established deep-link center, same as the Growth entry card) — identical observable behavior, and it avoids the "already on the tab, onAppear never fires" trap.
- **D5** Entrance convergence phase 1: PasteResumeView (the single dig-input host for all 4 tabs' 6 entries) auto-detects a running dig and jumps straight to resume-view; copy unified to two patterns ("开始第一次深挖" / view-status); false-exit guard cards switch to "查看最新报告 →" when a report exists. Legacy strings wiped repo-wide (assertion-enforced).
- **D6** Unfinished interview sessions get a terminal state: server List sweeps asking/finished older than 2h into `abandoned`; new `DELETE /api/interview/sessions/{sid}` voids (soft-delete, list-filtered, unfinished only). iOS: unfinished rows open an InterruptedSessionView (question count / answered count / explanation / void button) — no more 404 dead rows. Session resume stays in v3.15 (FR-G3).

## 5. Batch E — Contract Hardening (2/2 ✅)

- **E1** Draft-save response now includes `"text"` — the "saving…" spinner no longer hangs forever.
- **E2** `qa_v3141_local.py` contract-assertion suite: `contract_ok(payload, keys)` primitive over 10 endpoints (the 8 named + oneplus1/status + resume/history row-level), plus a drill that deletes 5 key fields from captured payloads and proves the same function goes red 5/5. **The suite immediately caught two legacy defects, both fixed**: (1) `entitlements: null` for fresh accounts (Go nil slice) broke iOS's non-optional array decode — now always `[]`; (2) ALREADY_OWNED was remapped onto the INTERNAL error code — now its own `CodeAlreadyOwned`.

## 6. Batch F — Disposition (took 2 / deferred 4)

- **F1/F2 deferred**: both need NavigationStack path bindings hoisted to the Tab level (navigation restructure). The multi-`navigationDestination` claim is partially stale on iOS 17+; current behavior verified reachable; full pop-to-root lands with the same restructure in v3.15.
- **F3 taken**: Report selection now filters `state='reported'` — one failed dig no longer poisons checkup/1+1/view/export/ondemand. Assertion: with a failed dig present, the report endpoint still returns the latest reported one.
- **F4 deferred**: refactoring DirectionReportView's frozen-constructor snapshot to read `app.latestDig` touches 12 consumption sites; pairs naturally with v3.15 FR-G1's report annotation.
- **F5 taken**: `deepdig.New()` sweeps orphaned digging/fire1_done rows to failed (with a retry-pointing message) **and refunds their dig_free ledger rows** — server restarts no longer leave forever-spinning digs or a misfiring 10-minute start lock.
- **F6 deferred**: the requirement itself suggests bundling it with v3.15 FR-G2/G3 (read-only review mode shares machinery with session resume).

## 7. Batch G — v3.15 Features (4/4 ⛔ zero implementation)

Repo-wide grep for the red-line features comes back clean; the changed-file list (12 iOS + 10 server) contains none of them. The tail CTA was made honest per the requirement; the real "carry your new resume" wiring is v3.15 FR-G1.

## 8. New Assertions (50, all green; floor was 18)

P0 boot (3) · P1 contract suite (10, incl. the red drill) · P2 money (8) · P3 dig pipeline (9) · P4 interview terminal states (4) · P5 free-tier gating (3) · P6 reverify display (1) · P7 iOS static (8, incl. copy-wipe assertions). Regression: `qa_v3140_local.py` 54/54 green against the v3.14.1 binary (health assertion widened to `v3.14.*` as the in-tree baseline; the other 53 unchanged).

## 9. Engineering Disciplines (requirement §8)

Single source of truth (state fetches write back `digState`); every retry re-issues a request; every response-shape change shipped with a same-PR contract assertion.

## 10. Deliverables

1. `pivotpath-v3.14.1-full-mac.zip` (no spaces, no sequence numbers)
2. This report + Chinese original
3. README v3.14.1 section + onekey/VERSION.txt entry + check.sh fingerprint v3.14.1
4. onekey synced: rebuilt darwin/arm64 binary; config/scripts unchanged (no config deltas)
5. iOS changed files (12): Models / AppState / PivotPathApp / PaywallView / GrowthView / DirectionReportView / DigAnimationView / PasteResumeView / OnePlusOneResumeView / InterviewTabView / InterviewReportView / PathsView

## 11. Known Boundaries (honest disclosure)

- No Xcode in the sandbox: iOS verified via swift_lint (35+26), repo-wide grep sweeps, and package extraction; final gate is your Mac ⌘B — send back any compile diffs and I'll bake them in.
- The interrupted-session "answered" count comes from the detail endpoint (shown after tapping in); the 2h-swept rows show the badge pre-tap.
- Rate limiting counts out-of-window idempotent receipts (any non-dedup purchase request); consumable rejections don't count — an implementation-time engineering decision, documented in commerce.go.
