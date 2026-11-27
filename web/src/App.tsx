import { useCallback, useMemo, useState } from "react";
import { Navigate, Route, Routes } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { APIClient } from "./lib/api";
import { clearToken, loadToken, saveToken } from "./lib/token";
import ChatPage from "./pages/ChatPage";
import ConnectPage from "./pages/ConnectPage";
import LogsPage from "./pages/LogsPage";
import SettingsPage from "./pages/SettingsPage";
import TaskDetailPage from "./pages/TaskDetailPage";
import TasksPage from "./pages/TasksPage";
import TrashPage from "./pages/TrashPage";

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

  const handleTokenChanged = useCallback((value: string) => {
    // Rotation happens inside an authenticated page; keep cached data and
    // in-progress form state, only swap the credential.
    saveToken(value);
    setToken(value);
  }, []);

  const client = useMemo(() => new APIClient(token, handleLogout), [token, handleLogout]);

  if (!token) {
    return <ConnectPage onConnected={handleConnected} />;
  }

  return (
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
  );
}
