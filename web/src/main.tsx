import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import "./style.css";
import { ThemeProvider, Toaster, TooltipProvider, Skeleton } from "./ui";
import { api, type AuthState } from "./lib/api";
import { Login } from "./components/Login";
import { AppShell } from "./components/AppShell";
import { ProvidersPage } from "./features/providers/ProvidersPage";
import { PlaygroundPage } from "./features/playground/PlaygroundPage";
import { KeysPage } from "./features/keys/KeysPage";

function App() {
  const [auth, setAuth] = useState<AuthState | null>(null);

  useEffect(() => {
    void api
      .authMe()
      .then(setAuth)
      .catch(() => setAuth({ authenticated: false, needs_setup: false }));
  }, []);

  if (!auth) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas">
        <div className="w-64 space-y-3">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-4 w-2/3" />
        </div>
      </div>
    );
  }

  if (!auth.authenticated) {
    return (
      <Login
        needsSetup={auth.needs_setup}
        onAuthenticated={(username) =>
          setAuth({ authenticated: true, needs_setup: false, username })
        }
      />
    );
  }

  return (
    <BrowserRouter basename="/admin">
      <AppShell
        username={auth.username || "admin"}
        onLogout={async () => {
          await api.authLogout().catch(() => {});
          setAuth({ authenticated: false, needs_setup: false });
        }}
      >
        <Routes>
          <Route path="/providers" element={<ProvidersPage />} />
          <Route path="/playground" element={<PlaygroundPage />} />
          <Route path="/keys" element={<KeysPage />} />
          <Route path="*" element={<Navigate to="/providers" replace />} />
        </Routes>
      </AppShell>
    </BrowserRouter>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ThemeProvider>
      <TooltipProvider>
        <App />
        <Toaster />
      </TooltipProvider>
    </ThemeProvider>
  </StrictMode>,
);
