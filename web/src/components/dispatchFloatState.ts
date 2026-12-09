import type { DispatchRun } from "../api";

import { tl } from "../i18n";
export type FloatTone = "ok" | "busy" | "mixed" | "alert" | "wait";
export type FloatRingMode = "none" | "running" | "queued" | "pulse" | "wait";
export type FloatIconKind = "check" | "activity" | "clock" | "alert" | "offline";
export type FloatPos = { side: "left" | "right"; y: number };

export type FloatCounts = {
  running: number;
  queued: number;
  issues: number;
  done: number;
  total: number;
};

export type FloatHighlight = {
  id: number;
  status: DispatchRun["status"];
  label: string;
};

export type FloatView = {
  tone: FloatTone;
  ring: FloatRingMode;
  icon: FloatIconKind;
  counts: FloatCounts;
  activeBadge: number;
  issueBadge: number;
  progress: number;
  note: string;
  summary: string;
  highlights: FloatHighlight[];
};

function shortLabel(run: DispatchRun): string {
  const title = (run.task || "").replace(/\s+/g, " ").trim();
  const prefix = run.worker ? `${run.worker} · ` : "";
  return title ? `${prefix}${title}` : run.worker || `#${run.id}`;
}

// Priority order for hover quick-peek items: issues first so problems surface
// immediately, followed by actively running and queued runs.
const highlightRank: Record<DispatchRun["status"], number> = {
  error: 0,
  blocked: 1,
  running: 2,
  queued: 3,
  done: 4,
};

export function deriveFloatView(runs: DispatchRun[] | null, stale: boolean): FloatView {
  const counts: FloatCounts = { running: 0, queued: 0, issues: 0, done: 0, total: 0 };
  for (const run of runs ?? []) {
    counts.total++;
    if (run.status === "blocked" || run.status === "error") counts.issues++;
    else if (run.status === "running") counts.running++;
    else if (run.status === "queued") counts.queued++;
    else counts.done++;
  }

  const active = counts.running + counts.queued;
  let tone: FloatTone = "ok";
  let ring: FloatRingMode = "none";
  let icon: FloatIconKind = "check";
  let activeBadge = 0;
  let issueBadge = 0;
  let note = "";

  if (stale) {
    tone = "alert";
    ring = "pulse";
    icon = "offline";
    issueBadge = counts.issues;
    note = runs ? tl("任务状态等待刷新") : tl("暂时无法获取任务状态");
  } else if (!runs) {
    tone = "wait";
    ring = "wait";
    icon = "clock";
    note = tl("正在读取任务状态");
  } else if (counts.issues > 0 && active > 0) {
    tone = "mixed";
    ring = counts.running > 0 ? "running" : "queued";
    icon = "alert";
    activeBadge = active;
    issueBadge = counts.issues;
  } else if (counts.issues > 0) {
    tone = "alert";
    ring = "pulse";
    icon = "alert";
    issueBadge = counts.issues;
  } else if (active > 0) {
    tone = "busy";
    ring = counts.running > 0 ? "running" : "queued";
    icon = counts.running > 0 ? "activity" : "clock";
    activeBadge = active;
  } else if (!runs.length) {
    note = tl("暂无任务");
  }

  // Batch completion progress arc is shown only while work is actively in
  // flight and at least one sibling run has already completed.
  const progress =
    !stale && active > 0 && counts.done > 0 && counts.total > 1
      ? Math.min(0.95, Math.max(0.06, counts.done / counts.total))
      : 0;

  const summary = [
    note,
    runs?.length
      ? tl("{0} 运行中，{1} 排队，{2} 异常，{3} 已完成", counts.running, counts.queued, counts.issues, counts.done)
      : "",
  ]
    .filter(Boolean)
    .join(" · ");

  const highlights: FloatHighlight[] = (runs ?? [])
    .filter((r) => r.status !== "done")
    .sort((a, b) => highlightRank[a.status] - highlightRank[b.status] || b.id - a.id)
    .slice(0, 2)
    .map((r) => ({ id: r.id, status: r.status, label: shortLabel(r) }));

  return { tone, ring, icon, counts, activeBadge, issueBadge, progress, note, summary, highlights };
}

export function clampNum(v: number, lo: number, hi: number): number {
  return Math.min(Math.max(v, lo), hi);
}

// Compute the resting (x, y) inside the chat pane. When the dispatch rail or
// mobile drawer is open (tucked=true), slide ~40% of the orb past the docked
// edge so it stays unobtrusive while remaining visible, tappable, and draggable.
export function placeFloatPos(
  p: FloatPos,
  box: { w: number; h: number; s: number },
  margin: number,
  tucked: boolean,
): { x: number; y: number } {
  const span = Math.max(0, box.h - box.s - 2 * margin);
  const y = clampNum(margin + p.y * span, margin, Math.max(margin, box.h - box.s - margin));
  if (tucked) {
    const tuck = Math.round(box.s * 0.4);
    const x = p.side === "left" ? -tuck : box.w - box.s + tuck;
    return { x, y };
  }
  const x = p.side === "left" ? margin : Math.max(margin, box.w - box.s - margin);
  return { x, y };
}

// Compute the snapped dock position from release coordinates and pointer
// velocity (px/ms). A brisk horizontal flick flips sides even before crossing
// the midpoint, and slight vertical momentum lets diagonal drags settle
// naturally against the rail edge.
export function snapFloatPos(
  pos: { x: number; y: number },
  vel: { vx: number; vy: number },
  box: { w: number; h: number; s: number },
  margin: number,
): FloatPos {
  const maxThrowX = Math.max(40, box.w * 0.42);
  const projectedCenterX = pos.x + box.s / 2 + clampNum(vel.vx * 140, -maxThrowX, maxThrowX);
  const side: "left" | "right" = projectedCenterX < box.w / 2 ? "left" : "right";

  const span = Math.max(1, box.h - box.s - 2 * margin);
  const projectedY = clampNum(pos.y + clampNum(vel.vy * 110, -140, 140), margin, margin + span);
  const y = clampNum((projectedY - margin) / span, 0, 1);
  return { side, y };
}

export function classifyEventTransition(
  prev: FloatView | null,
  next: FloatView,
): "done" | "alert" | null {
  if (!prev) return null;
  const wasActiveOrAlert = prev.tone === "busy" || prev.tone === "mixed" || prev.tone === "alert";
  if (wasActiveOrAlert && next.tone === "ok" && next.counts.done > 0) return "done";
  const enteredAlert =
    (prev.tone !== "alert" && prev.tone !== "mixed" && (next.tone === "alert" || next.tone === "mixed")) ||
    next.counts.issues > prev.counts.issues;
  if (enteredAlert) return "alert";
  return null;
}
