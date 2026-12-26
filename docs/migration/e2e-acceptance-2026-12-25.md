# Console settlement rectification — E2E acceptance and audit (2026-12-25)

Question answered: does the fusion-console rectification work (platform
settlement P2/P3 cutovers plus earlier fix waves) satisfy the acceptance
bar end to end — not just in unit suites but against live services?

Verdict: **PASS with two upstream/known gaps** (one filed upstream as
dahai80/fusion-harness#482, one documented as a pre-existing contract
behavior). Everything under console control is verified working,
fail-closed, and consistent with the settlement plan
(`architecture/fusion-factory-platform-settlement-2026-12-25.md`).

## Live E2E evidence

Environment: temp console data dir, console binary rebuilt from
`feat/freelancer-scout` (includes 470e227), live fusion-guard test daemon
(v0.2.0-rc.19, `guard.admit.material`, shared secret via env only) and live
fusion-harness daemon (v0.75.0) on isolated sockets.

### Guard-gated pilot admission (Go watcher path)

Fixture leads written into `<data>/business-team/scout/unified_leads.jsonl`;
console startup watcher pass produced the journal at
`business-team/pilot/default/events.jsonl`:

| Lead facts | Guard verdict | Console admission |
|---|---|---|
| `model_scope: auto` | admit | `review_candidate` |
| `model_scope: local_only` | blocked_scope/local_only | blocked, operator message mapped |
| no scope | blocked_scope/unknown_scope | blocked, operator message mapped |

### Fail-closed behavior (three distinct proofs)

1. Guard reachable but secret wrong (env omitted): all three leads blocked
   with visible reason `material admission gate error (fail closed): guard
   daemon error -32001: unauthorized: secret denied`. No silent admit.
2. Guard transport dead (Python import path, dead socket): `ImportPaused:
   material admission gate unavailable (fail closed): guard error [-32010]:
   connect … No such file or directory`.
3. Guard not configured (unit): `TestScopeGateNilFailsClosed` blocks.

### pilot_import.py (Python cutover)

- Guard path vs `--scope-admit legacy` on the same journal: identical
  totals, `match: true`, zero scope_blocked divergence.
- `g1_decision` journal events correctly bypass the gate (contract: only
  acquisition-kind material is gated).

### Stop evidence (harness authority)

- Console forwarding (33b16ed) covered by unit tests
  (`TestReportStopEvidenceMapsReasonAndParsesResult` et al.) plus a live
  daemon probe: `stop_evidence.report` validates contract fields (bogus
  reason and empty receipt rejected), `natural` → `emitted: false`.
- **Upstream gap (filed, dahai80/fusion-harness#482):** the harness daemon
  has no LifecycleBus jsonl sink wiring (`fusion_harness/daemon.py` offers
  no flag/env), so accepted reports are validated + logged but never
  journaled — every real deployment returns `emitted: false`. Console-side
  forwarding is correct; the durable authority record needs the upstream
  fix.

## Defects found by this E2E and fixed (TDD, RED→GREEN)

1. **model_scope dropped by the lead projection**
   (`businessLeadProjectionForPilot`): guard only ever saw scopeless facts,
   so every acquisition ruled unknown_scope even when the lead declared a
   scope. Pre-existing (the legacy Go gate had the same blindness — parity
   held, no regression), but it made the guard cutover unable to ever admit.
   Fixed; test `TestLeadProjectionForwardsModelScopeToGuard`.
2. **Python tenant default mismatch**: `build_guard_admit` defaulted
   `fusion-console` while the daemon bootstraps only `default` (and the Go
   client was already fixed to `default` in 6455a6a). Fixed;
   `test_build_guard_admit_default_tenant_matches_daemon_bootstrap`.
3. **Python client had no socket_path override** (parity with
   `GuardConfig.SocketPath`). Fixed; covered in the same test.

Commits: 470e227 (fixes + tests), 6455a6a (Go tenant default, earlier E2E
finding).

## Audit pass

- Secrets: guard shared secret resolved from `FUSION_GUARD_SHARED_SECRET`
  env only; test config.json carries no key material. Harness/guard socket
  paths configurable; secrets never in config files.
- Fail-visible: guard denials, transport errors, and harness forward
  failures all log with reasons; no silent drops found in the admission or
  stop-evidence paths.
- English logs/comments verified in all touched files; gofmt clean; `go
  vet ./...` clean.
- Suites: Go full `go test ./... -count=1` green; scripts 31 pytest + 272
  unittest green; agent-studio 5268 passed / 12 skipped (P3 cutover).
- Deprecation markers intact (`materialScopeBlocked`,
  `filter_scope_blocked` legacy path) — deletions remain gated per plan.

## Known non-issues (documented)

- `g1_decision` events skip the guard gate by contract — only
  acquisition-phase material is gated. Verified live.
- Watcher-path scopeless leads still block (`unknown_scope`) until the
  upstream scout (P6, fusion-channel) writes `model_scope` into
  `unified_leads.jsonl`. Console now forwards the field when present.

## Gaps outside this repo's control

| Gap | Where tracked |
|---|---|
| Harness daemon persists no stop-evidence journal | dahai80/fusion-harness#482 — **RESOLVED 2026-12-25** (PR #483, v0.75.1: `--jsonl-dir`/`FUSION_HARNESS_JSONL_DIR` wires the LifecycleBus sink; live E2E shows `emitted: true` + durable journal record; acceptance comment 8062100427). Deploy harness with the jsonl sink. |
| Harness daemon-side `emitted: false` until #482 lands | **RESOLVED** — flips to `emitted: true` once the daemon runs with `--jsonl-dir` |
| Scout does not yet emit `model_scope` on leads | P6 channel cutover (factory-ai#21) |

Push/PR remains gated on operator approval (repeatedly requested, not
granted); all work sits on local branch `feat/freelancer-scout` (console
commits through 470e227) and agent-studio 271a71c.
