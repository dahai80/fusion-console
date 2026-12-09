import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import type { TurnState } from "./TurnProgress";
import { tl } from "../i18n";
import "./chat-progress.css";

export type RailTurn = {
  // index of the user row in the conversation's entries (data-turn attribute)
  entry: number;
  question: string;
  reply: string;
  state: TurnState;
};

const stateLabel: Record<TurnState, string> = { run: "Working", wait: "Waiting for you", fail: "Not delivered", done: "" };

// plain strips markdown punctuation for the one-line preview.
export function plainExcerpt(md: string, max = 110) {
  const s = md
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/^>\s?.*$/gm, " ")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/[`*_#>|~-]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

// TurnRail is the tick navigation down the left edge of the conversation:
// one tick per question, colored by its state, the one in view highlighted.
// Mouse: ticks near the pointer swell, a preview card follows, click jumps.
// Touch: press and slide along the edge to scrub, lift to jump — the rail
// claims the gesture (touch-action: none) so it never fights the scroll.
export default function TurnRail({ turns, listRef }: { turns: RailTurn[]; listRef: RefObject<HTMLDivElement | null> }) {
  const railRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(0);
  const [inView, setInView] = useState(-1);
  const [hover, setHover] = useState<number | null>(null);
  const [scrub, setScrub] = useState(false);

  const shown = turns.length >= 2;
  useLayoutEffect(() => {
    const el = railRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setHeight(el.clientHeight));
    ro.observe(el);
    setHeight(el.clientHeight);
    return () => ro.disconnect();
  }, [shown]);

  // The question in view: the last one whose row starts above the upper
  // third of the viewport.
  const turnsKey = turns.map((t) => t.entry).join(",");
  useEffect(() => {
    const list = listRef.current;
    if (!list) return;
    let frame = 0;
    const measure = () => {
      frame = 0;
      const top = list.getBoundingClientRect().top + list.clientHeight / 3;
      let found = 0;
      turns.forEach((t, i) => {
        const row = list.querySelector<HTMLElement>(`[data-turn="${t.entry}"]`);
        if (row && row.getBoundingClientRect().top <= top) found = i;
      });
      setInView(found);
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(measure); };
    measure();
    list.addEventListener("scroll", onScroll, { passive: true });
    return () => { list.removeEventListener("scroll", onScroll); if (frame) cancelAnimationFrame(frame); };
  }, [listRef, turnsKey]); // eslint-disable-line react-hooks/exhaustive-deps

  const n = turns.length;
  // Tick pitch shrinks with the count so the rail always fits; capped so a
  // short conversation does not spread its ticks over the whole height.
  const pitch = n > 0 ? Math.max(3, Math.min(14, (height * 0.82) / n)) : 14;
  const span = pitch * (n - 1);
  const top0 = (height - span) / 2;
  const yOf = (i: number) => top0 + i * pitch;
  const indexAt = useCallback((clientY: number) => {
    const el = railRef.current;
    if (!el || n === 0) return null;
    const y = clientY - el.getBoundingClientRect().top;
    return Math.max(0, Math.min(n - 1, Math.round((y - top0) / pitch)));
  }, [n, top0, pitch]);

  const jump = (i: number) => {
    const list = listRef.current;
    const t = turns[i];
    if (!list || !t) return;
    const row = list.querySelector<HTMLElement>(`[data-turn="${t.entry}"]`);
    if (!row) return;
    const y = row.getBoundingClientRect().top - list.getBoundingClientRect().top + list.scrollTop - 8;
    const smooth = !matchMedia("(prefers-reduced-motion: reduce)").matches;
    list.scrollTo({ top: y, behavior: smooth ? "smooth" : "auto" });
    row.classList.remove("turn-flash");
    void row.offsetWidth; // restart the flash when the same row is hit twice
    row.classList.add("turn-flash");
  };

  if (n < 2) return null;
  const preview = hover !== null ? turns[hover] : null;
  const previewTop = hover !== null ? Math.max(4, Math.min(height - 4, yOf(hover))) : 0;
  return (
    <div
      ref={railRef}
      className="turn-rail"
      data-scrub={scrub || undefined}
      role="navigation"
      aria-label={tl("Questions in this conversation")}
      onPointerMove={(e) => {
        if (e.pointerType === "touch" && !scrub) return;
        setHover(indexAt(e.clientY));
      }}
      onPointerLeave={(e) => { if (e.pointerType !== "touch") setHover(null); }}
      onPointerDown={(e) => {
        if (e.pointerType !== "touch") return;
        e.currentTarget.setPointerCapture(e.pointerId);
        setScrub(true);
        setHover(indexAt(e.clientY));
      }}
      onPointerUp={(e) => {
        const i = indexAt(e.clientY);
        if (e.pointerType === "touch") {
          setScrub(false);
          setHover(null);
        }
        if (i !== null) jump(i);
      }}
      onPointerCancel={() => { setScrub(false); setHover(null); }}
    >
      {turns.map((t, i) => {
        // Bell-shaped swell around the pointer, like a dock magnifier.
        const d = hover === null ? 9 : Math.abs(i - hover);
        const swell = Math.exp(-(d * d) / 3);
        return (
          <span
            key={t.entry}
            className="turn-tick"
            data-state={t.state}
            data-current={i === inView || undefined}
            style={{ top: yOf(i), width: 6 + (i === inView ? 4 : 0) + swell * 8 }}
          />
        );
      })}
      {preview && (
        <div className="turn-preview" style={{ top: previewTop }} aria-hidden="true">
          <div className="turn-preview-meta">
            <span>{hover! + 1} / {n}</span>
            {stateLabel[preview.state] && <span data-state={preview.state}>{stateLabel[preview.state]}</span>}
          </div>
          <p className="turn-preview-q">{plainExcerpt(preview.question, 90)}</p>
          {preview.reply && <p className="turn-preview-a">{plainExcerpt(preview.reply)}</p>}
        </div>
      )}
    </div>
  );
}
