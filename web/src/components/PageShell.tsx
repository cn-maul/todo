import { useState, type ReactNode } from "react";
import { NavLink, useLocation } from "react-router";
import { Button, Tooltip } from "@heroui/react";
import { CloseIcon, LogoutIcon, SparklesIcon } from "./icons";
import ChatPanel from "./ChatPanel";
import type { APIClient } from "../lib/api";

const navLink = ({ isActive }: { isActive: boolean }) =>
  `rounded-lg px-3 py-1.5 text-sm transition hover:bg-surface-secondary hover:text-foreground ${
    isActive ? "bg-surface-secondary font-medium text-foreground" : "text-muted"
  }`;

function BrandMark() {
  return (
    <span className="flex size-8 items-center justify-center rounded-xl bg-gradient-to-br from-[var(--accent)] to-[var(--primary)] text-white shadow-sm">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" strokeLinejoin="round" className="size-4" aria-hidden>
        <path d="M20 6 9 17l-5-5" />
      </svg>
    </span>
  );
}

export default function PageShell({
  children,
  client,
  onLogout,
}: {
  children: ReactNode;
  client: APIClient;
  onLogout: () => void;
}) {
  // Sidebar starts open on desktop, collapsed on small screens where it
  // would cover the content as an overlay.
  const [chatOpen, setChatOpen] = useState(
    () => typeof window === "undefined" || window.innerWidth >= 768,
  );
  // The chat sidebar only makes sense next to the task list; keep settings
  // focused and full-width.
  const { pathname } = useLocation();
  const chatEnabled = pathname !== "/settings";

  return (
    <div className="flex min-h-dvh bg-background text-foreground">
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-10 border-b border-border bg-background/80 backdrop-blur-md">
          <div className="mx-auto flex max-w-4xl items-center justify-between gap-3 px-6 py-3.5">
            <div className="flex items-center gap-3">
              <BrandMark />
              <div className="leading-tight">
                <p className="text-base font-semibold tracking-tight">Todo</p>
                <p className="hidden text-xs text-muted sm:block">简单 · 单用户 · AI 加持</p>
              </div>
            </div>
            <div className="flex items-center gap-1.5">
              <nav className="flex items-center gap-0.5 rounded-xl bg-surface p-1 ring-1 ring-border/60">
                <NavLink to="/tasks" className={navLink}>
                  任务
                </NavLink>
                <NavLink to="/settings" className={navLink}>
                  设置
                </NavLink>
              </nav>
              {chatEnabled ? (
                <Tooltip>
                  <Button
                    isIconOnly
                    aria-label="切换对话面板"
                    variant={chatOpen ? "primary" : "ghost"}
                    onPress={() => setChatOpen((open) => !open)}
                  >
                    {chatOpen ? <CloseIcon className="size-4" /> : <SparklesIcon className="size-4" />}
                  </Button>
                  <Tooltip.Content>{chatOpen ? "收起对话" : "打开对话"}</Tooltip.Content>
                </Tooltip>
              ) : null}
              <Tooltip>
                <Button isIconOnly aria-label="退出登录" variant="ghost" onPress={onLogout}>
                  <LogoutIcon className="size-4" />
                </Button>
                <Tooltip.Content>退出登录</Tooltip.Content>
              </Tooltip>
            </div>
          </div>
        </header>
        <main className="mx-auto w-full max-w-4xl flex-1 px-6 py-8">{children}</main>

      </div>

      {chatEnabled && chatOpen ? (
        <aside className="fixed inset-y-0 right-0 z-20 flex w-[380px] max-w-[85vw] flex-col overflow-hidden border-l border-border bg-surface shadow-2xl md:sticky md:top-0 md:z-auto md:h-dvh md:w-[400px] md:max-w-none md:shrink-0 md:shadow-none">
          <div className="flex items-center justify-between border-b border-border px-4 py-3">
            <div className="flex items-center gap-2">
              <SparklesIcon className="size-4 text-[var(--accent)]" />
              <span className="text-sm font-semibold">AI 对话</span>
              <span className="rounded-full bg-surface-secondary px-2 py-0.5 text-[10px] font-medium text-muted">
                可操作任务
              </span>
            </div>
            <Button isIconOnly size="sm" variant="ghost" aria-label="收起面板" onPress={() => setChatOpen(false)}>
              <CloseIcon className="size-4" />
            </Button>
          </div>
          <div className="min-h-0 flex-1 p-3">
            <ChatPanel client={client} />
          </div>
        </aside>
      ) : null}
    </div>
  );
}
