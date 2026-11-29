# NoteToOffer Web v1

Web client for NoteToOffer: anonymous ATS resume check, email auth, five-seat review, three-pane editor, and a watermarked export preview. It reuses the existing Go API — there is no Web backend in this directory.

## Stack

- Next.js 15 (App Router) + TypeScript
- Tailwind CSS 3 with the iOS-aligned warm-paper/coral tokens (`#C2410C` primary)
- Cloudflare Pages (`notetooffer-web`) via `@cloudflare/next-on-pages` (Next server build + `_worker.js`)
- Direct browser calls to `https://api.notetooffer.com` (CORS enabled); `NEXT_PUBLIC_API_PROXY=0` keeps the legacy same-origin proxy fallback
- `pdfjs-dist` for PDF text extraction in the browser; `mammoth` for DOCX
- `node:test` + `tsx` for the pure-logic test suite

## Quick start

```bash
# from web/
pnpm install
cp .env.example .env.local

# terminal 1: a local HEAD backend (or use https://api.notetooffer.com once deployed)
cd ../server
AUTH_VERIFY_DEV=1 go run ./cmd/pivotpath -addr 127.0.0.1:18080 -config config -data /tmp/notetooffer-web

# terminal 2: web
cd ../web
API_ORIGIN=http://127.0.0.1:18080 pnpm dev
```

Open `http://localhost:3000`. In local development the Next rewrite forwards `/api/*` to `API_ORIGIN`, so the browser never makes a cross-origin request.

Useful commands:

```bash
pnpm typecheck
pnpm test
pnpm build          # Next server build (used by next-on-pages)
pnpm build:static   # static export to out/ (legacy/local preview)
pnpm preview        # serve out/ on http://127.0.0.1:4173 (after build:static)
```

## Environment

| Variable | Required | Purpose |
|---|---|---|
| `NEXT_PUBLIC_API_BASE` | production | Canonical API origin (`https://api.notetooffer.com`) |
| `NEXT_PUBLIC_API_PROXY` | no | `0` (production) → direct `https://api.notetooffer.com`; `1` → legacy same-origin `/api/*` proxy |
| `API_ORIGIN` | Pages Function / dev | Proxy target, e.g. `https://api.notetooffer.com` |
| `NEXT_PUBLIC_TURNSTILE_SITE_KEY` | production | Cloudflare Turnstile site key. Empty = no widget (local dev) |
| `NEXT_PUBLIC_DEMO_MODE` | no | `1` exposes `/review?id=demo-full` fixture data. Never enable in production |

## Routes

| Route | Rendering | Notes |
|---|---|---|
| `/` | pre-rendered | Landing page, SEO copy, FAQ + JSON-LD |
| `/ats-resume-checker` | pre-rendered shell + client tool | P0 SEO tool page; curl returns full HTML |
| `/pricing` | pre-rendered | Free vs Standard; no checkout yet |
| `/login`, `/register` | pre-rendered shell + client form | Auth; noindex |
| `/app` | client | Review wizard (snapshot → direction gate → review) |
| `/review?id=…` | client | Three-pane editor |
| `/report?id=…` | client | Report / polling |
| `/account` | client | Credits, invite code, track, delete |
| `/success` | client | Payment success/confirmation; reads `checkout_id`/`session_id` and verifies `/api/paywall/entitlements` |
| `/interview` | client | Text interview setup: quick/full, round, follow-up tier, resume version |
| `/interview/session?id=` | client | Text-only interview room; finish → report. No audio calls |
| `/journal` | client | Career journal: timeline + create/edit/delete captures |
| `/coach` | client | AVA coach: per-note text thread via `/api/brag/{note_id}/coach` |
| `/jobs` | client | Direction cards, search, personalized ranking, detail, save. No push |
| `/promo` | client | Invite code, credits, community screenshot claim (compressed client-side) |
| `/privacy.html`, `/terms.html`, `/zh/` | static public files | Preserved from the previous marketing site |

`trailingSlash` is enabled. `/quick-check` is redirected to `/ats-resume-checker`; legal pages redirect to the www marketing site.

## Cloudflare Pages（已上线）

- Project: `notetooffer-web`
- Production URL: `https://notetooffer-web.pages.dev`
- Custom domain: `https://app.notetooffer.com`（`www.notetooffer.com` 留给营销站）
- Build: `@cloudflare/next-on-pages@1.13.16` → `.vercel/output/static` + `_worker.js`
- Adapter peer range lists Next `<=15.5.2`; this build is Next `15.5.29` and passed next-on-pages locally. Pin `next@15.5.2` if a future adapter release rejects it.
- Output: `.vercel/output/static`
- Route exclusions: `scripts/patch-routes.mjs` keeps `/privacy*`, `/terms*`, `/zh/*`, `/assets/*`, `*.html` as static files; `/api/*` and RSC go through the worker.

Deploy commands (credentials stay in the shell/Pages settings, never in the repo):

```bash
# 1) build the Pages worker
pnpm pages:build

# 2) static file exclusions (legal pages, zh, assets)
pnpm pages:routes

# 3) deploy
CLOUDFLARE_API_TOKEN=... CLOUDFLARE_ACCOUNT_ID=... pnpm pages:deploy  # npx wrangler@4.169.0
```

Environment variables in the Pages project:

```
NEXT_PUBLIC_API_BASE=https://api.notetooffer.com
NEXT_PUBLIC_API_PROXY=0
API_ORIGIN=https://api.notetooffer.com
NEXT_PUBLIC_TURNSTILE_SITE_KEY=<Turnstile site key; empty is allowed and degrades gracefully>
```

- `NEXT_PUBLIC_*` are build-time values; `API_ORIGIN` is the worker rewrite target baked at build.
- Turnstile missing → the widget does not render and the form still submits; the API accepts an empty token when its secret is unset.
- Deployment policy: **no ACR**. The Go backend is deployed only through GitHub Actions → GHCR → Azure Container Apps, per `docs/DEPLOY-POLICY.md`.

## Architecture notes

- **Anonymous check is rule-based.** The Web client never adds an LLM call to `/api/public/quick-check`.
- **PDF/DOCX stay local.** `lib/extract.ts` reconstructs PDF lines from text-item coordinates and recovers indented bullet structure; DOCX list items are preserved from the converted HTML. Only text is sent.
- **Tokens are Bearer JWTs stored in `localStorage`.** The API does not support an httpOnly cookie session. Treat this as a v1 tradeoff; XSS surface is minimized (no third-party scripts except Turnstile). Access tokens refresh automatically on 401.
- **Editor edits persist locally.** There is no reviewed-units write endpoint yet (see DRAFT proposal in `docs/API-CONTRACT.md`). Edits are stored per review id under `nto.editor.<id>.v1` and are used by the watermarked preview. Desktop enhancements: `⌘Z` undo, `⌘↵` preview, `⌘S` local save, draggable pane widths (persisted under `nto.editor.layout.v1`), batch apply, and a local edit-history drawer. Server-side version history will be wired when the review export API lands.
- **Export uses the owner-confirmed server chain.** `POST /reviews/{id}/submit` → `POST /reviews/{id}/generate` → poll `/api/resume/rewrites/{id}` → `GET /api/resume/rewrites/{id}/export?format=pdf|docx`. Non-members receive `402 PAYWALL_REQUIRED`; free users keep the local watermarked preview. `history/{id}/export` is **not** used for PDF/DOCX (it is text-only).
- **Marketing/tool pages are pre-rendered at build time** and served through the next-on-pages worker; `curl` receives full HTML content, not a CSR shell. Interactive parts hydrate as client components.

## Backend gaps discovered during Web v1

These are outside the `web/` boundary and are documented in `docs/API-CONTRACT.md` §8:

1. Production `api.notetooffer.com` is still v7.1.0. The r129 routes `quick-check`, `reviews/{id}/units`, `direction-check`, and `promo/me` return 404 there. Deploy the `server/` HEAD before Web E2E.
2. Registration grant `signup:align:<account_id>` is not implemented in HEAD; `credits.align` stays 0. The Web UI shows the real balance and does not fake it.
3. `Authenticate` does not load `email_verified_at` / `username`, so email accounts are treated as unverified by `requireVerifiedAuth` and review creation returns `403 EMAIL_NOT_VERIFIED`. The Web UI surfaces a clear support message.
4. `GET /api/resume/history/{id}/export` is text-only. PDF/DOCX must use the rewrites chain: submit → generate → `GET /api/resume/rewrites/{id}/export`; non-members get 402.
5. Backend CORS is enabled; Web calls `https://api.notetooffer.com` directly. The Pages proxy remains as a fallback (`NEXT_PUBLIC_API_PROXY=1`).
6. Creem server checkout/webhook are live (`POST /api/billing/creem/checkout`, `POST /api/webhook/creem`); the Web checkout button is still a placeholder, but the payment success page is live at `https://app.notetooffer.com/success`.
7. Interview and AVA coach consume server-side credits. On a fresh local account those balances can be 0, so the UI disables the action and points to Promo/Account rather than bypassing the backend.

## Multilingual (aligned with iOS)

- **Languages:** English (`en`, default) and 中文（简体）(`zh-Hans`), matching iOS `LocalizationManager.supported`. Add a locale by dropping `<lang>.json` into `lib/i18n/messages/`, registering it in `lib/i18n/config.ts`, and exposing it in the switcher.
- **Keys:** English source strings are keys (gettext style, like iOS `L10n("...")`), `{0}` interpolation, missing-key fallback to readable English. Chinese lives in `lib/i18n/messages/zh-Hans.json`; iOS translations are reused where the key matches.
- **Switch:** `SiteHeader`, `AuthShell`, `AppShell` and Account expose the language picker. Choice persists in `nto.language` (localStorage) and `nto_language` (cookie); `<html lang>` and `document.title` update without reload.
- **Interface vs content:** interface language is independent from report/resume language. Reports and final resumes follow `report_language` / `resume_language` in the review flow, matching iOS.
- **Dates/numbers:** `lib/format.ts` follows the interface locale via `setFormatLocale`.
- **Chinese URL:** `/zh` and `/zh/ats-resume-checker` redirect to `/?lang=zh-Hans` / `/ats-resume-checker?lang=zh-Hans`; the query applies and persists the language.
- **Coverage:** `tests/i18n.test.ts` fails if a literal `t("...")` key has no Chinese entry or placeholders diverge.
- **SEO note:** app routes are `noindex`; the static HTML/metadata remain English, and `/zh` is a client-applied locale URL. Fully locale-prefixed server-rendered marketing routes are the next step if SEO parity is required.

See [docs/WEB-I18N.md](docs/WEB-I18N.md).

## Payment success page

- Canonical URL: **https://app.notetooffer.com/success**
- Creem success URL: `https://app.notetooffer.com/success?checkout_id={checkout_id}` (also accepts `checkout_session_id`, `session_id`, `order_id`).
- The page never marks an account paid from the query string. It polls `GET /api/paywall/entitlements` and only shows “Payment confirmed” when the server reports `standard`/`pro`.
- If the webhook is late, it shows “Payment is still processing” with a refresh action; if the checkout is cancelled/failed, it says no charge was confirmed.
- `https://notetooffer.com/success` should be a marketing-site/apex 301 to the app URL (marketing site is a separate deployment).

## P1 features

- **Interview (text only):** quick and full-round setup, typed answers, server-side report.
  `text_only: true` is always sent. The Web client never calls `answer-audio`, never sends
  `audio_b64`, never requests microphone access, and never loads `/api/interview/audio/*`.
- **AVA coach:** one journal entry at a time; `GET/POST/PUT /api/brag/{note_id}/coach` with
  version history. Coach turns use the server-side coach credit balance.
- **Journal:** timeline + captures CRUD, 2,000-character limit, no audio.
- **Jobs:** direction cards, search/location/remote/visa filters, `resume_id` personalization,
  detail + save. No APNs or push notifications.
- **Promo:** invite code + credits; community post claim uploads 1–6 screenshots compressed so the *whole*
  multipart body stays under 60 KB (JPEG, max 1600px); manual review.
- **Creem:** server checkout/webhook are live; Web pricing/account still show a placeholder/waitlist. The success page confirms entitlements from `/api/paywall/entitlements`; no card fields.
  call and no card fields.

## Tests

`pnpm test` covers:

- Placeholder detection, counting, resolution, and export gating
- Keyword coverage and P1 keyword-object normalization
- Flat/nested review response normalization
- Operation application (`replace`, `insert_before`, `insert_after`, `delete`, `move`) and undo-friendly snapshots
- Server scorecard fallback calculation
- **i18n coverage:** every literal `t()` key has a zh-Hans entry, placeholders match, and English fallback works
- **No-audio invariant:** static scan of `app/`, `components/`, and `lib/` for recording,
  `audio_b64`, `answer-audio`, and interview audio URLs

## QA evidence

The implementation was exercised against a local HEAD Go backend with Chrome:

- Anonymous quick check: 83 with pasted text; 86 with a generated PDF and 3 recovered bullets
- Multi-direction gate: submit disabled until one direction is selected
- Editor: apply, placeholder gate, fill, undo, preview, paywall
- No console/page errors on landing, quick-check, auth, workspace, editor, report, account

Lighthouse on the deployed Pages project:

| Page | Performance | Accessibility | Best practices | SEO | LCP | CLS |
|---|---:|---:|---:|---:|---:|---:|
| `https://notetooffer-web.pages.dev/` | 100 | 100 | 100 | 100 | 1.4 s | 0 |
| `https://notetooffer-web.pages.dev/ats-resume-checker` | 100 | 100 | 100 | 100 | 1.3 s | 0 |

Screenshots live in `docs/screenshots/` (not required at runtime).
