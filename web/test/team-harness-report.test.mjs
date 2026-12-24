import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const web = fileURLToPath(new URL("..", import.meta.url));

test("Team view does not poll the removed v1.6 harness sidecar report", () => {
    const page = fs.readFileSync(path.join(web, "src/TeamPage.tsx"), "utf8");
    const client = fs.readFileSync(path.join(web, "src/api.ts"), "utf8");
    const dispatch = fs.readFileSync(path.join(web, "src/components/DispatchCard.tsx"), "utf8");
    assert.doesNotMatch(page, /harnessReport|HarnessReport|Guard report/);
    assert.doesNotMatch(dispatch, /harnessReport|HarnessReport|Guard report/);
    assert.doesNotMatch(client, /harnessReport|HarnessReport|harness\/report/);
});
