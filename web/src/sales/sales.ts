// Sales Copilot wire types, mirrored verbatim from the domain-factory sales
// RPC results (Task 8). The console renders them read-only; every mutation
// goes through the /api/team/business/sales proxy routes.

export type SalesMessage = {
    id: string;
    thread_id: number;
    direction: "inbound" | "outbound" | "note";
    body: string;
    upstream_message_id?: string;
    created_at: string;
};

export type SalesReplyDraft = {
    draft_id: string;
    capability: string;
    playbook_id: string;
    body: string;
    generated_body: string;
    version: number;
    source: "generated" | "edited" | "rules";
    // Quote revision the draft was generated against; when both sides are
    // known the panel refuses to send a draft bound to an older revision.
    quote_revision_id?: number;
    requires_requote: boolean;
    requote_reason: string;
    stale: boolean;
    sent_at: string;
};

export type SalesThread = {
    canonical_id: string;
    messages: SalesMessage[];
    drafts: SalesReplyDraft[];
};

export type SalesQuoteRevision = {
    revision_id: number;
    revision: number;
    kind: string;
    amount: number;
    currency: string;
    duration_days: number;
    negotiation_only: boolean;
    approved_by: string;
    created_at: string;
};

export type SalesCalibration = {
    amount_ratio: number;
    duration_ratio: number;
    margin_floor_pct: number;
    explanation: string;
};

export type SalesPlaybookRank = {
    playbook_id: string;
    drafts: number;
    edited: number;
    requote_flags: number;
    edit_rate: number;
};

export type SalesLearning = {
    capability: string;
    state: "baseline" | "calibrated";
    profile_id?: string;
    sample_size: number;
    excluded: number;
    calibration?: SalesCalibration;
    playbook_ranking?: SalesPlaybookRank[];
    data_quality?: string[];
};

export type SalesCapability = "discovery" | "technical" | "negotiation" | "trust" | "followup";

export const SALES_CAPABILITIES: SalesCapability[] = ["discovery", "technical", "negotiation", "trust", "followup"];

// salesPrefillPitch is the G1 prefill contract: the preflight quote textarea
// prefers the current sales quote revision pitch (daemon-authored) over the
// legacy analysis.quote_suggestion.pitch, and falls back to empty.
export function salesPrefillPitch(lead: { quote?: { pitch?: string | null } | null; analysis?: { quote_suggestion?: { pitch?: string | null } | null } | null } | null): string {
    const revision = lead?.quote?.pitch?.trim();
    if (revision) return revision;
    const legacy = lead?.analysis?.quote_suggestion?.pitch?.trim();
    return legacy || "";
}
