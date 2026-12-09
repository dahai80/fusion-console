import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Activity, Check, Clock, CloudOff, PanelRightClose, TriangleAlert } from "lucide-react";
import type { DispatchRun } from "../api";
import {
  clampNum,
  classifyEventTransition,
  deriveFloatView,
  placeFloatPos,
  snapFloatPos,
  type FloatIconKind,
  type FloatPos,
  type FloatView,
} from "./dispatchFloatState";
import { tl } from "../i18n";
import "./dispatch-float.css";

const desktopQuery = window.matchMedia("(min-width: 48rem)");
const hoverFineQuery = window.matchMedia("(hover: hover) and (pointer: fine)");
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

const floatPosKey = "fc-dispatch-float-pos";
const DRAG_SLOP = 6;
const ORBIT_R = 27.5;
const ORBIT_C = 2 * Math.PI * ORBIT_R;

function readFloatPos(): FloatPos {
  try {
    const p = JSON.parse(localStorage.getItem(floatPosKey) || "null");
    if ((p?.side === "left" || p?.side === "right") && typeof p.y === "number") {
      return { side: p.side, y: clampNum(p.y, 0, 1) };
    }
  } catch { /* fall through to the default corner */ }
  return { side: "right", y: 0 };
}

function FloatGlyph({ kind }: { kind: FloatIconKind }) {
  switch (kind) {
    case "activity": return <Activity aria-hidden="true" />;
    case "clock": return <Clock aria-hidden="true" />;
    case "alert": return <TriangleAlert aria-hidden="true" />;
    case "offline": return <CloudOff aria-hidden="true" />;
    default: return <Check aria-hidden="true" />;
  }
}

function formatBadge(n: number): string {
  return n > 99 ? "99+" : String(n);
}

type GestureState = {
  id: number;
  sx: number;
  sy: number;
  ox: number;
  oy: number;
  moved: boolean;
  x: number;
  y: number;
  lastX: number;
  lastY: number;
  lastT: number;
  vx: number;
  vy: number;
};

// DispatchFloat is the always-visible floating task-status orb over the chat
// pane on both phones and desktops. Clicking it toggles the dispatch rail or
// mobile drawer open and closed; dragging snaps it to the nearer side edge
// without triggering a toggle.
// Colour, radial gradient, shape, and orbital motion carry all states without
// visible text on the orb:
//   - ok:    emerald circle + check
//   - busy:  amber circle + fluid orbital comet (or dashed orbit when queued)
//   - mixed: radial crimson core blooming into amber rim + orbital comet + dual badges
//   - alert: crimson rounded square + alert (or offline) + calm radar pulse
//   - wait:  neutral frosted circle while initial snapshot loads
export function DispatchFloat({ runs, stale, open, onToggle }: {
  runs: DispatchRun[] | null; stale: boolean; open: boolean; onToggle: () => void;
}) {
  const view = useMemo(() => deriveFloatView(runs, stale), [runs, stale]);

  const wrap = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState(readFloatPos);
  // w spans the whole page (the orb docks to the page edge); h and top are
  // the chat column's, so it never covers the app navigation or composer.
  const [box, setBox] = useState<{ w: number; h: number; s: number; top: number } | null>(null);
  const [ready, setReady] = useState(false);
  const [live, setLive] = useState<{ x: number; y: number } | null>(null);
  const [peek, setPeek] = useState(false);
  const [eventAnim, setEventAnim] = useState<{ kind: "done" | "alert"; seq: number } | null>(null);

  const gesture = useRef<GestureState | null>(null);
  const draggedAt = useRef(0);
  const prevView = useRef<FloatView | null>(null);
  const peekTimer = useRef<number | null>(null);

  useLayoutEffect(() => {
    const el = wrap.current;
    const parent = el?.parentElement;
    if (!el || !parent) return;
    const measure = () => setBox({
      w: document.documentElement.clientWidth, h: parent.clientHeight,
      s: el.offsetWidth || 40, top: parent.getBoundingClientRect().top,
    });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(parent);
    window.addEventListener("resize", measure);
    return () => { ro.disconnect(); window.removeEventListener("resize", measure); };
  }, []);

  // Enable snap transform transitions only after the first measured paint so
  // the orb never slides across the viewport from (0, 0) on initial mount.
  useEffect(() => {
    if (!box || ready) return;
    const id = requestAnimationFrame(() => setReady(true));
    return () => cancelAnimationFrame(id);
  }, [box, ready]);

  // Trigger a one-shot completion bloom or alert attention pulse when state
  // crosses a meaningful threshold.
  useEffect(() => {
    const kind = classifyEventTransition(prevView.current, view);
    prevView.current = view;
    if (!kind) return;
    setEventAnim((prev) => ({ kind, seq: (prev?.seq ?? 0) + 1 }));
    const timer = window.setTimeout(() => setEventAnim(null), 740);
    return () => window.clearTimeout(timer);
  }, [view]);

  // Dismiss the desktop hover quick-peek once the full rail opens.
  useEffect(() => {
    if (open) {
      if (peekTimer.current !== null) {
        window.clearTimeout(peekTimer.current);
        peekTimer.current = null;
      }
      setPeek(false);
    }
  }, [open]);

  useEffect(() => () => {
    if (peekTimer.current !== null) window.clearTimeout(peekTimer.current);
  }, []);

  const margin = box && box.w < 480 ? 13 : 16;
  function clamp(x: number, y: number) {
    if (!box) return { x, y };
    return {
      x: clampNum(x, margin, Math.max(margin, box.w - box.s - margin)),
      y: clampNum(y, margin, Math.max(margin, box.h - box.s - margin)),
    };
  }
  function place(p: FloatPos) {
    if (!box) return { x: 0, y: 0 };
    return placeFloatPos(p, box, margin, open);
  }
  const at = live ?? place(pos);

  function clearPeekTimer() {
    if (peekTimer.current !== null) {
      window.clearTimeout(peekTimer.current);
      peekTimer.current = null;
    }
  }
  function schedulePeek(show: boolean, delay: number) {
    clearPeekTimer();
    if (delay <= 0) { setPeek(show); return; }
    peekTimer.current = window.setTimeout(() => {
      peekTimer.current = null;
      setPeek(show);
    }, delay);
  }

  function onPointerDown(e: React.PointerEvent<HTMLButtonElement>) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    schedulePeek(false, 0);
    const now = performance.now();
    gesture.current = {
      id: e.pointerId,
      sx: e.clientX,
      sy: e.clientY,
      ox: at.x,
      oy: at.y,
      moved: false,
      x: at.x,
      y: at.y,
      lastX: e.clientX,
      lastY: e.clientY,
      lastT: now,
      vx: 0,
      vy: 0,
    };
    // Mouse has no implicit capture: without this a quick drag leaves the
    // button before crossing DRAG_SLOP and the moves never arrive.
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* pointer already gone */ }
  }

  function onPointerMove(e: React.PointerEvent<HTMLButtonElement>) {
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    const dx = e.clientX - g.sx;
    const dy = e.clientY - g.sy;
    if (!g.moved) {
      if (Math.hypot(dx, dy) < DRAG_SLOP) return;
      g.moved = true;
    }
    const now = performance.now();
    const dt = now - g.lastT;
    if (dt > 0 && dt < 120) {
      const ivx = (e.clientX - g.lastX) / dt;
      const ivy = (e.clientY - g.lastY) / dt;
      g.vx = g.vx * 0.4 + ivx * 0.6;
      g.vy = g.vy * 0.4 + ivy * 0.6;
    } else if (dt >= 120) {
      g.vx = 0;
      g.vy = 0;
    }
    g.lastX = e.clientX;
    g.lastY = e.clientY;
    g.lastT = now;

    const next = clamp(g.ox + dx, g.oy + dy);
    g.x = next.x;
    g.y = next.y;
    setLive(next);
  }

  function onPointerEnd(e: React.PointerEvent<HTMLButtonElement>) {
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    gesture.current = null;
    if (!g.moved) return;
    draggedAt.current = Date.now();
    if (box) {
      const staleVelocity = performance.now() - g.lastT > 85;
      const vel = staleVelocity ? { vx: 0, vy: 0 } : { vx: g.vx, vy: g.vy };
      const next = snapFloatPos({ x: g.x, y: g.y }, vel, box, margin);
      setPos(next);
      try { localStorage.setItem(floatPosKey, JSON.stringify(next)); } catch { /* position stays for this tab */ }
    }
    setLive(null);
  }

  function onClick() {
    // The click that ends a drag lands on the button too; swallow it.
    if (Date.now() - draggedAt.current < 400) return;
    schedulePeek(false, 0);
    onToggle();
  }

  const vpos = pos.y < 0.25 ? "top" : pos.y > 0.75 ? "bottom" : "mid";
  const showPeek = peek && !live && !open;
  const { counts } = view;
  const peekStats = [
    counts.running > 0 ? { key: "running", dot: "running", label: tl("{0} 运行中", counts.running) } : null,
    counts.queued > 0 ? { key: "queued", dot: "queued", label: tl("{0} 排队", counts.queued) } : null,
    counts.issues > 0 ? { key: "issues", dot: "issues", label: tl("{0} 异常", counts.issues) } : null,
    counts.done > 0 ? { key: "done", dot: "done", label: tl("{0} 已完成", counts.done) } : null,
  ].filter(Boolean) as Array<{ key: string; dot: string; label: string }>;

  return (
    <div
      ref={wrap}
      className="dispatch-float"
      data-tone={view.tone}
      data-ring={view.ring}
      data-side={pos.side}
      data-vpos={vpos}
      data-ready={ready ? "" : undefined}
      data-dragging={live ? "" : undefined}
      data-open={open ? "" : undefined}
      data-event={eventAnim?.kind}
      data-peek={showPeek ? "" : undefined}
      style={{ transform: `translate3d(${at.x}px,${at.y + (box?.top ?? 0)}px,0)`, visibility: box ? undefined : "hidden" }}
      onMouseEnter={() => {
        if (!open && !live && hoverFineQuery.matches) schedulePeek(true, 150);
      }}
      onMouseLeave={() => schedulePeek(false, 90)}
    >
      <span id="dispatch-counts" role="status" aria-atomic="true" className="sr-only">
        {view.summary}
      </span>
      <button
        type="button"
        id="dispatch-toggle"
        className="dispatch-float-btn"
        aria-controls="dispatch-rail"
        aria-expanded={open}
        aria-label={open ? tl("收起任务状态") : tl("展开任务状态")}
        aria-describedby="dispatch-counts"
        onFocus={(e) => {
          if (!open && !live && e.currentTarget.matches(":focus-visible")) schedulePeek(true, 0);
        }}
        onBlur={() => schedulePeek(false, 0)}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerEnd}
        onPointerCancel={onPointerEnd}
        onClick={onClick}
      >
        <span className="df-aura" aria-hidden="true" />
        {eventAnim && <span key={eventAnim.seq} className="df-burst" aria-hidden="true" />}
        <svg className="df-orbit" viewBox="0 0 60 60" aria-hidden="true">
          <circle className="df-orbit-track" cx="30" cy="30" r={ORBIT_R} />
          <circle
            className="df-orbit-progress"
            cx="30"
            cy="30"
            r={ORBIT_R}
            transform="rotate(-90 30 30)"
            strokeDasharray={ORBIT_C}
            strokeDashoffset={ORBIT_C * (1 - view.progress)}
            style={{ opacity: view.progress > 0 ? 1 : 0 }}
          />
          <g className="df-orbit-spin">
            <circle className="df-orbit-comet" cx="30" cy="30" r={ORBIT_R} />
          </g>
          <circle className="df-orbit-dash" cx="30" cy="30" r={ORBIT_R} />
        </svg>
        <span className="df-glyph" key={view.icon}>
          <FloatGlyph kind={view.icon} />
        </span>
        {view.activeBadge > 0 && (
          <b
            key={`a-${view.activeBadge}`}
            className="dispatch-float-count"
            data-kind="active"
            aria-hidden="true"
          >
            {formatBadge(view.activeBadge)}
          </b>
        )}
        {view.issueBadge > 0 && (
          <b
            key={`i-${view.issueBadge}`}
            className="dispatch-float-count"
            data-kind={view.tone === "mixed" ? "issue-sub" : "issue"}
            aria-hidden="true"
          >
            {formatBadge(view.issueBadge)}
          </b>
        )}
      </button>

      <div className="df-peek" role="tooltip" aria-hidden={!showPeek}>
        {view.note && (
          <div className="df-peek-note" data-alert={stale ? "" : undefined}>
            {view.note}
          </div>
        )}
        {peekStats.length > 0 && (
          <div className="df-peek-stats">
            {peekStats.map((s) => (
              <span key={s.key} className="df-peek-stat">
                <i className="df-dot" data-dot={s.dot} aria-hidden="true" />
                {s.label}
              </span>
            ))}
          </div>
        )}
        {view.highlights.length > 0 && (
          <ul className="df-peek-list">
            {view.highlights.map((item) => (
              <li key={item.id} className="df-peek-item">
                <i
                  className="df-dot"
                  data-dot={item.status === "error" || item.status === "blocked" ? "issues" : item.status}
                  aria-hidden="true"
                />
                <span>{item.label}</span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

export function DispatchRail({ desktop, open, onClose, headerActions, children }: {
  desktop: boolean; open: boolean; onClose: () => void; headerActions: ReactNode; children: ReactNode;
}) {
  const drawerRef = useRef<HTMLElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(open);
  const [drawerTop, setDrawerTop] = useState(0);

  useLayoutEffect(() => {
    const changed = open !== wasOpen.current;
    wasOpen.current = open;
    if (!desktop && open) {
      // Align the phone drawer header with the Chat toolbar, below the app navigation.
      const node = drawerRef.current;
      const chat = node?.closest(".chat-layout");
      function alignDrawer() {
        if (chat) setDrawerTop(Math.max(0, chat.getBoundingClientRect().top));
      }
      alignDrawer();
      if (changed) closeButton.current?.focus({ preventScroll: true });
      window.addEventListener("resize", alignDrawer);
      return () => window.removeEventListener("resize", alignDrawer);
    }
    if (changed) {
      const target = open ? closeButton.current : document.getElementById("dispatch-toggle");
      target?.focus({ preventScroll: true });
    }
  }, [desktop, open]);

  // Escape closes the non-modal mobile drawer unless a modal detail dialog is
  // currently open above it.
  useEffect(() => {
    if (desktop || !open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      if (document.querySelector("dialog[open]")) return;
      event.preventDefault();
      onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [desktop, open, onClose]);

  const content = <>
    <header className="flex shrink-0 items-center justify-between gap-1 pb-2 pl-1">
      <h2 className="text-xs font-semibold uppercase tracking-wide text-zinc-500 dark:text-zinc-400">{tl("Dispatches")}</h2>
      <div className="flex items-center gap-1">{headerActions}
        <button ref={closeButton} type="button" onClick={onClose} className="dispatch-rail-close" aria-controls="dispatch-rail" aria-expanded={true} aria-label={tl("收起任务状态")} title={tl("收起任务状态")}>
          <PanelRightClose size={17} aria-hidden="true" />
        </button>
      </div>
    </header>
    {children}
  </>;

  if (desktop) {
    return (
      <aside id="dispatch-rail" aria-label={tl("Dispatches")} className="dispatch-rail" hidden={!open}>
        {open && content}
      </aside>
    );
  }

  // Non-top-layer overlay drawer so the floating status bubble remains visible,
  // draggable, and tappable above the drawer on mobile viewports.
  if (!open) return null;
  return (
    <>
      <div
        className="dispatch-drawer-backdrop"
        style={{ top: drawerTop }}
        aria-hidden="true"
        onClick={onClose}
      />
      <aside
        id="dispatch-rail"
        ref={drawerRef}
        role="dialog"
        aria-modal="false"
        aria-label={tl("Dispatches")}
        className="dispatch-drawer"
        data-open=""
        style={{ top: drawerTop }}
      >
        <div className="dispatch-drawer-content">{content}</div>
      </aside>
    </>
  );
}
