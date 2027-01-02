import assert from "node:assert/strict";
import { test } from "node:test";
import { applyAgentEvent, emptyTurn, replayTurn } from "../src/chatTurn.ts";

const progress = { type: "text", text: "in progress" };
const usage = { type: "usage", session_id: "fixture", cost_usd: 0.125, tokens_in: 17, tokens_out: 5 };
const done = { type: "done" };

for (const text of ["", "verified answer"]) {
    test(`live and replay replace progress with the ${text ? "nonempty" : "empty"} authoritative result`, () => {
        const before = [progress, { type: "tool", tool: "fixture" }, usage];
        const liveProgress = before.reduce(applyAgentEvent, emptyTurn());
        assert.match(liveProgress.content, /in progress/);
        const result = { type: "result", authoritative: true, text };
        const live = [result, done].reduce(applyAgentEvent, liveProgress);
        const replay = replayTurn("agent", [...before, result, done]).view;
        assert.equal(live.content, text);
        assert.deepEqual(replay, live);
        assert.deepEqual(JSON.parse(replay.meta), usage);
    });
}

test("legacy result dedup and append behavior are unchanged", () => {
    const events = [progress, { type: "result", text: "in progress " }, { type: "result", text: " legacy final", authoritative: "true" }, done];
    const live = events.reduce(applyAgentEvent, emptyTurn());
    assert.equal(live.content, "in progress legacy final");
    assert.deepEqual(replayTurn("agent", events).view, live);
});
