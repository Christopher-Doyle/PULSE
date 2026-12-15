import { lazy, Suspense } from "react";
import { BrowserRouter, Route, Routes, useLocation } from "react-router";
import { AppShell } from "./app/AppShell";
import { LiveProvider } from "./app/live-context";
import { useSession } from "./app/contexts";
import { SessionProvider } from "./app/session";
import { NoSignal } from "./components/NoSignal";
import { PageErrorBoundary } from "./components/PageErrorBoundary";
import { AuthScreen } from "./pages/AuthScreen";
import { FleetPage } from "./pages/fleet/FleetPage";
import { NotFound } from "./pages/NotFound";
import { SettingsPage } from "./pages/settings/SettingsPage";

// Chart-heavy screens load on demand so the fleet view stays small.
const DevicePage = lazy(() =>
  import("./pages/device/DevicePage").then((m) => ({ default: m.DevicePage })),
);
const AlertsPage = lazy(() =>
  import("./pages/alerts/AlertsPage").then((m) => ({ default: m.AlertsPage })),
);
const ChecksPage = lazy(() =>
  import("./pages/checks/ChecksPage").then((m) => ({ default: m.ChecksPage })),
);
const ExplorerPage = lazy(() =>
  import("./pages/explorer/ExplorerPage").then((m) => ({ default: m.ExplorerPage })),
);

function PageLoading() {
  return (
    <div className="page">
      <span className="label">Loading</span>
    </div>
  );
}

function Screens() {
  const { pathname } = useLocation();
  return (
    <PageErrorBoundary resetKey={pathname}>
      <Suspense fallback={<PageLoading />}>
        <Routes>
          <Route path="/" element={<FleetPage />} />
          <Route path="/devices/:id" element={<DevicePage />} />
          <Route path="/alerts" element={<AlertsPage />} />
          <Route path="/checks" element={<ChecksPage />} />
          <Route path="/explorer" element={<ExplorerPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="*" element={<NotFound />} />
        </Routes>
      </Suspense>
    </PageErrorBoundary>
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
          <Screens />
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
