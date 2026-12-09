import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before, test } from "node:test";
import { chromium } from "playwright-core";
import { createServer } from "vite";

const provider = { id: "test", name: "Test", type: "gateway", model: "test-model", enabled: true };
const shotsDir = process.env.DF_SHOTS_DIR || "";

function makeRun(id, status, worker, task) {
  return {
    id,
    worker,
    agent: worker,
    task,
    conversation_id: 1,
    user: "admin",
    status,
    started_at: "2026-12-09T06:00:00Z",
    finished_at: status === "done" || status === "error" ? "2026-12-09T06:01:00Z" : "",
    elapsed_s: 42,
    cost_usd: 0.01,
    tokens_in: 1200,
    tokens_out: 450,
    detail: "",
    result: "",
    error: status === "error" ? "Exit code 1" : undefined,
    read: false,
  };
}

let vite;
let browser;
before(async () => {
  if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });
  vite = await createServer({ server: { host: "127.0.0.1", port: 0, hmr: false } });
  await vite.listen();
  browser = await chromium.launch();
});
after(async () => {
  await browser?.close();
  await vite?.close();
});

async function openChat(t, { viewport, hasTouch = false, initialDispatches = [] }) {
  const context = await browser.newContext({ viewport, hasTouch, isMobile: hasTouch });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(8000);

  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(`console.error: ${msg.text()}`);
  });

  let state = { dispatches: initialDispatches, fail: false };
  await page.route("**/api/**", async (route) => {
    const reqPath = new URL(route.request().url()).pathname;
    switch (reqPath) {
      case "/api/me":
        return route.fulfill({ json: { user: "admin" } });
      case "/api/settings/providers":
        return route.fulfill({ json: { providers: [provider] } });
      case "/api/conversations":
        return route.fulfill({ json: { conversations: [] } });
      case "/api/workers/status":
        return route.fulfill({ json: { workers: [] } });
      case "/api/dispatches":
        if (state.fail) return route.fulfill({ status: 503, json: { error: "offline" } });
        return route.fulfill({ json: { dispatches: state.dispatches, unread_by_conv: {} } });
      default:
        return route.fulfill({ json: {} });
    }
  });

  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.locator("#dispatch-toggle").waitFor({ state: "visible" });
  return {
    page,
    errors,
    setDispatches(dispatches, fail = false) {
      state = { dispatches, fail };
    },
  };
}

async function shot(page, name) {
  if (!shotsDir) return;
  await page.screenshot({ path: path.join(shotsDir, `${name}.png`) });
}

test("desktop: all 5 states, mixed gradient + dual badges, hover quick-peek, drag snap, rail toggle, 0 errors", async (t) => {
  const mixedRuns = [
    makeRun(1, "error", "claude", "Build pipeline failed on lint"),
    makeRun(2, "running", "codex", "Implement floating bubble polish"),
    makeRun(3, "queued", "agy", "Run Playwright regression suite"),
    makeRun(4, "done", "codex", "Audit design tokens"),
  ];
  const busyRuns = [
    makeRun(2, "running", "codex", "Implement floating bubble polish"),
    makeRun(4, "done", "codex", "Audit design tokens"),
  ];
  const queuedRuns = [makeRun(3, "queued", "agy", "Run Playwright regression suite")];
  const alertRuns = [
    makeRun(1, "error", "claude", "Build pipeline failed on lint"),
    makeRun(4, "done", "codex", "Audit design tokens"),
  ];
  const doneRuns = [makeRun(4, "done", "codex", "Audit design tokens")];

  const { page, errors, setDispatches } = await openChat(t, {
    viewport: { width: 1440, height: 900 },
    initialDispatches: busyRuns,
  });

  const wrap = page.locator(".dispatch-float");
  const btn = page.locator("#dispatch-toggle");

  await page.evaluate(() => document.documentElement.classList.add("dark"));
  // 1. Busy (running + 1 done -> batch progress arc)
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "busy");
  assert.equal(await wrap.getAttribute("data-ring"), "running");
  assert.equal((await btn.innerText()).trim(), "1");
  await page.waitForTimeout(480);
  await shot(page, "01-desktop-dark-busy");

  // 2. Transition busy -> mixed (radial red core + amber rim + dual badges)
  setDispatches(mixedRuns);
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "mixed");
  assert.equal(await wrap.getAttribute("data-ring"), "running");
  const activeBadge = await page.locator(".dispatch-float-count[data-kind=active]").textContent();
  const issueBadge = await page.locator(".dispatch-float-count[data-kind=issue-sub]").textContent();
  assert.equal(activeBadge, "2");
  assert.equal(issueBadge, "1");
  await page.waitForTimeout(500);
  const mixedStyles = await btn.evaluate((el) => {
    const cs = getComputedStyle(el);
    return {
      core: cs.getPropertyValue("--orb-core").trim(),
      edge: cs.getPropertyValue("--orb-edge").trim(),
      radius: cs.borderRadius,
    };
  });
  assert.ok(mixedStyles.core.toLowerCase().includes("c7000b") || mixedStyles.core.includes("199, 0, 11"), `unexpected core: ${mixedStyles.core}`);
  assert.equal(mixedStyles.radius, "50%");
  await shot(page, "02-desktop-dark-mixed");

  // Hover quick-peek card on desktop
  await btn.hover();
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.hasAttribute("data-peek"));
  const peekText = await page.locator(".df-peek").innerText();
  assert.match(peekText, /1 运行中/);
  assert.match(peekText, /1 异常/);
  assert.match(peekText, /claude/);
  await page.waitForTimeout(220);
  await shot(page, "03-desktop-dark-mixed-hover");
  await page.mouse.move(100, 100);
  await page.waitForFunction(() => !document.querySelector(".dispatch-float")?.hasAttribute("data-peek"));

  // Light mode check in mixed state + hover
  await page.evaluate(() => document.documentElement.classList.remove("dark"));
  await btn.hover();
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.hasAttribute("data-peek"));
  await page.waitForTimeout(220);
  await shot(page, "04-desktop-light-mixed-hover");
  await page.mouse.move(100, 100);
  await page.evaluate(() => document.documentElement.classList.add("dark"));

  // 3. Queued-only state (dashed orbit)
  setDispatches(queuedRuns);
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-ring") === "queued");
  assert.equal(await wrap.getAttribute("data-tone"), "busy");
  await page.waitForTimeout(220);
  await shot(page, "05-desktop-dark-queued");

  // 4. Pure alert state (rounded square)
  setDispatches(alertRuns);
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "alert");
  assert.equal(await wrap.getAttribute("data-ring"), "pulse");
  await page.waitForTimeout(450);
  assert.equal(await btn.evaluate((el) => getComputedStyle(el).borderRadius), "28%");
  await shot(page, "06-desktop-dark-alert");

  // 5. All done -> ok (emerald circle + no badges)
  setDispatches(doneRuns);
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "ok");
  assert.equal(await page.locator(".dispatch-float-count").count(), 0);
  await page.waitForTimeout(300);
  await shot(page, "07-desktop-dark-ok");

  // 6. Drag to left edge -> snaps left, persists, does not open rail
  const beforeBox = await btn.boundingBox();
  assert.ok(beforeBox);
  await page.mouse.move(beforeBox.x + beforeBox.width / 2, beforeBox.y + beforeBox.height / 2);
  await page.mouse.down();
  await page.mouse.move(340, 260, { steps: 12 });
  await page.mouse.up();
  await page.waitForTimeout(420);
  assert.equal(await wrap.getAttribute("data-side"), "left");
  assert.equal(await page.locator("#dispatch-rail").isVisible(), false);

  // Hover on left side opens peek card rightward inside viewport
  setDispatches(mixedRuns);
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "mixed");
  await btn.hover();
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.hasAttribute("data-peek"));
  const peekBox = await page.locator(".df-peek").boundingBox();
  const btnLeftBox = await btn.boundingBox();
  assert.ok(peekBox && btnLeftBox && peekBox.x > btnLeftBox.x + btnLeftBox.width - 1, "left-docked peek should open to the right");
  await page.mouse.move(800, 500);

  // 7. Click opens rail & hides bubble; close restores bubble
  await btn.click();
  await page.locator("#dispatch-rail").waitFor({ state: "visible" });
  assert.notEqual(await wrap.getAttribute("data-hidden"), null);
  await page.locator(".dispatch-rail-close").click();
  await page.waitForFunction(() => !document.querySelector(".dispatch-float")?.hasAttribute("data-hidden"));

  assert.deepEqual(errors, []);
});

test("mobile 390x844: mixed state renders cleanly, touch drag snaps, tap opens drawer, no console errors", async (t) => {
  const mixedRuns = [
    makeRun(1, "error", "claude", "Tests failing"),
    makeRun(2, "running", "codex", "Refining animation"),
  ];
  const { page, errors } = await openChat(t, {
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    initialDispatches: mixedRuns,
  });

  const wrap = page.locator(".dispatch-float");
  const btn = page.locator("#dispatch-toggle");
  await page.waitForFunction(() => document.querySelector(".dispatch-float")?.getAttribute("data-tone") === "mixed");
  await page.waitForTimeout(300);
  await shot(page, "08-mobile-dark-mixed");

  // Pointer drag across screen to left edge
  const b = await btn.boundingBox();
  assert.ok(b);
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await page.mouse.down();
  await page.mouse.move(40, 320, { steps: 10 });
  await page.mouse.up();
  await page.waitForTimeout(420);
  assert.equal(await wrap.getAttribute("data-side"), "left");
  assert.equal(await page.locator("#dispatch-rail").isVisible(), false);

  // Quick tap opens mobile drawer
  await btn.tap();
  await page.locator("dialog#dispatch-rail[open]").waitFor({ state: "visible" });
  await page.locator(".dispatch-rail-close").tap();
  await page.waitForFunction(() => !document.querySelector(".dispatch-float")?.hasAttribute("data-hidden"));

  assert.deepEqual(errors, []);
});
