// V2.2.1 human gates: an approval freezes the exact payload it was given.
// Mutating the payload afterwards invalidates the approval — the operator
// must re-approve, never "approve then edit".

export interface GateApproval {
    gateId: string;
    payloadHash: string;
    approvedAt: string;
}

// djb2 over stable JSON: deterministic, dependency-free, enough to detect
// any payload mutation between approval and submit (not a security hash —
// the daemon owns authority; this guards against silent drift in the form).
function stableStringify(value: unknown): string {
    if (value === null || typeof value !== "object") return JSON.stringify(value) ?? "null";
    if (Array.isArray(value)) return `[${value.map(stableStringify).join(",")}]`;
    const obj = value as Record<string, unknown>;
    const keys = Object.keys(obj).sort();
    return `{${keys.map((k) => `${JSON.stringify(k)}:${stableStringify(obj[k])}`).join(",")}}`;
}

export function payloadHash(payload: unknown): string {
    const s = stableStringify(payload);
    let h = 5381;
    for (let i = 0; i < s.length; i++) {
        h = ((h << 5) + h + s.charCodeAt(i)) >>> 0;
    }
    return h.toString(16).padStart(8, "0");
}

export function freezeGate(gateId: string, payload: unknown): GateApproval {
    return { gateId, payloadHash: payloadHash(payload), approvedAt: new Date().toISOString() };
}

export function assertApprovalValid(approval: GateApproval, payload: unknown): void {
    if (payloadHash(payload) !== approval.payloadHash) {
        throw new Error(`${approval.gateId} approval invalidated: final payload changed since approval — re-approve the current payload`);
    }
}
