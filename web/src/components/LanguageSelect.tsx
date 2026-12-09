import { Languages } from "lucide-react";
import { setLangPref, tl, useLangPref, type LangPref } from "../i18n";

// Interface language: follow the system (browser) language, or pin one.
// Language names stay in their own script so either reader finds theirs.
export function LanguageSelect({ className = "" }: { className?: string }) {
  const pref = useLangPref();
  const label = tl("界面语言");
  return (
    <label className={`inline-flex shrink-0 items-center gap-1.5 rounded-xl bg-zinc-200/60 py-1 pl-2.5 pr-1 text-sm text-zinc-500 dark:bg-zinc-800/60 dark:text-zinc-400 ${className}`} title={label}>
      <Languages size={15} className="shrink-0" aria-hidden />
      <select
        aria-label={label}
        value={pref}
        onChange={(e) => setLangPref(e.target.value as LangPref)}
        className="cursor-pointer rounded-lg bg-transparent py-1 pl-1 pr-1 text-sm font-medium text-zinc-700 outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 dark:text-zinc-200"
      >
        <option value="system">{tl("跟随系统")}</option>
        <option value="zh">简体中文</option>
        <option value="en">English</option>
      </select>
    </label>
  );
}
