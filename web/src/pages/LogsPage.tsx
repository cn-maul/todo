import { useEffect, useMemo, useState } from "react";
import { Button, Input } from "@heroui/react";
import { useInfiniteQuery } from "@tanstack/react-query";
import type { APIClient, AuditLog } from "../lib/api";
import { errorMessage, formatDateTime } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";

export default function LogsPage({
  client,
  onLogout,
}: {
  client: APIClient;
  onLogout: () => void;
}) {
  const [taskInput, setTaskInput] = useState("");
  const [taskFilter, setTaskFilter] = useState("");
  const [limit, setLimit] = useState(50);

  useEffect(() => {
    const timer = window.setTimeout(() => setTaskFilter(taskInput.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [taskInput]);

  const logsQuery = useInfiniteQuery({
    queryKey: ["logs", taskFilter, limit],
    queryFn: ({ pageParam }) =>
      client.listLogs({
        task: taskFilter || undefined,
        limit,
        before: pageParam,
      }),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (lastPage) => {
      if (!lastPage.has_more || lastPage.items.length === 0) return undefined;
      return lastPage.items[lastPage.items.length - 1].id;
    },
  });

  const logs = useMemo(
    () => logsQuery.data?.pages.flatMap((page) => page.items) ?? [],
    [logsQuery.data],
  );

  function clearFilters() {
    setTaskInput("");
    setTaskFilter("");
    setLimit(50);
  }

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-5">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">审计日志</h1>
            <p className="mt-1 text-sm text-muted">
              任务与子任务的全部变更记录，支持按任务编号筛选与分页加载。
            </p>
          </div>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={logsQuery.isFetching}
            onPress={() => void logsQuery.refetch()}
          >
            {logsQuery.isFetching ? "刷新中…" : "刷新"}
          </Button>
        </header>

        <ErrorBanner message={errorMessage(logsQuery.error)} />

        <div className="rounded-xl border border-border bg-surface p-3">
          <div className="flex flex-wrap items-center gap-3">
            <label className="min-w-0 flex-1 flex flex-col gap-1.5">
              <span className="text-sm font-medium">按任务筛选（编号/ID）</span>
              <Input
                className="w-full"
                placeholder="例如：T001 或 12"
                value={taskInput}
                onChange={(e) => setTaskInput(e.target.value)}
              />
            </label>
            <label className="flex items-center gap-1.5">
              <span className="text-sm font-medium shrink-0">每页</span>
              <select
                className="w-36 rounded-lg border border-border bg-surface px-2 py-1.5 text-sm outline-none focus:border-accent"
                value={String(limit)}
                onChange={(e) => setLimit(Number(e.target.value))}
              >
                <option value="20">20</option>
                <option value="50">50</option>
                <option value="100">100</option>
                <option value="200">200</option>
              </select>
            </label>
            {taskInput || taskFilter || limit !== 50 ? (
              <Button variant="ghost" size="sm" onPress={clearFilters}>
                清除筛选
              </Button>
            ) : null}
          </div>
        </div>

        {logsQuery.isLoading && logs.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted">加载中…</p>
        ) : logs.length === 0 ? (
          <div className="rounded-xl border border-dashed border-border px-6 py-12 text-center">
            <p className="text-sm text-muted">
              {taskFilter ? "该任务暂无变更记录。" : "暂无审计日志。"}
            </p>
          </div>
        ) : (
          <>
            <ul className="space-y-1.5">
              {logs.map((log) => (
                <LogItem key={log.id} log={log} />
              ))}
            </ul>

            {logsQuery.hasNextPage ? (
              <div className="flex justify-center pt-3">
                <Button
                  variant="secondary"
                  size="sm"
                  isDisabled={logsQuery.isFetchingNextPage}
                  onPress={() => void logsQuery.fetchNextPage()}
                >
                  {logsQuery.isFetchingNextPage
                    ? "加载中…"
                    : `加载更多（已显示 ${logs.length} 条）`}
                </Button>
              </div>
            ) : (
              <p className="text-center text-xs text-muted py-3">
                已显示全部 {logs.length} 条记录
              </p>
            )}
          </>
        )}
      </div>
    </PageShell>
  );
}

function LogItem({ log }: { log: AuditLog }) {
  const actorLabel =
    log.actor === "ai" ? "AI" : log.actor === "system" ? "系统" : "我";
  const actorClass =
    log.actor === "ai"
      ? "text-accent"
      : log.actor === "system"
        ? "text-sky-600 dark:text-sky-400"
        : "";

  return (
    <li className="rounded-lg border border-border bg-surface p-3">
      <div className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span className="font-mono tabular-nums text-muted">
          {formatDateTime(log.created_at)}
        </span>
        <span className={`font-medium ${actorClass}`}>{actorLabel}</span>
        <span className="text-foreground/80 break-all">{log.detail}</span>
      </div>
    </li>
  );
}
