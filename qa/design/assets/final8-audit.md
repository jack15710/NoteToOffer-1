# final8 / home v3 — A/B/C closeout

## A. Review entry no longer auto-loads the old resume

- Removed the automatic `restoreDraftIfNeeded()` field fill. On entry only **draft presence** is detected.
- When a 24h draft exists, one tappable line appears: **"Last draft available · Restore"** (zh: 有上次草稿 · 恢复).
  Nothing is filled until it is tapped. After tap the old text/role/company/JD/snapshot are applied.
- Empty state no longer shows the two gate lines ("Paste at least 50 characters" / "Add a target role").
  Gate hints appear only after the user has started typing.
- Evidence: `qa/evidence/r66-home/v3-review-empty.png`, `v3-review-draft.png`.

## B. Home v3 (two-level scroll)

### Structure
1. Greeting removed; brand row is one 36pt row with the invite link at the trailing edge.
2. Main card ≈ **225pt** (was 197): title **28 bold**, two-line reserved 68pt, button **52**.
3. Industry ticker: **3 rows × 28 = 84pt** (no visible "Industry news" label; whole block tappable).
4. Half cards: fixed usage copy (no invite/tier copy):
   - Pick a version + JD to align against the same facts
   - Not sure what to apply for? Start with directions
5. Root 68pt inset removed for the Home tab only; page content is natural height and scrolls as one page;
   **90pt blank** at the end. Other tabs keep their 68pt inset.
6. Jobs card is a second-level scroll:
   - fixed height **380pt on 390×844** (range 380–420 via `GeometryReader`: `min(max(h*0.48,380),420)`);
   - search bar at card top, 300ms debounce → `GET /api/jobs?q=`;
   - 10 rows in an internal ScrollView; no View all;
   - row = company 11 regular · job title 14 regular · location 11; 8pt row spacing;
   - first screen: search + **~1.6 rows** above the 742pt island (target ~1.5).

### Measured on 390×844 (iPhone 17e)
| Block | Value |
|---|---:|
| Brand row | 36.0 |
| Industry ticker (3 rows) | 84.0 |
| Main card | ≈225 (ticker bottom 177 → half top 418 minus two 8pt gaps) |
| Half-card row | 96.0 |
| Today card | 107.0 |
| Job card | **380.0** |
| Job card top | **637.0** |
| Job rows (28pt each) | 689 / 725 / 761 |
| Floating island top | **742.0** |
| Rows fully above island | **1 full + 17pt of row 2 ≈ 1.6** |
| Job card bottom / +90 blank | 1017 / 1107 |

The page scrolls; the job card's 10th row is reachable by the card's own internal scroll.
Evidence: `final8-light.png`, `final8-dark.png`, `final8-light-jobs.png` (page scrolled to the full job card).

### Adaptive
`GeometryReader` gives the Home tab full natural height; job card height clamps 380–420. On larger phones it
takes 420; on smaller phones it stays 380 and the page scrolls (no clipping). The 90pt tail leaves the card
bottom clear of the floating island.

## C. Startup audit + fix

Audit: `qa/evidence/r66-home/startup-audit.md`.

Pre-fix boot blockers found:
- health probe had a 2s request timeout but used `URLSession.shared` (no hard resource/race deadline);
- `deviceLogin()` had no explicit timeout → default **30s**;
- `AppState.bootstrap` serial tail after resume status (`loadLatestDig` → replay → rereview → track) was awaited
  even though none of it is needed for first paint;
- no optional home interface was awaited by the splash (that part was already correct).

Fixes:
- **8s whole-gate budget** around `resolveBaseURL + deviceLogin`; timeout → **offline/retry** card;
- health probe has a dedicated ephemeral session (4s request/resource, no connectivity wait) plus a **4s
  wall-clock race**; device login boot timeout **5s**;
- app bootstrap's post-home tail is now **five concurrent tasks** (`loadResumeStatus`, `loadLatestDig`,
  `replayPendingCaptures`, `resumeRereviewIfNeeded`, `trackOncePerDay`), each with an 8s cancellation deadline
  and no `await` in `bootstrap`;
- `BootSplash` replaced by a **brand row + home-shaped skeleton + visible progress**, so the first SwiftUI
  frame already looks like the home; no async work is placed in front of it.

Measured: normal LAN app-entry→skeleton 270ms, skeleton→core 797ms; simulated 2s delay skeleton→core 4.55s
(<8s) with visible progress (`v3-boot-2s.png`). Full table in `startup-audit.md`.

## Tests / build
- `V71HomeLoadUITests` updated to v3 anchors (`home.jobs.search`, no Roles label) and rerun:
  **4/4 passed**, `** TEST EXECUTE SUCCEEDED **`; log `qa/evidence/r66-home/v3-ui-tests.log`.
- Debug + Release builds succeeded.
