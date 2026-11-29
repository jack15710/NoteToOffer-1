# final7 — lighter Today/jobs + UI test closeout

## Visual change (weights only; no structure/size change)

| Element | Before | final7 |
|---|---|---|
| Today task title | 13 semibold | **13 regular / textHi** |
| Today title | 15 medium / textMid | unchanged |
| Job title | 14 semibold | **14 regular / textHi** |
| Company · location | 11 regular / textMid | unchanged |
| Roles matched to you | 15 medium / textMid | unchanged |
| View all | 13 semibold / accent | unchanged |
| Main card title | 26 bold | unchanged |
| Half-card titles | 16 semibold / textHi | unchanged |

The two lower cards are now visibly lighter than the main card and the two half cards; sizes are unchanged.

## Layout (unchanged from final6, measured)

| Item | Value |
|---|---:|
| Main card | 197.3 pt |
| Today card | 107.0 pt |
| Job card | 124.0 pt |
| Job card bottom | 724.0 pt |
| Floating island top | 742.0 pt |
| Visible job rows | 3 |

## UI tests

`V71HomeLoadUITests` was rewritten around the final home anchors:

- `home.main` / `home.main.title` / 五席评审 kicker
- `home.today.card` + 今天
- `home.jobs.card` + 为你匹配的岗位
- `home.industry.ticker`
- `home.invite.line`
- Timing hook renamed from `home.currentResume.<ms>` to **`home.main.reveal.<ms>`** (Debug-only, on the main-card kicker).
- Job rows are `NavigationLink` buttons (whole line one label), so Reddit is matched with `descendants(.any)` rather than staticTexts.
- Free-account "首场免费" is part of the primary button label; asserted as a button label.
- No test was deleted or skipped. The old tier-chip / 岗位发现 / 邀请制内测 / 当前简历 assertions were replaced with the new structure.

Command (with stub 18140 + fault proxies 18130/18131):

```bash
xcodebuild test-without-building -project PivotPath.xcodeproj -scheme PivotPath \
  -destination 'platform=iOS Simulator,id=F108B06C-C63C-4D92-8C9C-E1B2B93D459C' \
  -only-testing:PivotPathUITests/V71HomeLoadUITests CODE_SIGNING_ALLOWED=NO
```

Result: **4/4 passed**, `** TEST EXECUTE SUCCEEDED **`.
Full log: `qa/evidence/r66-home/final7-ui-tests.log`.

Screenshots: `qa/evidence/r66-home/final7-light.png`, `final7-dark.png`.
