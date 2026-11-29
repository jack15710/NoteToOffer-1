# r66 home — component assets

This folder exports the visual pieces used by the final r66 iOS home screen so the same values can be reused
in design review, QA, or a future web/prototype implementation. Everything is derived from the SwiftUI code;
no third-party icon packs, image assets or Lottie files were added.

Reference for content/order only: `qa/design/r66-v4-dark-A1-topline.png`.
Final screenshots: `qa/evidence/r66-home/final8-light.png`, `final8-dark.png` (v3 top) and `final8-light-jobs.png`
(page scrolled to the full two-level jobs card). First screen: search + ~1.6 job rows above the island top 742.0pt.
Self-audit: `final8-audit.md` (home v3 + review draft + startup fix) and `qa/evidence/r66-home/startup-audit.md`.
UI test log: `qa/evidence/r66-home/v3-ui-tests.log` (4/4 passed).

## Files

| File | What it is |
|---|---|
| `logo-mark-light.png` | 120×120 @3x crop of the current 36pt N mark from the light final8 screenshot. Background is the page background (not transparent). |
| `logo-mark-dark.png` | Same mark from the dark final8 screenshot. |
| `icon-1024.png` | 1024×1024 **opaque RGB** app icon from the same SwiftUI accent→violet gradient + white N, generated with `ImageRenderer`; also installed in `ios/PivotPath/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png`. |
| `final5-audit.md` | Previous iteration audit (final5). |
| `final6-audit.md` | final6 measured card heights / hierarchy (history). |
| `final7-audit.md` | final7 lighter Today/jobs weights (history). |
| `final8-audit.md` | Home v3: review draft behavior, 3-row ticker, 225pt main card, two-level jobs card, 90pt page tail, startup fix. |
| `colors.json` | Semantic color tokens (`PP.*`) with exact light/dark hex values and usage notes, plus the brand mark gradient. |
| `layout-type.json` | Radius / spacing / type scale table for the final home, including the unchanged floating tab bar. |
| `sf-symbols.md` | Every SF Symbol used on the home screen, with source file and role. |
| `README.md` | This file. |

### N mark source

The mark is **not** an exported app icon and was not redrawn. It is the existing code-drawn `PPBrandMark` in
`ios/PivotPath/Features/Home/HomeHeader.swift`:

```swift
RoundedRectangle(cornerRadius: size * 0.30)
    .fill(LinearGradient(colors: [PP.accent, PP.violet], ...))
Text("N").font(.system(size: size * 0.52, weight: .heavy)).foregroundColor(.white)
```

- size on the final home: **36pt**
- the PNGs are literal 3x screenshot crops (120px), useful as visual reference; for a real app icon/asset,
  render `PPBrandMark(size: 36)` on a transparent background instead of using these crops.
- `icon-1024.png` is the full-bleed 1024 app icon: same gradient parameters (`PP.accent` #E85D2A → `PP.violet`
  #6D28D9, topLeading → bottomTrailing) + white heavy N. RGB, no alpha; iOS applies the rounded icon mask.
- light gradient uses `PP.accent` #E85D2A → `PP.violet` #6D28D9; dark uses #ED7838 → #A78BFA.

### Colors and type

- `colors.json` mirrors `ios/PivotPath/Core/Theme.swift` (adaptive UIColor values). The home uses only these
  semantic tokens; no raw RGB values in the home views.
- `layout-type.json` mirrors the constants and per-view values in `HomeHeader.swift`, `HomeView.swift`,
  `HomeIndustry.swift`, `HomeTodayCard.swift`, and the unchanged `PPTabBar.swift`.
- Main card title is the one intentional 2-line area (68pt reserved); all other single-line labels use
  `lineLimit(1)` + `minimumScaleFactor`.
- Type scale (v3): no greeting / brand **18 semibold textMid** / slogan **11 textLow** / body 13 /
  main title **28 bold** / half-card title **16 semibold** / Today **15 medium textMid** /
  Today task names **13 regular** / job title **14 regular** / meta 11 / industry ticker 13.
- First-screen fit (v3): brand row 36; ticker 84; main card ≈225; half 96; Today 107; job card **380**
  (adaptive 380–420); job card top 637; job rows 689/725/761; island top **742**; search + **~1.6 job rows**
  above the island. Page ends with **90pt** blank. See `final8-audit.md`.
- UI tests: `V71HomeLoadUITests` **4/4 passed** after the v3 anchors (`home.main.title`, `home.today.card`,
  `home.jobs.card`, `home.jobs.search`, `home.industry.ticker`, `home.invite.line`); timing hook is
  `home.main.reveal.<ms>`; log at `qa/evidence/r66-home/v3-ui-tests.log`.

## Screenshot state (important)

Final screenshots were taken on the iOS 27.2 simulator `F108B06C-C63C-4D92-8C9C-E1B2B93D459C` with:

- account/device: `r61-std-1` (standard tier)
- appearance: `PP_APPEARANCE=light` / `PP_APPEARANCE=dark`
- **temporarily granted 1 review credit** (review balance 0 → 1) so the primary card shows the
  “Run a new review / View current resume” state. The home itself no longer displays any remaining count.
- **10 QA job postings seeded** into the local dev DB (source `seed`) so the jobs section can be reviewed;
  the home renders the first 3 and “View all” opens the full list.
- Quota hints were moved to the flow first screens: review input step (`review.quota`, `/api/home/status`),
  direction exploration (`direction.quota`, `/api/paywall/config` + `/api/home/status` tier), and the existing
  interview quota banner is now the first block in `InterviewHomeV5View`.

The account's real review balance before this QA session was 0. To restore and remove the QA fixtures:

```bash
# local dev server DB used for the screenshots
DB=/tmp/pp-r61/data/pivotpath.db
sqlite3 "$DB" "UPDATE quota_wallets SET balance=0, updated_at='2026-11-22T09:00:17Z'
               WHERE account_id='acct_c1ed90417b766c82942c44e9' AND kind='review' AND period_start='2026-11-01';"
sqlite3 "$DB" "DELETE FROM job_postings WHERE source='seed';"
```

These are QA-only data changes; no server code or API was modified.

## Build

```bash
cd ios
xcodebuild -project PivotPath.xcodeproj -scheme PivotPath -configuration Debug \
  -sdk iphonesimulator -destination 'generic/platform=iOS Simulator' \
  CODE_SIGNING_ALLOWED=NO build
```

See the final report for the Debug/Release build result.

## What was removed / kept

- Removed every remaining-count line from the home (main card, half cards, Today). Today keeps only the
  completion circle + task name; `0/3 done` remains inside its card. Half cards keep title + two-line
  description + entry unchanged.
- Final6 hierarchy: main 26 bold > half 16 semibold > Today/Roles 15 medium textMid > job 14 semibold >
  body 13 > meta 11.
- Jobs: one card with header + View all inside, three one-line rows, row spacing 8, card padding 12;
  job titles are regular weight (final7).
- Today task names are regular weight (final7); the Today/Roles headings stay 15 medium textMid.

- Removed the previous large hero (big slogan + animated Canvas), the top-right Career toolbar item, and the
  horizontal industry radar section. Mode switching remains in **Me → Student mode**; industry updates remain
  as the thin top ticker plus its list/detail.
- Kept all home destinations: industry ticker → industry list; main card → review flow / current version;
  Resume variants; Direction discovery; Today tasks; Roles matched to you → View all / job detail; invite code.
- The floating `PPTabBar` island is unchanged.
