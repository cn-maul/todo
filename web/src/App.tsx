import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { Navigate, Route, Routes } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { APIClient } from "./lib/api";
import { clearToken, loadToken, saveToken, TOKEN_KEY } from "./lib/token";

// Route-level code splitting keeps the initial bundle small; the chat page in
// particular pulls in the SSE client and is rarely the first screen.
const ChatPage = lazy(() => import("./pages/ChatPage"));
const ConnectPage = lazy(() => import("./pages/ConnectPage"));
const LogsPage = lazy(() => import("./pages/LogsPage"));
const SettingsPage = lazy(() => import("./pages/SettingsPage"));
const TaskDetailPage = lazy(() => import("./pages/TaskDetailPage"));
const TasksPage = lazy(() => import("./pages/TasksPage"));
const TrashPage = lazy(() => import("./pages/TrashPage"));

function RouteFallback() {
  return <p className="py-16 text-center text-sm text-muted">加载中…</p>;
}

export default function App() {
  const [token, setToken] = useState<string>(() => loadToken());
  const queryClient = useQueryClient();

  const handleLogout = useCallback(() => {
    clearToken();
    try {
      for (let i = sessionStorage.length - 1; i >= 0; i -= 1) {
        const key = sessionStorage.key(i);
        if (key?.startsWith("todo.pending.")) sessionStorage.removeItem(key);
      }
    } catch {
      // Storage may be unavailable; clearing the in-memory state still works.
    }
    queryClient.clear();
    setToken("");
  }, [queryClient]);

  const handleConnected = useCallback(
    (value: string) => {
      saveToken(value);
      queryClient.clear();
      setToken(value);
    },
    [queryClient],
  );

  const handleTokenChanged = useCallback(
    (value: string) => {
      // Rotation happens inside an authenticated page; keep cached data and
      // in-progress form state, only swap the credential. Cancel in-flight
      // requests from the old client so their late 401s cannot log us out.
      void queryClient.cancelQueries();
      saveToken(value);
      setToken(value);
    },
    [queryClient],
  );

  const handleUnauthorized = useCallback(
    (usedToken: string) => {
      // A request created before rotation may still fail with the old token.
      // localStorage is the single source of truth and is updated before the
      // React state, so a late 401 from an old client cannot clear a new token.
      if (usedToken !== loadToken()) return;
      handleLogout();
    },
    [handleLogout],
  );

  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== TOKEN_KEY) return;
      const next = event.newValue ?? "";
      if (!next) queryClient.clear();
      setToken(next);
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, [queryClient]);

  const client = useMemo(
    () => new APIClient(token, handleUnauthorized),
    [token, handleUnauthorized],
  );

  if (!token) {
    return (
      <Suspense fallback={<RouteFallback />}>
        <ConnectPage onConnected={handleConnected} />
      </Suspense>
    );
  }

  return (
    <Suspense fallback={<RouteFallback />}>
      <Routes>
        <Route path="/" element={<Navigate to="/tasks" replace />} />
        <Route path="/tasks" element={<TasksPage client={client} onLogout={handleLogout} />} />
        <Route
          path="/tasks/:ref"
          element={<TaskDetailPage client={client} onLogout={handleLogout} />}
        />
        <Route path="/chat" element={<ChatPage client={client} onLogout={handleLogout} />} />
        <Route
          path="/settings"
          element={
            <SettingsPage
              client={client}
              onLogout={handleLogout}
              onTokenChanged={handleTokenChanged}
            />
          }
        />
        <Route
          path="/setup"
          element={
            <SettingsPage
              client={client}
              onLogout={handleLogout}
              onTokenChanged={handleTokenChanged}
              setup
            />
          }
        />
        <Route path="/logs" element={<LogsPage client={client} onLogout={handleLogout} />} />
        <Route path="/trash" element={<TrashPage client={client} onLogout={handleLogout} />} />
        <Route path="*" element={<Navigate to="/tasks" replace />} />
      </Routes>
    </Suspense>
  );
}
