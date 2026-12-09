import type { LucideIcon } from "lucide-react";
import { Button } from "./ui";

import { tl } from "../i18n";
// Shared page-level state primitives (DESIGN.md tokens: zinc neutrals +
// indigo accent, rounded-xl, dark mode variants mandatory).

// Centered placeholder for a page or panel with nothing to show yet.
export function EmptyState({
  icon: Icon,
  title,
  hint,
  action,
}: {
  icon: LucideIcon;
  title: string;
  hint?: string;
  action?: { label: string; onClick: () => void };
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-zinc-200/80 dark:border-zinc-700/80 bg-zinc-50/50 dark:bg-zinc-900/50 px-6 py-12 text-center">
      <Icon size={28} className="text-zinc-400 dark:text-zinc-500" />
      <div className="text-sm font-medium text-zinc-700 dark:text-zinc-300">{title}</div>
      {hint && <div className="max-w-sm text-xs text-zinc-500 dark:text-zinc-400">{hint}</div>}
      {action && (
        <Button className="mt-2" onClick={action.onClick}>{action.label}</Button>
      )}
    </div>
  );
}

// Inline error banner with optional retry; callers own the retry logic.
export function ErrorState({
  title,
  detail,
  retry,
}: {
  title: string;
  detail: string;
  retry?: () => void;
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-red-500/20 bg-red-500/5 px-6 py-8 text-center">
      <div className="text-sm font-medium text-red-600 dark:text-red-400">{title}</div>
      {detail && <div className="max-w-md break-all text-xs text-zinc-500 dark:text-zinc-400">{detail}</div>}
      {retry && (
        <Button variant="outline" className="mt-2" onClick={retry}>{tl("重试")}</Button>
      )}
    </div>
  );
}

// Small pulsing accent badge for background work in flight (installing,
// streaming, polling). Pair with a label in the page header.
export function PendingBadge({ label }: { label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-500/10 px-2 py-0.5 text-xs font-medium text-indigo-600 dark:text-indigo-400">
      <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-indigo-500" />
      {label}
    </span>
  );
}
