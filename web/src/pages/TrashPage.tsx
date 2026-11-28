import { useMemo, useState } from "react";
import { Button, Input } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { APIClient, TaskSummary } from "../lib/api";
import { errorMessage, formatDateTime, STATUS_LABELS } from "../lib/api";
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
    // The trash is the set of soft-deleted tasks, regardless of their last
    // status. Fetching every task and filtering deleted_at keeps this page
    // correct even when the task was active/todo/done when deleted.
    queryFn: () => client.listTasks({ include_deleted: true }),
  });

  const restoreTask = useMutation({
    mutationFn: (ref: string) => client.restoreTask(ref),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tasks-trash"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });

  const purgeTask = useMutation({
    mutationFn: (ref: string) => client.purgeTask(ref),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tasks-trash"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });

  const filtered = useMemo(() => {
    const tasks = (tasksQuery.data?.items ?? []).filter(
      (task) => task.deleted_at !== null,
    );
    const needle = search.trim().toLowerCase();
    if (!needle) return tasks;
    return tasks.filter(
      (task) =>
        task.title.toLowerCase().includes(needle) ||
        task.ref.toLowerCase().includes(needle) ||
        task.next_step.toLowerCase().includes(needle),
    );
  }, [tasksQuery.data, search]);

  async function handleRestore(ref: string, title: string) {
    if (!window.confirm(`恢复任务 ${ref}「${title}」？`)) return;
    try {
      await restoreTask.mutateAsync(ref);
    } catch {
      // error rendered in banner
    }
  }

  async function handlePurge(ref: string, title: string) {
    if (
      !window.confirm(
        `永久删除 ${ref}「${title}」？\n\n任务及其子任务将被永久删除，且无法恢复。`,
      )
    ) {
      return;
    }
    try {
      await purgeTask.mutateAsync(ref);
    } catch {
      // error rendered in banner
    }
  }

  const actionError = errorMessage(
    tasksQuery.error ?? restoreTask.error ?? purgeTask.error,
  );

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-5">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">回收站</h1>
            <p className="mt-1 text-sm text-muted">
              这里只显示已删除的任务。恢复后按原状态回到任务列表（已取消任务需在
              任务列表勾选“含已取消”）；永久删除不可恢复。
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
          <label className="block">
            <span className="sr-only">搜索已删除任务</span>
            <Input
              className="w-full"
              type="search"
              placeholder="搜索标题 / 下一步 / 编号"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>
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
                restoring={restoreTask.isPending && restoreTask.variables === task.ref}
                purging={purgeTask.isPending && purgeTask.variables === task.ref}
                onRestore={(ref, title) => handleRestore(ref, title)}
                onPurge={(ref, title) => handlePurge(ref, title)}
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
  purging,
  onRestore,
  onPurge,
}: {
  task: TaskSummary;
  restoring: boolean;
  purging: boolean;
  onRestore: (ref: string, title: string) => void;
  onPurge: (ref: string, title: string) => void;
}) {
  return (
    <li className="rounded-xl border border-border bg-surface p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-xs text-muted">{task.ref}</span>
            <span className="rounded-full border border-border px-2 py-0.5 text-xs text-muted">
              {STATUS_LABELS[task.status]}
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
            isDisabled={restoring || purging}
            onPress={() => onRestore(task.ref, task.title)}
          >
            {restoring ? "恢复中…" : "恢复"}
          </Button>
          <Button
            size="sm"
            variant="danger"
            isDisabled={restoring || purging}
            onPress={() => onPurge(task.ref, task.title)}
          >
            {purging ? "删除中…" : "永久删除"}
          </Button>
        </div>
      </div>
    </li>
  );
}
