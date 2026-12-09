import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Check, Clock, CloudOff, Loader2, PanelRightClose, TriangleAlert } from "lucide-react";
import type { DispatchRun } from "../api";
import "./dispatch-float.css";

const desktopQuery = window.matchMedia("(min-width: 48rem)");
// v2: the desktop rail now starts collapsed behind the floating status pill;
// the new key drops the old "expanded unless collapsed" default.
const preferenceKey = "fc-dispatch-rail-v2";

export function useDispatchRail() {
  const [desktop, setDesktop] = useState(desktopQuery.matches);
  const [docked, setDocked] = useState(() => {
    try { return localStorage.getItem(preferenceKey) === "expanded"; } catch { return false; }
  });
  const [drawer, setDrawer] = useState(false);
  useEffect(() => {
    const resize = () => { setDesktop(desktopQuery.matches); setDrawer(false); };
    desktopQuery.addEventListener("change", resize);
    return () => desktopQuery.removeEventListener("change", resize);
  }, []);
  function setOpen(open: boolean) {
    if (!desktop) { setDrawer(open); return; }
    setDocked(open);
    try { localStorage.setItem(preferenceKey, open ? "expanded" : "collapsed"); } catch { /* In-tab preference still works. */ }
  }
  return { desktop, open: desktop ? docked : drawer, setOpen };
}

type Tone = "ok" | "busy" | "alert" | "wait";
type FloatPos = { side: "left" | "right"; y: number };
const floatPosKey = "fc-dispatch-float-pos";
const DRAG_SLOP = 6;

function readFloatPos(): FloatPos {
  try {
    const p = JSON.parse(localStorage.getItem(floatPosKey) || "null");
    if ((p?.side === "left" || p?.side === "right") && typeof p.y === "number") {
      return { side: p.side, y: Math.min(1, Math.max(0, p.y)) };
    }
  } catch { /* fall through to the default corner */ }
  return { side: "right", y: 0 };
}

// DispatchFloat is the floating task-status bubble over the message list,
// shown whenever the dispatch rail is closed, on phones and desktops alike.
// It carries no visible text: colour and shape say the state (green circle +
// check = everything finished fine, amber circle + spinning ring = work is
// running or queued, red rounded square + alert = something needs a look),
// the accessible name and tooltip carry the full counts. Mouse and touch can
// drag it; it snaps to the nearer side edge and remembers where it was put.
// A press that moved past DRAG_SLOP is a drag and never opens the rail.
export function DispatchFloat({ runs, stale, onOpen }: {
  runs: DispatchRun[] | null; stale: boolean; onOpen: () => void;
}) {
  const counts = { running: 0, queued: 0, issues: 0, done: 0 };
  for (const run of runs ?? []) {
    const group = run.status === "blocked" || run.status === "error" ? "issues" : run.status;
    counts[group]++;
  }
  let tone: Tone = "ok";
  let Icon = Check;
  let badge = 0;
  let note = "";
  if (stale) { tone = "alert"; Icon = CloudOff; note = runs ? "任务状态等待刷新" : "暂时无法获取任务状态"; }
  else if (!runs) { tone = "wait"; Icon = Clock; note = "正在读取任务状态"; }
  else if (counts.issues) { tone = "alert"; Icon = TriangleAlert; badge = counts.issues; }
  else if (counts.running || counts.queued) { tone = "busy"; Icon = counts.running ? Loader2 : Clock; badge = counts.running + counts.queued; }
  else if (!runs.length) note = "暂无任务";
  const summary = [note, runs?.length ? `${counts.running} 运行中，${counts.queued} 排队，${counts.issues} 异常，${counts.done} 已完成` : ""]
    .filter(Boolean).join(" · ");

  const wrap = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState(readFloatPos);
  const [box, setBox] = useState<{ w: number; h: number; s: number } | null>(null);
  const [live, setLive] = useState<{ x: number; y: number } | null>(null);
  const gesture = useRef<{ id: number; sx: number; sy: number; ox: number; oy: number; moved: boolean; x: number; y: number } | null>(null);
  const draggedAt = useRef(0);

  useLayoutEffect(() => {
    const el = wrap.current;
    const parent = el?.parentElement;
    if (!el || !parent) return;
    const measure = () => setBox({ w: parent.clientWidth, h: parent.clientHeight, s: el.offsetWidth || 44 });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(parent);
    return () => ro.disconnect();
  }, []);

  const margin = box && box.w < 480 ? 8 : 12;
  function clamp(x: number, y: number) {
    if (!box) return { x, y };
    return {
      x: Math.min(Math.max(margin, x), Math.max(margin, box.w - box.s - margin)),
      y: Math.min(Math.max(margin, y), Math.max(margin, box.h - box.s - margin)),
    };
  }
  function place(p: FloatPos) {
    if (!box) return { x: 0, y: 0 };
    const span = Math.max(0, box.h - box.s - 2 * margin);
    return clamp(p.side === "left" ? margin : box.w - box.s - margin, margin + p.y * span);
  }
  const at = live ?? place(pos);

  function onPointerDown(e: React.PointerEvent<HTMLButtonElement>) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    gesture.current = { id: e.pointerId, sx: e.clientX, sy: e.clientY, ox: at.x, oy: at.y, moved: false, x: at.x, y: at.y };
    // Mouse has no implicit capture: without this a quick drag leaves the
    // button before crossing DRAG_SLOP and the moves never arrive.
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* pointer already gone */ }
  }
  function onPointerMove(e: React.PointerEvent<HTMLButtonElement>) {
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    const dx = e.clientX - g.sx, dy = e.clientY - g.sy;
    if (!g.moved) {
      if (Math.hypot(dx, dy) < DRAG_SLOP) return;
      g.moved = true;
    }
    const next = clamp(g.ox + dx, g.oy + dy);
    g.x = next.x; g.y = next.y;
    setLive(next);
  }
  function onPointerEnd(e: React.PointerEvent<HTMLButtonElement>) {
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    gesture.current = null;
    if (!g.moved) return;
    draggedAt.current = Date.now();
    if (box) {
      const span = Math.max(1, box.h - box.s - 2 * margin);
      const next: FloatPos = { side: g.x + box.s / 2 < box.w / 2 ? "left" : "right", y: Math.min(1, Math.max(0, (g.y - margin) / span)) };
      setPos(next);
      try { localStorage.setItem(floatPosKey, JSON.stringify(next)); } catch { /* position stays for this tab */ }
    }
    setLive(null);
  }
  function onClick() {
    // The click that ends a drag lands on the button too; swallow it.
    if (Date.now() - draggedAt.current < 400) return;
    onOpen();
  }

  return <div ref={wrap} className="dispatch-float" data-tone={tone} data-dragging={live ? "" : undefined}
    style={{ transform: `translate3d(${at.x}px,${at.y}px,0)`, visibility: box ? undefined : "hidden" }}>
    <span id="dispatch-counts" role="status" aria-atomic="true" className="sr-only">{summary}</span>
    <button type="button" id="dispatch-toggle" aria-controls="dispatch-rail" aria-expanded={false}
      aria-label="展开任务状态" aria-describedby="dispatch-counts" title={summary}
      onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerEnd} onPointerCancel={onPointerEnd}
      onClick={onClick}>
      <Icon aria-hidden="true" />
      {badge > 0 && <b className="dispatch-float-count" aria-hidden="true">{badge > 99 ? "99+" : badge}</b>}
    </button>
  </div>;
}

export function DispatchRail({ desktop, open, onClose, headerActions, children }: {
  desktop: boolean; open: boolean; onClose: () => void; headerActions: ReactNode; children: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(open);
  useLayoutEffect(() => {
    const changed = open !== wasOpen.current;
    wasOpen.current = open;
    const node = dialog.current;
    if (open && node) {
      // Align the phone drawer header with the Chat toolbar, below the app navigation.
      const chat = node.closest(".chat-layout");
      function alignDrawer() {
        if (chat && node) node.style.top = Math.max(0, chat.getBoundingClientRect().top) + "px";
      }
      alignDrawer();
      node.showModal();
      closeButton.current?.focus({ preventScroll: true });
      window.addEventListener("resize", alignDrawer);
      return () => { window.removeEventListener("resize", alignDrawer); node.close(); };
    }
    if (changed) {
      const target = open ? closeButton.current : document.getElementById("dispatch-toggle");
      target?.focus({ preventScroll: true });
    }
  }, [desktop, open]);
  const content = <>
    <header className="flex shrink-0 items-center justify-between gap-1 pb-2 pl-1">
      <h2 className="text-xs font-semibold uppercase tracking-wide text-zinc-500 dark:text-zinc-400">Dispatches</h2>
      <div className="flex items-center gap-1">{headerActions}
        <button ref={closeButton} type="button" onClick={onClose} className="dispatch-rail-close" aria-controls="dispatch-rail" aria-expanded={true} aria-label="收起任务状态" title="收起任务状态">
          <PanelRightClose size={17} aria-hidden="true" />
        </button>
      </div>
    </header>
    {children}
  </>;
  if (desktop) return <aside id="dispatch-rail" aria-label="Dispatches" className="dispatch-rail" hidden={!open}>
    {open && content}
  </aside>;
  return <dialog id="dispatch-rail" className="dispatch-drawer" ref={dialog} aria-label="Dispatches"
    onCancel={event => { event.preventDefault(); onClose(); }}
    onClick={event => { if (event.target === event.currentTarget) onClose(); }}>
    {open && <div className="dispatch-drawer-content">{content}</div>}
  </dialog>;
}
