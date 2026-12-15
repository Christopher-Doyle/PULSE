import { BrowserRouter, Route, Routes } from "react-router";
import { AppShell } from "./app/AppShell";
import { LiveProvider } from "./app/live-context";
import { useSession } from "./app/contexts";
import { SessionProvider } from "./app/session";
import { NoSignal } from "./components/NoSignal";
import { AuthScreen } from "./pages/AuthScreen";
import { DevicePage } from "./pages/device/DevicePage";
import { FleetPage } from "./pages/fleet/FleetPage";
import { NotFound } from "./pages/NotFound";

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
          <Routes>
            <Route path="/" element={<FleetPage />} />
            <Route path="/devices/:id" element={<DevicePage />} />
            <Route path="*" element={<NotFound />} />
          </Routes>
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
