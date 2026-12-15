import { lazy, Suspense } from "react";
import { BrowserRouter, Route, Routes } from "react-router";
import { AppShell } from "./app/AppShell";
import { LiveProvider } from "./app/live-context";
import { useSession } from "./app/contexts";
import { SessionProvider } from "./app/session";
import { NoSignal } from "./components/NoSignal";
import { AuthScreen } from "./pages/AuthScreen";
import { FleetPage } from "./pages/fleet/FleetPage";
import { NotFound } from "./pages/NotFound";

// Chart-heavy screens load on demand so the fleet view stays small.
const DevicePage = lazy(() =>
  import("./pages/device/DevicePage").then((m) => ({ default: m.DevicePage })),
);

function PageLoading() {
  return (
    <div className="page">
      <span className="label">Loading</span>
    </div>
  );
}

function Gate() {
  const { session, error, refresh } = useSession();
  if (!session) {
    return (
      <main className="splash">
        {error ? (
          <NoSignal
            word="NO SIGNAL"
            title="The PULSE server is not answering"
            action={
              <button type="button" className="btn" onClick={() => void refresh()}>
                Try again
              </button>
            }
          >
            <p>{error}</p>
            <p>Check that pulse-server is running, then try again.</p>
          </NoSignal>
        ) : (
          <span className="label">Connecting to the server</span>
        )}
      </main>
    );
  }
  if (session.state === "setup_required") return <AuthScreen mode="setup" />;
  if (session.state === "signed_out") return <AuthScreen mode="login" />;
  return (
    <BrowserRouter>
      <LiveProvider>
        <AppShell>
          <Suspense fallback={<PageLoading />}>
            <Routes>
              <Route path="/" element={<FleetPage />} />
              <Route path="/devices/:id" element={<DevicePage />} />
              <Route path="*" element={<NotFound />} />
            </Routes>
          </Suspense>
        </AppShell>
      </LiveProvider>
    </BrowserRouter>
  );
}

export function App() {
  return (
    <SessionProvider>
      <Gate />
    </SessionProvider>
  );
}
