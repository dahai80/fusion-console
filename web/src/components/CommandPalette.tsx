import { useEffect, useMemo, useRef, useState } from "react";
import { PALETTE_GROUPS, scoreItem, type PaletteItem } from "../lib/palette";
import { tl } from "../i18n";

// CommandPalette is the Cmd+K overlay: a hand-rolled combobox (input +
// grouped results, no listbox dependency). Focus stays trapped in the input
// — results are pointer-clickable but not tabbable; arrows / Enter / Escape
// are the keyboard contract, and Tab is swallowed so focus cannot leak out.
export default function CommandPalette({ open, onClose, items }: { open: boolean; onClose: () => void; items: PaletteItem[] }) {
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  // Groups render in fixed header order; within a group the fuzzy score
  // sorts (stable sort keeps builder order on ties, e.g. the empty query).
  const groups = useMemo(() => {
    const scored = items
      .map((item) => ({ item, score: scoreItem(query, item) }))
      .filter((s) => s.score > 0)
      .sort((a, b) => b.score - a.score);
    return PALETTE_GROUPS
      .map((name) => ({ name, items: scored.filter((s) => s.item.group === name).map((s) => s.item) }))
      .filter((g) => g.items.length > 0);
  }, [items, query]);
  const rows = useMemo(() => groups.flatMap((g) => g.items), [groups]);

  useEffect(() => {
    if (!open) return;
    console.debug("palette open");
    setQuery("");
    setSelected(0);
    inputRef.current?.focus();
  }, [open]);

  useEffect(() => { setSelected(0); }, [query]);
  // The 4s convs poll can swap rows mid-search; clamp so `selected` never
  // points past the list (Enter would silently no-op).
  useEffect(() => {
    setSelected((s) => Math.min(s, Math.max(0, rows.length - 1)));
  }, [rows.length]);

  // Keep the arrow-key selection visible without jumping the scroll on hover.
  useEffect(() => {
    listRef.current?.querySelector('[data-selected="true"]')?.scrollIntoView({ block: "nearest" });
  }, [selected, rows.length]);

  if (!open) return null;

  const runItem = (item: PaletteItem) => {
    console.debug("palette run:", item.id);
    onClose();
    item.run();
  };
  const close = (why: string) => {
    console.debug("palette close:", why);
    onClose();
  };
  const onKeyDown = (e: React.KeyboardEvent) => {
    // Cmd/Ctrl+K closes from inside the input: the global useHotkeys map is
    // disabled while the palette is open (and skips editable targets), so
    // this is the only path that keeps mod+k a true toggle everywhere.
    if (e.key === "k" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); close("mod+k"); return; }
    if (e.key === "Escape") { e.preventDefault(); close("escape"); return; }
    if (e.key === "Tab") { e.preventDefault(); return; }
    if (e.key === "ArrowDown") { e.preventDefault(); setSelected((s) => Math.min(s + 1, rows.length - 1)); return; }
    if (e.key === "ArrowUp") { e.preventDefault(); setSelected((s) => Math.max(s - 1, 0)); return; }
    if (e.key === "Enter") {
      e.preventDefault();
      const item = rows[selected];
      if (item) runItem(item);
    }
  };

  return (
    <div className="fixed inset-0 z-50 bg-black/40" onClick={() => close("backdrop")}>
      <div
        className="mx-auto mt-[12vh] w-[min(36rem,calc(100vw-2rem))] overflow-hidden rounded-2xl border border-zinc-200/80 bg-white shadow-md shadow-zinc-900/5 dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
      >
        <input
          ref={inputRef}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={onKeyDown}
          placeholder={tl("Search pages, sessions, actions…")}
          aria-label={tl("Command palette")}
          className="w-full border-b border-zinc-200/80 bg-transparent px-4 py-3 text-sm outline-none placeholder:text-zinc-400 dark:border-zinc-800"
        />
        <div ref={listRef} className="max-h-[60vh] overflow-y-auto p-2">
          {rows.length === 0 && (
            <p className="px-3 py-6 text-center text-sm text-zinc-400">{tl("No matches")}</p>
          )}
          {groups.map((g) => (
            <div key={g.name} className="mb-1 last:mb-0">
              <p className="px-3 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wider text-zinc-400">{g.name}</p>
              {g.items.map((item) => {
                const on = rows.indexOf(item) === selected;
                return (
                  <button
                    key={item.id}
                    type="button"
                    tabIndex={-1}
                    data-selected={on}
                    onClick={() => runItem(item)}
                    className={`flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-sm ${
                      on
                        ? "bg-indigo-500/10 text-indigo-600 dark:text-indigo-400"
                        : "text-zinc-700 hover:bg-zinc-200/60 dark:text-zinc-300 dark:hover:bg-zinc-800/60"
                    }`}
                  >
                    <span className="min-w-0 flex-1 truncate">{item.label}</span>
                    {item.hint && <span className="ml-auto shrink-0 text-xs text-zinc-400">{item.hint}</span>}
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
