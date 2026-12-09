import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { EN } from "./locales/en";
import { ZH } from "./locales/zh";

// localStorage stand-in so the preference round-trip can be checked under bun.
const store = new Map<string, string>();
(globalThis as { localStorage?: unknown }).localStorage = {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => void store.set(k, v),
  removeItem: (k: string) => void store.delete(k),
};
const { getLang, getLangPref, setLangPref, tl, tMsg } = await import("./i18n");

const CJK = /[㐀-鿿]/;
const placeholders = (s: string) => [...s.matchAll(/\{\d+\}/g)].map((m) => m[0]).sort().join();

function sources(dir: string, out: string[] = []): string[] {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) { if (e.name !== "locales") sources(p, out); }
    else if (/\.tsx?$/.test(e.name) && !/\.test\./.test(e.name)) out.push(p);
  }
  return out;
}

describe("dictionaries", () => {
  test("every Chinese tl() source string has an English entry", () => {
    const missing: string[] = [];
    for (const file of sources(import.meta.dir)) {
      for (const m of readFileSync(file, "utf8").matchAll(/\btl\(("(?:[^"\\]|\\.)*")/g)) {
        const key = JSON.parse(m[1]) as string;
        if (CJK.test(key) && !(key in EN)) missing.push(`${file.slice(import.meta.dir.length + 1)}: ${key}`);
      }
    }
    expect(missing).toEqual([]);
  });

  test("translations keep their {n} placeholders and leave no Chinese in English", () => {
    for (const [k, v] of Object.entries(EN)) {
      expect(placeholders(v)).toBe(placeholders(k));
      expect(CJK.test(v)).toBe(false);
    }
    for (const [k, v] of Object.entries(ZH)) expect(placeholders(v)).toBe(placeholders(k));
  });
});

describe("tl / preference", () => {
  test("outside a browser the source language is used", () => {
    expect(getLangPref()).toBe("system");
    expect(getLang()).toBe("zh");
    expect(tl("保存")).toBe("保存");
  });

  test("English choice translates both directions and persists", () => {
    setLangPref("en");
    expect(store.get("fc-lang")).toBe("en");
    expect(tl("保存")).toBe("Save");
    expect(tl("已添加 {0}", "w1")).toBe("Added w1");
    expect(tl("Models")).toBe("Models");
    expect(tl("一个没有词条的句子")).toBe("一个没有词条的句子");
  });

  test("Chinese choice translates English sources", () => {
    setLangPref("zh");
    expect(store.get("fc-lang")).toBe("zh");
    expect(tl("Models")).toBe("模型");
    expect(tl("保存")).toBe("保存");
  });

  test("server messages: exact, pattern and prefix", () => {
    setLangPref("en");
    expect(tMsg("无效的更新请求")).toBe("Invalid update request");
    expect(tMsg("11433 端口当前由 python3（PID 42）占用")).toBe("Port 11433 is in use by python3 (PID 42)");
    expect(tMsg("AI 派工失败：timeout")).toBe("AI dispatch failed: timeout");
    expect(tMsg("plain english")).toBe("plain english");
  });

  test("back to follow-system clears the stored choice", () => {
    setLangPref("system");
    expect(store.has("fc-lang")).toBe(false);
    expect(getLangPref()).toBe("system");
  });
});
