import { useState } from "react";
import { Button, Input } from "@heroui/react";
import { useQuery } from "@tanstack/react-query";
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
  const [taskFilter, setTaskFilter] = useState("");
  const [limit, setLimit] = useState(50);
  const [before, setBefore] = useState<number | null>(null);

  const logsQuery = useQuery({
    queryKey: ["logs", taskFilter, limit, before],
    queryFn: () =>
      client.listLogs({
        task: taskFilter || undefined,
        limit,
        before: before ?? undefined,
      }),
    placeholderData: (prev) => prev,
  });

  const logs = logsQuery.data?.items ?? [];
  const total = logsQuery.data?.count ?? 0;

  function loadMore() {
    if (logs.length > 0) {
      const lastId = logs[logs.length - 1].id;
      setBefore(lastId);
    }
  }

  function clearFilters() {
    setTaskFilter("");
    setBefore(null);
    setLimit(50);
  }

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-5">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">审计日志</h1>
            <p className="mt-1 text-sm text-muted">
              任务与子任务的全部变更记录，支持按任务筛选与无限滚动。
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
              <span className="text-sm font-medium">按任务筛选（编号/标题/ID）</span>
              <Input
                className="w-full"
                placeholder="例如：T001 或 标题关键词"
                value={taskFilter}
                onChange={(e) => {
                  setTaskFilter(e.target.value);
                  setBefore(null);
                }}
              />
            </label>
            <label className="flex items-center gap-1.5">
              <span className="text-sm font-medium shrink-0">每页</span>
              <select
                className="w-36 rounded-lg border border-border bg-surface px-2 py-1.5 text-sm outline-none focus:border-accent"
                value={String(limit)}
                onChange={(e) => {
                  setLimit(Number(e.target.value));
                  setBefore(null);
                }}
              >
                <option value="20">20</option>
                <option value="50">50</option>
                <option value="100">100</option>
                <option value="200">200</option>
              </select>
            </label>
            {taskFilter || before ? (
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

            {(logs.length < total && logs.length > 0) ? (
              <div className="flex justify-center pt-3">
                <Button
                  variant="secondary"
                  size="sm"
                  isDisabled={logsQuery.isFetching}
                  onPress={loadMore}
                >
                  {logsQuery.isFetching ? "加载中…" : `加载更多（已显示 ${logs.length} / ${total}）`}
                </Button>
              </div>
            ) : logs.length > 0 ? (
              <p className="text-center text-xs text-muted py-3">
                已显示全部 {logs.length} 条记录
              </p>
            ) : null}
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