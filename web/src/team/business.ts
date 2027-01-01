// One pending G1 quote-approve row from the domain-factory approval store,
// proxied through GET /api/team/business/gates/pending (the console stores
// nothing; decisions go back via approval.decide on the rowid).
export type BusinessGate = {
    id: number;
    ref: string;
    subject_type: string;
    subject_hash: string;
    action: string;
    status: string;
    requested_at: string;
    decided_at?: string;
    lead?: {
        lead_id: string;
        canonical_id: string;
        title: string;
        stage?: string;
        budget_min?: number | null;
        budget_max?: number | null;
        currency?: string;
        fit_tier?: string;
        recommendation?: string;
        summary?: string;
        quote_amount?: number | null;
        quote_currency?: string;
    } | null;
};

export type BusinessRole = {
    id: string;
    status: string;
    evidence: string;
    recorded_at?: string | null;
    human_gate?: string;
    artifact?: string | null;
};

export type BusinessEvidence = {
    kind: string;
    raw_file?: string | null;
    raw_sha256?: string | null;
    observed_at?: string | null;
};

export type BusinessQuoteSuggestion = {
    amount?: number | null;
    currency?: string | null;
    duration_days?: number | null;
    estimated_cost?: number | null;
    pitch?: string | null;
    rationale?: string | null;
};

export type BusinessAnalysis = {
    fit_tier?: string | null;
    fit_score?: number | null;
    recommendation?: string | null;
    summary?: string | null;
    analyzed_at?: string | null;
    quote_suggestion?: BusinessQuoteSuggestion | null;
};

export type BusinessQuote = {
    status?: string | null;
    submission?: string | null;
    amount?: number | null;
    currency?: string | null;
    duration_days?: number | null;
    pitch?: string | null;
    // Sales Copilot revision pin (present when the projection carries it);
    // refine falls back to 0 = "pin to the daemon's current revision".
    revision_id?: number | null;
    approved_by?: string | null;
    drafted_at?: string | null;
};

export type BusinessRejection = {
    canonical_id: string;
    rejected_at: string;
    rejected_by: string;
    reason: string;
    last_stage: string;
    last_version: string;
};

export type DeliveryFacts = {
    message_status: string;
    message_id: number;
    package_sha256: string;
    formal_submission_status: string;
    verification_status: string;
    verification_owner?: string;
    verification_due_at?: string;
    evidence_integrity_error?: string;
};

export type BusinessLead = {
    canonical_id: string;
    platform: string;
    project_id?: number | null;
    title: string;
    description: string;
    url?: string | null;
    currency?: string | null;
    budget?: { minimum?: number | null; maximum?: number | null } | null;
    jobs?: string[];
    status?: string | null;
    bid_stats?: { bid_count?: number | null; bid_avg?: number | null } | null;
    collected_at?: string | null;
    updated_at?: string | null;
    // "" is real on the wire: ring dispatches park gated leads at an empty
    // stage until the operator's G1 decision.
    stage: "" | "scouted" | "analyzed" | "quote_drafted" | "bid_submitted" | "awarded" | "building" | "builder_done" | "accepted" | "delivery_verification" | "delivered" | "closed" | "rejected";
    project_dir?: string;
    delivery_facts?: DeliveryFacts | null;
    sources: BusinessEvidence[];
    analysis?: BusinessAnalysis | null;
    quote?: BusinessQuote | null;
    rejected?: BusinessRejection | null;
};

export type BusinessBidResponse = {
    canonical_id: string;
    stage: string;
    bid_id: number;
    status: string;
};

export type BusinessAwardCheckResponse = {
    canonical_id: string;
    stage: string;
    bid_status: string;
};

export type BusinessBuilderRunResponse = {
    canonical_id: string;
    stage: string;
    status: string;
    version: string;
};

export type BusinessAuditOutcome = {
    verdict: string;
    findings?: string[];
    adapter: string;
    version?: string;
};

export type BusinessAcceptorRunResponse = {
    canonical_id: string;
    stage: string;
    status: string;
    checks?: Record<string, unknown>;
    audit?: BusinessAuditOutcome;
};

export type BusinessDeliveryBuildResponse = {
    canonical_id: string;
    stage: string;
    version: string;
};

export type BusinessDeliveryConfirmResponse = {
    canonical_id: string;
    stage: string;
    message_id: number;
    notification_only: boolean;
};

export type BusinessCloseResponse = {
    canonical_id: string;
    stage: string;
};

export type BusinessAdvanceResult = {
    canonical_id: string;
    status: string;
    detail?: string;
};

export type BusinessAdvanceResponse = {
    team: string;
    stage: string;
    results: BusinessAdvanceResult[];
    errors: BusinessAdvanceResult[];
};

export type BusinessHistoryVersion = {
    version: string;
    has_analysis: boolean;
    has_quote: boolean;
    rework: { reworked_at: string; reworked_by: string; reason: string } | null;
    reject: BusinessRejection | null;
};

export type BusinessHistoryResponse = {
    team: string;
    canonical_id: string;
    current_version: string;
    versions: BusinessHistoryVersion[];
};

export type BusinessCard = {
    role: string;
    count: number;
    description: string;
};

export type BusinessRingHealth = {
    state: "ok" | "failing";
    consecutive_failures: number;
    last_status: string;
    last_run_id: string;
    last_error?: string;
    checked_at: string;
};

export type TeamBusiness = {
    source: "api" | "empty" | "partial" | "offline";
    team: string;
    fetched_at: string;
    updated_at?: string | null;
    total: number;
    returned: number;
    offset: number;
    limit: number;
    truncated: boolean;
    leads: BusinessLead[];
    roles: BusinessRole[];
    cards: BusinessCard[];
    warnings: string[];
    hidden_by_filter: number;
    ring_health?: BusinessRingHealth | null;
    stage_counts?: Record<string, number> | null;
    stage_total?: number;
};

export const BUSINESS_TEAM = "freelancer-business";
export const BUSINESS_ROLES = ["lead", "scout", "bidder", "bid", "builder", "acceptor"] as const;

export function businessRoleState(role: BusinessRole) {
    if (role.human_gate === "quote_approval_required") return "Quote approval required";
    if (role.status === "recorded") return "Recorded";
    return "Not started";
}

// Server business mutations fail with terse machine codes (e.g.
// "ownership_missing"). Map the known codes to actionable operator-facing
// text; unknown messages pass through unchanged.
const BUSINESS_ERROR_TEXT: Record<string, string> = {
    ownership_missing: "The Freelancer account ownership lease is not activated. On the server run: fusion-console business-owner claim --resource-type freelancer_account --resource-key freelancer:authenticated-user --owner <operator> --epoch <n> --activate",
    ownership_already_claimed: "An active ownership lease already exists. Wait for it to expire or revoke it first.",
    ownership_revoked: "Ownership was revoked. Claim again with a higher epoch to re-activate.",
    ownership_epoch_rollback: "The epoch is not above the current ownership floor. Use a higher epoch number.",
    ownership_mismatch: "Ownership state does not match this request. The lease may have changed; refresh and retry.",
    ownership_not_active: "The ownership lease exists but is not active. Renew or re-claim it.",
    ownership_malformed: "The ownership state file is corrupt. Inspect business-team/ownership/ and repair it before bidding.",
    ownership_io_error: "Ownership state could not be written. Check disk permissions on the console data directory.",
    ownership_lock_unavailable: "The ownership state lock could not be acquired. Check disk permissions on the console data directory.",
    ownership_unavailable: "Ownership checking is unavailable in this process.",
    ownership_resource_invalid: "Invalid ownership resource identifier.",
    ownership_epoch_invalid: "The ownership epoch must be a positive integer.",
    ownership_ttl_invalid: "The ownership lease lifetime must be positive.",
};

export function businessErrorText(raw: string): string {
    const text = raw.trim();
    if (BUSINESS_ERROR_TEXT[text]) return BUSINESS_ERROR_TEXT[text];
    // Preflight failures carry the upstream status inline; a 404 means the
    // project no longer exists on Freelancer (closed or removed since the
    // scout collected it) and the lead can never be bid on.
    if (text.includes("preflight failed") && (text.includes("404") || text.includes("NOT_FOUND"))) {
        return "This project no longer exists on Freelancer (closed or removed since it was collected). It cannot be bid on; pick another lead.";
    }
    if (text.includes("preflight failed")) {
        return "Freelancer project preflight failed. The project may have changed on the platform; refresh the lead or pick another one.";
    }
    return text;
}
