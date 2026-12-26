# P0 Delivery Evidence and Read-Compatible Migration

## Notification is not formal delivery

The delivery confirmation route sends one explicitly authorized employer message. A valid `MessageReceipt` proves only that notification attempt. It does not prove package upload, formal project submission, employer acceptance, payment, or income.

After a valid message receipt, the route returns `notification_only: true` and persists stage `delivery_verification`. The prior Acceptor approval remains valid. The route stores `delivery/vNNN/receipt.json` and `delivery/vNNN/facts.json`.

`facts.json` records:

- `message_status`: `sent` or `unknown`
- `message_id`: reconciliation identifier only; not rendered in the workbench or event log
- `package_sha256`: hash of the actual local `package.zip`
- `formal_submission_status`: `unverified` until independently validated
- `verification_status`: `verification_required`, `historical_review_required`, or `evidence_integrity_error`; P0 has no trusted path that emits `verified`
- `verification_owner` and `verification_due_at`: local verification responsibility and deadline
- `evidence_integrity_error`: present when stored evidence is missing, unreadable, malformed, or inconsistent; this is a fail-visible state, not ordinary absent evidence

## Unknown message outcomes

A transport failure, missing receipt ID, zero receipt ID, or other invalid receipt is an unknown message outcome. The handler persists `message_status: unknown`, formal submission `unverified`, and verification required before returning an error.

Unknown outcomes do not authorize automatic resend, restart resend, delivery success, employer-accepted close, or revenue. A second confirmation conflicts because the project has left `accepted`. Operators must reconcile the actual upstream state through a separately designed verification flow.

## P0 formal-delivery trust boundary

No `delivery/vNNN/formal_submission.json` content can preserve effective stage `delivered` in P0. A local declaration—even one containing project, milestone, submission, timestamp, validator, and validation-basis fields—is self-asserted data, not an independently trusted official read-back. The resolver logs such declarations but always returns `delivery_verification`, with formal submission `unverified`.

Message-only statuses, message receipts, package files, local Acceptor reports, and local formal declarations are insufficient. Corrupt formal declarations additionally produce `evidence_integrity_error`; they are never promoted.

This P0 change does not implement formal upload/submission, trusted proof import, or upstream verification. No formal evidence is generated or backfilled for real historical records. A future trusted verification flow must independently bind the project, milestone, submission, and package before it can introduce a `verified` state.

## Legacy read behavior

Legacy raw `delivered` records with a package and message receipt resolve during reads to `delivery_verification` with `historical_review_required`, including records carrying local formal declarations. The package hash is recomputed. Message status is derived from the stored receipt. P0 never preserves `delivered` from local files alone.

Read resolution performs local file reads only. It does not rewrite `project.json`, create facts for old history, backdate evidence, fabricate receipts, call external APIs, resend messages, or add revenue. Unreadable facts, package hash mismatches, and missing package evidence fail visible instead of claiming delivery.

## Close semantics

`employer_accepted` close requires both formal submission and verification status `verified`. Since P0 has no trusted verification path, employer-accepted close remains unavailable and returns conflict `formal_delivery_verification_required`; this includes locally declared formal evidence. Manual local-disposition close remains available with a reason.

Manual close still requires a reason. It records `local_disposition: true`; it is not an assertion of client acceptance, formal delivery, payment, or income. Closed remains terminal.

## Controller integration

`resolveBusinessDelivery(canonicalID)` is the shared resolver seam. Shared lead/card derivation must call it, attach the resulting `delivery_facts` to the lead payload, and use the effective stage for legacy records. The integration belongs to the controller-owned shared business read path, not this module.
