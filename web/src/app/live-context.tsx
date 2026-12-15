import { useEffect, useState, type ReactNode } from "react";
import { LiveStore } from "../lib/live";
import { LiveContext } from "./contexts";

/** Provides the live fleet store. Pass `store` to supply a started store
 * (tests); otherwise one is created and started here. */
export function LiveProvider({ children, store }: { children: ReactNode; store?: LiveStore }) {
  const [live] = useState(() => store ?? new LiveStore());
  const owned = store === undefined;

  useEffect(() => {
    if (owned) void live.start();
    const t = setInterval(() => live.tick(), 1000);
    return () => {
      clearInterval(t);
      if (owned) live.stop();
    };
  }, [live, owned]);

  return <LiveContext.Provider value={live}>{children}</LiveContext.Provider>;
}
