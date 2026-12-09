import React, { createContext, useContext, useEffect, useLayoutEffect, useState, useSyncExternalStore } from "react";

import { tl } from "../i18n";
// Shared UI primitives styled after shadcn/ui design tokens
// (zinc neutrals + indigo accent, rounded-xl, subtle borders/shadows).

export function Button({
  variant = "default",
  className = "",
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "default" | "ghost" | "outline" | "destructive";
}) {
  const styles: Record<string, string> = {
    default:
      "bg-indigo-600 text-white hover:bg-indigo-500 shadow-sm shadow-indigo-950/20",
    ghost: "hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60",
    outline:
      "border border-zinc-200/80 dark:border-zinc-700/80 hover:bg-zinc-100 dark:hover:bg-zinc-800/60",
    destructive: "bg-red-900/90 text-white hover:bg-red-800",
  };
  return (
    <button
      className={`inline-flex items-center justify-center gap-2 rounded-xl px-4 py-2 text-sm font-medium transition-colors disabled:opacity-50 disabled:pointer-events-none ${styles[variant]} ${className}`}
      {...props}
    />
  );
}

export function Input({ className = "", ...props }: React.InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={`w-full rounded-xl border border-zinc-200/80 dark:border-zinc-700/80 bg-white dark:bg-zinc-900 px-3 py-2 text-sm pointer-coarse:text-base placeholder:text-zinc-400 focus:outline-none focus:ring-2 focus:ring-indigo-500/50 ${className}`}
      {...props}
    />
  );
}

export function Textarea({ className = "", ...props }: React.TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: React.Ref<HTMLTextAreaElement> }) {
  return (
    <textarea
      className={`w-full rounded-xl border border-zinc-200/80 dark:border-zinc-700/80 bg-white dark:bg-zinc-900 px-3 py-2 text-sm pointer-coarse:text-base placeholder:text-zinc-400 focus:outline-none focus:ring-2 focus:ring-indigo-500/50 resize-none ${className}`}
      {...props}
    />
  );
}

export function Select({ className = "", ...props }: React.SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={`w-full rounded-xl border border-zinc-200/80 dark:border-zinc-700/80 bg-white dark:bg-zinc-900 px-3 py-2 text-sm pointer-coarse:text-base focus:outline-none focus:ring-2 focus:ring-indigo-500/50 ${className}`}
      {...props}
    />
  );
}

export function Card({ className = "", ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={`rounded-2xl border border-zinc-200/80 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-sm shadow-zinc-900/5 ${className}`}
      {...props}
    />
  );
}

// Segmented tab strip shared by the Setup and Agents pages. Block-level with
// fit width so consecutive strips stack instead of flowing onto one line.
// Below sm the unselected tabs collapse to icons (label kept as tooltip and
// accessible name) so five tabs fit a phone width without overlapping.
export function SegmentedTabs<T extends string>({
  label, tabs, value, onChange, strong = false, className = "",
}: {
  label: string;
  tabs: { id: T; label: string; icon: React.ComponentType<{ size?: number; className?: string }> }[];
  value: T;
  onChange: (id: T) => void;
  strong?: boolean;
  className?: string;
}) {
  return (
    <div role="tablist" aria-label={label}
      className={`flex w-full gap-1 overflow-x-auto rounded-xl bg-zinc-200/60 p-1 [scrollbar-width:none] dark:bg-zinc-800/60 sm:w-fit ${className}`}>
      {tabs.map(({ id, label: text, icon: Icon }) => {
        const on = value === id;
        return (
          <button key={id} type="button" role="tab" aria-selected={on} aria-label={text} title={text} onClick={() => onChange(id)}
            className={`inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-3 py-2 text-sm transition-colors sm:py-1.5 ${
              strong ? "font-semibold sm:px-4" : "font-medium"} ${
              on ? "flex-1 bg-white text-zinc-900 shadow-sm dark:bg-zinc-900 dark:text-white sm:flex-none"
                : "shrink-0 text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"}`}>
            <Icon size={15} className="shrink-0" />
            <span className={on ? "" : "hidden sm:inline"}>{text}</span>
          </button>
        );
      })}
    </div>
  );
}

export function Badge({
  tone = "neutral",
  children,
}: {
  tone?: "neutral" | "ok" | "warn" | "err";
  children: React.ReactNode;
}) {
  const tones: Record<string, string> = {
    neutral: "bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300",
    ok: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
    warn: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
    err: "bg-red-500/10 text-red-600 dark:text-red-400",
  };
  return (
    <span className={`inline-flex items-center rounded-lg px-2 py-0.5 text-xs font-medium ${tones[tone]}`}>
      {children}
    </span>
  );
}

export type ConfirmRequest = {
  title: string;
  body?: React.ReactNode;
  confirmLabel?: string;
  danger?: boolean;
  onConfirm: () => void;
};

// Styled confirmation dialog (UI spec S21: native confirm is banned).
// Callers hold one ConfirmRequest | null in state and render this when set.
export function ConfirmDialog({
  request,
  onCancel,
}: {
  request: ConfirmRequest | null;
  onCancel: () => void;
}) {
  if (!request) return null;
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-zinc-950/40 p-4" onClick={onCancel}>
      <div
        className="w-full max-w-sm rounded-2xl border border-zinc-200/80 bg-white p-4 shadow-xl shadow-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
        role="alertdialog"
        aria-modal="true"
        aria-label={request.title}
      >
        <h3 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{request.title}</h3>
        {request.body && (
          <div className="mt-1.5 text-sm text-zinc-600 dark:text-zinc-400">{request.body}</div>
        )}
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" onClick={onCancel}>{tl("取消")}</Button>
          <Button
            variant={request.danger ? "destructive" : "default"}
            onClick={() => { request.onConfirm(); onCancel(); }}
          >
            {request.confirmLabel ?? tl("确认")}
          </Button>
        </div>
      </div>
    </div>
  );
}

// Styled text-input dialog (UI spec S21: native prompt is banned).
export function PromptDialog({
  request,
  onCancel,
}: {
  request: (PromptRequest & { onConfirm: (value: string) => void }) | null;
  onCancel: () => void;
}) {
  const [value, setValue] = React.useState("");
  React.useEffect(() => {
    setValue(request?.initial ?? "");
  }, [request]);
  if (!request) return null;
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-zinc-950/40 p-4" onClick={onCancel}>
      <div
        className="w-full max-w-sm rounded-2xl border border-zinc-200/80 bg-white p-4 shadow-xl shadow-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-modal="true"
        aria-label={request.title}
      >
        <h3 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{request.title}</h3>
        <Input
          className="mt-2"
          value={value}
          autoFocus
          onChange={(e) => setValue(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && value.trim()) { request.onConfirm(value.trim()); onCancel(); }
          }}
        />
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" onClick={onCancel}>{tl("取消")}</Button>
          <Button
            disabled={!value.trim()}
            onClick={() => { request.onConfirm(value.trim()); onCancel(); }}
          >
            {request.confirmLabel ?? tl("确认")}
          </Button>
        </div>
      </div>
    </div>
  );
}

export type PromptRequest = {
  title: string;
  initial?: string;
  confirmLabel?: string;
};

export type ThemeMode = "system" | "light" | "dark";

function themeMode(value?: string | null): ThemeMode {
  return value === "light" || value === "dark" ? value : "system";
}

// The top-bar button cycles light → dark → system → light on each click.
const THEME_CYCLE: ThemeMode[] = ["light", "dark", "system"];
export const nextThemeMode = (mode: ThemeMode): ThemeMode => THEME_CYCLE[(THEME_CYCLE.indexOf(mode) + 1) % THEME_CYCLE.length];
export const THEME_LABELS: Record<ThemeMode, string> = { get system() { return tl("跟随系统"); }, get light() { return tl("浅色"); }, get dark() { return tl("深色"); } };

const colorScheme = window.matchMedia("(prefers-color-scheme: dark)");
function subscribeToScheme(notify: () => void) {
  colorScheme.addEventListener("change", notify);
  return () => colorScheme.removeEventListener("change", notify);
}
const ThemeCtx = createContext<{ dark: boolean; mode: ThemeMode; setMode: (mode: ThemeMode) => void }>({
  dark: false, mode: "system", setMode: () => {},
});

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const [mode, selectMode] = useState(() => themeMode(document.documentElement.dataset.theme));
  const systemDark = useSyncExternalStore(subscribeToScheme, () => colorScheme.matches);
  const dark = mode === "dark" || (mode === "system" && systemDark);
  useLayoutEffect(() => {
    document.documentElement.dataset.theme = mode;
    document.documentElement.classList.toggle("dark", dark);
  }, [dark, mode]);
  useEffect(() => {
    const sync = (event: StorageEvent) => {
      if (event.key === "fc-theme" || event.key === null) selectMode(themeMode(event.newValue));
    };
    window.addEventListener("storage", sync);
    return () => window.removeEventListener("storage", sync);
  }, []);
  function setMode(next: ThemeMode) {
    selectMode(next);
    try { localStorage.setItem("fc-theme", next); } catch { /* Keep the in-tab preference. */ }
  }
  return <ThemeCtx.Provider value={{ dark, mode, setMode }}>{children}</ThemeCtx.Provider>;
}

export const useTheme = () => useContext(ThemeCtx);
