# App Store Readiness — NoteToOffer (v7.1 / r70)

> Status snapshot: **2026-11-23**. This document is an operational checklist, not a substitute for Apple's current review guidelines or legal advice.

## 1. Already in place

| Requirement | Where / evidence |
|---|---|
| In-app account deletion (Apple 5.1.1(v)) | `DELETE /api/me` (authenticated). Client: `Me → Data & Privacy → Delete account`. Server: `Store.DeleteAccountCascade` removes the account and its resume/interview/notes/quota data in one transaction, including `sessions` (all access/refresh tokens). |
| Deletion confirmation and export-first path | The delete confirmation sheet explains that deletion is irreversible, offers **Export all data first**, and states that backups are purged within 30 days. |
| Deletion audit | Every successful self-service deletion writes one row to `admin_audit`: `action=account_delete`, `target=<account id>`, timestamp; `before_json`/`after_json` are empty. No email/name/resume content is written. |
| Post-delete local cleanup | Client clears access/refresh tokens and Keychain items, scoped AppState caches, `URLCache`, and the pending-capture queue, then forces the root view back to the login screen. |
| Data export | `GET /api/me/export/all` (resume versions + original note text) and `GET /api/me/export/captures`; exposed in `Me → Data & Privacy`. Export is available before deletion. |
| Privacy Policy page | Public server-rendered `GET /legal/privacy`; English first, version/effective date at top; includes data categories (resume text, interview audio/transcripts, email, device ID), purposes, third parties (DeepSeek, Anthropic, Resend, Neon), retention (backups 30 days), rights, 13+ children rule, contact. |
| Terms of Service page | Public server-rendered `GET /legal/terms`; English first, version/effective date at top; eligibility 13+, accounts, AI output disclaimer, subscriptions/IAP, user content, acceptable use, termination/deletion, liability, contact. |
| Editable legal content | Defaults are embedded in the server binary; operations can edit `<config>/legal/privacy.json` and `<config>/legal/terms.json` (version/effective date/title/sections) and the next page load reflects it without a restart. Copies are in `server/config/legal/` and `onekey/config/legal/`. |
| App entry point | `Me → Data & privacy` includes **Privacy Policy · Terms of Service**, opened in an in-app `SFSafariViewController`. |
| IAP capability (hidden) | StoreKit 2 / App Store Server Notifications V2 code exists, but purchase UI is gated by server feature/config flags and is not exposed by default. See `docs/APPLE-IAP.md`. |
| Age rating | Product is designed for 13+; Privacy Policy and Terms state 13+ and prohibit under-13 use. Set the App Store age rating to **13+** (or the equivalent required by Apple's questionnaire). |

## 2. Must be completed in App Store Connect / operations

### 2.1 App Privacy Nutrition Label

Declare the following in App Store Connect → App Privacy. All categories below are **linked to the user's identity** where the app account exists; **not used for tracking** (no ATT prompt is expected).

| Apple data type | What we collect | Purpose |
|---|---|---|
| Contact Info → Email Address | Account email, verification, support replies | App functionality, account management |
| User Content → Resumes / Other User Content | Resume text/files, profile fields, notes, interview answers, generated resumes | App functionality |
| User Content → Audio Data | Interview audio recordings when voice mode is used; transcripts | App functionality |
| Identifiers → User ID | Account ID and entitlement records | App functionality, security |
| Identifiers → Device ID | Device identifier used for anonymous device login/session | App functionality, security |
| Usage Data → Product Interaction | Feature usage, quota usage, interview/review events | App functionality, analytics (if analytics is declared) |
| Diagnostics → Crash / Performance Data | Server logs and basic diagnostic events if collected/exported to the app | App functionality, security |
| Purchases → Purchase History | Apple IAP transaction/entitlement state | App functionality |

Also declare third-party AI processing in the privacy policy (already covered): DeepSeek/Anthropic process resume/interview text to generate reviews, rewrites, and reports; Resend delivers verification email; Neon hosts the database.

Checklist:
- [ ] Apple Privacy questionnaire completed with the table above.
- [ ] No tracking / no data broker sharing declared (current design).
- [ ] Privacy Policy URL set to the public `https://<api-host>/legal/privacy`.
- [ ] Confirm the public deployment actually serves TLS and the page is reachable without login.

### 2.2 Screenshots and description

- [ ] 6.9"/6.7" iPhone screenshots (and iPad if the app supports iPad) for review.
- [ ] Description includes resume review, resume generation, interview practice, and subscription terms.
- [ ] Keywords/subtitle do not promise interviews, offers, or employment outcomes.
- [ ] Subscription disclosure (price, period, auto-renewal, cancellation) matches StoreKit products if IAP is enabled.
- [ ] Support URL and marketing URL are public and reachable.

### 2.3 Review account (email verification)

The product uses email verification; a reviewer cannot complete registration with an unverified address. Prepare a dedicated, pre-verified demo account.

1. Create a test account with a dedicated support-owned inbox (do **not** use a personal account or commit credentials to the repo).
2. Complete email verification via the Resend verification email (open the verification link/code; `email_verified_at` should be non-null).
3. Confirm the account can access review, generation, and interview features (seed any required sample data).
4. Put the test email and password only in App Store Connect → App Review Information → Notes, together with: “This account is pre-verified; no email step is required.”
5. If Apple insists on testing registration itself, provide a second verification flow:
   - Reviewer registers with a review-owned email alias, or
   - Provide a time-boxed verification code through App Review Notes (never a production user's code).
   - Be explicit that verification is mandatory and that the code expires.
6. Re-check the account has no production customer data and can be disabled after review.

Checklist:
- [ ] Pre-verified review account created and tested.
- [ ] Credentials pasted only in App Store Connect review notes.
- [ ] Reviewer notes include the 13+ age rating rationale and where to find delete/export.
- [ ] Test account can be revoked after approval.

### 2.4 Support URL / contact

- [ ] Public support URL (can point to the legal page or a hosted support page) and `support@notetooffer.com` are monitored.
- [ ] Privacy requests (export/delete/questions) have an owner and response SLA.
- [ ] Public privacy/terms pages are served by a stable production domain, not localhost.

### 2.5 IAP / subscriptions

- [ ] If subscriptions are offered, create the final App Store Connect products and attach them to the build.
- [ ] Configure App Store Server Notifications V2 to `POST /api/payments/webhook/apple`.
- [ ] Verify restore purchases and subscription management.
- [ ] If IAP remains hidden for this submission, ensure no purchase or subscription UI is reachable in the review build.

## 3. Known review risks / notes

- **Email verification:** the reviewer must use the pre-verified account or complete verification; document this clearly.
- **Account deletion:** must be reachable in-app before purchase/review completes; do not hide it behind support-only flow.
- **AI output:** Terms state that AI output may be inaccurate and is not a guarantee of interviews/offers; do not market it as an employment decision tool.
- **Audio:** if voice interview is available, the privacy label and policy must declare audio/transcripts; provide a text-only path for users who do not want recording.
- **Minors:** 13+ only; if the product is later offered to schools/minors, a separate parental-consent and privacy review is required.
- **Legal review:** have counsel review the English Privacy Policy/Terms before publication; version/effective date must match the deployed files.

## 4. Local verification

```bash
# Legal pages (public, no token)
curl -i http://127.0.0.1:18080/legal/privacy
curl -i http://127.0.0.1:18080/legal/terms

# Account deletion + audit
# (covered by TestDeleteMeInvalidatesTokenDeletesDataAndAudits)

cd server && GOCACHE=/tmp/gocache go test -count=1 ./...
```

Expected: both legal pages return `200` and `Content-Type: text/html`; deletion test verifies token invalidation, cascade removal, and the `account_delete` audit row.

## 5. Page screenshots (local render)

- Privacy Policy: `docs/screenshots/legal-privacy.png`
- Terms of Service: `docs/screenshots/legal-terms.png`

Rendered from `GET /legal/privacy` / `GET /legal/terms` (Version 1.0 · Effective date 2026-11-23).
