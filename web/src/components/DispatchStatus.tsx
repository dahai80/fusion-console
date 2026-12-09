import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Check, CircleAlert, Clock, CloudOff, ListChecks, Loader2, PanelRightClose } from "lucide-react";
import type { DispatchRun } from "../api";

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

type Tone = "running" | "queued" | "error" | "done" | "idle";

// DispatchFloat is the floating task-status pill shown over the message list
// whenever the dispatch rail is closed, on phones and desktops alike. Live
// work (running / queued) and failures turn it brand red with a labelled
// count so it reads at a glance; tapping it opens the rail.
export function DispatchFloat({ runs, stale, onOpen }: {
  runs: DispatchRun[] | null; stale: boolean; onOpen: () => void;
}) {
  const counts = { running: 0, queued: 0, issues: 0, done: 0 };
  for (const run of runs ?? []) {
    const group = run.status === "blocked" || run.status === "error" ? "issues" : run.status;
    counts[group]++;
  }
  let tone: Tone = "idle";
  let Icon = ListChecks;
  let label = "暂无任务";
  let extra = "";
  if (stale) { Icon = CloudOff; label = runs ? "等待刷新" : "暂时无法获取"; }
  else if (!runs) { Icon = Clock; label = "正在读取"; }
  else if (counts.running || counts.queued) {
    tone = counts.running ? "running" : "queued";
    Icon = counts.running ? Loader2 : Clock;
    label = counts.running ? `${counts.running} 运行中` : `${counts.queued} 排队`;
    const rest = [counts.running && counts.queued ? `${counts.queued} 排队` : "", counts.issues ? `${counts.issues} 异常` : ""].filter(Boolean);
    extra = rest.join(" · ");
  }
  else if (counts.issues) { tone = "error"; Icon = CircleAlert; label = `${counts.issues} 异常`; }
  else if (runs.length) { tone = "done"; Icon = Check; label = `全部完成 · ${counts.done}`; }
  const summary = runs?.length
    ? `${counts.running} 运行中，${counts.queued} 排队，${counts.issues} 异常，${counts.done} 已完成`
    : label;
  return <div className="dispatch-float" data-tone={tone}>
    <span id="dispatch-counts" role="status" aria-atomic="true" className="sr-only">{summary}</span>
    <button type="button" id="dispatch-toggle" aria-controls="dispatch-rail" aria-expanded={false}
      aria-label="展开任务状态" aria-describedby="dispatch-counts" title={`展开任务状态 · ${summary}`} onClick={onOpen}>
      <Icon aria-hidden="true" />
      <span key={label + extra} className="dispatch-float-label" aria-hidden="true">
        {label}{extra && <span className="dispatch-float-extra">· {extra}</span>}
      </span>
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
