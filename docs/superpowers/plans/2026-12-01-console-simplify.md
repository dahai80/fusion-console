# Console Simplify Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restructure the console web UI to a task-based IA (8 tabs → 4), add Cmd+K command palette + keyboard navigation, deduplicate surfaces, and split the App.tsx/PipelinePage mega-components — web-only, zero backend changes.

**Architecture:** All changes live in `web/src/`. `App.tsx` keeps owning `Page`/`Navigation` state but its `Page` type shrinks to four task verbs; folded pages (Dashboard, Team, Gateway, Knowledge Base, Feedback) re-mount as tabs/overlays inside the surviving surfaces. New files: `components/CommandPalette.tsx`, `lib/palette.ts`, `hooks/useHotkeys.ts`, `components/states.tsx`, `pages/SetupPage.tsx`, plus extraction targets `pages/` and `pipeline/` panels. `internal/` gets zero diffs; `webdist` embed is rebuilt at the end.

**Tech Stack:** React + TypeScript + Tailwind v4 + bun (existing). No new npm dependencies — the palette is a hand-rolled combobox. Verification: `bunx tsc --noEmit && bun run build` per task, browser smoke via Chrome DevTools MCP at interaction milestones, `go test ./... -count=1` once at the end.

**Spec:** `docs/superpowers/specs/2026-12-01-console-simplify-design.md` (approved 2026-12-01) — the plan argues from it; executors read both.

## Global Constraints

- Zero diffs under `internal/` — web/ + webdist only; `git diff --stat main...HEAD -- internal/` must be empty at the end.
- DESIGN.md tokens only (zinc neutrals, indigo accent); `lucide-react` icons only; dark mode must work on every touched surface.
- No new npm dependencies.
- English-only code comments; user-facing copy stays bilingual where it is today.
- After every task: `cd web && bunx tsc --noEmit && bun run build` green (app stays runnable — no long-lived broken intermediate).
- Files < 400 lines after the Task 8 split.
- Branch `feat/console-simplify` cut from current `main` tip; `main` untouched (M4 awaits human review there).
- Every commit message ends `Co-Authored-By: Claude Code <noreply@anthropic.com>`.
- console daemon currently STOPPED — Task 1 starts it (`./scripts/start.sh start`) and it stays up through Task 9.

## Review Focus

1. Typing inside any input/textarea/palette field while global keys are live must never hijack keys (`g`/`n` produce text, not navigation) — pinned by Task 7 smoke step 3.
2. Old deep links (`?team=<name>`, pipeline deep-link) must still resolve after the Team→Agents merge — pinned by Task 3 smoke step 2.
3. Pipeline degraded mode (daemon down) must still show the offline badge + labeled demo data, never demo-as-API — pinned by Task 5 smoke steps 4-5.
4. Dark mode on the new Setup page and palette — pinned by Task 4 smoke step 2 and Task 6 smoke step 5.
5. An in-flight SSE chat stream must survive navigating away and back on the merged Work page — pinned by Task 3 smoke step 4.

---

### Task 1: Branch + scripted task baseline (before any edit)

**Files:**
- Create: `.superpowers/sdd/2026-12-01-console-simplify/progress.md` (ledger + baseline table)

**Interfaces:**
- Produces: baseline metrics table (T1-T5: clicks / page hops / seconds) that Task 9 re-measures against; workspace ledger path used by all later tasks.

- [ ] **Step 1: Create branch and workspace**

```bash
cd /Users/dahai/fusion/fusion-console
git checkout -b feat/console-simplify
mkdir -p .superpowers/sdd/2026-12-01-console-simplify
```

- [ ] **Step 2: Start the console**

```bash
./scripts/start.sh start   # confirm :11480 answers
```

- [ ] **Step 3: Measure the 5-task baseline** via Chrome DevTools MCP against `http://127.0.0.1:11480`: T1 login→new chat→send a message; T2 dispatch an agent task; T3 open Pipeline→browse a source→ignore one row; T4 approve an open gate (if no live gate, record "no gate available — path simulated to the approve confirm click" and use the same simulation in Task 9); T5 find today's cost. Count clicks + page hops + seconds per task. If bizplane daemon is down, start it from `/Users/dahai/fusion/business/bizplane` for T3/T4.

- [ ] **Step 4: Record** the table into `progress.md` with the ledger header `# SDD ledger — plan: docs/superpowers/plans/2026-12-01-console-simplify.md`, then commit nothing (workspace is git-ignored).

### Task 2: Shared state components + hotkeys hook

**Files:**
- Create: `web/src/components/states.tsx`
- Create: `web/src/hooks/useHotkeys.ts`

**Interfaces:**
- Produces: `EmptyState({ icon, title, hint?, action?: { label, onClick } })`, `ErrorState({ title, detail, retry?: () => void })`, `PendingBadge({ label })` — all React FCs in `components/states.tsx`, DESIGN.md tokens only.
- Produces: `useHotkeys(map: HotkeyMap, opts?: { enabled?: () => boolean })` in `hooks/useHotkeys.ts`, where `type HotkeyMap = Record<string, (e: KeyboardEvent) => void>`; keys are either single keys (`"n"`) or space-separated sequences (`"g w"`). The hook's listener skips the event when `e.target` is an input/textarea/select/contenteditable or `e.metaKey||e.ctrlKey` (except when the map itself registers a meta combo). Sequence buffer times out after 1000ms.

- [ ] **Step 1: Write `components/states.tsx`** with the three components above.
- [ ] **Step 2: Write `hooks/useHotkeys.ts`** with the guard + sequence buffer logic described above.
- [ ] **Step 3: Verify**

```bash
cd web && bunx tsc --noEmit && bun run build
```

- [ ] **Step 4: Commit** `feat(web): shared empty/error states + global hotkeys hook`

### Task 3: Nav restructure — 4-page IA, Team→Agents, Dashboard fold

**Files:**
- Modify: `web/src/App.tsx` (Page type line ~103, Navigation state line ~117, header nav lines ~320-330, sideTab line ~531, page render lines ~205-212)

**Interfaces:**
- Consumes: `useHotkeys`, state components from Task 2.
- Produces: `type Page = "work" | "agents" | "pipeline" | "setup"`; `Navigation` gains no new fields but `page` only ever holds those four; legacy values map on load: `chat|dashboard→work`, `team→agents`, `gateway|rag→setup`, `feedback→work` (with the feedback overlay opened). `TeamPage` mounts inside the Agents surface as an inner tab `"workers" | "teams"` (default workers); `?team=<name>` deep link lands on agents+teams tab with the team selected. Dashboard's live counts become a Work header strip (`running agents / open gates / today cost` — data already fetched in App); Dashboard's UsageCharts + TaskOverview mount at the bottom of the Work page. FeedbackPage becomes a full-screen overlay toggled from the account menu (`feedbackOpen` state), not a top-level page.

- [ ] **Step 1: Change the `Page` type + `Navigation` mapping** (load-time alias map for legacy values).
- [ ] **Step 2: Merge Team into Agents** (inner tab, deep-link preserved).
- [ ] **Step 3: Fold Dashboard into Work** (header strip + charts at page bottom).
- [ ] **Step 4: Move Feedback to account-menu overlay.**
- [ ] **Step 5: Rewrite header nav** to the four tabs: Work · Agents · Pipeline · Setup.
- [ ] **Step 6: Verify + browser smoke** (Chrome DevTools MCP): (1) four tabs render, dark+light; (2) `?team=` deep link selects the team; (3) dashboard data visible in Work; (4) send a chat message, navigate to Agents and back mid-stream — stream continues.
- [ ] **Step 7: Commit** `feat(web): task-based IA — 8 tabs to 4 (work/agents/pipeline/setup)`

### Task 4: Setup page (gateway + models + knowledge base + code)

**Files:**
- Create: `web/src/pages/SetupPage.tsx`
- Modify: `web/src/App.tsx` (remove the inner `"gateway" | "models"` tab state at line ~2140; render SetupPage)

**Interfaces:**
- Consumes: existing `GatewayBackends`, `ModelsPage`, `RagPage`, `CodePage` components unchanged.
- Produces: `SetupPage` with `type SetupTab = "gateway" | "models" | "knowledge" | "code"` (default `"gateway"`), tab state internal to SetupPage; App renders `<SetupPage onOpenFeedback={...} />` only.

- [ ] **Step 1: Write `pages/SetupPage.tsx`** assembling the four existing pages as inner tabs (reuse the tab styling already in App.tsx's gateway page).
- [ ] **Step 2: Rewire App.tsx** to drop its own gateway/models tab state.
- [ ] **Step 3: Verify + smoke:** all four tabs functional; dark + light screenshots.
- [ ] **Step 4: Commit** `feat(web): setup page consolidates gateway/models/knowledge/code`

### Task 5: Pipeline idle-hide + degraded-mode guard

**Files:**
- Modify: `web/src/App.tsx` (top bar conditional + Work strip gate count click-through)

**Interfaces:**
- Consumes: the pipeline state App already fetches for badge data.
- Produces: Pipeline tab hidden from the top bar when no active pipeline project AND no pending gate; `?tab=pipeline` force-shows it regardless; the Work header strip's "open gates" count is a button that navigates to pipeline. Offline/degraded behavior untouched (frontend already labels demo data).

- [ ] **Step 1: Implement the idle-hide + deep-link force-show.**
- [ ] **Step 2: Wire the Work strip gate-count button.**
- [ ] **Step 3: Verify + smoke with daemon down:** stop the bizplane daemon, reload — Pipeline tab hides, `?tab=pipeline` still opens it with the offline badge and demo data labeled as such; no mutation buttons active in degraded mode.
- [ ] **Step 4: Restart bizplane daemon.**
- [ ] **Step 5: Commit** `feat(web): pipeline tab hides when idle, deep-link preserved`

### Task 6: Command palette (Cmd+K)

**Files:**
- Create: `web/src/components/CommandPalette.tsx`
- Create: `web/src/lib/palette.ts`
- Modify: `web/src/App.tsx` (mount + Cmd+K binding + item context)

**Interfaces:**
- Consumes: `Page` from Task 3; sessions/live-runs/pipeline-gate data already in App state.
- Produces: in `lib/palette.ts`:
  `type PaletteItem = { id: string; group: "Navigate" | "Actions" | "Runs" | "Gates"; label: string; hint?: string; keywords?: string; run: () => void }`
  and `buildPaletteItems(ctx: PaletteContext): PaletteItem[]` where `PaletteContext = { navigate: (p: Page) => void; sessions: { id: string; title: string }[]; openSession: (id: string) => void; runs: { id: string; label: string; active: boolean }[]; openRun: (id: string) => void; gates: { id: string; label: string }[]; openGate: (id: string) => void; actions: PaletteItem[] }` — App supplies `actions`: new chat, toggle theme, open feedback overlay, logout.
  In `components/CommandPalette.tsx`: `CommandPalette({ open, onClose, items }: { open: boolean; onClose: () => void; items: PaletteItem[] })` — hand-rolled combobox: subsequence fuzzy match scored by (prefix > word-start > subsequence), grouped rendering, arrow/enter navigation, Escape closes, focus trapped in its input while open.

- [ ] **Step 1: Write `lib/palette.ts`** (types + builder + fuzzy scorer).
- [ ] **Step 2: Write `components/CommandPalette.tsx`.**
- [ ] **Step 3: Wire into App** (Cmd+K toggles, items from `buildPaletteItems` with live context).
- [ ] **Step 4: Verify + smoke:** Cmd+K opens; typing `pipe` finds Pipeline; Enter navigates; a session title finds its conversation; gate items list pending gates; Escape closes; dark + light.
- [ ] **Step 5: Commit** `feat(web): Cmd+K command palette over pages/sessions/runs/gates`

### Task 7: Keyboard navigation + gate-list keys

**Files:**
- Modify: `web/src/App.tsx` (register `useHotkeys` map)
- Modify: `web/src/pipeline/PipelinePage.tsx` (gate-list keyboard support + hint bar)

**Interfaces:**
- Consumes: `useHotkeys` from Task 2; `CommandPalette` open state from Task 6 (hotkeys disabled while palette open — `enabled` option).
- Produces: global map `{"g w"→work, "g a"→agents, "g p"→pipeline, "g s"→setup, "n"→new chat, "mod+k"→toggle palette}`. PipelinePage accepts optional `gateKeys?: boolean` prop; when true and the gate approval list has focus, `j/k` move selection, `Enter` opens, `a` approve, `r` reject — with a one-line hint bar (`j/k move · ⏎ open · a approve · r reject`) rendered above the list only while it has focus. Gate approval buttons remain the source of truth (keyboard paths call the same handlers).

- [ ] **Step 1: Register the global map in App.**
- [ ] **Step 2: Add gate-list keyboard mode + hint bar in PipelinePage.**
- [ ] **Step 3: Verify + smoke:** typing `gateway` into the palette input then chat composer — keys insert text, no navigation fires; `g w`/`g a`/`g p`/`g s` navigate; `n` opens a new chat; gate keys act on the selected gate; hint bar shows/hides with focus.
- [ ] **Step 4: Commit** `feat(web): global keyboard nav + gate-list keyboard approval`

### Task 8: Component split (App.tsx, PipelinePage.tsx < 400 lines each)

**Files:**
- Create: `web/src/pages/WorkPage.tsx`, `web/src/pages/AgentsSurface.tsx` (move the merged Team+Agents page bodies out of App.tsx)
- Create: `web/src/pipeline/SourceBrowsePanel.tsx`, `web/src/pipeline/GatesPanel.tsx`, `web/src/pipeline/OutboundEditor.tsx` (extract from PipelinePage.tsx — TeamBindingPanel already exists separately)
- Modify: `web/src/App.tsx`, `web/src/pipeline/PipelinePage.tsx` (become router/shell + composition)

**Interfaces:**
- Consumes: everything built in Tasks 2-7 stays put; this task is pure extraction — no behavior change, props threaded explicitly.
- Produces: App.tsx as shell (nav state, palette mount, global hotkeys, page routing) < 400 lines; PipelinePage as data-loading + composition < 400 lines; each extracted panel owns its own local state and API calls exactly as before (move, don't rewrite).

- [ ] **Step 1: Extract WorkPage + AgentsSurface from App.tsx** (state that only these pages use moves with them; shared nav/session state stays in App and passes down as props).
- [ ] **Step 2: Extract the three PipelinePage panels.**
- [ ] **Step 3: Verify:** `wc -l` on App.tsx and PipelinePage.tsx each < 400; `bunx tsc --noEmit && bun run build` green; smoke — one pass through all four tabs confirms no regression.
- [ ] **Step 4: Commit** `refactor(web): split App and PipelinePage into focused panels`

### Task 3b: Restore Dashboard as its own page (user ruling 2026-12-01)

**Files:**
- Modify: `web/src/App.tsx` (Page type, PAGE_ALIAS, top bar, Work page body)

**Interfaces:**
- Consumes: Task 3's WorkPage/WorkStrip structure; orphaned `web/src/Dashboard.tsx` (still in tree).
- Produces: `Page` gains `"dashboard"`; top bar = Work · Agents · Dashboard · Pipeline · Setup (Pipeline visibility rule from Task 5 unchanged); `PAGE_ALIAS` maps `dashboard→dashboard`; Work's bottom charts panel removed; WorkStrip removed (counts live on Dashboard); Dashboard.tsx remounted as the page with UsageCharts + TaskOverview; TodayCost in the Agents header stays.

- [ ] **Step 1: Restore the page** (type, alias, top bar, render Dashboard.tsx).
- [ ] **Step 2: Un-fold Work** (remove bottom panel + WorkStrip; keep the rest of WorkPage intact).
- [ ] **Step 3: Verify** tsc + build green; smoke: 5 tabs, `?tab=dashboard` renders charts, Work page clean.
- [ ] **Step 4: Commit** `feat(web): restore Dashboard as top-level page (user ruling)`

### Task 9: Baseline re-run + verification + docs + deploy

**Files:**
- Modify: `.superpowers/sdd/2026-12-01-console-simplify/progress.md` (final metrics + verdicts)
- Modify: `README.md`, `README_CN.md` (navigation section only)

**Interfaces:**
- Consumes: Task 1 baseline table.

- [ ] **Step 1: Re-run the T1-T5 script** exactly as measured in Task 1; record the after table next to the baseline; compute deltas. Target: ≥40% click reduction on the T2→T4 dispatch/approve path, no task slower. If target missed, record the miss with cause — do not silently pass.
- [ ] **Step 2: Logic-untouched proof:**

```bash
git diff --stat main...HEAD -- internal/   # must be empty
cd /Users/dahai/fusion/fusion-console && go test ./... -count=1   # 384 pass expected
```

- [ ] **Step 3: Update README.md + README_CN.md** navigation sections (EN + CN), no other doc churn.
- [ ] **Step 4: Build + deploy:** `make web && make build`, restart console (`./scripts/start.sh restart`), confirm :11480 serves the new UI from the embedded webdist (not stale assets).
- [ ] **Step 5: Close the ledger:** metrics table, verdict per Review Focus item, `PLAN COMPLETE — no push/PR; human review first.`
