# Design: Chart-based Insights view

## Overview
A second Insights view shows charts, tables and a templated summary for a 30 or 90 day window. It sits beside the classic view and is selected by query parameter, build-time env or a code default. One new backend endpoint returns the numbers.

## Architecture

### View switching
- `frontend/lib/insights-view.ts` exports `InsightsView = "classic" | "charts"`, `DEFAULT_INSIGHTS_VIEW = "classic"` and `resolveInsightsView(searchParam, env)`. Precedence: `?view=`, then `NEXT_PUBLIC_INSIGHTS_VIEW`, then the default.
- `app/dashboard/insights/page.tsx` changes only to render `ChartsInsights` or `MemberInsights` from the resolved view. It already uses `useSearchParams` inside `<Suspense>`.
- The frontend is a static export, so `NEXT_PUBLIC_*` is fixed at build time. `make frontend-build INSIGHTS_VIEW=charts` and the Dockerfile build arg pass it through.

### Request flow
```
GET /api/v1/insights/{memberID}/summary?days=30|90
  api.insSummary -> insightsMember (ownership) -> InsightsService.Summary
    -> insights.Service.Summary(ctx, memberID, days)
       -> kg.EmotionGroupCounts / EmotionGroupWeekly
       -> kg.CompletedCallsWeekly / CountCompletedCalls
       -> kg.WindowNodes / kg.WindowEdges
       -> kg.Surges (RecentDays: 7, Limit: 8)
```

## Components and Interfaces

### Backend
- `internal/memory/kg/emotion_groups.go`: group constants and labels, `EmotionGroup(key) (group, ok)`, `EmotionGroupKeys()` (parallel key and group slices for SQL `unnest`).
- `internal/memory/kg/summary.go` (new file, `read.go` untouched):
  - `EmotionGroupCounts` and `EmotionGroupWeekly` join `kg_nodes` (label EMOTION) to `kg_node_mentions_log` and to `unnest($keys, $groups)` on `canonical_key`, then `COUNT(DISTINCT call_id)` and `SUM(count_in_call)`. Weekly buckets use `date_trunc('week', mentioned_at)`.
  - `CompletedCallsWeekly` and `CountCompletedCalls` read `calls` where `status = 'completed'`, by `started_at`.
  - `WindowNodes` and `WindowEdges` return window sessions plus decayed weight (`DefaultLambda`), filter `is_active`.
  - Every query filters `family_member_id`, repeats it on joins, and binds parameters.
- `internal/memory/insights/summary.go`: `Service.Summary(ctx, memberID, days)`. Clamps `days` to 30 or 90 (default 90), computes the current and equal-length prior window, shares, headline, new themes (`first_seen` inside the window) and `people_feelings` (FEELS_ABOUT edges to PERSON nodes, grouped by the emotion's group). Uses `s.now` for testability and returns empty slices, never nil.
- `internal/api/insights.go`: `Summary` on `InsightsService`, route `r.Get("/summary", a.insSummary)`, `days` validation with `httpx.FieldError`. `fakeInsights` gains the method.

### Frontend
```
components/insights-charts/
  charts-insights.tsx   page body, wires hook + selector + sections
  days-selector.tsx     30/90 radio group
  summary-section.tsx   stat tiles + narrative
  feelings-section.tsx  ring + weekly stacked bars
  changes-section.tsx   surges, themes, conversations per week
  tables-section.tsx    helps, triggers, people
  chart-card.tsx        title, description, (i), chart, text alternative
  info-dialog.tsx       built on components/ui/dialog.tsx
  states.tsx            loading, error, empty
lib/
  insights.ts           Summary types, useSummary, insightKeys.summary
  insights-summary-text.ts   pure buildNarrative and change helpers
  insights-chart-data.ts     mappers (gap fill, share rounding)
  insights-view.ts
```
- Shared four-colour group palette. Meaning also comes from labels and legend counts.
- Charts are client components. Vitest setup gets a `ResizeObserver` stub for `ResponsiveContainer` in jsdom.

## Data Models

### Emotion groups (each of the 26 `kg.Emotions` keys in exactly one)
- Positive: happy, excited, proud, calm, hopeful, grateful, loved
- Low or sad: sad, lonely, left_out, hurt, disappointed, tired, bored
- Frustrated or angry: angry, frustrated, jealous, annoyed
- Worried or anxious: anxious, worried, scared, nervous, overwhelmed, embarrassed, guilty, confused

### Summary response (JSON, empty arrays instead of null)
- `window_days`, `from`, `to`
- `headline`: conversations in the window and in the prior window, analysed count, top feeling group and share, new themes count, surge count
- `emotion_mix`: per group sessions, mentions, share and emotions inside, for the current and prior window
- `emotion_weekly`: sessions per group per week
- `conversations_weekly`
- `surges` (reuses `SurgeItem`)
- `themes`: window sessions and new or recurring status
- `helps` (HELPS_WITH), `triggers` (TRIGGERED_BY)
- `people_feelings`: per person, sessions per emotion group

### Frontend state
- `?view=classic|charts`, `?days=30|90`, `?member=<id>`. Cache key `insightKeys.summary(member, days)` under `insightKeys.all(member)`.

## Decisions
| Decision | Reason |
| --- | --- |
| Backend returns numbers, frontend writes the text | Wording is testable and changeable without a backend deploy, with no LLM cost or risk |
| One summary request instead of five | Faster load. Each period is cached, so switching back is instant. |
| Fixed 7-day surge window | A surge means "lately". The info popup states it. |
| Plain session counts for proportions | Easy to explain to parents |
| Recharts pinned to 3.10.1 | Peer deps allow React 19. Exact pin avoids surprise upgrades. |

## Error Handling
- Invalid `days`: field error from the API. Unknown member or another parent's member: 404. Service failure: 500.
- Frontend shows loading, error and empty states matching the classic page, and an empty state per chart.

## Testing Strategy
- Go: group mapping (each key in exactly one group, unknown returns false), window queries with `testdb` and `kgtest` (same-group feelings count once, out-of-window excluded, other members never appear, window vs all-time sessions), `Summary` end to end at fixed dates (`now` = 2026-05-01) and with an empty member, handler tests (success, 404, bad `days`, 500).
- Frontend: `resolveInsightsView` precedence, `buildNarrative` (zero, one, many, no prior window, no surges), chart mappers, component tests with a stubbed hook, empty states, dialog keyboard behavior, axe checks.

## Correctness Properties
- Every emotion key belongs to exactly one group, so no feeling is counted in two groups.
- A call with two feelings in the same group adds 1, not 2, to that group's session count.
- Data from another family member never appears in a summary.
- Only the Insights page file changes in the classic path: with `?view=classic` (or the default) the page renders exactly as before.
- The summary never names a "most mentioned person".
- `days` values other than 30 and 90 never reach the queries.
- Resolving the view always returns a valid `InsightsView`, whatever the inputs.
