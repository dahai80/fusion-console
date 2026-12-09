import { useEffect, useRef, useState } from "react";
import {
  Bot,
  ChevronDown,
  KeyRound,
  LayoutDashboard,
  Loader2,
  LogOut,
  Megaphone,
  MessageSquare,
  Monitor,
  Moon,
  Settings,
  Sparkles,
  Sun,
  Workflow,
} from "lucide-react";
import { api } from "../api";
import ConsoleUpdate from "../ConsoleUpdate";
import { Button, THEME_LABELS, nextThemeMode, useTheme } from "./ui";
import { progress as setupProgress, useSetupStatus } from "../setupStatus";
import type { Page } from "../App";

import { tl } from "../i18n";
function TopBar({
  user, page, setPage, onLogout, onWizard, onFeedback,
}: {
  user: string; page: Page; setPage: (p: Page) => void; onLogout: () => void; onWizard: () => void; onFeedback: () => void;
}) {
  const { mode, setMode } = useTheme();
  const nextMode = nextThemeMode(mode);
  const themeHint = tl("外观：{0}，点击切换为{1}", THEME_LABELS[mode], THEME_LABELS[nextMode]);
  // Phones have no hover tooltip: name the new mode briefly after each tap.
  const [themeToast, setThemeToast] = useState(false);
  useEffect(() => {
    if (!themeToast) return;
    const t = setTimeout(() => setThemeToast(false), 1200);
    return () => clearTimeout(t);
  }, [themeToast, mode]);
  const tab = (id: Page, label: string, Icon: typeof Bot) => (
    <button
      aria-label={label}
      onClick={() => setPage(id)}
      className={`inline-flex shrink-0 items-center gap-2 rounded-xl px-3 py-1.5 text-sm font-medium transition-colors ${
        page === id
          ? "bg-indigo-600 text-white shadow-sm"
          : "text-zinc-500 hover:bg-zinc-200/60 dark:text-zinc-400 dark:hover:bg-zinc-800/60"
      }`}
    >
      <Icon size={16} />
      {/* H5: icons only below sm — seven labeled tabs overflow a phone width */}
      <span className="hidden sm:inline">{label}</span>
    </button>
  );
  return (
    <header className="relative z-20 flex items-center justify-between border-b border-zinc-200/80 dark:border-zinc-800 bg-white/60 dark:bg-zinc-900/60 px-4 py-2 backdrop-blur">
      <div className="flex min-w-0 items-center gap-4">
        <span className="hidden shrink-0 font-semibold tracking-tight sm:inline">fusion-console</span>
        <nav className="flex gap-1 overflow-x-auto">
          {tab("work", "Work", MessageSquare)}
          {tab("pipeline", "Pipeline", Workflow)}
          {tab("dashboard", "Dashboard", LayoutDashboard)}
          {tab("agents", "Agents", Bot)}
          {tab("setup", "Setup", Settings)}
        </nav>
      </div>
      <div className="flex items-center gap-2 text-sm text-zinc-500">
        <ConsoleUpdate />
        <button type="button" onClick={() => { setMode(nextMode); setThemeToast(true); }} title={themeHint} aria-label={themeHint}
          className="relative inline-flex shrink-0 items-center rounded-xl p-2 hover:bg-zinc-200/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 dark:hover:bg-zinc-800/60">
          {mode === "system" ? <Monitor size={16} /> : mode === "dark" ? <Moon size={16} /> : <Sun size={16} />}
          {themeToast && (
            <span role="status" className="pointer-events-none absolute right-0 top-full mt-1.5 whitespace-nowrap rounded-lg bg-zinc-900 px-2 py-1 text-xs text-white shadow-lg dark:bg-zinc-100 dark:text-zinc-900">
              {THEME_LABELS[mode]}
            </span>
          )}
        </button>
        <UserMenu user={user} onLogout={onLogout} onWizard={onWizard} onFeedback={onFeedback} />
      </div>
    </header>
  );
}

// UserMenu is the top-right account dropdown: avatar trigger, live setup
// progress with a one-click way back into the onboarding wizard, the
// one-click gateway API key (for users who skipped the wizard), and logout.
function UserMenu({ user, onLogout, onWizard, onFeedback }: { user: string; onLogout: () => void; onWizard: () => void; onFeedback: () => void }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [rawKey, setRawKey] = useState("");
  const [copied, setCopied] = useState(false);
  const [err, setErr] = useState("");
  const { status, refresh } = useSetupStatus();
  const rootRef = useRef<HTMLDivElement>(null);
  const p = setupProgress(status);
  const setupDone = status.loaded && p.done === p.total;
  const initial = (user || "?").slice(0, 1).toUpperCase();

  useEffect(() => {
    if (!open) return;
    void refresh();
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open, refresh]);

  const provision = async () => {
    setBusy(true); setErr(""); setRawKey(""); setCopied(false);
    try {
      const r = await api.provisionGatewayKey();
      setRawKey(r.raw_key || "");
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(rawKey);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };

  return (
    <div ref={rootRef} className="relative">
      <button
        onClick={() => { setOpen(!open); if (!open) { setRawKey(""); setErr(""); } }}
        aria-label={tl("账户菜单 · {0}", user)}
        aria-expanded={open}
        className="flex items-center gap-1.5 rounded-xl py-1 pl-1 pr-1.5 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60"
      >
        <span className="relative flex size-7 items-center justify-center rounded-full bg-indigo-600 text-xs font-semibold text-white">
          {initial}
          {status.loaded && !setupDone && (
            <span className="absolute -right-0.5 -top-0.5 size-2.5 rounded-full border-2 border-white bg-amber-500 dark:border-zinc-900" />
          )}
        </span>
        <span className="hidden sm:inline">{user}</span>
        <ChevronDown size={14} />
      </button>
      {open && (
        <div className="absolute right-0 z-50 mt-1 w-[min(20rem,calc(100vw-2rem))] rounded-xl border border-zinc-200/80 bg-white p-3 shadow-md shadow-zinc-900/5 dark:border-zinc-800 dark:bg-zinc-900">
          <button
            onClick={() => { setOpen(false); onWizard(); }}
            className="w-full rounded-xl border border-indigo-200 bg-indigo-500/5 p-3 text-left transition-colors hover:bg-indigo-500/10 dark:border-indigo-500/30"
          >
            <span className="flex items-center gap-2 text-sm font-medium text-indigo-700 dark:text-indigo-300">
              <Sparkles size={14} /> {setupDone ? tl("新手引导") : tl("继续新手引导")}
              <span className="ml-auto text-xs font-normal text-zinc-500">{status.loaded ? `${p.done}/${p.total}` : "…"}</span>
            </span>
            <span className="mt-2 block h-1 overflow-hidden rounded-full bg-indigo-500/15">
              <span className="block h-full rounded-full bg-indigo-500 transition-[width] duration-500"
                style={{ width: `${(p.done / p.total) * 100}%` }} />
            </span>
            <span className="mt-1.5 block text-xs text-zinc-500">
              {!status.loaded ? tl("检查中…") : setupDone ? tl("网关、模型、测试调用都已就绪，可以重新检查或配置 Worker") : tl("网关 → 模型 → 试一次，几分钟就能开始对话")}
            </span>
          </button>
          <div className="mt-3 space-y-2 border-t border-zinc-100 pt-3 dark:border-zinc-800">
            {rawKey ? (
              <div className="space-y-2">
                <p className="text-xs font-medium text-amber-700 dark:text-amber-400">
                  {tl("这把 key 只显示这一次（console 已在系统钥匙串里存了一份）。")}
                </p>
                <div className="flex items-center gap-2">
                  <code className="min-w-0 flex-1 truncate rounded-lg bg-zinc-100 px-2 py-1.5 font-mono text-xs dark:bg-zinc-800">{rawKey}</code>
                  <Button variant="outline" onClick={copy} disabled={copied}>
                    {copied ? tl("已复制") : tl("复制")}
                  </Button>
                </div>
              </div>
            ) : (
              <button onClick={provision} disabled={busy}
                title={tl("给网关发一把新的 API key（存进系统钥匙串），给 Claude Code、Codex 等外部工具用")}
                className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-zinc-600 hover:bg-zinc-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800">
                {busy ? <Loader2 size={14} className="animate-spin" /> : <KeyRound size={14} />}
                {busy ? tl("创建中…") : tl("创建网关 API key")}
              </button>
            )}
            {err && <p className="text-xs text-red-500">{err}</p>}
            <button
              onClick={() => { setOpen(false); onFeedback(); }}
              className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              <Megaphone size={14} /> {tl("反馈 Feedback")}
            </button>
            <button
              onClick={onLogout}
              className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              <LogOut size={14} /> {tl("退出登录")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

export default TopBar;
