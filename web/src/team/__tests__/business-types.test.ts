import { describe, it, expect } from "bun:test";
import type { BusinessLead, BusinessRejection, BusinessHistoryVersion } from "../business";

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
