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
  // The assertions use the Chinese UI copy, so pin the browser language.
  const context = await browser.newContext({ viewport, hasTouch, isMobile: hasTouch, locale: "zh-CN" });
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

  // 7. Click opens rail -> bubble stays visible and tucks partly into the docked edge;
  //    drag while open snaps & tucks without closing; subsequent clicks collapse & re-open.
  const pane = page.locator(".dispatch-float").locator("..");
  await btn.click();
  await page.locator("#dispatch-rail").waitFor({ state: "visible" });
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "true");
  assert.notEqual(await wrap.getAttribute("data-open"), null);
  await page.waitForTimeout(440);
  const paneLeftOpen = await pane.boundingBox();
  const openBox = await btn.boundingBox();
  assert.ok(paneLeftOpen && openBox);
  assert.ok(openBox.x < paneLeftOpen.x, "open left-docked bubble should tuck partly past left edge");
  assert.ok(openBox.x + openBox.width > paneLeftOpen.x + 20, "open left-docked bubble should keep a tappable edge visible");
  await shot(page, "09-desktop-open-left-tucked");

  // Drag tucked bubble from its visible half to the right edge while rail stays open
  const dragStartX = paneLeftOpen.x + 14;
  await page.mouse.move(dragStartX, openBox.y + openBox.height / 2);
  await page.mouse.down();
  await page.mouse.move(paneLeftOpen.x + paneLeftOpen.width - 20, openBox.y + 80, { steps: 12 });
  await page.mouse.up();
  await page.waitForTimeout(440);
  assert.equal(await wrap.getAttribute("data-side"), "right");
  assert.equal(await page.locator("#dispatch-rail").isVisible(), true);

  const openRightBox = await btn.boundingBox();
  assert.ok(openRightBox);
  assert.ok(openRightBox.x + openRightBox.width > paneLeftOpen.x + paneLeftOpen.width, "open right-docked bubble should tuck partly past right edge");
  assert.ok(openRightBox.x < paneLeftOpen.x + paneLeftOpen.width - 20, "open right-docked bubble should keep a tappable edge visible");
  await shot(page, "09b-desktop-open-right-tucked");

  // Click visible peeking half of the same bubble to collapse rail -> bubble slides back fully inside pane
  await page.mouse.click(paneLeftOpen.x + paneLeftOpen.width - 14, openRightBox.y + openRightBox.height / 2);
  await page.waitForFunction(() => document.getElementById("dispatch-rail")?.hasAttribute("hidden"));
  await page.waitForTimeout(440);
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "false");
  const paneClosed = await pane.boundingBox();
  const closedRightBox = await btn.boundingBox();
  assert.ok(paneClosed && closedRightBox && closedRightBox.x + closedRightBox.width <= paneClosed.x + paneClosed.width);

  // Click same bubble again to re-open rail
  await btn.click();
  await page.locator("#dispatch-rail").waitFor({ state: "visible" });
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "true");

  assert.deepEqual(errors, []);
});

test("mobile 390x844: bubble tucks partly into edge above open drawer, drag does not toggle, same bubble toggles open/close/open", async (t) => {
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
  await shot(page, "08-mobile-closed-mixed");

  // Drag across screen to left edge while closed -> does not open drawer
  const b = await btn.boundingBox();
  assert.ok(b);
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await page.mouse.down();
  await page.mouse.move(40, 320, { steps: 10 });
  await page.mouse.up();
  await page.waitForTimeout(440);
  assert.equal(await wrap.getAttribute("data-side"), "left");
  assert.equal(await page.locator("#dispatch-rail").count(), 0);

  // Tap bubble to open mobile drawer -> bubble tucks partly into left edge above backdrop/drawer
  await btn.tap();
  await page.locator("#dispatch-rail[data-open]").waitFor({ state: "visible" });
  await page.waitForTimeout(440);
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "true");
  const openLeftBox = await btn.boundingBox();
  assert.ok(openLeftBox);
  assert.ok(openLeftBox.x < 0, "open left-docked mobile bubble should tuck partly past left viewport edge");
  assert.ok(openLeftBox.x + openLeftBox.width > 20, "open left-docked mobile bubble should remain clearly visible and tappable");
  const noOverflowLeft = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
  assert.equal(noOverflowLeft, true, "tucked bubble must not create horizontal page overflow");
  await shot(page, "10-mobile-open-left-tucked");

  // Hit-test visible portion verifies bubble is genuinely above the drawer and backdrop
  const visibleLeftX = Math.max(8, openLeftBox.x + openLeftBox.width - 12);
  const hitIsBubble = await page.evaluate(({ x, y }) => {
    const el = document.elementFromPoint(x, y);
    return Boolean(el && el.closest("#dispatch-toggle"));
  }, { x: visibleLeftX, y: openLeftBox.y + openLeftBox.height / 2 });
  assert.equal(hitIsBubble, true, "tucked bubble must be hit-testable above the open mobile drawer");

  // Drag bubble to right edge while drawer is open -> snaps & tucks right, drawer stays open
  await page.mouse.move(visibleLeftX, openLeftBox.y + openLeftBox.height / 2);
  await page.mouse.down();
  await page.mouse.move(340, 220, { steps: 10 });
  await page.mouse.up();
  await page.waitForTimeout(440);
  assert.equal(await wrap.getAttribute("data-side"), "right");
  assert.equal(await page.locator("#dispatch-rail[data-open]").isVisible(), true);
  const openRightBox = await btn.boundingBox();
  assert.ok(openRightBox);
  assert.ok(openRightBox.x + openRightBox.width > 390, "open right-docked mobile bubble should tuck partly past right viewport edge");
  assert.ok(openRightBox.x < 370, "open right-docked mobile bubble should remain clearly visible and tappable");
  const noOverflowRight = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
  assert.equal(noOverflowRight, true, "right-tucked bubble must not create horizontal page overflow");
  await shot(page, "11-mobile-open-right-tucked");

  // Tap visible half of same bubble to collapse drawer -> drawer closes, bubble glides fully back in
  await page.touchscreen.tap(390 - 14, openRightBox.y + openRightBox.height / 2);
  await page.waitForFunction(() => !document.getElementById("dispatch-rail"));
  await page.waitForTimeout(440);
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "false");
  const closedBox = await btn.boundingBox();
  assert.ok(closedBox && closedBox.x + closedBox.width <= 390);

  // Tap same bubble again to re-open drawer -> drawer opens cleanly & tucks back in
  await btn.tap();
  await page.locator("#dispatch-rail[data-open]").waitFor({ state: "visible" });
  assert.equal(await btn.isVisible(), true);
  assert.equal(await btn.getAttribute("aria-expanded"), "true");

  // Escape closes mobile drawer cleanly
  await page.keyboard.press("Escape");
  await page.waitForFunction(() => !document.getElementById("dispatch-rail"));

  assert.deepEqual(errors, []);
});
