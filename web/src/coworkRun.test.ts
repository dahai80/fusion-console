import test from "node:test";
import assert from "node:assert/strict";
import { applyChatEvent, emptyTurn, messageEntry, replayTurn, type TurnEvent } from "./chatTurn.ts";
import type { Message } from "./api.ts";

test("cowork job and run events retain the executable run in replay", () => {
  const events: TurnEvent[] = [
    { type: "cowork_job", job_id: "job-1", run_state: "QUEUED" },
    { type: "delta", text: "partial" },
    { type: "cowork_run", job_id: "job-1", run_state: "WAITING_HUMAN_APPROVAL", run: {
      job_id: "job-1", run_state: "WAITING_HUMAN_APPROVAL", pending_approvals: [
        { approval_id: "approval-1", version: 2, tool_name: "Bash" },
      ],
    } },
  ];
  let live = emptyTurn();
  for (const event of events) live = applyChatEvent(live, event);
  const replay = replayTurn("chat", events);
  assert.deepEqual(replay.view, live);
  assert.equal(replay.view.run?.run_state, "WAITING_HUMAN_APPROVAL");
  assert.deepEqual(replay.approval, { id: "approval-1", version: 2, jobID: "job-1", detail: "Bash" });
});

test("hydrated messages keep typed artifact IDs and run references", () => {
  const message = {
    ID: 1, ConvID: 2, Role: "assistant", Content: "done", Meta: "{}",
    job_id: "job-1", artifact_ids: ["art-1"],
    Run: { job_id: "job-1", run_state: "SUCCEEDED" },
  } as Message;
  assert.deepEqual(messageEntry(message), {
    role: "assistant", content: "done", meta: "{}", jobID: "job-1",
    artifactIDs: ["art-1"], run: message.Run,
  });
});
