# Business Reject + Rework + History Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add Reject (terminal), Rework (return to scouted with versioned archive), and a browsable version history to the Business Workbench, so the reviewer has the full refuse / redo / inspect loop instead of a one-way ratchet.

**Architecture:** Go owns the archive helper (filesystem move + version numbering) because both writer paths already live in `teambusiness.go`. Two new endpoints (`reject`, `rework`) plus one read endpoint (`history`) are added next to the existing `advance` handler. Frontend adds a Rejected card, two action buttons on the Lead Detail, and a collapsible History section. Rejected leads are guarded against by both writer paths via a tombstone file check.

**Tech Stack:** Go 1.x (net/http, encoding/json, os, path/filepath), Python 3.12 (pytest for the analyst/bidder scripts), React 19 + TypeScript + Tailwind v4 + bun test, lucide-react icons.

**Spec:** `docs/superpowers/specs/2026-12-22-business-reject-rework-design.md`

## Global Constraints

- All work local and uncommitted. **No commits to the repo.** The binding user constraint from the freelancer-scout session: "注意这个方案和专门为这个方案的实现只保留在本地，不提交配置库".
- No Team dispatch, no external submission, no scheduler, no mailbox mutation, no employer contact.
- Comments, logs, CI, GitHub artifacts: English only. `README.md` English; `README_CN.md` Chinese.
- TDD required: failing test first, observe RED, implement minimal code, observe GREEN, run full suites.
- Python tests: `source /Users/dahai/fusion/.venv/bin/activate && python -m pytest scripts/ -q`.
- Go tests: `go test ./internal/server -run <Pattern> -count=1` from the repo root.
- Frontend tests: `cd web && bun test src/` (currently 97 passing).
- TypeScript: `cd web && bunx tsc -b --force` must be clean.
- 4-space indent (Go uses gofmt tabs per repo rule).
- No docstrings in Python; always include logging.
- Canonical id sanitization: replace `:` with `_` (e.g. `freelancer:40877696` → `freelancer_40877696`).
- Version dir format: `v%03d` (e.g. `v001`, `v002`).

## Review Focus

Five input classes the spec implies but no single task's tests fully exercise; each gets a pinning test in the owning task:

1. **Lead id with no live artifacts** (freshly scouted, never analyzed). Reject must report `skipped`, not create empty version dirs. → Task 2.
2. **Reject on a lead already rejected** (idempotency). Second reject must report `already_rejected` without rewriting the tombstone. → Task 2.
3. **Rework on a lead in `scouted` or `analyzed`** (wrong-stage guard). Must return 400, not silently clear. → Task 3.
4. **Analyst re-run on an already-analyzed lead with a paired quote.** Archive must move both files into one version dir. → Task 4.
5. **History list when only some versions have a quote** (e.g. rework happened before first bidder run). Versions with no quote must still appear, with `has_quote: false`. → Task 5.

---

### Task 1: Canonical-id helper + version-dir scanner

Smallest reusable piece: pure functions that the archive helper and the
tombstone writer both need. No I/O yet.

**Files:**
- Create: `internal/server/businesshistory.go`
- Test: `internal/server/businesshistory_test.go`

**Interfaces:**
- Consumes: nothing from earlier tasks.
- Produces:
  - `func businessCanonicalSafe(canonicalID string) string` — replaces
    `:` with `_`, trims whitespace, rejects empty after trim.
  - `func businessHistoryRoot(consoleDir, canonicalID string) string` —
    returns `<consoleDir>/business-team/history/<safe>`.
  - `func businessNextVersionDir(historyRoot string) (version string,
    absPath string, err error)` — scans `historyRoot` for `v*` dirs,
    returns the next `v%03d`. If the directory does not exist, returns
    `("v001", <path>/v001, nil)` without creating anything.
  - `func businessLiveArtifactPaths(consoleDir, canonicalID string)
    (analysisPath, quotePath string)` — returns the live file paths
    using the existing `business-analysis` / `business-quotes`
    conventions already used in `teambusiness.go`.

- [ ] **Step 1: Write the failing test**

```go
func TestBusinessCanonicalSafeReplacesColon(t *testing.T) {
    if got := businessCanonicalSafe("freelancer:40877696"); got != "freelancer_40877696" {
        t.Fatalf("got %q", got)
    }
    if got := businessCanonicalSafe("freelancer_email:abc-def"); got != "freelancer_email_abc-def" {
        t.Fatalf("got %q", got)
    }
}

func TestBusinessNextVersionDirStartsAtV001(t *testing.T) {
    dir := t.TempDir()
    root := filepath.Join(dir, "history", "freelancer_40877696")
    v, p, err := businessNextVersionDir(root)
    if err != nil || v != "v001" || !strings.HasSuffix(p, "v001") {
        t.Fatalf("v=%q p=%q err=%v", v, p, err)
    }
}

func TestBusinessNextVersionDirIncrements(t *testing.T) {
    dir := t.TempDir()
    root := filepath.Join(dir, "history", "x")
    if err := os.MkdirAll(filepath.Join(root, "v001"), 0o755); err != nil {
        t.Fatal(err)
    }
    if err := os.MkdirAll(filepath.Join(root, "v007"), 0o755); err != nil {
        t.Fatal(err)
    }
    v, _, err := businessNextVersionDir(root)
    if err != nil || v != "v008" {
        t.Fatalf("v=%q err=%v", v, err)
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/server -run TestBusinessCanonicalSafe -count=1`
Expected: FAIL with "undefined: businessCanonicalSafe"

- [ ] **Step 3: Implement the helpers in `internal/server/businesshistory.go`**

Four functions per the Interfaces block. Use `os.ReadDir` + a regex
`^v(\d{3})$` to scan versions. `businessLiveArtifactPaths` must use the
same basename convention the rest of `teambusiness.go` uses for
analysis and quote files (sanitized canonical id + `.json`).

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/server -run 'TestBusinessCanonicalSafe|TestBusinessNextVersionDir' -count=1`
Expected: PASS, 3/3

- [ ] **Step 5: Commit**

```bash
git add internal/server/businesshistory.go internal/server/businesshistory_test.go
git commit -m "feat(business): canonical-id and version-dir helpers"
```

---

### Task 2: Archive helper + reject tombstone writer

The archive helper is called by every writer path before overwriting;
the tombstone writer is called by the reject endpoint. Both are
filesystem-only and stay in Go.

**Files:**
- Modify: `internal/server/businesshistory.go`
- Test: `internal/server/businesshistory_test.go`

**Interfaces:**
- Consumes: Task 1 helpers.
- Produces:
  - `func archiveBusinessArtifacts(consoleDir, canonicalID string)
    (archivedVersion string, err error)` — if neither live file
    exists, returns `"", nil`. Otherwise picks the next version dir,
    copies analysis+quote (whichever exist) into it, deletes the live
    files, returns the version string. **Idempotent:** if the live
    bytes equal the bytes in the latest existing version dir, reuses
    that dir instead of creating a new one (returns its version).
  - `func writeBusinessRejectTombstone(consoleDir, canonicalID,
    rejectedBy, reason, lastStage, lastVersion string) error` — writes
    both `<consoleDir>/business-team/rejected/<safe>.json` (top-level
    tombstone) and `<historyRoot>/<lastVersion>/reject.json`
    (in-version audit). Top-level tombstone shape:
    `{canonical_id, rejected_at, rejected_by, reason, last_stage,
    last_version}` with `rejected_at` in RFC3339 UTC.
  - `func readBusinessRejectTombstone(consoleDir, canonicalID string)
    (*businessRejection, error)` — returns `(nil, nil)` if the
    tombstone does not exist; non-nil only when the lead is rejected.
  - `type businessRejection struct { CanonicalID, RejectedAt,
    RejectedBy, Reason, LastStage, LastVersion string }` with the
    matching JSON tags snake_cased.

- [ ] **Step 1: Write the failing tests**

```go
func TestArchiveBusinessArtifactsNoopWhenNothingLive(t *testing.T) {
    dir := t.TempDir()
    v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
    if err != nil || v != "" {
        t.Fatalf("v=%q err=%v", v, err)
    }
}

func TestArchiveBusinessArtifactsMovesBothFiles(t *testing.T) {
    dir := t.TempDir()
    analysis, quote := businessLiveArtifactPaths(dir, "freelancer:40877696")
    mustWrite(t, analysis, []byte(`{"fit":"strong"}`))
    mustWrite(t, quote, []byte(`{"amount":1000}`))
    v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
    if err != nil || v != "v001" {
        t.Fatalf("v=%q err=%v", v, err)
    }
    if _, err := os.Stat(analysis); !os.IsNotExist(err) {
        t.Fatalf("analysis still present: %v", err)
    }
    if _, err := os.Stat(quote); !os.IsNotExist(err) {
        t.Fatalf("quote still present: %v", err)
    }
    root := businessHistoryRoot(dir, "freelancer:40877696")
    if _, err := os.Stat(filepath.Join(root, "v001", "analysis.json")); err != nil {
        t.Fatalf("archived analysis missing: %v", err)
    }
    if _, err := os.Stat(filepath.Join(root, "v001", "quote.json")); err != nil {
        t.Fatalf("archived quote missing: %v", err)
    }
}

func TestArchiveBusinessArtifactsIdempotentWhenBytesMatch(t *testing.T) {
    dir := t.TempDir()
    analysis, quote := businessLiveArtifactPaths(dir, "freelancer:40877696")
    body := []byte(`{"fit":"strong"}`)
    mustWrite(t, analysis, body)
    mustWrite(t, quote, []byte(`{"amount":1000}`))
    if _, err := archiveBusinessArtifacts(dir, "freelancer:40877696"); err != nil {
        t.Fatal(err)
    }
    // Simulate "rework then rewrite identical bytes": restore live
    // files with the exact same content.
    mustWrite(t, analysis, body)
    mustWrite(t, quote, []byte(`{"amount":1000}`))
    v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
    if err != nil || v != "v001" {
        t.Fatalf("expected reuse of v001, got v=%q err=%v", v, err)
    }
}

func TestWriteAndReadRejectTombstone(t *testing.T) {
    dir := t.TempDir()
    if err := writeBusinessRejectTombstone(dir, "freelancer:40877696",
        "dahai", "budget too low", "analyzed", "v002"); err != nil {
        t.Fatal(err)
    }
    r, err := readBusinessRejectTombstone(dir, "freelancer:40877696")
    if err != nil || r == nil {
        t.Fatalf("r=%v err=%v", r, err)
    }
    if r.RejectedBy != "dahai" || r.Reason != "budget too low" ||
        r.LastStage != "analyzed" || r.LastVersion != "v002" {
        t.Fatalf("tombstone mismatch: %+v", r)
    }
}

func TestReadRejectTombstoneMissingReturnsNil(t *testing.T) {
    dir := t.TempDir()
    r, err := readBusinessRejectTombstone(dir, "freelancer:40877696")
    if err != nil || r != nil {
        t.Fatalf("r=%v err=%v", r, err)
    }
}
```

Add a small `mustWrite(t, path, body)` test helper that creates parent
dirs and writes the file.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/server -run 'TestArchiveBusinessArtifacts|TestWriteAndReadRejectTombstone|TestReadRejectTombstoneMissing' -count=1`
Expected: FAIL with "undefined: archiveBusinessArtifacts"

- [ ] **Step 3: Implement `archiveBusinessArtifacts`, `writeBusinessRejectTombstone`, `readBusinessRejectTombstone`**

Archive:
1. `os.Stat` both live paths. If both `IsNotExist`, return `"", nil`.
2. Compute `historyRoot` and scan for the latest existing version.
3. If a latest version exists, compare bytes of the live files with
   the archived ones; if they match (for both files that exist),
   return that version without creating anything new.
4. Otherwise, get the next version dir from Task 1, `os.MkdirAll`,
   copy each live file into it (`analysis.json` / `quote.json`),
   then `os.Remove` the live files.

Tombstone writer: marshal the struct, `os.MkdirAll` both target
parents, write the top-level tombstone and the in-version
`reject.json`. Use `time.Now().UTC().Format(time.RFC3339)`.

Tombstone reader: read the top-level file, return `(nil, nil)` on
`IsNotExist`, otherwise unmarshal.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/server -run 'TestArchive|TestWriteAndReadReject|TestReadRejectTombstoneMissing' -count=1`
Expected: PASS, 5/5

- [ ] **Step 5: Commit**

```bash
git add internal/server/businesshistory.go internal/server/businesshistory_test.go
git commit -m "feat(business): archive helper and reject tombstone"
```

---

### Task 3: Reject + rework HTTP handlers

Two new POST endpoints next to `advance`. Both must refuse to act on
rejected leads (idempotency) and validate the lead's current stage.

**Files:**
- Modify: `internal/server/teambusiness.go` (add handlers + route registration)
- Modify: `internal/server/server.go` (register routes if not already
  auto-registered through the business team mux)
- Test: `internal/server/teambusiness_test.go`

**Interfaces:**
- Consumes: Task 2 helpers, existing `newTeamOperationsServer(t,
  socket)` test builder, existing auth-cookie flow.
- Produces:
  - `POST /api/team/business/reject` — body `{team, lead_ids[],
    reason, rejected_by}`, response `{team, results: [{canonical_id,
    status, detail}]}`. Status values: `rejected`, `skipped` (wrong
    stage), `already_rejected`.
  - `POST /api/team/business/rework` — body `{team, lead_id, reason,
    reworked_by}`, response `{team, canonical_id, status,
    archived_version}`. Status `reworked` on success; 400 if the lead
    is not in `quote_drafted`; 409 if already rejected.

- [ ] **Step 1: Write the failing tests**

Use the existing `newTeamOperationsServer` helper. Seed the test
console dir with a `unified_leads.jsonl` containing one lead and a
live `analysis.json` so the lead is in `analyzed`.

```go
func TestTeamBusinessRejectHappyPath(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    body := map[string]any{
        "team": "freelancer-business",
        "lead_ids": []string{"freelancer:40877696"},
        "reason": "budget too low",
        "rejected_by": "dahai",
    }
    resp := postJSON(t, s, cookie, "/api/team/business/reject", body)
    if resp.Code != 200 {
        t.Fatalf("code=%d body=%s", resp.Code, resp.Body.String())
    }
    var out struct {
        Results []struct{ CanonicalID, Status, Detail string }
    }
    json.Unmarshal(resp.Body.Bytes(), &out)
    if len(out.Results) != 1 || out.Results[0].Status != "rejected" {
        t.Fatalf("unexpected: %+v", out)
    }
}

func TestTeamBusinessRejectSkipsWrongStage(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    // No artifacts seeded — lead is still in `scouted`.
    seedScoutedLead(t, s.consoleDir(), "freelancer:40877696")
    body := map[string]any{
        "team": "freelancer-business",
        "lead_ids": []string{"freelancer:40877696"},
        "reason": "nope",
        "rejected_by": "dahai",
    }
    resp := postJSON(t, s, cookie, "/api/team/business/reject", body)
    var out struct {
        Results []struct{ CanonicalID, Status string }
    }
    json.Unmarshal(resp.Body.Bytes(), &out)
    if out.Results[0].Status != "skipped" {
        t.Fatalf("expected skipped, got %+v", out)
    }
}

func TestTeamBusinessRejectIsIdempotent(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    body := map[string]any{
        "team": "freelancer-business",
        "lead_ids": []string{"freelancer:40877696"},
        "reason": "first",
        "rejected_by": "dahai",
    }
    postJSON(t, s, cookie, "/api/team/business/reject", body)
    body["reason"] = "second"
    resp := postJSON(t, s, cookie, "/api/team/business/reject", body)
    var out struct {
        Results []struct{ CanonicalID, Status string }
    }
    json.Unmarshal(resp.Body.Bytes(), &out)
    if out.Results[0].Status != "already_rejected" {
        t.Fatalf("expected already_rejected, got %+v", out)
    }
}

func TestTeamBusinessReworkWrongStageReturns400(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    body := map[string]any{
        "team": "freelancer-business",
        "lead_id": "freelancer:40877696",
        "reason": "redo",
        "reworked_by": "dahai",
    }
    resp := postJSON(t, s, cookie, "/api/team/business/rework", body)
    if resp.Code != 400 {
        t.Fatalf("expected 400, got %d", resp.Code)
    }
}

func TestTeamBusinessReworkHappyPath(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedQuoteDraftedLead(t, s.consoleDir(), "freelancer:40877696")
    body := map[string]any{
        "team": "freelancer-business",
        "lead_id": "freelancer:40877696",
        "reason": "redo",
        "reworked_by": "dahai",
    }
    resp := postJSON(t, s, cookie, "/api/team/business/rework", body)
    if resp.Code != 200 {
        t.Fatalf("code=%d body=%s", resp.Code, resp.Body.String())
    }
    analysis, quote := businessLiveArtifactPaths(s.consoleDir(), "freelancer:40877696")
    if _, err := os.Stat(analysis); !os.IsNotExist(err) {
        t.Fatalf("analysis should be cleared, err=%v", err)
    }
    if _, err := os.Stat(quote); !os.IsNotExist(err) {
        t.Fatalf("quote should be cleared, err=%v", err)
    }
}
```

Add three test seed helpers (`seedScoutedLead`, `seedAnalyzedLead`,
`seedQuoteDraftedLead`) that write the right files into the test
console dir.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/server -run 'TestTeamBusinessReject|TestTeamBusinessRework' -count=1`
Expected: FAIL with 404 (route not registered)

- [ ] **Step 3: Implement handlers + register routes**

In `teambusiness.go`, add `handleTeamBusinessReject` and
`handleTeamBusinessRework`. Use the existing pattern: parse JSON body,
validate fields, look up lead stage via the same read-model used by
`advance` (`businessLeadStageFor(consoleDir, canonicalID)` — factor
this helper out of the existing read path if it does not already
exist), then either:

- Reject: archive + write tombstone; append `{canonical_id, status:
  "rejected", detail: <version>}` to results.
- Rework: archive + write `rework.json` audit in the version dir
  (`{reworked_at, reworked_by, reason}`); return 200 with
  `archived_version`.

For "already rejected": `readBusinessRejectTombstone` returns non-nil
→ status `already_rejected` (HTTP 200) for reject, HTTP 409 for
rework.

Register routes in `server.go` (or wherever `/api/team/business/advance`
is registered) with `s.auth.Require` wrapping, before the SPA
fallback.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/server -run 'TestTeamBusinessReject|TestTeamBusinessRework' -count=1`
Expected: PASS, 5/5

- [ ] **Step 5: Commit**

```bash
git add internal/server/teambusiness.go internal/server/teambusiness_test.go internal/server/server.go
git commit -m "feat(business): reject and rework endpoints"
```

---

### Task 4: Archive-on-overwrite + rejected-lead guard in analyst/bidder paths

The two existing writer paths must call `archiveBusinessArtifacts`
before overwriting, and must refuse to act on a lead whose tombstone
exists.

**Files:**
- Modify: `internal/server/teambusiness.go` (the analyst and bidder
  dispatch legs of `handleTeamBusinessAdvance`)
- Test: `internal/server/teambusiness_test.go`

**Interfaces:**
- Consumes: Task 2 helpers, Task 3 handlers.
- Produces: behavior change only — no new exported symbols. The
  analyst and bidder legs now call `archiveBusinessArtifacts` before
  shelling out, and `readBusinessRejectTombstone` at the top.

- [ ] **Step 1: Write the failing tests**

```go
func TestTeamBusinessAnalystArchivesBeforeOverwrite(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    seedQuoteForLead(t, s.consoleDir(), "freelancer:40877696")
    // Run analyst again on the same lead.
    body := map[string]any{
        "team": "freelancer-business",
        "stage": "analyst",
        "lead_ids": []string{"freelancer:40877696"},
    }
    resp := postJSON(t, s, cookie, "/api/team/business/advance", body)
    if resp.Code != 200 {
        t.Fatalf("code=%d body=%s", resp.Code, resp.Body.String())
    }
    root := businessHistoryRoot(s.consoleDir(), "freelancer:40877696")
    entries, _ := os.ReadDir(root)
    if len(entries) == 0 {
        t.Fatalf("expected at least one archived version, got none")
    }
}

func TestTeamBusinessAnalystRefusesRejectedLead(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    if err := writeBusinessRejectTombstone(s.consoleDir(),
        "freelancer:40877696", "dahai", "nope", "analyzed", "v001"); err != nil {
        t.Fatal(err)
    }
    body := map[string]any{
        "team": "freelancer-business",
        "stage": "analyst",
        "lead_ids": []string{"freelancer:40877696"},
    }
    resp := postJSON(t, s, cookie, "/api/team/business/advance", body)
    if resp.Code != 409 {
        t.Fatalf("expected 409, got %d body=%s", resp.Code, resp.Body.String())
    }
}
```

`seedQuoteForLead` writes only a `quotes/<safe>.json` (lead already
has analysis from `seedAnalyzedLead`, so the pair makes it
quote_drafted).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/server -run 'TestTeamBusinessAnalystArchives|TestTeamBusinessAnalystRefuses' -count=1`
Expected: FAIL — first test finds no history dir; second gets 200
instead of 409.

- [ ] **Step 3: Wire archive + tombstone guard into the writer paths**

In `handleTeamBusinessAdvance`, in the analyst loop (before the
script shell-out):
```go
if r, _ := readBusinessRejectTombstone(s.consoleDir(), cid); r != nil {
    // append {cid, "rejected", "lead is rejected"} result, continue
}
archived, err := archiveBusinessArtifacts(s.consoleDir(), cid)
if err != nil { /* 500 */ }
if archived != "" { log.Printf("server: business advance archived %s -> %s", cid, archived) }
```

Same shape in the bidder loop. Return 409 if any lead is rejected and
the request was single-lead; for batch requests, mark the rejected
ones as `status: "rejected"` in the per-lead results and continue
with the rest.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/server -run 'TestTeamBusiness' -count=1`
Expected: PASS, all TeamBusiness tests

- [ ] **Step 5: Commit**

```bash
git add internal/server/teambusiness.go internal/server/teambusiness_test.go
git commit -m "feat(business): archive-on-overwrite and rejected-lead guard"
```

---

### Task 5: History read endpoint

Read-only endpoint returning the version list for a lead. Used by the
frontend History section.

**Files:**
- Modify: `internal/server/teambusiness.go`
- Modify: `internal/server/server.go`
- Test: `internal/server/teambusiness_test.go`

**Interfaces:**
- Consumes: Task 1 helpers, Task 2 tombstone reader.
- Produces:
  - `GET /api/team/business/history?team=<team>&lead_id=<cid>` — 200
    with `{team, canonical_id, current_version, versions: [{version,
    has_analysis, has_quote, rework, reject}]}`; `rework` and `reject`
    are null when the corresponding audit file is absent.

- [ ] **Step 1: Write the failing tests**

```go
func TestTeamBusinessHistoryListsVersions(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedQuoteDraftedLead(t, s.consoleDir(), "freelancer:40877696")
    // Trigger a rework so v001 is archived with a rework audit.
    body := map[string]any{
        "team": "freelancer-business",
        "lead_id": "freelancer:40877696",
        "reason": "redo",
        "reworked_by": "dahai",
    }
    postJSON(t, s, cookie, "/api/team/business/rework", body)
    resp := getJSON(t, s, cookie,
        "/api/team/business/history?team=freelancer-business&lead_id=freelancer:40877696")
    if resp.Code != 200 {
        t.Fatalf("code=%d", resp.Code)
    }
    var out struct {
        CanonicalID string `json:"canonical_id"`
        Versions []struct {
            Version string `json:"version"`
            HasAnalysis bool `json:"has_analysis"`
            HasQuote bool `json:"has_quote"`
            Rework *struct{ Reason string } `json:"rework"`
        } `json:"versions"`
    }
    json.Unmarshal(resp.Body.Bytes(), &out)
    if len(out.Versions) != 1 || out.Versions[0].Version != "v001" {
        t.Fatalf("unexpected: %+v", out)
    }
    if !out.Versions[0].HasAnalysis || !out.Versions[0].HasQuote {
        t.Fatalf("expected both artifacts in v001: %+v", out.Versions[0])
    }
    if out.Versions[0].Rework == nil || out.Versions[0].Rework.Reason != "redo" {
        t.Fatalf("expected rework audit: %+v", out.Versions[0].Rework)
    }
}

func TestTeamBusinessHistoryEmptyWhenNoHistory(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedScoutedLead(t, s.consoleDir(), "freelancer:40877696")
    resp := getJSON(t, s, cookie,
        "/api/team/business/history?team=freelancer-business&lead_id=freelancer:40877696")
    if resp.Code != 200 {
        t.Fatalf("code=%d", resp.Code)
    }
    var out struct{ Versions []any }
    json.Unmarshal(resp.Body.Bytes(), &out)
    if len(out.Versions) != 0 {
        t.Fatalf("expected empty versions, got %+v", out.Versions)
    }
}
```

Add a `getJSON(t, s, cookie, url)` helper if not already present.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/server -run 'TestTeamBusinessHistory' -count=1`
Expected: FAIL with 404

- [ ] **Step 3: Implement the history handler**

`handleTeamBusinessHistory`: parse `team` + `lead_id` query params,
compute `historyRoot`, `os.ReadDir` it, for each `v*` dir:
- `has_analysis` = `os.Stat(dir/analysis.json)` succeeds
- `has_quote` = `os.Stat(dir/quote.json)` succeeds
- `rework` = unmarshal `dir/rework.json` if present, else null
- `reject` = unmarshal `dir/reject.json` if present, else null

Sort versions ascending by the numeric suffix. `current_version` =
the highest version string, or `""` if none.

Register `GET /api/team/business/history` with auth in `server.go`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/server -run 'TestTeamBusinessHistory' -count=1`
Expected: PASS, 2/2

- [ ] **Step 5: Commit**

```bash
git add internal/server/teambusiness.go internal/server/teambusiness_test.go internal/server/server.go
git commit -m "feat(business): history read endpoint"
```

---

### Task 6: Read-model + Rejected card in lead payload

The lead list response must surface `stage: "rejected"` plus the
rejection metadata, and the cards row must include a 7th Rejected
card.

**Files:**
- Modify: `internal/server/teambusiness.go` (read model + cards aggregation)
- Test: `internal/server/teambusiness_test.go`

**Interfaces:**
- Consumes: Task 2 tombstone reader.
- Produces:
  - `businessLead` gains `Rejected *businessRejection
    `json:"rejected,omitempty"``.
  - `businessLead.Stage` may now be `"rejected"`.
  - The cards payload includes `{role: "rejected", count: N,
    description: "Terminal — refused by reviewer"}` as the 7th entry.

- [ ] **Step 1: Write the failing test**

```go
func TestTeamBusinessListIncludesRejectedCardAndStage(t *testing.T) {
    s, cookie := newTeamOperationsServer(t, "")
    seedAnalyzedLead(t, s.consoleDir(), "freelancer:40877696")
    if err := writeBusinessRejectTombstone(s.consoleDir(),
        "freelancer:40877696", "dahai", "nope", "analyzed", "v001"); err != nil {
        t.Fatal(err)
    }
    resp := getJSON(t, s, cookie, "/api/team/business?team=freelancer-business")
    if resp.Code != 200 {
        t.Fatalf("code=%d", resp.Code)
    }
    var out struct {
        Cards []struct{ Role string; Count int } `json:"cards"`
        Leads []struct {
            CanonicalID string `json:"canonical_id"`
            Stage string `json:"stage"`
            Rejected *struct{ Reason string } `json:"rejected"`
        } `json:"leads"`
    }
    json.Unmarshal(resp.Body.Bytes(), &out)
    var rejectedCard int = -1
    for _, c := range out.Cards {
        if c.Role == "rejected" { rejectedCard = c.Count }
    }
    if rejectedCard != 1 {
        t.Fatalf("expected rejected card count=1, got %d (cards=%+v)", rejectedCard, out.Cards)
    }
    var found bool
    for _, l := range out.Leads {
        if l.CanonicalID == "freelancer:40877696" {
            found = true
            if l.Stage != "rejected" || l.Rejected == nil || l.Rejected.Reason != "nope" {
                t.Fatalf("lead mismatch: %+v", l)
            }
        }
    }
    if !found { t.Fatalf("lead not in response") }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/server -run 'TestTeamBusinessListIncludesRejected' -count=1`
Expected: FAIL — no rejected card, no rejected stage

- [ ] **Step 3: Wire the tombstone into the read model**

In the lead-assembly loop in `teambusiness.go`, call
`readBusinessRejectTombstone`. If non-nil:
- set `lead.Stage = "rejected"`
- set `lead.Rejected = r`
- increment the rejected card count

Append a 7th card to the cards slice with role `rejected`. Existing
cards (lead/scout/analyst/bidder/builder/acceptor) keep their
semantics — a rejected lead does NOT count toward any of them.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/server -run 'TestTeamBusinessListIncludesRejected' -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/server/teambusiness.go internal/server/teambusiness_test.go
git commit -m "feat(business): rejected stage and card in read model"
```

---

### Task 7: Frontend API bindings + types

Pure additions to `web/src/team/business.ts` and `web/src/api.ts`. No
UI yet.

**Files:**
- Modify: `web/src/team/business.ts`
- Modify: `web/src/api.ts`
- Test: `web/src/team/__tests__/business-types.test.ts` (new)

**Interfaces:**
- Consumes: backend endpoints from Tasks 3, 5, 6.
- Produces:
  - `BusinessLead.stage: "scouted" | "analyzed" | "quote_drafted" | "rejected"`
  - `BusinessLead.rejected?: BusinessRejection | null`
  - `type BusinessRejection = { canonical_id: string; rejected_at:
    string; rejected_by: string; reason: string; last_stage: string;
    last_version: string }`
  - `type BusinessHistoryVersion = { version: string; has_analysis:
    boolean; has_quote: boolean; rework: {reworked_at: string;
    reworked_by: string; reason: string} | null; reject:
    BusinessRejection | null }`
  - `type BusinessHistoryResponse = { team: string; canonical_id:
    string; current_version: string; versions:
    BusinessHistoryVersion[] }`
  - `api.teamBusinessReject(payload: {team: string; lead_ids:
    string[]; reason: string; rejected_by: string}): Promise<{team:
    string; results: {canonical_id: string; status: string; detail:
    string}[]}>`
  - `api.teamBusinessRework(payload: {team: string; lead_id: string;
    reason: string; reworked_by: string}): Promise<{team: string;
    canonical_id: string; status: string; archived_version: string}>`
  - `api.teamBusinessHistory(team: string, leadID: string):
    Promise<BusinessHistoryResponse>`

- [ ] **Step 1: Write the failing test**

```ts
import { describe, it, expect } from "bun:test";
import type { BusinessLead, BusinessHistoryVersion } from "../business";

describe("business types", () => {
    it("lead stage includes rejected", () => {
        const lead: BusinessLead = {
            canonical_id: "freelancer:1",
            title: "x",
            stage: "rejected",
            rejected: {
                canonical_id: "freelancer:1",
                rejected_at: "2026-12-22T00:00:00Z",
                rejected_by: "dahai",
                reason: "nope",
                last_stage: "analyzed",
                last_version: "v001",
            },
        } as BusinessLead;
        expect(lead.stage).toBe("rejected");
        expect(lead.rejected?.reason).toBe("nope");
    });

    it("history version shape", () => {
        const v: BusinessHistoryVersion = {
            version: "v001",
            has_analysis: true,
            has_quote: false,
            rework: null,
            reject: null,
        };
        expect(v.has_quote).toBe(false);
    });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd web && bun test src/team/__tests__/business-types.test.ts`
Expected: FAIL — `rejected` is not a known property on `BusinessLead`

- [ ] **Step 3: Add types + api bindings**

In `business.ts`, extend the `BusinessLead` type union, add the new
types. In `api.ts`, add the three new functions following the
existing `teamBusinessAdvance` shape (same `fetch` wrapper, same
error handling).

- [ ] **Step 4: Run tests + typecheck**

Run: `cd web && bun test src/ && bunx tsc -b --force`
Expected: 98+/98+ pass, tsc clean

- [ ] **Step 5: Commit**

```bash
git add web/src/team/business.ts web/src/api.ts web/src/team/__tests__/business-types.test.ts
git commit -m "feat(business-web): reject/rework/history types and api bindings"
```

---

### Task 8: Rejected card + Reject button + Rework button + History section

The visible reviewer workflow. One cohesive UI task because the four
pieces share state (the selected lead) and splitting them would force
artificial prop-drilling.

**Files:**
- Modify: `web/src/team/BusinessWorkbench.tsx`
- Modify: `web/src/locales/zh.ts`
- Modify: `web/src/locales/en.ts`
- Test: `web/src/team/BusinessWorkbench.review.test.tsx` (new)

**Interfaces:**
- Consumes: Task 7 types and api bindings.
- Produces: visible Reject/Rework buttons on the Lead Detail, a 7th
  Rejected card in the cards row, a collapsible History section.

- [ ] **Step 1: Write the failing tests**

Use the same fixture-based rendering pattern as
`BusinessWorkbench.race.test.tsx`. Stub `api.teamBusinessReject`,
`api.teamBusinessRework`, `api.teamBusinessHistory` with `bun:test`
mocks.

```tsx
it("shows Reject button on analyzed lead", async () => {
    renderWorkbench({ leads: [analyzedLead], cards: defaultCards });
    const btn = await screen.findByRole("button", { name: /Reject|拒绝/ });
    expect(btn).toBeDefined();
});

it("shows Rework button only on quote_drafted lead", async () => {
    renderWorkbench({ leads: [quoteDraftedLead], cards: defaultCards });
    const btn = await screen.findByRole("button", { name: /Rework|打回/ });
    expect(btn).toBeDefined();
});

it("hides Rework button on analyzed lead", async () => {
    renderWorkbench({ leads: [analyzedLead], cards: defaultCards });
    await screen.findByText(analyzedLead.title);
    const btn = screen.queryByRole("button", { name: /Rework|打回/ });
    expect(btn).toBeNull();
});

it("renders rejected card with count", async () => {
    renderWorkbench({
        leads: [rejectedLead],
        cards: [...defaultCards, { role: "rejected", count: 1, description: "" }],
    });
    const card = await screen.findByText(/Rejected|已拒绝/);
    expect(card).toBeDefined();
});

it("history section lists versions on expand", async () => {
    const historySpy = mock(() => Promise.resolve({
        team: "freelancer-business",
        canonical_id: "freelancer:1",
        current_version: "v001",
        versions: [{ version: "v001", has_analysis: true, has_quote: true, rework: null, reject: null }],
    }));
    api.teamBusinessHistory = historySpy;
    renderWorkbench({ leads: [quoteDraftedLead], cards: defaultCards });
    const expander = await screen.findByRole("button", { name: /History|历史/ });
    fireEvent.click(expander);
    await screen.findByText("v001");
    expect(historySpy).toHaveBeenCalled();
});
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd web && bun test src/team/BusinessWorkbench.review.test.tsx`
Expected: FAIL — no Reject/Rework/History elements

- [ ] **Step 3: Implement UI changes**

In `BusinessWorkbench.tsx`:

1. **Rejected card.** Add to the cards-row render. Match the existing
   card style. Clicking filters the queue to rejected leads. The
   default "All" tab must exclude rejected (update the visibleLeads
   memo).

2. **Reject button** in Lead Detail. Rendered when
   `selected.stage === "analyzed" || selected.stage ===
   "quote_drafted"`. Outline variant, rose/red tint. Click opens a
   small inline prompt (not a full modal — match existing patterns)
   with two fields: reason (textarea), approver (text input,
   pre-filled from the last approver). Submit calls
   `api.teamBusinessReject` with `lead_ids: [selected.canonical_id]`,
   then refreshes the lead list.

3. **Rework button** in Lead Detail. Rendered only when
   `selected.stage === "quote_drafted"`. Outline variant, amber tint.
   Same inline prompt shape (reason + approver). Submit calls
   `api.teamBusinessRework` with `lead_id: selected.canonical_id`,
   then refreshes.

4. **History section.** A disclosure triangle below the quote block,
   rendered when the lead has any history (or always — let the
   endpoint return empty). Click fetches
   `api.teamBusinessHistory(BUSINESS_TEAM, selected.canonical_id)`
   once (memoized per canonical id) and lists versions newest-first:
   version label, `has_analysis`/`has_quote` badges, rework/reject
   audit if present.

Add zh + en translations for every new string: "Reject", "Rework",
"History", "Rejected", "Reason", "Approver", "Confirm reject",
"Confirm rework", "No history yet", etc.

- [ ] **Step 4: Run tests + typecheck**

Run: `cd web && bun test src/ && bunx tsc -b --force`
Expected: all bun tests pass (97 + new), tsc clean

- [ ] **Step 5: Commit**

```bash
git add web/src/team/BusinessWorkbench.tsx web/src/team/BusinessWorkbench.review.test.tsx web/src/locales/zh.ts web/src/locales/en.ts
git commit -m "feat(business-web): reject, rework, and history UI"
```

---

### Task 9: End-to-end smoke + README updates

Run the full local stack against the live console and verify the
three reviewer actions work end-to-end. Update the bilingual READMEs.

**Files:**
- Modify: `README.md` (English)
- Modify: `README_CN.md` (Chinese)
- Modify: `.superpowers/sdd/2026-12-22-freelancer-scout/progress.md`
  (ledger entry)

**Interfaces:**
- Consumes: everything above, deployed via `make web build &&
  ./scripts/start.sh restart`.

- [ ] **Step 1: Build and restart**

Run: `make web build && ./scripts/start.sh restart`
Expected: webdist rebuilt, bin rebuilt, server pid changes, health 200

- [ ] **Step 2: End-to-end smoke**

Using the admin cookie flow from earlier sessions:
1. Pick an analyzed lead, POST reject with a reason. Expect
   `status: "rejected"`. GET `/api/team/business` and confirm the
   lead's `stage` is `rejected`, the rejected card count is 1, and
   `lead.rejected.reason` matches.
2. Pick a quote_drafted lead, POST rework with a reason. Expect
   `status: "reworked"`, `archived_version` non-empty. GET
   `/api/team/business` and confirm the lead is back to `scouted`.
   GET `/api/team/business/history` and confirm one version with the
   rework audit.
3. Try to re-run analyst on the rejected lead. Expect 409.

- [ ] **Step 3: Update READMEs**

In `README.md` and `README_CN.md`, in the Business workbench section,
add a "Reviewer actions" subsection covering:
- Approve (existing) — moves `analyzed` → `quote_drafted`.
- Reject — terminal, from `analyzed` or `quote_drafted`, writes a
  tombstone and archives current artifacts.
- Rework — only from `quote_drafted`, archives current version and
  returns the lead to `scouted`.
- History — version list per lead, visible in the Lead Detail.

Also update the filesystem layout diagram to include
`history/<cid>/vNNN/` and `rejected/<cid>.json`.

- [ ] **Step 4: Append ledger milestone**

In `.superpowers/sdd/2026-12-22-freelancer-scout/progress.md`, append
a dated entry summarizing the reject/rework/history implementation,
tests run, and the local-only constraint reaffirmed.

- [ ] **Step 5: Final verification**

Run all suites:
- `go test ./internal/server -count=1` — full server package green
- `source /Users/dahai/fusion/.venv/bin/activate && python -m pytest scripts/ -q` — all Python green
- `cd web && bun test src/ && bunx tsc -b --force` — all web green

- [ ] **Step 6: Commit**

```bash
git add README.md README_CN.md .superpowers/sdd/2026-12-22-freelancer-scout/progress.md
git commit -m "docs(business): reviewer actions reject/rework/history"
```
