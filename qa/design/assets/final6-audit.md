# final6 self-audit — measured heights + type hierarchy

Screen: iPhone 17e, 390 × 844 pt, 3x screenshot. Global screen coordinates (0 = top edge).
Measured with a temporary GeometryReader probe (`PP_HOME_GEOM=1`), removed before the final build/screenshots.

## Requested numbers

| Item | Value |
|---|---:|
| Main card height | **197.3 pt** (~198) |
| Today card height | **107.0 pt** |
| Job card height | **124.0 pt** |
| Job card bottom y | **724.0 pt** |
| Floating island top y | **742.0 pt** |
| Visible job rows on first screen | **3** |

Job rows: y = 636.0 / 664.0 / 692.0 (20pt each; row 3 bottom 712.0).
Card top 600.0, bottom 724.0; 3 rows are fully visible with 18pt between the card bottom and the island.

## Type hierarchy (fixed inversion)

| Role | Size / weight / color | Notes |
|---|---|---|
| Main card title | **26 bold / textHi** | two-line reserved area 62pt; long titles wrap, card stays 197.3 |
| Half-card titles | **16 semibold / textHi** | Resume variants / Direction discovery |
| Today title | **15 medium / textMid** | back inside its card; 0/3 done at 11 |
| Roles matched to you | **15 medium / textMid** | inside job card; View all 13 accent |
| Job title | **14 semibold / textHi** | one line with company/location |
| Body | 13 | secondary/body copy |
| Meta | 11 | company·location, badges, counts, slogan |
| Brand wordmark | 18 semibold / textMid | lowered contrast, N gradient unchanged |
| Slogan | 11 / textLow | lower contrast, not dirty |
| Industry ticker | 13 | one line |
| Main kicker / badge | 13 bold / 11 semibold | below main title |
| Primary button | 17 semibold / height 44 | |

The Today/Roles headings (15 medium textMid) are deliberately below the two half-card titles
(16 semibold textHi) and far below the main title (26 bold).

## Other measured blocks

| Block | Height |
|---|---:|
| Brand header content | 54.3 |
| Industry ticker | 28 |
| Main card | 197.3 |
| Half-card row | 96.0 (unchanged) |
| Today card | 107.0 |
| Job card | 124.0 |
| Floating island | 68.0 (top 742.0) |

## Changes in final6

1. Today header moved back inside the card; 0/3 done retained; rows 26pt with expanded ~44pt hit shape.
2. Job card row spacing 12 → 8; card padding 16 → 12; still 3 jobs.
3. Main card title area fixed to two lines (62pt reserved); card height 197.3 (~198).
4. Today/Roles headings 15 medium textMid; half-card titles 16 semibold textHi; main 26 bold.
5. Brand wordmark 18 semibold textMid; slogan 11 textLow; N gradient unchanged.

Screenshots: `qa/evidence/r66-home/final6-light.png`, `final6-dark.png`.
