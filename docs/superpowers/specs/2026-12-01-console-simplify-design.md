# fusion-console Simplify — UI/UX Restructure Design

> Status: DRAFT for human approval. Branch target: `feat/console-simplify`
> (cut from current `main` M4 tip; main stays untouched pending the M4
> review). 2026-12-01.

## Intent

fusion-console is a developer tool. The current UI is a feature inventory:
8 top-level tabs, mode switches inside pages, and a 2494-line App.tsx +
1713-line PipelinePage where every screen re-renders the world. The
developer's actual jobs are three: **dispatch work, watch it run, approve
the gates**. The restructure reorganizes navigation around those jobs,
adds keyboard-first interaction, and removes duplication — business logic
(backend handlers, contracts, daemon wiring) does not change.

## Goals

1. Task-based IA: top-level navigation ≤ 5 entries, each named after a job
   to be done, not a backend subsystem.
2. Keyboard-first: command palette (Cmd+K) covering navigation and the
   10 highest-frequency actions; every gate approval dispatchable without
   the mouse.
3. Deduplication: one surface per piece of information (run status appears
   once; agent registry appears once; cost data appears once).
4. Measured: a 5-task scripted baseline (clicks / page hops / seconds)
   recorded BEFORE the change; the same script re-run after; target ≥ 40%
   click reduction on the dispatch→approve→artifact path.
5. Component hygiene: App.tsx and PipelinePage each decomposed to files
   < 400 lines; failure/empty states share one set of components.

## Non-goals

- No backend/API changes (internal/server untouched except, if strictly
  needed, none is anticipated; webdist rebuild is expected).
- No visual redesign of the design language: DESIGN.md (zinc + indigo,
  lucide-react, dark mode) stays authoritative.
- No new business capability; the palette only exposes existing routes.
- No i18n rework (bilingual copy conventions stay).

## Approaches considered

- **A. Pure subtraction** — delete rarely used tabs, keep structure.
  Cheapest, but leaves the mode confusion and mouse-only approvals intact.
- **B. Full IA rebuild + keyboard layer (chosen)** — task-based nav, one
  command palette, decompose the two mega-components. More work, but the
  user asked for keyboard/commands in wave one, and both changes touch the
  same files — splitting them means rebuilding App.tsx twice.
- **C. New shell from scratch** — rejected: throws away working chat/SSE
  wiring, high regression risk for zero logic gain.

## New information architecture

| Now (8 tabs) | After | Why |
| --- | --- | --- |
| Chat (+ side tab Team) | **Work** (chat + dispatch feed stay the home surface) | chat is the main brain; merges the dispatches sidebar already living there |
| Agents (+ Dashboard partially) | **Agents** (workers, teams view merges in) | team page = roster of agents; same mental model |
| Pipeline | **Pipeline** (kept as a Work sub-surface, deep-linkable, out of the top bar when idle) | pipeline matters only when a delivery project is active |
| Dashboard | **Dashboard** (kept as its own top-level page — user ruling 2026-12-01, supersedes the original fold-into-Work plan) | usage charts + task overview stay a first-class surface |
| Gateway | **Setup** (gateway + models + knowledge base + code install) | all "configure the machine once" jobs live together |
| Knowledge Base | Setup | same |
| Team | Agents | same data domain |
| Feedback | footer/help menu entry | not a daily job |

Top bar after: **Work · Agents · Dashboard · Pipeline · Setup** (+ account
menu; 5 entries, within the ≤5 goal). Pipeline is always visible (user
ruling 2026-12-01, supersedes the original hide-when-idle rule).
Costs stay visible in the Agents header (today-cost figure), Dashboard
keeps its charts + task overview.

## Command palette + keyboard (wave one)

- `Cmd+K` palette: fuzzy list of pages, conversations, live runs, pipeline
  gates awaiting approval, and actions (new chat, toggle theme, logout).
  Built on a small headless combobox (no new heavy dependency — Radix/
  cmdk-style primitive implemented in components/ui.tsx if bundle cost
  demands).
- Global keys: `g w` Work, `g a` Agents, `g p` Pipeline, `g s` Setup;
  `n` new chat; `⌘⏎` send; `j/k` move through gate approval list, `⏎`
  open, `a` approve, `r` reject — with a visible one-line hint bar when a
  gate list has focus.
- Input fields keep their native keys; shortcuts disabled while typing.

## Baseline + verification (proves correctness besides you and me)

1. **Scripted task baseline, before any edit** (recorded into the plan
   workspace): (T1) login→new chat→send a message; (T2) dispatch an agent
   task; (T3) open Pipeline→browse source→ignore one row; (T4) approve an
   open gate; (T5) find today's cost. Each: clicks + hops + seconds.
2. **Same script re-run after** — ≥40% click reduction target on the
   dispatch→approve path, no task slower.
3. `go test ./...` green (384) + `tsc` + `bun build` green; diff contains
   no `internal/server` changes — logic unchanged by construction.
4. bizplane daemon contract unchanged: any UI-removed entry point still
   exists server-side; state machine still rejects invalid ops.
5. Independent fresh-model review of the whole branch after the wave.
6. Human uses it for a week — final judge.

## Constraints

- DESIGN.md tokens only; no new colors/icons beyond lucide-react.
- Dark mode must keep working on every touched surface.
- Webdist rebuild + `make build` each commit; binary stays embed-current.
- English-only comments; bilingual user-facing copy unchanged.
- Each sub-step keeps the app runnable (no long-lived broken intermediate).

## Left to the builder

- Exact palette item list and ranking (derives from the T1-T5 baseline).
- Component split boundaries inside App.tsx / PipelinePage.
- Which of the folded surfaces keep a deep-link alias.
