# Tasks: Chart-based Insights view

Status: implemented (commit `0033c2a`). Checkboxes reflect that the code, tests and docs exist in the repo. Tests were not re-run when this file was written.
Requirement references point to `requirements.md`.

- [x] 1. Emotion groups in the ontology
  - `internal/memory/kg/emotion_groups.go`: group constants, labels, `EmotionGroup`, `EmotionGroupKeys`.
  - Tests: every key in `kg.Emotions` maps to exactly one group, no group lists an unknown key, unknown key returns false.
  - _Requirements: R4_

- [x] 2. Windowed read queries
  - New `internal/memory/kg/summary.go`: `EmotionGroupCounts`, `EmotionGroupWeekly`, `CompletedCallsWeekly`, `CountCompletedCalls`, `WindowNodes`, `WindowEdges`. Do not modify `read.go`.
  - Tests: same-group feelings in one call count once, call outside window excluded, other member never appears, window sessions differ from all-time counter.
  - _Requirements: R3, R4_

- [x] 3. `insights.Summary` service
  - Response types and `Service.Summary` with window clamp, prior window, shares, headline, new themes, people feelings, surges (7 days, limit 8), empty slices.
  - Tests: end-to-end ingest at fixed dates, empty member, tenant isolation.
  - _Requirements: R3, R4_

- [x] 4. API endpoint
  - Add `Summary` to `InsightsService`, register `/summary`, validate `days`, update `fakeInsights`.
  - Tests: success, other parent's child gives 404, bad `days` field error, service error gives 500.
  - _Requirements: R3_

- [x] 5. Frontend view-switch infrastructure
  - Read the Next.js docs in `node_modules` first. Add `lib/insights-view.ts` and a stub `ChartsInsights`. Minimal edit to `page.tsx`. Member-picker links keep `view` and `days`.
  - Tests: `resolveInsightsView` precedence and fallback.
  - _Requirements: R1_

- [x] 6. Chart foundation
  - Pin `recharts` at `3.10.1`. Build `chart-card`, `info-dialog` (on the existing `Dialog`), a table fallback and the shared palette. Add the `ResizeObserver` stub to Vitest setup.
  - Tests: dialog keyboard open and close, text alternative renders, axe clean.
  - _Requirements: R6, R7_

- [x] 7. Data hook, selector and Summary section
  - `useSummary` and `insightKeys.summary` in `lib/insights.ts`. `DaysSelector`. `buildNarrative` and change helpers. Stat tiles and narrative with loading, error and empty states.
  - Tests: narrative cases, selector changes the request.
  - _Requirements: R2, R5_

- [x] 8. Feelings charts
  - Ring chart and stacked weekly bars, with client-side gap fill.
  - Tests: mappers (gap fill, share rounding), component test with stubbed hook.
  - _Requirements: R4, R6_

- [x] 9. "What's changing" charts
  - Surges paired bars (reuse `ExplainDialog`), themes bar chart (new vs recurring), conversations per week. Friendly empty states and info popups.
  - Tests: mappers and empty states.
  - _Requirements: R4, R6_

- [x] 10. Tables
  - What helps, Triggers, How each person comes up, with info popups and "Why?" where an edge exists.
  - Tests: rendering, sort order, empty states.
  - _Requirements: R6_

- [x] 11. Docs and final verification
  - Extend `docs/INSIGHTS_QUERIES.md` (queries, endpoint, grouping, surge definition, per-view endpoint table) and add "Switching between Insights views" (section 13). Run Go build, vet and tests, and frontend typecheck, lint, test and build. Confirm `?view=classic` is unchanged.
  - _Requirements: R1, R7_
