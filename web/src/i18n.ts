import { useSyncExternalStore } from "react";
import { EN } from "./locales/en";
import { ZH } from "./locales/zh";

// UI language. Source strings stay inline in the components (mostly Chinese,
// some English); t() maps them to the active language through the two
// dictionaries below, so the Chinese UI is exactly the source text and a
// missing entry degrades to the source instead of a blank.
export type Lang = "zh" | "en";
export type LangPref = "system" | Lang;

const STORAGE_KEY = "fc-lang";
const CJK = /[㐀-鿿]/;

function readPref(): LangPref {
  // Node's optional localStorage getter warns unless a file is configured.
  if (typeof window === "undefined" || typeof globalThis.localStorage === "undefined") return "system";
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === "zh" || v === "en") return v;
  } catch { /* storage blocked: follow the system */ }
  return "system";
}

// systemLang follows the browser's first preferred language: any Chinese
// locale shows Simplified Chinese, everything else falls back to English.
export function systemLang(): Lang {
  // Outside a browser (unit tests under node/bun) keep the source language.
  if (typeof window === "undefined" || typeof navigator === "undefined") return "zh";
  const first = navigator.languages?.[0] || navigator.language || "";
  return first.toLowerCase().startsWith("zh") ? "zh" : "en";
}

let pref: LangPref = readPref();
let lang: Lang = pref === "system" ? systemLang() : pref;
const listeners = new Set<() => void>();

function apply() {
  const next = pref === "system" ? systemLang() : pref;
  const changed = next !== lang;
  lang = next;
  if (typeof document !== "undefined") document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
  return changed;
}

function emit() {
  for (const l of listeners) l();
}

if (typeof window !== "undefined") {
  apply();
  window.addEventListener("languagechange", () => { if (pref === "system" && apply()) emit(); });
  // Another tab changed the preference: follow it here too.
  window.addEventListener("storage", (e) => {
    if (e.key !== STORAGE_KEY) return;
    pref = readPref();
    apply();
    emit();
  });
}

export const getLang = (): Lang => lang;
export const getLangPref = (): LangPref => pref;

export function setLangPref(next: LangPref) {
  pref = next;
  try {
    if (next === "system") localStorage.removeItem(STORAGE_KEY);
    else localStorage.setItem(STORAGE_KEY, next);
  } catch { /* keep the in-tab choice */ }
  apply();
  emit();
}

function subscribe(cb: () => void) {
  listeners.add(cb);
  return () => { listeners.delete(cb); };
}

// useLang re-renders the caller when the language changes. App calls it at
// the root, so the whole tree re-renders; components that cache translated
// text in useMemo add the returned lang to their deps.
export function useLang(): Lang {
  return useSyncExternalStore(subscribe, getLang, getLang);
}

export function useLangPref(): LangPref {
  return useSyncExternalStore(subscribe, getLangPref, getLangPref);
}

// t translates a source string and fills {0}, {1}… with the extra args.
export function tl(source: string, ...args: (string | number | null | undefined)[]): string {
  let out = source;
  if (CJK.test(source)) {
    if (lang === "en") out = EN[source] ?? source;
  } else if (lang === "zh") {
    out = ZH[source] ?? source;
  }
  if (args.length) out = out.replace(/\{(\d+)\}/g, (m, i) => (Number(i) < args.length ? String(args[Number(i)] ?? "") : m));
  return out;
}

// tMsg translates a message that came from the server or a daemon: exact
// dictionary hits first, then the known dynamic patterns.
export function tMsg(msg: string): string {
  if (!msg || lang !== "en" || !CJK.test(msg)) return msg;
  const exact = EN[msg];
  if (exact) return exact;
  for (const [re, fn] of EN_PATTERNS) {
    const m = msg.match(re);
    if (m) return fn(m);
  }
  // "前缀：details" — translate the known prefix, keep the details.
  const cut = msg.indexOf("：");
  if (cut > 0) {
    const head = EN[msg.slice(0, cut + 1)];
    if (head) return head + tMsg(msg.slice(cut + 1));
  }
  return msg;
}

const EN_PATTERNS: [RegExp, (m: RegExpMatchArray) => string][] = [
  [/^(\d+) 端口当前由 (.+)（PID (\d+)）占用$/, (m) => `Port ${m[1]} is in use by ${m[2]} (PID ${m[3]})`],
];

// English token counts use the compact K/M/B notation instead of 万 / 亿.
const compactEn = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 2 });
export const compactNumberEn = (n: number) => compactEn.format(n);

const MONTHS_EN = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
// monthLabel(12) → "12月" / "Dec".
export const monthLabel = (month: number) => (lang === "en" ? MONTHS_EN[month - 1] ?? String(month) : `${month}月`);
