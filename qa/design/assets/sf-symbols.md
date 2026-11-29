# r66 home — SF Symbols used

All symbols are Apple SF Symbols from the system library; no bundled icon files and no third-party icon packs.
Paths in the source: `ios/PivotPath/Features/Home/` and the quota hints in the review/direction screens.

| Symbol | Where | Role |
|---|---|---|
| `doc.text.fill` | `HomeView.swift` main card kicker | 5-seat panel / resume document |
| `ticket.fill` | `HomeHeader.swift` invite link (inactive) | Invite code entry |
| `checkmark.seal.fill` | `HomeHeader.swift` invite link (active) | Active beta / invite access |
| `chevron.right` | Main secondary link, half cards | Affordance / "open" |
| `target` | `HomeView.swift` half card icon tile | Resume variants |
| `safari` | `HomeView.swift` half card icon tile | Direction discovery |
| `checkmark` | `HomeTodayCard.swift` completion circle | Task done state |
| `magnifyingglass` | `HomeView.swift` jobs card search + boot skeleton | Search roles / companies / locations |
| `xmark.circle.fill` | `HomeView.swift` jobs search clear | Clear query |
| `clock.arrow.circlepath` | `ReviewFlowV71View.swift` draft row | Explicit "Last draft available · Restore" |
| `info.circle` | `ReviewFlowV71View.swift` review quota hint; `V71ToolsView.swift` direction quota hint | Moved quota line on the flow first screen |
| `exclamationmark.triangle.fill` | `HomeView.swift` inline error rows | Section-level failure |
| `arrow.right.circle.fill` | `HomeIndustry.swift` detail sheet action hint | Suggested next action |
| `checkmark.seal` | `HomeIndustry.swift` detail sheet source line | Source attribution |
| `flame.fill` | `PPTabBar.swift` Home tab | Tab bar (unchanged) |
| `doc.text.fill` | `PPTabBar.swift` Resume tab | Tab bar (unchanged) |
| `person.wave.2.fill` | `PPTabBar.swift` Interview tab | Tab bar (unchanged) |
| `pencil.line` | `PPTabBar.swift` Journal tab | Tab bar (unchanged) |
| `person.crop.circle.fill` | `PPTabBar.swift` Me tab | Tab bar (unchanged) |

Notes:

- Today no longer uses task icons or chevrons (only completion circle + task name); the Today title sits inside the card header.
- The jobs card has no header icon and no View all; its top row is a search field (`magnifyingglass`), and its rows have no chevrons.
- The five-seat rings are **not** SF Symbols; they are drawn with SwiftUI `Circle` strokes (`PPSeatRings` in `HomeHeader.swift`) using `PP.rtRoleColor`.
- The brand mark is **not** an SF Symbol; it is the code-drawn `PPBrandMark` (rounded gradient tile + white "N").
- No icon font, Lottie file, or remote image is used on the home screen. The app icon is the separate 1024×1024 `icon-1024.png` gradient+N asset.
