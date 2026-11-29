# final5 self-audit — measured card heights + type scale

Screen: iPhone 17e, 390 × 844 pt, 3x screenshot. Coordinates are global screen points (0 = top edge).
Measurements were taken with a temporary GeometryReader probe (`PP_HOME_GEOM=1`) and the probe was removed
before the final build/screenshots.

## Measured heights

| Block | Height (pt) | y / notes |
|---|---:|---|
| Brand header content (greeting + N mark + wordmark + slogan) | 54.3 | top safe area not counted in the probe content frame |
| Industry ticker | 28.0 | 13pt single line |
| Main card (5-seat panel) | **198.3** | y=166.7; biggest card, visual center |
| Half-card row (both cards, equal height) | **96.0** | y=377.0 |
| Today block (section title + rows card) | 100.3 | y=485.0 |
| Today rows card | **79.0** | y=506.3; target ≈78 |
| Job card (single card, header + 3 rows) | **143.7** | y=597.3 → bottom 741.0 |
| Job row (one line) | 20.0 | rows y=641.0 / 673.0 / 705.0 |
| Floating tab island | 68.0 | top = **742.0** |
| Visible job rows on first screen | **3** | row 3 bottom 725.0; card bottom 741.0 |

Type hierarchy check (largest → smallest):

1. Main card title **26 bold**
2. Brand 19 bold (brand mark, not a content heading)
3. Section titles (Today / Roles) + half-card titles **16 semibold**
4. Job title **14 semibold**
5. Body **13**
6. Meta / company·location / badges **11**

No inversion: Today/Roles (16) are no longer larger than the half-card titles (16), and the main title (26) is
clearly the largest content heading.

## Type table (final5)

| Role | Size | Weight | Notes |
|---|---:|---|---|
| Greeting | 12 | regular | textLow, one line |
| Brand wordmark | 19 | bold | Note/To/Offer; brand not translated |
| Slogan | 13 | regular | one line |
| Industry ticker | 13 | regular (company semibold) | single line, truncates |
| Main kicker (5-seat panel) | 13 | bold | smaller than main title |
| Main title | 26 | bold | one line, minScale 0.65 |
| Main meta (date · versions) / badge | 11 | regular / semibold | no quota line |
| Primary button | 17 | semibold | height 50 |
| Main secondary link | 13 | semibold | View current resume |
| Section titles (Today / Roles) | 16 | semibold | no longer 20 |
| Half-card title | 16 | semibold | same rank as section titles |
| Half-card description | 11 | regular | two lines |
| Today row title | 13 | semibold | visual row 26; contentShape ~44 |
| Today count | 11 | semibold | 0/3 done |
| Job card title (Roles) | 16 | semibold | inside the card |
| Job title | 14 | semibold | one line |
| Company · location | 11 | regular | one line, truncates |
| Job card View all | 13 | semibold | inside the card |

## Tradeoff note

The request listed Today rows at 28–30pt and the Today card at ≈78pt. Those two cannot both hold for three rows.
final5 uses **26pt visual rows** (+8.5pt contentShape around each row for a ~44pt hit area), which yields a **79pt**
rows card and keeps the job card bottom (741.0) above the island (742.0) with **3** visible jobs.
If 28–30pt rows are preferred, the Today card grows to ~85pt and the job card bottom/visible count will regress.

## Screenshots

- `qa/evidence/r66-home/final5-light.png`
- `qa/evidence/r66-home/final5-dark.png`
