# Dashboard Business Tab Design

## Intent and why

The freelancer-business workbench (six-role pipeline, lead queue, lead detail)
currently renders only inside TeamPage when the focused team is exactly
`freelancer-business`. The user wants it surfaced as a first-class Dashboard
tab so it is visible without navigating into the Team page.

## Goals

- Add a new `business` tab to the Dashboard tab bar.
- The tab renders the existing `BusinessWorkbench` component with
  `team="freelancer-business"` hard-coded (no team switcher inside the tab).
- Tab order: Overview / Projects / Teams / Business / Failures.
- TeamPage behavior is completely unchanged — the existing
  `<BusinessWorkbench team={focusTeam || snap?.team || ""} />` mount stays.
- All existing verification evidence (isolated binary, normal-account) remains
  valid because no existing component logic changes.

## Non-goals

- No team switcher inside the Business tab (single-team scope).
- No changes to BusinessWorkbench component internals.
- No changes to TeamPage mount conditions or deep-link semantics.
- No backend changes.

## Anti-goals

- Do not remove the TeamPage BusinessWorkbench mount (that is option C,
  explicitly not chosen).
- Do not add a redirect from `?tab=team&team=freelancer-business` to Dashboard.

## Approaches considered

- **A (chosen)**: New independent `business` tab. Entry is prominent,
  Teams diagnostics stay separate, TeamPage untouched, minimal diff.
- **B**: Merge into existing `teams` tab (show workbench when freelancer-business
  is selected). Fewer tabs but entry is hidden behind a switcher; rejected.
- **C**: New tab as sole entry, remove TeamPage mount, redirect old deep link.
  Single entry but touches verified TeamPage paths; rejected.

## How it gets built

- `web/src/Dashboard.tsx`: add `"business"` to the tab union type, add one
  entry to the tab-bar array (`BriefcaseBusiness` icon, already imported for
  Projects — reuse or add a second import alias), and add a conditional render
  block `{tab === "business" && <BusinessWorkbench team="freelancer-business" />}`.
- `BUSINESS_TEAM` constant is already exported from
  `web/src/team/business.ts`; import it rather than hard-coding the string.
- No new API routes, no new state management, no new polling — BusinessWorkbench
  owns its own fetch lifecycle and generation guard.

## i18n

- Tab label: source string `"Business"` in the tab-bar array. Add `en.ts`
  entry (English is already correct) and `zh.ts` entry `"Business": "业务"`.
  The existing `BusinessWorkbench` component already has all its strings
  registered; no new strings are introduced by this change.

## What is left to the builder

- Exact tab-bar array entry syntax and icon choice.
- Whether to deep-link `?tab=dashboard&dtab=business` (not required by the
  request; Dashboard has no sub-tab deep-link today, so skip it).
- Test: extend the existing Dashboard render test or add a minimal assertion
  that the Business tab button exists and clicking it renders the workbench
  section (`[aria-label]` or `[data-role-id]` presence).
