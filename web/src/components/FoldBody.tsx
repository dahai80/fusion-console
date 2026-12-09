import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import { tl } from "../i18n";
import "./chat-fold.css";

// Long chat messages fold the way NONO's long replies do: past ~9 lines the
// body shows its opening with a fade, a chevron at the bottom right opens it,
// and an opened body keeps a second chevron at its top right to fold it
// again. A message still streaming never folds; one the reader watched
// finish stays open. Opened ids are remembered for this tab.
const FOLD_EM = 13.2;
const opened = new Set<string>();

export default function FoldBody({ id, live, children }: { id: string; live: boolean; children: ReactNode }) {
  const shell = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const [long, setLong] = useState(false);
  const [open, setOpen] = useState(() => opened.has(id));
  const wasLive = useRef(live);

  useEffect(() => { setOpen(opened.has(id)); }, [id]);
  useEffect(() => {
    if (wasLive.current && !live) { opened.add(id); setOpen(true); }
    wasLive.current = live;
  }, [live, id]);
  useLayoutEffect(() => {
    const el = body.current;
    if (!el) return;
    const limit = parseFloat(getComputedStyle(el).fontSize) * FOLD_EM + 6;
    const next = el.scrollHeight > limit;
    if (next !== long) setLong(next);
  });
  useEffect(() => {
    const el = body.current;
    if (!el) return;
    const ro = new ResizeObserver(() => {
      const limit = parseFloat(getComputedStyle(el).fontSize) * FOLD_EM + 6;
      setLong(el.scrollHeight > limit);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  function toggle(next: boolean) {
    if (next) opened.add(id); else opened.delete(id);
    setOpen(next);
    if (!next) requestAnimationFrame(() => shell.current?.scrollIntoView({ block: "nearest" }));
  }
  const foldable = long && !live;
  const clip = foldable && !open;
  return <div ref={shell} className="chat-fold" data-open={foldable && open ? "" : undefined}>
    <div ref={body} className={clip ? "chat-fold-body clip" : "chat-fold-body"}>{children}</div>
    {foldable && open && <button type="button" className="chat-fold-btn chat-fold-top" aria-expanded aria-label={tl("折叠")} title={tl("折叠")} onClick={() => toggle(false)}>
      <ChevronUp aria-hidden="true" />
    </button>}
    {foldable && <button type="button" className="chat-fold-btn" aria-expanded={open} aria-label={open ? tl("折叠") : tl("展开全文")} title={open ? tl("折叠") : tl("展开全文")} onClick={() => toggle(!open)}>
      {open ? <ChevronUp aria-hidden="true" /> : <ChevronDown aria-hidden="true" />}
    </button>}
  </div>;
}
