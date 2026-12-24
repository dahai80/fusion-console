// V2.2.1 Task 20: G3 verification binding for the production workbench.
// A frozen G3 binding ties sow_hash + build_id + verification_hash +
// artifact_hash together; acceptance and delivery stay separate facts.

import { payloadHash } from "./gates";

export interface VerificationEvidence {
    case: string;
    result: string;
    logRef: string;
}

export interface G3Binding {
    sowHash: string;
    buildId: string;
    verificationHash: string;
    artifactHash: string;
    acceptancePass: boolean;
    deliveryReady: boolean;
    frozen: boolean;
    approvedBy: string | null;
    bindingHash: string;
    disputed: boolean;
    reconciliationReadOnly: boolean;
    artifactReceipts: { key: string; artifactId: string }[];
    submitReceipts: { key: string; ref: string }[];
    notifyReceipts: { key: string; ref: string }[];
}

// Three separate operation keys: uploading the artifact, formally
// submitting it, and notifying anyone are distinct actions, each with
// its own receipt — build success grants none of them.
export const OPERATION_KEYS = {
    upload: "production.artifact.upload",
    submit: "production.delivery.submit",
    notify: "production.delivery.notify",
} as const;

export function bindFromLookup(lookup: { manifest?: Record<string, unknown> }): G3Binding {
    const m = lookup.manifest ?? {};
    const s = (k: string) => (typeof m[k] === "string" ? (m[k] as string) : "");
    return createG3Binding({
        sowHash: s("sow_hash"),
        buildId: s("build_id"),
        verificationHash: s("verification_hash"),
        artifactHash: s("artifact_hash"),
    });
}

// Presentation rows for the workbench: exact SOW diff, requirement/
// acceptance matrix, commercial terms, and policy/compliance verdicts —
// rendered only when the daemon actually sent them.
export function presentationFields(
    lookup: Record<string, unknown>,
): { key: string; value: string }[] {
    const rows: { key: string; value: string }[] = [];
    const push = (key: string, value: unknown) => {
        if (value === undefined || value === null || value === "") return;
        rows.push({ key, value: typeof value === "string" ? value : JSON.stringify(value) });
    };
    push("sow_diff", lookup.sow_diff);
    push("acceptance_matrix", lookup.acceptance_matrix);
    const amount = lookup.amount as { value?: unknown; currency?: unknown } | undefined;
    if (amount && amount.value !== undefined) {
        push("amount", `${amount.value}${amount.currency ? ` ${amount.currency}` : ""}`);
    }
    push("deadline", lookup.deadline);
    push("account", lookup.account);
    push("policy_verdict", lookup.policy_verdict);
    push("compliance_verdict", lookup.compliance_verdict);
    return rows;
}

// Visible failure states: unsupported executor or missing ownership must
// show up as explicit badges, never as a silently empty panel.
export function bindingStates(lookup: Record<string, unknown>): {
    unsupportedExecutor: boolean;
    ownershipMissing: boolean;
} {
    const hasManifest = !!lookup.manifest && Object.keys(lookup.manifest as object).length > 0;
    return {
        unsupportedExecutor: lookup.executor_supported === false || (!hasManifest && lookup.executor_supported === undefined),
        ownershipMissing: lookup.ownership === "missing" || (!hasManifest && lookup.ownership === undefined),
    };
}

export function createG3Binding(parts: {
    sowHash: string;
    buildId: string;
    verificationHash: string;
    artifactHash: string;
}): G3Binding {
    const binding: G3Binding = {
        ...parts,
        acceptancePass: false,
        deliveryReady: false,
        frozen: false,
        approvedBy: null,
        bindingHash: "",
        disputed: false,
        reconciliationReadOnly: false,
        artifactReceipts: [],
        submitReceipts: [],
        notifyReceipts: [],
    };
    binding.bindingHash = payloadHash(bindingParts(binding));
    return binding;
}

function bindingParts(g: G3Binding) {
    return {
        sowHash: g.sowHash,
        buildId: g.buildId,
        verificationHash: g.verificationHash,
        artifactHash: g.artifactHash,
    };
}

// Verification is never self-attested: without rerun evidence with real
// log refs, a skipped verification stays skipped.
export function recordVerification(
    g: G3Binding,
    report: { status: string; evidence: VerificationEvidence[] },
): G3Binding {
    if (report.status === "pass" && report.evidence.length === 0) {
        throw new Error("verification evidence required: a pass without rerun evidence is self-attestation");
    }
    const verificationHash = payloadHash(report);
    return {
        ...g,
        verificationHash,
        acceptancePass: report.status === "pass",
        deliveryReady: false,
    };
}

export function freezeG3(g: G3Binding, approvedBy: string): G3Binding {
    return { ...g, frozen: true, approvedBy, bindingHash: payloadHash(bindingParts(g)) };
}

// Any change to a frozen component invalidates the approval — the
// operator re-approves the new bytes, never edits after approval.
export function assertG3Approval(g: G3Binding): void {
    if (!g.frozen) {
        throw new Error("G3 binding not approved: freeze before delivery actions");
    }
    if (payloadHash(bindingParts(g)) !== g.bindingHash) {
        throw new Error("G3 approval invalidated: sow/build/verification/artifact bytes changed since approval");
    }
}

export function recordDispute(g: G3Binding, _disputeId: string): G3Binding {
    return {
        ...g,
        disputed: true,
        reconciliationReadOnly: true,
        deliveryReady: false,
    };
}

// A dispute freezes new delivery but reconciliation stays readable.
export function deliveryAllowed(g: G3Binding): boolean {
    if (g.disputed) return false;
    if (!g.frozen || !g.acceptancePass) return false;
    return true;
}

// Delivery action path: re-verifies the approval bytes before any
// submit receipt is recorded. Panels must use this instead of
// recordFormalSubmit so a stale bindingHash fails visible.
export function formalSubmit(g: G3Binding, ref: string): G3Binding {
    assertG3Approval(g);
    return recordFormalSubmit(g, ref);
}

export function recordArtifactUpload(g: G3Binding, artifactId: string): G3Binding {
    return {
        ...g,
        artifactReceipts: [...g.artifactReceipts, { key: OPERATION_KEYS.upload, artifactId }],
    };
}

export function recordFormalSubmit(g: G3Binding, ref: string): G3Binding {
    if (g.artifactReceipts.length === 0) {
        throw new Error("formal submit requires an uploaded artifact receipt");
    }
    return {
        ...g,
        submitReceipts: [...g.submitReceipts, { key: OPERATION_KEYS.submit, ref }],
        deliveryReady: true,
    };
}
