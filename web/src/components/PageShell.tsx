import { useState, type ReactNode } from "react";
import { NavLink } from "react-router";
import { Button } from "@heroui/react";
import ChatPanel from "./ChatPanel";
import type { APIClient } from "../lib/api";

const navLink = ({ isActive }: { isActive: boolean }) =>
  `rounded-lg px-2.5 py-1.5 text-sm transition hover:bg-surface-secondary hover:text-foreground ${
    isActive ? "bg-surface-secondary font-medium text-foreground" : "text-muted"
  }`;

export default function PageShell({
  children,
  client,
  onLogout,
}: {
  children: ReactNode;
  client: APIClient;
  onLogout: () => void;
}) {
  const [chatOpen, setChatOpen] = useState(true);

  return (
    <div className="flex min-h-dvh bg-background text-foreground">
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-10 border-b border-border bg-background/85 backdrop-blur">
          <div className="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-2 px-4 py-3">
            <span className="text-lg font-semibold tracking-tight">Todo</span>
            <nav className="flex flex-wrap items-center gap-1">
              <NavLink to="/tasks" className={navLink}>
                任务
              </NavLink>
              <NavLink to="/settings" className={navLink}>
                设置
              </NavLink>
              <Button
                size="sm"
                variant={chatOpen ? "primary" : "ghost"}
                onPress={() => setChatOpen((open) => !open)}
              >
                对话{chatOpen ? " ✓" : ""}
              </Button>
              <Button size="sm" variant="ghost" onPress={onLogout}>
                退出
              </Button>
            </nav>
          </div>
        </header>
        <main className="mx-auto w-full max-w-4xl px-4 py-6">{children}</main>
      </div>

      {chatOpen ? (
        <aside className="flex w-[380px] max-w-[45vw] shrink-0 flex-col gap-3 border-l border-border bg-surface p-3">
          <div className="flex items-center justify-between">
            <span className="text-sm font-semibold">AI 对话</span>
            <Button size="sm" variant="ghost" onPress={() => setChatOpen(false)}>
              收起
            </Button>
          </div>
          <div className="min-h-0 flex-1">
            <ChatPanel client={client} />
          </div>
        </aside>
      ) : null}
    </div>
  );
}
