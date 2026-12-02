import type { Page } from "../App";

export type PaletteGroup = "Navigate" | "Actions" | "Runs" | "Gates";

export type PaletteItem = {
  id: string;
  group: PaletteGroup;
  label: string;
  hint?: string;
  keywords?: string;
  run: () => void;
};

export type PaletteContext = {
  navigate: (p: Page) => void;
  sessions: { id: string; title: string }[];
  openSession: (id: string) => void;
  runs: { id: string; label: string; active: boolean }[];
  openRun: (id: string) => void;
  gates: { id: string; label: string }[];
  openGate: (id: string) => void;
  actions: PaletteItem[];
};

// Header render order is fixed: Navigate, Actions, Runs, Gates.
export const PALETTE_GROUPS: PaletteGroup[] = ["Navigate", "Actions", "Runs", "Gates"];

// fuzzyScore ranks one query against one string: prefix > word-start >
// substring > subsequence; 0 means no match. Case-insensitive, empty query
// matches everything at the lowest rank so the palette lists all items.
export function fuzzyScore(query: string, text: string): number {
  const q = query.toLowerCase().trim();
  const t = text.toLowerCase();
  if (!q) return 1;
  if (t.startsWith(q)) return 100;
  const idx = t.indexOf(q);
  if (idx >= 0) {
    const wordStart = idx === 0 || /[\s/_\-:.]/.test(t[idx - 1] ?? "");
    return wordStart ? 80 : 60;
  }
  let at = 0;
  for (const ch of q) {
    const found = t.indexOf(ch, at);
    if (found < 0) return 0;
    at = found + 1;
  }
  return 40;
}

// scoreItem matches the label at full weight and keywords at 0.8 so a
// keywords-only hit ranks below the same hit on the label itself.
export function scoreItem(query: string, item: PaletteItem): number {
  const byLabel = fuzzyScore(query, item.label);
  const byKeywords = item.keywords ? fuzzyScore(query, item.keywords) * 0.8 : 0;
  return Math.max(byLabel, byKeywords);
}

// buildPaletteItems assembles the palette from live Shell state: the five
// pages plus sessions under Navigate, App-supplied actions under Actions,
// then dispatch runs and pipeline gates. Empty groups drop out at render.
export function buildPaletteItems(ctx: PaletteContext): PaletteItem[] {
  const pages: { page: Page; label: string; keywords: string }[] = [
    { page: "work", label: "Work", keywords: "chat conversations home" },
    { page: "agents", label: "Agents", keywords: "workers teams studio" },
    { page: "dashboard", label: "Dashboard", keywords: "usage charts cost tasks overview" },
    { page: "pipeline", label: "Pipeline", keywords: "gates delivery stages" },
    { page: "setup", label: "Setup", keywords: "settings gateway models knowledge configuration" },
  ];
  return [
    ...pages.map((p) => ({
      id: `nav.${p.page}`,
      group: "Navigate" as const,
      label: p.label,
      keywords: p.keywords,
      run: () => ctx.navigate(p.page),
    })),
    ...ctx.sessions.map((s) => ({
      id: `session.${s.id}`,
      group: "Navigate" as const,
      label: s.title,
      hint: "conversation",
      keywords: "session chat conversation open",
      run: () => ctx.openSession(s.id),
    })),
    ...ctx.actions,
    ...ctx.runs.map((r) => ({
      id: `run.${r.id}`,
      group: "Runs" as const,
      label: r.label,
      hint: r.active ? "running" : "finished",
      keywords: "run dispatch task",
      run: () => ctx.openRun(r.id),
    })),
    ...ctx.gates.map((g) => ({
      id: `gate.${g.id}`,
      group: "Gates" as const,
      label: g.label,
      keywords: "gate pipeline approval waiting",
      run: () => ctx.openGate(g.id),
    })),
  ];
}
