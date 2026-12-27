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
    stage: "scouted" | "analyzed" | "quote_drafted" | "bid_submitted" | "awarded" | "building" | "builder_done" | "accepted" | "delivery_verification" | "delivered" | "closed" | "rejected";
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

export type BusinessAcceptorRunResponse = {
    canonical_id: string;
    stage: string;
    status: string;
    checks?: Record<string, unknown>;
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
};

export const BUSINESS_TEAM = "freelancer-business";
export const BUSINESS_ROLES = ["lead", "scout", "analyst", "bidder", "builder", "acceptor"] as const;

export function businessRoleState(role: BusinessRole) {
    if (role.human_gate === "quote_approval_required") return "Quote approval required";
    if (role.status === "recorded") return "Recorded";
    return "Not started";
}
