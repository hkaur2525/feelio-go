# Requirements: Chart-based Insights view

Reconstructed from the approved plan in Kiro session `sess_089ffbe2` (2026-11-10). Implemented in commit `0033c2a`. Queries and switching are documented in `docs/INSIGHTS_QUERIES.md` (sections 12 and 13).

## Introduction
Keep the current Insights page (`MemberInsights`) unchanged. Add a second, chart-based view with a 30 or 90 day selector, a summary section, charts, tables and an (i) info popup per chart. The new view can replace the old one with a one-line change.

## Requirements

### R1. Coexistence and switching
1. The classic view SHALL keep its current behavior, and `kg/read.go` SHALL NOT be modified.
2. The view SHALL be chosen by `?view=classic|charts`, then `NEXT_PUBLIC_INSIGHTS_VIEW`, then `DEFAULT_INSIGHTS_VIEW` (default `classic`). Invalid values SHALL fall through to the next level.
3. The route and nav link SHALL stay the same. Member-picker links SHALL preserve `view` and `days`.
4. `docs/INSIGHTS_QUERIES.md` SHALL explain the switching, including that the static export needs a rebuild for env changes and how to remove the old view later.

### R2. Window selector
1. The user SHALL be able to choose 30 or 90 days, default 90, stored in `?days=`.
2. The selector SHALL use radio-group semantics and large touch targets.

### R3. Backend summary endpoint
1. `GET /api/v1/insights/{memberID}/summary?days=30|90` SHALL return structured numbers only: `window_days`, `from`, `to`, `headline`, `emotion_mix` (current and prior window), `emotion_weekly`, `conversations_weekly`, `surges`, `themes`, `helps`, `triggers`, `people_feelings`. Empty collections SHALL be `[]`, not `null`.
2. The endpoint SHALL check ownership, return 404 for another parent's child, reject other `days` values with a field error, and map service errors to 500.
3. Every query SHALL filter by `family_member_id` (also repeated on joins) and use bound parameters only.

### R4. Emotion groups and counting
1. All 26 `kg.Emotions` keys SHALL belong to exactly one of four groups: Positive, Low or sad, Frustrated or angry, Worried or anxious.
2. Ring and trend counts SHALL use `COUNT(DISTINCT call_id)` per group, so two feelings of one group in one call count once. Slices need not add up to the number of conversations, and the info popup SHALL say so.
3. Theme and surge ranking SHALL use decayed weight with window-scoped session counts.
4. Surges SHALL always use a fixed 7-day recent window against the previous 30 days, independent of the selector. A surge is an edge that came up in at least 2 conversations in the last 7 days and more than 2x its weekly baseline, ranked by `recent / max(baseline, 0.25)`.
5. The emotion mix SHALL include inferred feelings, as the classic Feelings section does.

### R5. Summary section
1. Text SHALL come from templates in a pure, tested frontend function, not an LLM.
2. The summary SHALL show stat tiles with change versus the prior window and 2 to 3 observational sentences. It SHALL NOT diagnose, and SHALL reuse the "not a diagnosis" note.
3. The summary SHALL NOT show a "most mentioned person".

### R6. Charts and tables
1. Feelings: ring chart of the four groups with legend counts and percentages, and a stacked weekly bar chart by group with missing weeks filled with 0 on the client.
2. What's changing: surges as paired bars (this week vs usual weekly rate, factor as text), themes bar chart coloured new vs recurring, conversations per week.
3. Tables: What helps (HELPS_WITH), Triggers (TRIGGERED_BY), How each person comes up (group mix with a small stacked bar). Columns: name, sessions in window, last mentioned. The per-person table SHALL keep person names.
4. Each chart SHALL have an (i) button opening a dialog that explains what it shows, how it is counted and its limits.
5. Each chart SHALL have a text or table alternative. Colour SHALL NOT be the only signal.
6. Loading, error and empty states SHALL match the classic page.

### R7. Dependencies and quality
1. `recharts` SHALL be pinned to exactly `3.10.1`.
2. Frontend code SHALL follow `frontend/AGENTS.md` (read the Next.js docs in `node_modules` first).
3. Only the Insights view SHALL change in the frontend, `useSummary` SHALL sit under `insightKeys.all(member)` so forget and clear invalidate it.
4. Each task SHALL leave the repo building with tests passing. Final checks: `go build ./...`, `go vet ./...`, `go test ./...`, and in `frontend`: `npm run typecheck`, `lint`, `test`, `build`.

## Out of scope
- LLM-written summaries.
- Changing the classic view.
- Gap filling on the server.
