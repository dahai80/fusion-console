# Freelancer business end-to-end design — 2026-12-23

## Intent

Complete the Freelancer business pipeline end to end: real automatic bidding after
per-project human approval, real Builder execution, real Acceptor verification, and
real external delivery to the employer. Every external side effect is gated, evidenced,
and auditable. No stage is faked: counts reflect reality, failures surface visibly.

## User-authorized scope change (2026-12-23)

The user explicitly authorized real automatic bidding and external delivery.
Prior local-only restrictions on bidding/delivery are lifted with one hard rule:

- **Every bid requires explicit human approval for that specific project.** No
  automatic, batch, or scheduled bidding without approval. Delivery to the employer
  also requires human confirmation after Acceptor acceptance.

Still forbidden: payments (milestone release, deposits), employer chat initiated
outside the delivery flow, any mailbox mutation, reproducing credentials anywhere.

## Goals

- One project = one work directory under `~/fusion/business`, outputs organized by
  role inside the project.
- Full state machine from scout to employer acceptance, persisted and auditable.
- Real bid submission through the Freelancer API with per-bid evidence.
- Award detection from real evidence only (API bid status / employer award email).
- Builder executes the awarded work inside the project's `builder/` directory.
- Acceptor verifies Builder output deterministically before delivery.
- Delivery package submitted to the employer only after human confirmation.
- Console workbench shows real stage counts and per-stage actions.

## Non-goals

- No payment/milestone handling.
- No employer negotiation chat beyond bid and delivery messages.
- No scheduled auto-bidding daemon.
- No multi-tenant anything: single operator, local machine.

## Anti-goals (failure even if it works)

- A bid submitted without per-project approval.
- Award inferred from anything other than real evidence.
- Delivery sent without Acceptor pass + human confirmation.
- Stage counts showing zeros while work exists (the original sin this design fixes).

## Project work directory (decided with user, 2026-12-23)

Root: `~/fusion/business/freelancer-<project_id>-<title-slug>/`
(email-only leads: `freelancer_email-<safe-id>-<slug>/`).

- Created at lead decision (first approval/reject transition out of scouted).
- Scouted-only leads stay in `unified_leads.jsonl`; no directory yet.
- Canonical identity lives in `project.json`; the directory name is a convenience
  label, never the identity.
- Existing `history/<id>/vNNN/` versioning moves into each role directory.

Layout:

```
project.json        # canonical id, stage, timestamps, source refs, dir name
scout/              # lead evidence pointers (API/email raw locations)
analyst/vNNN/       # analysis.json per version
bidder/vNNN/        # quote.json + pitch per version
bid/                # real bid receipts: bid id, amount, period, status, timestamps
award/              # award evidence (API record / employer email locator)
builder/            # execution workspace (worker cwd) + outputs + run logs
acceptor/vNNN/      # acceptance reports per version
delivery/vNNN/      # delivery package + submission receipt
events.jsonl        # per-project audit: actor, action, inputs, outputs, errors
```

- Reject/Rework archives the current version per role, same semantics as the
  existing reviewer design (reject terminal, rework only from quote_drafted,
  history viewable).
- `~/fusion/business/.gitignore` gains `freelancer-*/` so project outputs (which
  reference credentials and hold client material) never enter the business repo.

## State machine

```
scouted ──Analyst──> analyzed ──Approve──> quote_drafted ──BidApprove──> bid_submitted
   ▲                    │                       │                               │
   │                  Reject                  Reject                  award evidence
   │                    │                       │                               ▼
   │                    ▼                       ▼                            awarded
   │                 rejected               rejected                           │
   │                                          │                          Builder run
   └────── Rework (only quote_drafted) ───────┘                               │
                                                                       builder_done
                                                                              │
                                                                       Acceptor check
                                                                       pass │  fail─┐
                                                                            ▼        ▼
                                                                        accepted  rework
                                                                            │  (builder)
                                                                  human confirm
                                                                            ▼
                                                                        delivered
                                                                            │
                                                                  employer acceptance
                                                                            ▼
                                                                          closed
```

- `rejected` stays terminal; rework only from `quote_drafted` (unchanged reviewer rules).
- `quote_drafted -> bid_submitted` requires the bid approval payload: approver,
  amount, period, pitch, and it must be for the project in question — recorded in
  `bid/` and `events.jsonl`.
- `awarded` requires real evidence: Freelancer API shows the bid awarded, or an
  award email from `freelancer.com` whose project id matches. Never inferred from
  the quote or from silence.
- `delivered` requires a delivery receipt; `closed` requires employer acceptance
  evidence or a user-confirmed manual close with reason.
- Builder rework loops `builder_done -> building` with a new version directory.

## Freelancer execution adapter

New module (Go, `internal/server/freelancer/`) owning all outbound Freelancer calls:

- Bid submit, bid status query, project read: Freelancer HTTP API, token from
  `FREELANCER_OAUTH_TOKEN` env then the existing keychain entry (same resolution
  as the Scout; never logged or persisted).
- Every call: bounded timeout, retry only on idempotent reads, response stored as
  the receipt in `bid/` (submission) or `award/` (status evidence).
- Fail visible: API error surfaces to the workbench with the daemon-style message;
  no offline demo envelope for any mutation.
- Read paths (bid status polling, project read) are the only automatic calls;
  writes (bid submit, delivery message) fire only on explicit human action.

## Builder and Acceptor

- Builder = a managed agent run through the console agent adapter, using the
  **fusion-code** CLI (user decision, 2026-12-23; the console injects
  `FUSION_*` provider env per the existing fusionCodeEnv path — never
  `ANTHROPIC_*`), with cwd = the project's `builder/` directory, given:
  requirement text, analysis, quote scope, and the project workdir contract.
  Outputs land in `builder/`; run log captured; each run a version.
- Builder completion requires a self-declared deliverable list + exit status;
  both recorded.
- Acceptor = deterministic checker (`scripts/freelancer_acceptor.py` in the same
  style as analyst/bidder scripts): verifies declared deliverables exist, run log
  has no fatal errors, package integrity; produces `acceptor/vNNN/report.json`
  with pass/fail and reasons. Acceptor fail blocks the delivery confirmation UI.
- Delivery packaging: Builder deliverables + acceptance report zipped into
  `delivery/vNNN/`; human confirms; adapter sends via the Freelancer API message
  endpoint on the awarded project; receipt stored.

## Bilingual role documents (user decision, 2026-12-23)

Every role's document output exists in both Chinese and English, stored side by
side in the same version directory:

- Analyst: `analysis.json` (data, single copy) + `analysis.zh.md` / `analysis.en.md`
- Bidder: `quote.json` + `quote.zh.md` / `quote.en.md`; pitch likewise
- Acceptor: `report.json` + `report.zh.md` / `report.en.md`
- Builder: `deliverables.json` + `summary.zh.md` / `summary.en.md`

Rule: deterministic data (JSON) is single-copy language-neutral truth; the paired
`.zh.md`/`.en.md` carry the human-readable narrative. Both are generated in the
same role run — missing one language file fails that role's output validation.
External-facing documents (bid pitch, delivery message) default to English
(Freelancer is English-language); the Chinese copy is for the operator.

## Console workbench changes

- `stageStats` and filters read real stages; Builder/Acceptor counts stop being
  hardcoded zeros.
- New per-stage actions: Bid approve+submit (with confirmation payload), Builder
  run/status, Acceptor run, Delivery confirm.
- Detail panel shows bid receipts, award evidence, acceptance report, delivery
  receipt; audit trail readable from `events.jsonl`.
- Role roster counts (bidder in-stage vs completed) recomputed from real stages.

## Migration

- Existing 2 non-scouted leads (and any future history trees) move into their
  project directories on first access or by a one-shot migration script.
- `analysis/`, `quotes/`, `history/`, `rejected/` under the console data dir stay
  read-only during a grace period, then removed after verified migration.

## Credentials and safety

- Freelancer token: env then keychain, never logged, never in any file under the
  project directory, never in receipts (receipts store bid ids and status, not tokens).
- QQ mailbox stays read-only (award email evidence uses the existing Scout email path).
- All comments/logs English; README bilingual; no commits/pushes/PRs for this
  feature — implementation stays on the local branch until the user says otherwise.

## Settled decisions (2026-12-23, user)

1. Builder engine: managed agent path with the **fusion-code** CLI.
2. Award polling: manual refresh only — a "check award" button on
   `bid_submitted` leads calls the adapter's bid-status read; no background poll.
3. Non-code work (writing, data entry): same Builder path with a lighter
   Acceptor rule set (deliverables exist + summary present + package integrity;
   no build/test gates).
