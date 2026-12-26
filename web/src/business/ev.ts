// D-17 expected-value decision support (design §4).
// Bid:  EV = P(win) * [P(paid|win) * R - C] - B
// Bounty (develop-first): EV = P(reward) * R - C - B
// R is net USD payout after commission, withdrawal share, and FX loss;
// C covers production, acceptance, and rework; B covers preparation and
// bidding. With insufficient sample size the result carries a
// deterministic scenario range (low halves each probability, high caps
// at 1 after a 1.5x lift) plus the sample size — never a point claim.

export const MIN_SAMPLE_SIZE = 10;

export interface EVInput {
    rewardUsd: number;
    costUsd: number;
    bidCostUsd: number;
    sampleSize?: number;
}

export interface EVResult {
    ev: number;
    formula: string;
    sampleSufficient: boolean;
    sampleSize?: number;
    scenarios?: { low: number; high: number };
}

function requireProb(name: string, p: number): number {
    if (!Number.isFinite(p) || p < 0 || p > 1) {
        throw new Error(`${name} must be within [0, 1], got ${p}`);
    }
    return p;
}

export function scenarioRange(p: number): { low: number; high: number } {
    return { low: p * 0.5, high: Math.min(1, p * 1.5) };
}

function finish(ev: number, formula: string, input: EVInput): EVResult {
    const sample = input.sampleSize;
    const sufficient = sample === undefined || sample >= MIN_SAMPLE_SIZE;
    const out: EVResult = { ev, formula, sampleSufficient: sufficient };
    if (sample !== undefined) {
        out.sampleSize = sample;
    }
    if (!sufficient) {
        out.scenarios = { low: 0, high: 0 };
    }
    return out;
}

function fillBidScenarios(result: EVResult, input: EVInput & { pWin: number; pPaidGivenWin: number }): void {
    const win = scenarioRange(input.pWin);
    const paid = scenarioRange(input.pPaidGivenWin);
    result.scenarios = {
        low: win.low * (paid.low * input.rewardUsd - input.costUsd) - input.bidCostUsd,
        high: win.high * (paid.high * input.rewardUsd - input.costUsd) - input.bidCostUsd,
    };
}

export function evBid(input: EVInput & { pWin: number; pPaidGivenWin: number }): EVResult {
    const pWin = requireProb("pWin", input.pWin);
    const pPaid = requireProb("pPaidGivenWin", input.pPaidGivenWin);
    const ev = pWin * (pPaid * input.rewardUsd - input.costUsd) - input.bidCostUsd;
    const result = finish(ev, "P(win) * [P(paid|win) * R - C] - B", input);
    if (result.scenarios) {
        fillBidScenarios(result, input);
    }
    return result;
}

export function evBounty(input: EVInput & { pReward: number }): EVResult {
    const pReward = requireProb("pReward", input.pReward);
    const ev = pReward * input.rewardUsd - input.costUsd - input.bidCostUsd;
    const result = finish(ev, "P(reward) * R - C - B", input);
    if (result.scenarios) {
        const reward = scenarioRange(pReward);
        result.scenarios = {
            low: reward.low * input.rewardUsd - input.costUsd - input.bidCostUsd,
            high: reward.high * input.rewardUsd - input.costUsd - input.bidCostUsd,
        };
    }
    return result;
}
