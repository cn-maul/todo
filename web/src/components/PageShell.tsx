import type { ReactNode } from "react";
import { NavLink } from "react-router";
import { Button } from "@heroui/react";

const navLink = ({ isActive }: { isActive: boolean }) =>
  `rounded-lg px-2.5 py-1.5 text-sm transition hover:bg-surface-secondary hover:text-foreground ${
    isActive ? "bg-surface-secondary font-medium text-foreground" : "text-muted"
  }`;

export default function PageShell({
  children,
  onLogout,
}: {
  children: ReactNode;
  onLogout: () => void;
}) {
  return (
    <div className="min-h-dvh bg-background text-foreground">
      <header className="sticky top-0 z-10 border-b border-border bg-background/85 backdrop-blur">
        <div className="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-2 px-4 py-3">
          <span className="text-lg font-semibold tracking-tight">Todo</span>
          <nav className="flex flex-wrap items-center gap-1">
            <NavLink to="/tasks" className={navLink}>
              任务
            </NavLink>
            <NavLink to="/chat" className={navLink}>
              对话
            </NavLink>
            <NavLink to="/settings" className={navLink}>
              设置
            </NavLink>
            <Button size="sm" variant="ghost" onPress={onLogout}>
              退出
            </Button>
          </nav>
        </div>
      </header>
      <main className="mx-auto w-full max-w-4xl px-4 py-6">{children}</main>
    </div>
  );
}
