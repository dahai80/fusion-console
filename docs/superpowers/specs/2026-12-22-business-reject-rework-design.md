# Business Workbench: Reject + Rework + History

**Date:** 2026-12-22
**Branch:** `feat/freelancer-scout` (local-only; no commits)
**Status:** Approved by user 2026-12-22

## Intent

Today the Business Workbench is a one-way ratchet: a lead moves from
`scouted` to `analyzed` to `quote_drafted`, and nothing moves back. The
reviewer has only one button ("Approve and draft quote") and no way to:

- refuse a bad-fit lead without leaving it parked in the queue;
- send a drafted quote back for a fresh analysis when the price or the
  pitch is wrong;
- see what an earlier version of the analysis or quote said before it
  was overwritten.

This spec adds three missing reviewer actions — Reject, Rework, and a
versioned history — so the human stays in the loop without becoming a
data-entry clerk.

## User's decisions (verbatim)

- **Reject:** "终态，永不回来" — terminal; a rejected lead is never
  re-analyzed and never returns to the pipeline.
- **Rework:** "历史分析和报价按照版本管理，可以打回则清空，但可以查看历史"
  — history is versioned; rework clears current analysis+quote and
  returns the lead to `scouted`, but earlier versions stay browsable.
- **Rework entry:** "只在 quote_drafted 阶段" — the Rework button
  only appears once a quote draft exists. To redo a lead that has only
  been analyzed, the reviewer just runs Analyst again (no dedicated
  button needed).

## Goals

1. Reviewer can Reject a lead from `analyzed` or `quote_drafted`. The
   lead becomes terminal (`stage = "rejected"`), shows up under a new
   Rejected card count, and is excluded from future Analyst runs.
2. Reviewer can Rework a lead from `quote_drafted`. The lead returns to
   `scouted`; current `analysis.json` and `quote.json` are archived to
   `history/<canonical_id>/vNNN/` and deleted from the live paths; the
   next Analyst run starts clean.
3. Every overwrite of an analysis or quote (including the implicit
   overwrite when Analyst is re-run on an already-analyzed lead) first
   archives the previous artifact to the version directory.
4. Reviewer can read the history of a lead: list of versions with
   timestamps, plus the rework/reject audit trail.
5. Local-only. No Team dispatch, no external submission, no scheduler.

## Non-goals

- Auto-reject based on score threshold.
- Multi-reviewer approval chains.
- Restoring an old version as the live one (only "archive and clear"
  is supported; restoration would be a separate feature).
- Email or API re-ingestion of a rejected lead: a rejected lead is
  terminal at the Console level; if the upstream Scout re-ingests the
  same canonical id, the analyst/bidder paths must still refuse it.

## Anti-goals

- Showing rejected leads in the active queue by default.
- Losing history on rework — the whole point of rework is that the
  previous version survives.

## Constraints

- All work local and uncommitted (user's binding constraint from the
  earlier freelancer-scout session).
- No external mutations: no bidding, employer contact, payments,
  mailbox writes.
- Comments, logs, CI, GitHub: English only. `README.md` English;
  `README_CN.md` Chinese.
- TDD required: failing test first, observe RED, implement minimal
  code, observe GREEN, run full suites.
- Python tests run with `source /Users/dahai/fusion/.venv/bin/activate
  && python -m pytest scripts/ -q`.
- Frontend tests run with `cd web && bun test src/`.
- Go tests run with `go test ./internal/server -run <Pattern> -count=1`.

## Stage state machine

```
scouted ──Run Analyst──> analyzed ──Approve──> quote_drafted
   ▲                       │                      │
   │                       │                      │
   │                    Reject                 Reject
   │                       │                      │
   │                       ▼                      ▼
   │                    rejected              rejected
   │                   (terminal)            (terminal)
   │                                              │
   └────────────── Rework ────────────────────────┘
                  (only from quote_drafted)
```

Rejecting is allowed from `analyzed` or `quote_drafted`. Rejecting
from `scouted` is a no-op (HTTP 400) — there is nothing to refuse yet.

Rework is allowed only from `quote_drafted`. Calling rework on a lead
in any other stage returns HTTP 400.

## Filesystem layout

```
~/.fusion/fusion-console/business-team/
  analysis/<basename>.json              # live
  quotes/<basename>.json                # live
  history/<canonical_id_safe>/
    v001/
      analysis.json                     # archived analysis (may be absent for v001 if rework happened before first analysis; see edge cases)
      quote.json                        # archived quote (always present when rework archives)
      rework.json                       # {reworked_at, reworked_by, reason}
    v002/
      analysis.json
      quote.json
      rework.json
    reject.json                         # terminal tombstone (only present for the final version when rejected)
  rejected/<canonical_id_safe>.json     # tombstone: {canonical_id, rejected_at, rejected_by, reason, last_stage, last_version}
```

`canonical_id_safe` is the canonical id with `:` replaced by `_`
(e.g. `freelancer:40877696` → `freelancer_40877696`).

Version numbering: when archiving, the next version directory is
`v%03d` = highest existing `v*` dir + 1, or `v001` if none. The reject
tombstone lands inside the *current* (live) version dir at the moment
of rejection; if no history exists yet, the tombstone is written at
`history/<cid>/v001/reject.json`.

## Archival rules

- **Before Analyst overwrites** an existing `analysis/<basename>.json`:
  archive it (and the paired `quotes/<basename>.json` if present) to
  `history/<cid>/vNNN/`, then delete the live files, then proceed.
- **Before Bidder overwrites** an existing `quotes/<basename>.json`:
  archive just the quote to `history/<cid>/vNNN/`, then delete the
  live file, then proceed. (The analysis is still live in this case,
  so we archive a copy of the analysis too — the version dir is meant
  to be self-contained.)
- **On Rework** from `quote_drafted`: archive both analysis and quote
  to `history/<cid>/vNNN/`, write `rework.json` audit, delete both
  live files, set lead stage back to `scouted` (the in-memory read
  model already derives stage from artifact presence, so deleting the
  files is sufficient — no separate stage write).
- **On Reject**: archive the current analysis/quote if present to
  `history/<cid>/vNNN/` (or reuse the existing vNNN if nothing was
  modified since the last archive — see "idempotent archive" below),
  write `history/<cid>/vNNN/reject.json`, delete live files, write
  the top-level tombstone at `rejected/<cid>.json`.

### Idempotent archive

If the live analysis/quote bytes equal the bytes already in the
highest existing version dir, skip creating a new version (reuse it).
This prevents spurious empty versions when a reject happens right
after a rework.

## API additions

All routes are wrapped in `s.auth.Require` and registered before the
SPA fallback, matching the existing `/api/team/business/advance`.

### POST `/api/team/business/reject`

Body:
```json
{
  "team": "freelancer-business",
  "lead_ids": ["freelancer:40877696", "freelancer_email:abc"],
  "reason": "Budget too low for scope",
  "rejected_by": "dahai"
}
```

Response 200:
```json
{
  "team": "freelancer-business",
  "results": [
    {"canonical_id": "freelancer:40877696", "status": "rejected", "detail": "history/freelancer_40877696/v003"},
    {"canonical_id": "freelancer_email:abc", "status": "skipped", "detail": "lead not in analyzed or quote_drafted"}
  ]
}
```

Validation:
- `team` required, must be the configured business team.
- `lead_ids` non-empty, each must currently be in `analyzed` or
  `quote_drafted`; others are reported as `skipped`.
- `reason` required, trimmed, 1–500 chars.
- `rejected_by` required, trimmed, 1–120 chars.

### POST `/api/team/business/rework`

Body:
```json
{
  "team": "freelancer-business",
  "lead_id": "freelancer:40877696",
  "reason": "Quote too aggressive, redo analysis",
  "reworked_by": "dahai"
}
```

Response 200:
```json
{
  "team": "freelancer-business",
  "canonical_id": "freelancer:40877696",
  "status": "reworked",
  "archived_version": "v002",
  "lead": { /* updated businessLead shape with stage=scouted */ }
}
```

Validation:
- Single lead only (one rework per call — clearer audit).
- Lead must be in `quote_drafted`.
- `reason` 1–500, `reworked_by` 1–120.

### GET `/api/team/business/history?team=<team>&lead_id=<cid>`

Response 200:
```json
{
  "team": "freelancer-business",
  "canonical_id": "freelancer:40877696",
  "current_version": "v003",
  "versions": [
    {
      "version": "v001",
      "has_analysis": true,
      "has_quote": true,
      "rework": {"reworked_at": "2026-12-22T22:00:00Z", "reworked_by": "dahai", "reason": "…"},
      "reject": null
    },
    {
      "version": "v002",
      "has_analysis": true,
      "has_quote": true,
      "rework": null,
      "reject": {"rejected_at": "…", "rejected_by": "…", "reason": "…"}
    }
  ]
}
```

This is a read-only summary. Fetching the full content of an archived
analysis or quote is out of scope for v1; the version list is enough
for the reviewer to see "what happened".

## Read-model changes

`businessLead` gains:
- `stage` may now also be `"rejected"`.
- `rejected` block (omitempty): `{rejected_at, rejected_by, reason,
  last_stage, last_version}` — populated when the top-level
  `rejected/<cid>.json` tombstone exists.

`businessCards` gains a 7th entry: `{role: "rejected", count: N,
description: "Terminal — refused by reviewer"}`.

The lead list filter logic in `BusinessWorkbench.tsx` adds a
"Rejected" tab that shows only rejected leads. The default "All" tab
excludes rejected (to keep the active queue clean); the user can
still find them under Rejected.

## Analyst/Bidder overwrite hook

Both writer paths in `internal/server/teambusiness.go` (around the
calls that shell out to `freelancer_analyst.py` and
`freelancer_bidder.py`) gain a pre-step:

```go
archiveExistingBusinessArtifacts(consoleDir, canonicalID) (archivedVersion string, err error)
```

This function:
1. Computes the live analysis/quote paths from the canonical id.
2. If neither exists, returns `"", nil`.
3. Otherwise, picks the next version dir (or reuses the latest if
   bytes match), copies analysis+quote into it, deletes the live
   files, returns the version string.

Both writer paths ignore a `("", nil)` result and otherwise log the
archived version.

Rejected-lead guard: both writer paths must first check
`rejected/<cid>.json`; if present, return a 409
`lead_rejected` error before doing any work.

## Frontend changes

`web/src/team/business.ts`:
- `BusinessLead.stage` union gains `"rejected"`.
- New types: `BusinessRejection`, `BusinessHistoryVersion`,
  `BusinessHistoryResponse`.
- New API bindings in `web/src/api.ts`: `teamBusinessReject`,
  `teamBusinessRework`, `teamBusinessHistory`.

`BusinessWorkbench.tsx`:
- Cards row gains a Rejected card (7th), wired to filter the queue.
- Lead Detail for `analyzed` or `quote_drafted` shows a "Reject"
  button (outline variant, rose/red tint per DESIGN.md status palette)
  next to the existing Approve/Rework buttons. Click prompts for
  reason + approver in a modal.
- Lead Detail for `quote_drafted` shows a "Rework" button (outline,
  amber) that prompts for reason + approver.
- Lead Detail gains a collapsible "History" section that lazily
  fetches `/api/team/business/history` on first expand and lists
  versions newest-first.

New translations in `web/src/locales/zh.ts` and `en.ts` for every new
UI string. (Chinese inline in components, `t()` maps via locales.)

## Edge cases

- **Rework with no history yet.** First rework creates `v001/`
  containing the artifacts being cleared. The new analysis after the
  rework will be archived into `v002/` on the *next* overwrite.
- **Reject right after rework.** Idempotent archive prevents an empty
  version; the reject tombstone lands in the most recent version dir.
- **Analyst re-run on an already-analyzed lead.** Behaves like an
  implicit rework minus the audit entry: archives the current
  analysis (and quote if present) before overwriting. This means
  "re-run Analyst" is the de-facto rework path for analyzed-but-not-
  quoted leads, exactly as the user described.
- **Concurrent writes.** Single-user console; no locking. If two
  archive calls race, the version-dir scan is best-effort — worst
  case one version is skipped in numbering, never data loss (files
  are moved, not deleted).
- **Rejected lead re-ingested by Scout.** The analyst path checks
  the tombstone first and refuses with 409. The lead reappears in
  the queue filtered under Rejected; it never re-enters the active
  pipeline.

## What's left to the builder

- Exact Tailwind classes for the Reject/Rework buttons (match the
  existing destructive/warning button style in the codebase).
- Exact modal primitive to use for the reason+approver prompts
  (match existing modals in TeamPage).
- Whether the history section auto-expands on lead selection or
  waits for click (default: wait for click).
- Python vs Go for the archive helper. Recommendation: Go, because
  both writer paths are in Go and the helper is filesystem-only.

## Open decisions made by me (not the user)

- **7th card** vs folding rejected into "All": chose 7th card so the
  count is visible without filtering.
- **Tombstone at two paths** (top-level `rejected/<cid>.json` + in-
  version `reject.json`): the top-level tombstone is the fast guard
  for the analyst/bidder paths; the in-version one is for history
  browsing. Both are written atomically enough for a single-user
  console.
- **No restoration** of an old version as live: out of scope; rework
  always means "start fresh," never "roll back."
