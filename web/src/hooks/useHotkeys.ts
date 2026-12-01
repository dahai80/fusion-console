import { useEffect, useRef } from "react";

export type HotkeyMap = Record<string, (e: KeyboardEvent) => void>;

const SEQUENCE_TIMEOUT_MS = 1000;

const MODIFIER_KEYS = new Set(["shift", "alt", "meta", "control", "capslock"]);

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
}

// Global keyboard hotkeys. Map keys are single keys ("n"), space-separated
// sequences ("g w"), or "mod+<key>" combos ("mod+k"). Plain-key events from
// typing targets are skipped; mod chords fire anywhere. Sequence buffers
// expire after 1s.
export function useHotkeys(map: HotkeyMap, opts?: { enabled?: () => boolean }) {
  const mapRef = useRef(map);
  const enabledRef = useRef(opts?.enabled);
  mapRef.current = map;
  enabledRef.current = opts?.enabled;

  useEffect(() => {
    let buffer: string[] = [];
    let lastAt = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const resetBuffer = () => {
      buffer = [];
      if (timer) {
        clearTimeout(timer);
        timer = undefined;
      }
    };

    const handler = (e: KeyboardEvent) => {
      if (enabledRef.current && !enabledRef.current()) return;

      const key = e.key.toLowerCase();
      const entries = Object.entries(mapRef.current);

      // Modifier chords: only match explicit "mod+<key>" registrations.
      // Chords also fire from typing targets (Cmd+K must open the palette
      // while the chat composer is focused); plain-key sequences below
      // still skip editable targets.
      if (e.metaKey || e.ctrlKey) {
        for (const [combo, fn] of entries) {
          const parts = combo.split("+");
          if (parts[0] === "mod" && parts[parts.length - 1] === key) {
            console.debug("hotkey fired:", combo);
            e.preventDefault();
            fn(e);
          }
        }
        return;
      }
      if (isEditableTarget(e.target)) return;
      if (MODIFIER_KEYS.has(key)) return;

      // Stale buffer from a paused-typing gap: start over.
      if (buffer.length > 0 && Date.now() - lastAt > SEQUENCE_TIMEOUT_MS) {
        console.debug("hotkey sequence expired:", buffer.join(" "));
        resetBuffer();
      }

      buffer.push(key);
      lastAt = Date.now();
      const joined = buffer.join(" ");

      for (const [combo, fn] of entries) {
        if (combo === joined) {
          console.debug("hotkey fired:", combo);
          resetBuffer();
          fn(e);
          return;
        }
      }

      // Keep buffering only while some registered sequence starts with it.
      if (entries.some(([combo]) => combo.startsWith(joined))) {
        if (timer) clearTimeout(timer);
        timer = setTimeout(() => {
          console.debug("hotkey sequence timed out:", buffer.join(" "));
          resetBuffer();
        }, SEQUENCE_TIMEOUT_MS);
      } else {
        resetBuffer();
      }
    };

    window.addEventListener("keydown", handler);
    return () => {
      window.removeEventListener("keydown", handler);
      if (timer) clearTimeout(timer);
    };
  }, []);
}
