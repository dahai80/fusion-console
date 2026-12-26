import test from "node:test";
import assert from "node:assert/strict";
import { teamHref } from "./teamLink.ts";

test("Team navigation selects the teams tab and encodes immutable team identity", () => {
    const url = new URL(teamHref("freelancer business/亚太"), "http://127.0.0.1:11480");
    assert.equal(url.searchParams.get("tab"), "team");
    assert.equal(url.searchParams.get("team"), "freelancer business/亚太");
});
