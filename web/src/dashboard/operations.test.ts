import test from "node:test";
import assert from "node:assert/strict";
import { financeMetric, moneyMetric, openProjectCards, projectProgress, projectsState, shouldReadDashboardProjects } from "./operations.ts";

test("finance zero is data while missing remains unavailable", () => {
    assert.equal(financeMetric(0), "0");
    assert.equal(financeMetric(null), "—");
    assert.equal(financeMetric(undefined), "—");
});

test("money uses the daemon configured currency", () => {
    assert.match(moneyMetric(12, "USD"), /US\$|\$/);
    assert.match(moneyMetric(12, "USD"), /12/);
    assert.equal(moneyMetric(null, "USD"), "—");
});

test("only received open cards render", () => {
    assert.deepEqual(openProjectCards([{ status: "active", code: "open" }, { status: "archived", code: "closed" }]), [{ status: "active", code: "open" }]);
});

test("progress with no stages stays finite", () => {
    assert.equal(projectProgress(2, 6), 33);
    assert.equal(projectProgress(0, 0), 0);
});

test("offline empty and error states differ", () => {
    assert.equal(projectsState({ source: "offline" }, null), "offline");
    assert.equal(projectsState({ source: "api", projects: [] }, null), "empty");
    assert.equal(projectsState(null, "daemon unavailable"), "error");
    assert.equal(projectsState({ source: "api", projects: [{}] }, null), "ready");
});

test("project polling only reads the visible Projects tab", () => {
    assert.equal(shouldReadDashboardProjects("projects", "visible"), true);
    assert.equal(shouldReadDashboardProjects("overview", "visible"), false);
    assert.equal(shouldReadDashboardProjects("projects", "hidden"), false);
});
