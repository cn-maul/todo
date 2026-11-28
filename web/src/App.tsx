import { useCallback, useMemo, useState } from "react";
import { Navigate, Route, Routes } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { APIClient } from "./lib/api";
import { clearToken, loadToken, saveToken } from "./lib/token";
import ConnectPage from "./pages/ConnectPage";
import ChatPage from "./pages/ChatPage";
import SettingsPage from "./pages/SettingsPage";
import TasksPage from "./pages/TasksPage";
import PageShell from "./components/PageShell";

export default function App() {
  const [token, setToken] = useState<string>(() => loadToken());
  const queryClient = useQueryClient();

  const handleLogout = useCallback(() => {
    clearToken();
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

  const handleUnauthorized = useCallback(
    (usedToken: string) => {
      if (usedToken !== loadToken()) return;
      handleLogout();
    },
    [handleLogout],
  );

  const client = useMemo(
    () => new APIClient(token, handleUnauthorized),
    [token, handleUnauthorized],
  );

  if (!token) {
    return <ConnectPage onConnected={handleConnected} />;
  }

  return (
    <PageShell onLogout={handleLogout}>
      <Routes>
        <Route path="/" element={<Navigate to="/tasks" replace />} />
        <Route path="/tasks" element={<TasksPage client={client} />} />
        <Route path="/chat" element={<ChatPage client={client} />} />
        <Route path="/settings" element={<SettingsPage client={client} />} />
        <Route path="*" element={<Navigate to="/tasks" replace />} />
      </Routes>
    </PageShell>
  );
}
