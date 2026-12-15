import { useEffect } from "react";

/** Screen chords: "g" then a key within a second. */
export const CHORDS: { key: string; path: string; label: string }[] = [
  { key: "f", path: "/", label: "Fleet" },
  { key: "a", path: "/alerts", label: "Alerts" },
  { key: "c", path: "/checks", label: "Service checks" },
  { key: "e", path: "/explorer", label: "Explorer" },
  { key: "s", path: "/settings", label: "Settings" },
];

const CHORD_WINDOW_MS = 1000;

function typing(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return target.isContentEditable || tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

interface Handlers {
  go: (path: string) => void;
  palette: () => void;
  help: () => void;
}

export function useShortcuts({ go, palette, help }: Handlers): void {
  useEffect(() => {
    let pendingG = 0;
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        palette();
        return;
      }
      if (e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
      if (e.key === "?") {
        e.preventDefault();
        help();
        return;
      }
      if (e.key === "g") {
        pendingG = e.timeStamp;
        return;
      }
      if (pendingG && e.timeStamp - pendingG < CHORD_WINDOW_MS) {
        const chord = CHORDS.find((c) => c.key === e.key);
        pendingG = 0;
        if (chord) {
          e.preventDefault();
          go(chord.path);
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [go, palette, help]);
}
