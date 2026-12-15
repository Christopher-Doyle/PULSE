// Context objects and the hooks that read them. Providers live in
// session.tsx and live-context.tsx.

import { createContext, useContext, useSyncExternalStore } from "react";
import type { LiveState, LiveStore } from "../lib/live";
import type { SessionState } from "../lib/types";

export interface SessionContextValue {
  session: SessionState | null;
  error: string | null;
  setSession: (s: SessionState) => void;
  refresh: () => Promise<void>;
  logout: () => Promise<void>;
}

export const SessionContext = createContext<SessionContextValue | null>(null);

export function useSession(): SessionContextValue {
  const ctx = useContext(SessionContext);
  if (!ctx) throw new Error("useSession outside SessionProvider");
  return ctx;
}

export const LiveContext = createContext<LiveStore | null>(null);

export function useLiveStore(): LiveStore {
  const s = useContext(LiveContext);
  if (!s) throw new Error("useLive outside LiveProvider");
  return s;
}

/** Subscribe to a slice of live state. Selectors must return stable values
 * (state fields or memoised derivations), not fresh objects. */
export function useLive<T>(select: (s: LiveState) => T): T {
  const store = useLiveStore();
  return useSyncExternalStore(store.subscribe, () => select(store.getState()));
}

/** Shared one-second clock so every age counter ticks together. */
const clock = {
  now: Date.now(),
  listeners: new Set<() => void>(),
  timer: undefined as ReturnType<typeof setInterval> | undefined,
};

function subscribeClock(fn: () => void): () => void {
  clock.listeners.add(fn);
  clock.timer ??= setInterval(() => {
    clock.now = Date.now();
    clock.listeners.forEach((l) => l());
  }, 1000);
  return () => {
    clock.listeners.delete(fn);
    if (clock.listeners.size === 0 && clock.timer !== undefined) {
      clearInterval(clock.timer);
      clock.timer = undefined;
    }
  };
}

export function useNow(): number {
  return useSyncExternalStore(subscribeClock, () => clock.now);
}
