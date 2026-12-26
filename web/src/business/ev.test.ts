import { describe, expect, test } from "bun:test";
import { MIN_SAMPLE_SIZE, evBid, evBounty, scenarioRange } from "./ev";

describe("evBid", () => {
    test("computes EV = P(win) * [P(paid|win) * R - C] - B", () => {
        const r = evBid({ rewardUsd: 200, costUsd: 50, bidCostUsd: 10, pWin: 0.5, pPaidGivenWin: 0.8 });
        // 0.5 * [0.8 * 200 - 50] - 10 = 0.5 * 110 - 10 = 45
        expect(r.ev).toBeCloseTo(45, 9);
        expect(r.formula).toBe("P(win) * [P(paid|win) * R - C] - B");
    });

    test("zero win probability floors at negative bid cost", () => {
        const r = evBid({ rewardUsd: 200, costUsd: 50, bidCostUsd: 10, pWin: 0, pPaidGivenWin: 0.8 });
        expect(r.ev).toBeCloseTo(-10, 9);
    });
});

describe("evBounty", () => {
    test("computes EV = P(reward) * R - C - B", () => {
        const r = evBounty({ rewardUsd: 300, costUsd: 100, bidCostUsd: 20, pReward: 0.4 });
        // 0.4 * 300 - 100 - 20 = 0
        expect(r.ev).toBeCloseTo(0, 9);
        expect(r.formula).toBe("P(reward) * R - C - B");
    });
});

describe("sample sufficiency and scenario range", () => {
    test("probabilities are validated to [0, 1]", () => {
        expect(() => evBid({ rewardUsd: 1, costUsd: 0, bidCostUsd: 0, pWin: 1.2, pPaidGivenWin: 0.5 })).toThrow(/pWin/);
        expect(() => evBounty({ rewardUsd: 1, costUsd: 0, bidCostUsd: 0, pReward: -0.1 })).toThrow(/pReward/);
        expect(() => evBid({ rewardUsd: 1, costUsd: 0, bidCostUsd: 0, pWin: 0.5, pPaidGivenWin: 2 })).toThrow(/pPaidGivenWin/);
    });

    test("insufficient sample marks scenarios and reports sample size", () => {
        const r = evBid({
            rewardUsd: 200, costUsd: 50, bidCostUsd: 10,
            pWin: 0.5, pPaidGivenWin: 0.8, sampleSize: MIN_SAMPLE_SIZE - 1,
        });
        expect(r.sampleSufficient).toBe(false);
        expect(r.sampleSize).toBe(MIN_SAMPLE_SIZE - 1);
        expect(r.scenarios).toBeDefined();
    });

    test("sufficient sample needs no scenario range", () => {
        const r = evBid({
            rewardUsd: 200, costUsd: 50, bidCostUsd: 10,
            pWin: 0.5, pPaidGivenWin: 0.8, sampleSize: MIN_SAMPLE_SIZE,
        });
        expect(r.sampleSufficient).toBe(true);
        expect(r.scenarios).toBeUndefined();
    });

    test("scenario range is deterministic: low halves, high caps at 1", () => {
        const low = scenarioRange(0.5);
        expect(low.low).toBeCloseTo(0.25, 9);
        expect(low.high).toBeCloseTo(0.75, 9);
        const capped = scenarioRange(0.9);
        expect(capped.high).toBe(1);
    });

    test("scenario EV brackets the point estimate for bid kind", () => {
        const input = { rewardUsd: 200, costUsd: 50, bidCostUsd: 10, pWin: 0.5, pPaidGivenWin: 0.8, sampleSize: 2 };
        const r = evBid(input);
        expect(r.scenarios!.low).toBeLessThan(r.ev);
        expect(r.scenarios!.high).toBeGreaterThan(r.ev);
        // Deterministic: low applies both probabilities at half strength.
        const manualLow = 0.25 * [0.4 * 200 - 50][0] - 10;
        expect(r.scenarios!.low).toBeCloseTo(manualLow, 9);
    });
});
