import test from "node:test";
import assert from "node:assert/strict";
import { entryKey, mergeEntries, settleLocal, supersedeWith, type TimelineEntry } from "./chatTimeline.ts";

const row = (role: string, content: string, meta?: string): TimelineEntry => ({ role, content, meta });

test("entryKey prefers stable meta ids over content", () => {
  assert.equal(entryKey(row("assistant", "a", '{"team_msg_id":"m1"}')), "assistant|team_msg_id:m1");
  assert.equal(entryKey(row("assistant", "same text", '{"background_run":7}')), "assistant|background_run:7");
  assert.equal(entryKey(row("user", "hello")), "user|c:hello");
  assert.equal(entryKey(row("user", "x", "not json")), "user|meta:not json");
});

test("mergeEntries dedupes live appends against the view", () => {
  const cur = [row("user", "hi"), row("assistant", "team a: working", '{"team_msg_id":"m1"}')];
  const inc = [
    row("assistant", "team a: working", '{"team_msg_id":"m1"}'), // already shown
    row("assistant", "team a: done", '{"team_msg_id":"m2"}'),    // new
  ];
  const merged = mergeEntries(cur, inc);
  assert.equal(merged.length, 3);
  assert.equal(merged.at(-1)?.meta, '{"team_msg_id":"m2"}');
  assert.equal(mergeEntries(cur, []).length, 2, "empty incoming is a no-op");
  assert.equal(mergeEntries(cur, inc).length, mergeEntries(cur, inc).length, "merge is stable");
});

test("supersedeWith keeps the server list but preserves a live turn bubble", () => {
  const server = [row("user", "hi"), row("assistant", "done")];
  assert.deepEqual(supersedeWith([row("user", "hi")], server), server);
  const live = [...server, row("assistant", "")];
  const kept = supersedeWith(live, server);
  assert.equal(kept.length, 3);
  assert.equal(kept.at(-1)?.content, "", "empty assistant bubble survives the refresh");
  assert.deepEqual(supersedeWith([row("user", "hi"), row("assistant", "partial draft")], server), server, "no live bubble -> plain replace");
});

const local = (role: string, content: string, state: "sending" | "failed" = "sending"): TimelineEntry => ({ role, content, local: state });

test("supersedeWith keeps a sent message the server has not stored yet", () => {
  const server = [row("user", "hi"), row("assistant", "done")];
  const view = [...server, local("user", "second"), local("assistant", "**error:** no provider")];
  const kept = supersedeWith(view, server);
  assert.equal(kept.length, 4, "a turn rejected before it started keeps the user row");
  assert.equal(kept[2].content, "second");
  const caught = [...server, row("user", "second"), row("assistant", "reply")];
  assert.deepEqual(supersedeWith(view, caught), caught, "server caught up -> plain replace");
  const repeated = [row("user", "go"), row("assistant", "ok")];
  const again = supersedeWith([...repeated, local("user", "go")], repeated);
  assert.equal(again.length, 3, "same text sent twice is not mistaken for the stored first one");
  const running = [...server, row("user", "second")];
  const live = supersedeWith([...server, local("user", "second"), row("assistant", "")], running);
  assert.equal(live.length, 4, "server stored the question but not the reply: placeholder stays");
  assert.equal(live.at(-1)?.content, "");
});

test("settleLocal marks rows the server never kept as failed", () => {
  const server = [row("user", "hi"), row("assistant", "done")];
  const view = [...server, local("user", "second"), local("assistant", "**error:** harness denied")];
  const failed = settleLocal(view, server);
  assert.equal(failed.length, 4);
  assert.equal(failed[2].local, "failed");
  const stored = [...server, row("user", "second"), row("assistant", "reply")];
  assert.deepEqual(settleLocal(view, stored), stored);
  const placeholderOnly = settleLocal([...server, local("user", "x"), row("assistant", "")], server);
  assert.equal(placeholderOnly.length, 3, "an empty placeholder is dropped, the user row kept");
});

test("settleLocal keeps the error bubble when only the question was stored", () => {
  const server = [row("user", "hi"), row("assistant", "done")];
  const view = [...server, local("user", "q"), local("assistant", "**error:** 500")];
  const stored = [...server, row("user", "q")];
  const out = settleLocal(view, stored);
  assert.equal(out.length, 4);
  assert.equal(out.at(-1)?.local, "failed");
  assert.equal(supersedeWith(out, stored).length, 4, "a later refresh keeps it");
});
