import { describe, expect, test } from "bun:test";
import {
  assertG3Approval,
  bindFromLookup,
  bindingStates,
  presentationFields,
  createG3Binding,
  deliveryAllowed,
  freezeG3,
  OPERATION_KEYS,
  recordArtifactUpload,
  recordDispute,
  recordFormalSubmit,
  formalSubmit,
  recordVerification,
} from "../src/business/production";

const VALID = {
  sowHash: "a".repeat(8),
  buildId: "build-1",
  verificationHash: "b".repeat(8),
  artifactHash: "c".repeat(8),
};

describe("bindFromLookup", () => {
  test("maps daemon production lookup fields onto a fresh binding", () => {
    const g3 = bindFromLookup({
      manifest: {
        sow_hash: "sow-abc",
        build_id: "build-7",
        verification_hash: "ver-001",
        artifact_hash: "art-999",
      },
    });
    expect(g3.sowHash).toBe("sow-abc");
    expect(g3.buildId).toBe("build-7");
    expect(g3.verificationHash).toBe("ver-001");
    expect(g3.artifactHash).toBe("art-999");
    expect(g3.acceptancePass).toBe(false);
    expect(g3.deliveryReady).toBe(false);
  });

  test("missing fields become empty strings, never undefined", () => {
    const g3 = bindFromLookup({ manifest: {} });
    expect(g3.sowHash).toBe("");
    expect(g3.buildId).toBe("");
  });
});

describe("presentationFields", () => {
  test("extracts commercial and compliance presentation rows from lookup", () => {
    const rows = presentationFields({
      manifest: { build_id: "build-7" },
      sow_diff: "- old\n+ new",
      acceptance_matrix: [{ requirement: "R1", acceptance: "A1", result: "pass" }],
      amount: { value: 1200, currency: "USD" },
      deadline: "2026-12-31",
      account: "acct-1",
      policy_verdict: "allowed",
      compliance_verdict: "pass",
    });
    const map = Object.fromEntries(rows.map((r) => [r.key, r.value]));
    expect(map.sow_diff).toBe("- old\n+ new");
    expect(map.amount).toBe("1200 USD");
    expect(map.deadline).toBe("2026-12-31");
    expect(map.account).toBe("acct-1");
    expect(map.policy_verdict).toBe("allowed");
    expect(map.compliance_verdict).toBe("pass");
    expect(map.acceptance_matrix).toContain("R1");
  });

  test("missing commercial fields are absent, not empty rows", () => {
    const rows = presentationFields({ manifest: {} });
    expect(rows.find((r) => r.key === "amount")).toBeUndefined();
    expect(rows.find((r) => r.key === "policy_verdict")).toBeUndefined();
  });
});

describe("bindingStates", () => {
  test("surfaces unsupported executor and missing ownership visibly", () => {
    const s = bindingStates({ manifest: {}, executor_supported: false, ownership: "missing" });
    expect(s.unsupportedExecutor).toBe(true);
    expect(s.ownershipMissing).toBe(true);
    const ok = bindingStates({ manifest: { build_id: "b" }, executor_supported: true, ownership: "active" });
    expect(ok.unsupportedExecutor).toBe(false);
    expect(ok.ownershipMissing).toBe(false);
  });
});

describe("G3 binding", () => {
  test("creates binding with separate acceptance facts", () => {
    const g3 = createG3Binding(VALID);
    expect(g3.acceptancePass).toBe(false);
    expect(g3.deliveryReady).toBe(false);
    expect(g3.frozen).toBe(false);
  });

  test("successful build does not imply client acceptance", () => {
    const g3 = createG3Binding(VALID);
    expect(g3.acceptancePass).toBe(false);
    expect(g3.deliveryReady).toBe(false);
  });

  test("skipped verification cannot become pass", () => {
    const g3 = createG3Binding(VALID);
    expect(() =>
      recordVerification(g3, { status: "pass", evidence: [] }),
    ).toThrow(/verification evidence required/);
  });

  test("verification with evidence sets acceptance_pass but not delivery_ready", () => {
    let g3 = createG3Binding(VALID);
    g3 = recordVerification(g3, {
      status: "pass",
      evidence: [{ case: "case-1", result: "pass", logRef: "log-1" }],
    });
    expect(g3.acceptancePass).toBe(true);
    expect(g3.deliveryReady).toBe(false);
  });

  test("approval freezes the binding bytes", () => {
    const frozen = freezeG3(createG3Binding(VALID), "operator");
    expect(frozen.frozen).toBe(true);
    expect(frozen.approvedBy).toBe("operator");
  });

  test("changing any component after approval invalidates it", () => {
    const frozen = freezeG3(createG3Binding(VALID), "operator");
    for (const mutate of [
      (g3: ReturnType<typeof createG3Binding>) =>
        ({ ...g3, sowHash: "d".repeat(8) }),
      (g3: ReturnType<typeof createG3Binding>) =>
        ({ ...g3, buildId: "build-2" }),
      (g3: ReturnType<typeof createG3Binding>) =>
        ({ ...g3, verificationHash: "e".repeat(8) }),
      (g3: ReturnType<typeof createG3Binding>) =>
        ({ ...g3, artifactHash: "f".repeat(8) }),
    ]) {
      expect(() => assertG3Approval(mutate(frozen) as never)).toThrow(
        /invalidated/,
      );
    }
  });

  test("unchanged binding passes assertG3Approval", () => {
    const frozen = freezeG3(createG3Binding(VALID), "operator");
    expect(() => assertG3Approval(frozen)).not.toThrow();
  });
});

describe("dispute freeze", () => {
  test("dispute blocks new delivery but preserves read-only reconciliation", () => {
    let g3 = createG3Binding(VALID);
    g3 = recordVerification(g3, {
      status: "pass",
      evidence: [{ case: "c", result: "pass", logRef: "l" }],
    });
    g3 = recordDispute(g3, "dispute-1");
    expect(g3.disputed).toBe(true);
    expect(deliveryAllowed(g3)).toBe(false);
    expect(g3.reconciliationReadOnly).toBe(true);
  });
});

describe("separate operation keys", () => {
  test("upload, submit, and notify have distinct keys and receipts", () => {
    expect(new Set(Object.values(OPERATION_KEYS)).size).toBe(3);
    let g3 = createG3Binding(VALID);
    g3 = recordArtifactUpload(g3, "artifact-1");
    expect(g3.artifactReceipts).toEqual([
      { key: OPERATION_KEYS.upload, artifactId: "artifact-1" },
    ]);
    g3 = recordFormalSubmit(g3, "receipt-9");
    expect(g3.submitReceipts).toEqual([{ key: OPERATION_KEYS.submit, ref: "receipt-9" }]);
    expect(g3.artifactReceipts).toHaveLength(1);
    expect(g3.notifyReceipts).toEqual([]);
  });

  test("build and test completion grant no operation receipts", () => {
    let g3 = createG3Binding(VALID);
    g3 = recordVerification(g3, {
      status: "pass",
      evidence: [{ case: "c", result: "pass", logRef: "l" }],
    });
    expect(g3.artifactReceipts).toEqual([]);
    expect(g3.submitReceipts).toEqual([]);
    expect(g3.notifyReceipts).toEqual([]);
  });
});

describe("guarded formal submit", () => {
  const passBinding = () => {
    let g3 = createG3Binding(VALID);
    g3 = recordVerification(g3, {
      status: "pass",
      evidence: [{ case: "c", result: "pass", logRef: "l" }],
    });
    return g3;
  };

  test("formalSubmit rejects a binding that was never frozen", () => {
    let g3 = passBinding();
    g3 = recordArtifactUpload(g3, "artifact-1");
    expect(() => formalSubmit(g3, "receipt-9")).toThrow(/not approved/);
  });

  test("formalSubmit rejects byte drift after freeze", () => {
    let g3 = passBinding();
    g3 = freezeG3(g3, "operator");
    g3 = recordArtifactUpload(g3, "artifact-1");
    const drifted = { ...g3, sowHash: "deadbeef" };
    expect(() => formalSubmit(drifted, "receipt-9")).toThrow(/invalidated/);
  });

  test("formalSubmit records the submit receipt on an intact frozen binding", () => {
    let g3 = passBinding();
    g3 = freezeG3(g3, "operator");
    g3 = recordArtifactUpload(g3, "artifact-1");
    g3 = formalSubmit(g3, "receipt-9");
    expect(g3.submitReceipts).toEqual([{ key: OPERATION_KEYS.submit, ref: "receipt-9" }]);
    expect(g3.deliveryReady).toBe(true);
  });
});
