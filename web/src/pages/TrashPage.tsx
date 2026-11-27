import { useMemo, useState } from "react";
import { Button, Input } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { APIClient, TaskSummary } from "../lib/api";
import { errorMessage, formatDateTime } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";

export default function TrashPage({
  client,
  onLogout,
}: {
  client: APIClient;
  onLogout: () => void;
}) {
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");

  const tasksQuery = useQuery({
    queryKey: ["tasks-trash"],
    queryFn: () =>
      client.listTasks({
        include_deleted: true,
        status: "cancelled",
      }),
  });

  const restoreTask = useMutation({
    mutationFn: (ref: string) => client.restoreTask(ref),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tasks-trash"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });

  const deleteTask = useMutation({
    mutationFn: (ref: string) => client.deleteTask(ref),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tasks-trash"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });

  const filtered = useMemo(() => {
    const tasks = tasksQuery.data?.items ?? [];
    const needle = search.trim().toLowerCase();
    return tasks.filter((task) => {
      if (!needle) return true;
      return (
        task.title.toLowerCase().includes(needle) ||
        task.ref.toLowerCase().includes(needle) ||
        task.next_step.toLowerCase().includes(needle)
      );
    });
  }, [tasksQuery.data, search]);

  async function handleRestore(ref: string, title: string) {
    if (!window.confirm(`恢复任务 ${ref}「${title}」？`)) return;
    try {
      await restoreTask.mutateAsync(ref);
    } catch {
      // error rendered in banner
    }
  }

  async function handlePermanentDelete(ref: string, title: string) {
    if (!window.confirm(`永久删除 ${ref}「${title}」？此操作不可撤销。`)) return;
    try {
      await deleteTask.mutateAsync(ref);
    } catch {
      // error rendered in banner
    }
  }

  const actionError = errorMessage(
    tasksQuery.error ?? restoreTask.error ?? deleteTask.error,
  );

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-5">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">回收站</h1>
            <p className="mt-1 text-sm text-muted">
              已删除与已取消的任务。恢复后重新出现在任务列表；永久删除不可撤销。
            </p>
          </div>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={tasksQuery.isFetching}
            onPress={() => void tasksQuery.refetch()}
          >
            {tasksQuery.isFetching ? "刷新中…" : "刷新"}
          </Button>
        </header>

        <ErrorBanner message={actionError} />

        <div className="rounded-xl border border-border bg-surface p-3">
          <Input
            className="w-full"
            type="search"
            placeholder="搜索标题 / 下一步 / 编号"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>

        {tasksQuery.isLoading && filtered.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted">加载中…</p>
        ) : filtered.length === 0 ? (
          <div className="rounded-xl border border-dashed border-border px-6 py-12 text-center">
            <p className="text-sm text-muted">
              {search.trim() ? "没有匹配的已删除任务。" : "回收站是空的。"}
            </p>
          </div>
        ) : (
          <ul className="space-y-2">
            {filtered.map((task) => (
              <TrashItem
                key={task.id}
                task={task}
                restoring={restoreTask.isPending}
                deleting={deleteTask.isPending}
                onRestore={(ref, title) => handleRestore(ref, title)}
                onDelete={(ref, title) => handlePermanentDelete(ref, title)}
              />
            ))}
          </ul>
        )}
      </div>
    </PageShell>
  );
}

function TrashItem({
  task,
  restoring,
  deleting,
  onRestore,
  onDelete,
}: {
  task: TaskSummary;
  restoring: boolean;
  deleting: boolean;
  onRestore: (ref: string, title: string) => void;
  onDelete: (ref: string, title: string) => void;
}) {
  const statusLabel = task.status === "cancelled" ? "已取消" : "已删除";
  const statusColor =
    task.status === "cancelled"
      ? "border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-200"
      : "border-danger/30 bg-danger-soft text-danger-soft-foreground";

  return (
    <li className="rounded-xl border border-border bg-surface p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-xs text-muted">{task.ref}</span>
            <span className={`rounded-full px-2 py-0.5 text-xs ${statusColor}`}>
              {statusLabel}
            </span>
            {task.blocked_reason ? (
              <span className="rounded-full bg-danger-soft px-2 py-0.5 text-xs text-danger-soft-foreground">
                受阻：{task.blocked_reason}
              </span>
            ) : null}
          </div>
          <h3 className="mt-1.5 truncate text-base font-medium text-muted">
            {task.title}
          </h3>
          {task.next_step ? (
            <p className="mt-1 line-clamp-1 text-sm text-muted">
              下一步：{task.next_step}
            </p>
          ) : null}
          {task.cancel_reason ? (
            <p className="mt-1 line-clamp-1 text-sm text-muted">
              取消原因：{task.cancel_reason}
            </p>
          ) : null}
          {task.deleted_at ? (
            <p className="mt-1 text-xs text-muted">
              删除于 {formatDateTime(task.deleted_at)}
            </p>
          ) : null}
        </div>
        <div className="flex shrink-0 gap-2">
          <Button
            size="sm"
            variant="primary"
            isDisabled={restoring || deleting}
            onPress={() => onRestore(task.ref, task.title)}
          >
            {restoring ? "恢复中…" : "恢复"}
          </Button>
          <Button
            size="sm"
            variant="danger"
            isDisabled={restoring || deleting}
            onPress={() => onDelete(task.ref, task.title)}
          >
            {deleting ? "删除中…" : "永久删除"}
          </Button>
        </div>
      </div>
    </li>
  );
}