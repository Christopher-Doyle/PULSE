import { useCallback, useEffect, useState, type ReactNode } from "react";
import { api, setCsrfToken } from "../lib/api";
import type { SessionState } from "../lib/types";
import { SessionContext } from "./contexts";

function message(e: unknown): string {
  return e instanceof Error ? e.message : "The server could not be reached.";
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setState] = useState<SessionState | null>(null);
  const [error, setError] = useState<string | null>(null);

  const setSession = useCallback((s: SessionState) => {
    setCsrfToken(s.csrf_token);
    setState(s);
    setError(null);
  }, []);

  const refresh = useCallback(
    () => api.session().then(setSession, (e: unknown) => setError(message(e))),
    [setSession],
  );

  const logout = useCallback(async () => {
    await api.logout();
    setCsrfToken(undefined);
    await refresh();
  }, [refresh]);

  useEffect(() => {
    let cancelled = false;
    api.session().then(
      (s) => {
        if (!cancelled) setSession(s);
      },
      (e: unknown) => {
        if (!cancelled) setError(message(e));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [setSession]);

  return (
    <SessionContext.Provider value={{ session, error, setSession, refresh, logout }}>
      {children}
    </SessionContext.Provider>
  );
}
