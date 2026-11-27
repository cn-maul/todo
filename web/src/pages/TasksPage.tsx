import { useMemo, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { Button, Input } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { APIClient, TaskStatus } from "../lib/api";
import { errorMessage } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";
import TaskCard from "../components/TaskCard";

type Tab = "active" | "todo" | "done";

export default function TasksPage({
  client,
  onLogout,
}: {
  client: APIClient;
  onLogout: () => void;
}) {
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<Tab>("active");
  const [search, setSearch] = useState("");
  const [showCancelled, setShowCancelled] = useState(false);
  const [newTitle, setNewTitle] = useState("");
  const [newStatus, setNewStatus] = useState<"todo" | "active">("todo");

  const tasksQuery = useQuery({
    queryKey: ["tasks"],
    queryFn: () => client.listTasks(),
  });

  const setupQuery = useQuery({
    queryKey: ["setup"],
    queryFn: () => client.setupStatus(),
  });

  const createTask = useMutation({
    mutationFn: (vars: { title: string; status: "todo" | "active" }) =>
      client.createTask(vars),
    onSuccess: (_task, vars) => {
      setNewTitle("");
      setTab(vars.status);
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });

  const tasks = tasksQuery.data?.items;

  const counts = useMemo(() => {
    const result: Record<TaskStatus, number> = { active: 0, todo: 0, done: 0, cancelled: 0 };
    for (const task of tasks ?? []) {
      result[task.status] += 1;
    }
    return result;
  }, [tasks]);

  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    const filtered = (tasks ?? []).filter((task) => {
      const inTab =
        tab === "done"
          ? task.status === "done" || (showCancelled && task.status === "cancelled")
          : task.status === tab;
      if (!inTab) return false;
      if (!needle) return true;
      return (
        task.title.toLowerCase().includes(needle) ||
        task.next_step.toLowerCase().includes(needle) ||
        task.ref.toLowerCase().includes(needle)
      );
    });
    if (tab === "done") {
      filtered.sort((a, b) => (b.completed_at ?? "").localeCompare(a.completed_at ?? ""));
    }
    return filtered;
  }, [tasks, tab, search, showCancelled]);

  function submitNewTask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const title = newTitle.trim();
    if (!title) return;
    createTask.mutate({ title, status: newStatus });
  }

  const tabs: { key: Tab; label: string; count: number }[] = [
    { key: "active", label: "进行中", count: counts.active },
    { key: "todo", label: "待办", count: counts.todo },
    { key: "done", label: "已完成", count: counts.done },
  ];

  const pageError = errorMessage(tasksQuery.error ?? createTask.error);

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-5">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">任务</h1>
            <p className="mt-1 text-sm text-muted">
              {tasks ? `共 ${tasks.length} 条任务` : "加载中…"}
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

        <ErrorBanner message={pageError} />

        {setupQuery.data && !setupQuery.data.llm_configured ? (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-800 dark:text-amber-200">
            <span>
              {setupQuery.data.llm_error
                ? "AI 配置读取异常，请到设置页检查。"
                : "AI 尚未配置。任务功能可正常使用，配置后可在对话里管理任务。"}
            </span>
            <Link
              to="/setup"
              className="shrink-0 font-medium underline underline-offset-4"
            >
              去配置
            </Link>
          </div>
        ) : null}

        <form
          className="flex flex-col gap-2 rounded-xl border border-border bg-surface p-3 sm:flex-row"
          onSubmit={submitNewTask}
        >
          <Input
            className="min-w-0 flex-1"
            aria-label="新任务标题"
            placeholder="添加任务，例如：整理会考冲刺课资料"
            maxLength={200}
            value={newTitle}
            onChange={(event) => setNewTitle(event.target.value)}
          />
          <div className="flex gap-2">
            <select
              aria-label="新任务状态"
              className="rounded-lg border border-border bg-surface px-2 py-1.5 text-sm outline-none focus:border-accent"
              value={newStatus}
              onChange={(event) => setNewStatus(event.target.value as "todo" | "active")}
            >
              <option value="todo">待办</option>
              <option value="active">进行中</option>
            </select>
            <Button
              type="submit"
              variant="primary"
              isDisabled={!newTitle.trim() || createTask.isPending}
            >
              {createTask.isPending ? "添加中…" : "添加"}
            </Button>
          </div>
        </form>

        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-2">
          <div className="flex flex-wrap gap-1" role="tablist" aria-label="任务状态">
            {tabs.map((item) => (
              <button
                key={item.key}
                type="button"
                role="tab"
                aria-selected={tab === item.key}
                onClick={() => setTab(item.key)}
                className={`rounded-lg px-3 py-1.5 text-sm transition ${
                  tab === item.key
                    ? "bg-surface-secondary font-medium text-foreground"
                    : "text-muted hover:bg-surface-secondary hover:text-foreground"
                }`}
              >
                {item.label}
                <span className="ml-1.5 text-xs tabular-nums text-muted">{item.count}</span>
              </button>
            ))}
          </div>
          <div className="flex flex-1 items-center justify-end gap-3">
            {tab === "done" ? (
              <label className="flex items-center gap-2 text-xs text-muted">
                <input
                  type="checkbox"
                  className="size-3.5 accent-sky-500"
                  checked={showCancelled}
                  onChange={(event) => setShowCancelled(event.target.checked)}
                />
                含已取消（{counts.cancelled}）
              </label>
            ) : null}
            <Input
              className="w-48"
              type="search"
              aria-label="搜索任务"
              placeholder="搜索标题 / 下一步"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
        </div>

        {tasksQuery.isLoading ? (
          <p className="py-10 text-center text-sm text-muted">加载中…</p>
        ) : visible.length === 0 ? (
          <div className="rounded-xl border border-dashed border-border px-6 py-12 text-center">
            <p className="text-sm text-muted">
              {search.trim()
                ? "没有匹配的任务。"
                : tab === "done"
                  ? showCancelled
                    ? "还没有已完成或已取消的任务。"
                    : "还没有已完成的任务。"
                  : tab === "active"
                    ? "没有进行中的任务。开始一条待办，或新建任务。"
                    : "没有待办任务。"}
            </p>
          </div>
        ) : (
          <ul className="space-y-2">
            {visible.map((task) => (
              <li key={task.id}>
                <TaskCard task={task} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </PageShell>
  );
}
