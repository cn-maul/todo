import { useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { Button, Input } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { APIError, errorMessage, formatDateTime } from "../lib/api";
import type { APIClient, Task, TaskPatchInput } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";
import StatusPill from "../components/StatusPill";

export default function TaskDetailPage({
  client,
  onLogout,
}: {
  client: APIClient;
  onLogout: () => void;
}) {
  const { ref = "" } = useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const [subtaskTitle, setSubtaskTitle] = useState("");
  const [reason, setReason] = useState("");
  const [action, setAction] = useState<"block" | "cancel" | null>(null);

  const taskQuery = useQuery({
    queryKey: ["task", ref],
    queryFn: () => client.getTask(ref),
    enabled: ref !== "",
  });
  const task = taskQuery.data;

  const logsQuery = useQuery({
    queryKey: ["logs", ref],
    queryFn: () => client.listLogs({ task: ref, limit: 30 }),
    enabled: task !== undefined,
  });

  function refresh() {
    void queryClient.invalidateQueries({ queryKey: ["task", ref] });
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    void queryClient.invalidateQueries({ queryKey: ["logs", ref] });
  }

  const patchTask = useMutation({
    mutationFn: (input: TaskPatchInput) => client.updateTask(ref, input),
    onSuccess: refresh,
    onError: (err) => {
      // Someone else changed the task between load and save. Reload so the
      // editor (keyed by updated_at) shows the current version.
      if (err instanceof APIError && err.code === "stale_update") refresh();
    },
  });
  const completeTask = useMutation({
    mutationFn: (force: boolean) => client.completeTask(ref, force),
    onSuccess: refresh,
  });
  const blockTask = useMutation({
    mutationFn: (value: string) => client.blockTask(ref, value),
    onSuccess: refresh,
  });
  const unblockTask = useMutation({
    mutationFn: () => client.unblockTask(ref),
    onSuccess: refresh,
  });
  const cancelTask = useMutation({
    mutationFn: (value: string) => client.cancelTask(ref, value),
    onSuccess: refresh,
  });
  const deleteTask = useMutation({
    mutationFn: () => client.deleteTask(ref),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      navigate("/tasks");
    },
  });
  const restoreTask = useMutation({
    mutationFn: () => client.restoreTask(ref),
    onSuccess: refresh,
  });
  const reopenTask = useMutation({
    mutationFn: () => client.reopenTask(ref),
    onSuccess: refresh,
  });
  const addSubtask = useMutation({
    mutationFn: (value: string) => client.addSubtask(ref, value),
    onSuccess: () => {
      setSubtaskTitle("");
      refresh();
    },
  });
  const toggleSubtask = useMutation({
    mutationFn: (vars: { id: number; done: boolean }) =>
      client.updateSubtask(vars.id, { done: vars.done }),
    onSuccess: refresh,
  });
  const deleteSubtask = useMutation({
    mutationFn: (id: number) => client.deleteSubtask(id),
    onSuccess: refresh,
  });

  async function handleComplete() {
    try {
      await completeTask.mutateAsync(false);
    } catch (err) {
      if (err instanceof APIError && err.code === "open_subtasks") {
        const count = err.openSubtasks ?? 0;
        if (
          window.confirm(
            `还有 ${count} 个子任务未完成，仍要完成 ${task?.ref ?? "该任务"} 吗？`,
          )
        ) {
          try {
            await completeTask.mutateAsync(true);
          } catch {
            // The mutation error is rendered in the banner.
          }
        } else {
          completeTask.reset();
        }
      }
    }
  }

  function submitReason(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = reason.trim();
    if (!value) return;
    if (action === "block") blockTask.mutate(value);
    if (action === "cancel") cancelTask.mutate(value);
    setReason("");
    setAction(null);
  }

  function submitSubtask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = subtaskTitle.trim();
    if (!value) return;
    addSubtask.mutate(value);
  }

  async function handleDelete() {
    if (!task) return;
    if (!window.confirm(`确定删除 ${task.ref}「${task.title}」吗？`)) return;
    try {
      await deleteTask.mutateAsync();
    } catch {
      // The mutation error is rendered in the banner.
    }
  }

  const actionError =
    [
      taskQuery.error,
      logsQuery.error,
      patchTask.error,
      completeTask.error,
      blockTask.error,
      unblockTask.error,
      cancelTask.error,
      deleteTask.error,
      restoreTask.error,
      reopenTask.error,
      addSubtask.error,
      toggleSubtask.error,
      deleteSubtask.error,
    ]
      .map(errorMessage)
      .find((message) => message !== "") ?? "";
  const actionErrorText =
    patchTask.error instanceof APIError && patchTask.error.code === "stale_update"
      ? "任务已被其他客户端修改，已加载最新版本；请检查后再保存。"
      : actionError;

  return (
    <PageShell onLogout={onLogout}>
      <div className="mb-4">
        <Link to="/tasks" className="text-sm text-muted transition hover:text-foreground">
          ← 返回任务
        </Link>
      </div>

      {taskQuery.isLoading ? (
        <p className="py-10 text-center text-sm text-muted">加载中…</p>
      ) : !task ? (
        <div className="space-y-3">
          <ErrorBanner message={actionError || "任务不存在或无法访问。"} />
          <p className="text-sm text-muted">请返回任务列表重试。</p>
        </div>
      ) : (
        <div className="space-y-6">
          <ErrorBanner message={actionErrorText} />

          <header className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-sm text-muted">{task.ref}</span>
              <StatusPill status={task.status} />
              {task.deleted_at ? (
                <span className="rounded-full bg-danger-soft px-2 py-0.5 text-xs text-danger-soft-foreground">
                  已删除
                </span>
              ) : null}
              {task.blocked_reason ? (
                <span className="rounded-full bg-danger-soft px-2 py-0.5 text-xs text-danger-soft-foreground">
                  受阻：{task.blocked_reason}
                </span>
              ) : null}
            </div>
            <div className="flex flex-wrap items-start justify-between gap-3">
              <h1 className="text-2xl font-semibold tracking-tight">{task.title}</h1>
              <span className="text-xs text-muted">更新于 {formatDateTime(task.updated_at)}</span>
            </div>
            {task.completed_at ? (
              <p className="text-sm text-muted">完成于 {formatDateTime(task.completed_at)}</p>
            ) : null}
            {task.cancel_reason ? (
              <p className="text-sm text-muted">取消原因：{task.cancel_reason}</p>
            ) : null}
          </header>

          {task.deleted_at ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-danger/30 bg-danger-soft p-3">
              <p className="text-sm text-danger-soft-foreground">
                这个任务已删除，编号不会重用。恢复后可继续操作。
              </p>
              <Button
                size="sm"
                variant="secondary"
                isDisabled={restoreTask.isPending}
                onPress={() => restoreTask.mutate()}
              >
                {restoreTask.isPending ? "恢复中…" : "恢复任务"}
              </Button>
            </div>
          ) : null}

          {!task.deleted_at && (task.status === "active" || task.status === "todo") ? (
            <TaskEditor
              key={`${task.id}:${task.updated_at}`}
              task={task}
              saving={patchTask.isPending}
              onSave={(input) => patchTask.mutate(input)}
            />
          ) : (
            <div className="rounded-xl border border-border bg-surface p-4 text-sm">
              {task.next_step ? (
                <p>
                  <span className="text-muted">下一步：</span>
                  {task.next_step}
                </p>
              ) : (
                <p className="text-muted">没有填写下一步。</p>
              )}
            </div>
          )}

          {!task.deleted_at ? (
            <div className="flex flex-wrap items-center gap-2">
              {task.status === "done" || task.status === "cancelled" ? (
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={reopenTask.isPending}
                  onPress={() => reopenTask.mutate()}
                >
                  {reopenTask.isPending ? "重新打开中…" : "重新打开"}
                </Button>
              ) : null}
              {task.status === "active" || task.status === "todo" ? (
                <>
                  {task.status === "todo" ? (
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={patchTask.isPending}
                      onPress={() => patchTask.mutate({ status: "active" })}
                    >
                      开始
                    </Button>
                  ) : (
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={patchTask.isPending}
                      onPress={() => patchTask.mutate({ status: "todo" })}
                    >
                      移到待办
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="primary"
                    isDisabled={completeTask.isPending}
                    onPress={() => void handleComplete()}
                  >
                    {completeTask.isPending ? "完成中…" : "完成"}
                  </Button>
                  {task.blocked_reason ? (
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={unblockTask.isPending}
                      onPress={() => unblockTask.mutate()}
                    >
                      解除受阻
                    </Button>
                  ) : (
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={() => setAction(action === "block" ? null : "block")}
                    >
                      标记受阻
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="danger-soft"
                    onPress={() => setAction(action === "cancel" ? null : "cancel")}
                  >
                    取消任务
                  </Button>
                </>
              ) : null}
              <Button
                size="sm"
                variant="danger"
                isDisabled={deleteTask.isPending}
                onPress={() => void handleDelete()}
              >
                删除
              </Button>
            </div>
          ) : null}

          {action ? (
            <form
              className="flex flex-col gap-2 rounded-xl border border-border bg-surface-secondary p-3"
              onSubmit={submitReason}
            >
              <label className="text-sm font-medium" htmlFor="reason">
                {action === "block" ? "受阻原因" : "取消原因"}
              </label>
              <Input
                id="reason"
                className="w-full"
                autoFocus
                maxLength={500}
                placeholder={action === "block" ? "例如：等对方回复" : "例如：不需要了"}
                value={reason}
                onChange={(event) => setReason(event.target.value)}
              />
              <div className="flex gap-2">
                <Button
                  type="submit"
                  size="sm"
                  variant={action === "cancel" ? "danger" : "primary"}
                  isDisabled={!reason.trim() || blockTask.isPending || cancelTask.isPending}
                >
                  确认
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onPress={() => {
                    setAction(null);
                    setReason("");
                  }}
                >
                  放弃
                </Button>
              </div>
            </form>
          ) : null}

          <section className="rounded-xl border border-border bg-surface p-4">
            <div className="flex items-center justify-between gap-3">
              <h2 className="text-sm font-semibold">子任务</h2>
              <span className="text-xs tabular-nums text-muted">
                {task.subtask_done}/{task.subtask_total}
                {task.subtask_total >= 50 ? " · 已达上限" : ""}
              </span>
            </div>

            {task.subtasks.length === 0 ? (
              <p className="mt-3 text-sm text-muted">暂无子任务。</p>
            ) : (
              <ul className="mt-3 space-y-2">
                {task.subtasks.map((subtask) => (
                  <li
                    key={subtask.id}
                    className="flex items-center gap-3 rounded-lg bg-surface-secondary px-3 py-2"
                  >
                    <input
                      type="checkbox"
                      aria-label={subtask.title}
                      className="size-4 shrink-0 accent-emerald-500"
                      checked={subtask.done}
                      disabled={
                        task.deleted_at !== null ||
                        (task.status !== "active" && task.status !== "todo") ||
                        toggleSubtask.isPending
                      }
                      onChange={(event) =>
                        toggleSubtask.mutate({ id: subtask.id, done: event.target.checked })
                      }
                    />
                    <span
                      className={`min-w-0 flex-1 text-sm ${
                        subtask.done ? "text-muted line-through" : ""
                      }`}
                    >
                      {subtask.title}
                    </span>
                    {!task.deleted_at && (task.status === "active" || task.status === "todo") ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onPress={() => {
                          if (window.confirm(`删除子任务「${subtask.title}」？`)) {
                            deleteSubtask.mutate(subtask.id);
                          }
                        }}
                      >
                        删除
                      </Button>
                    ) : null}
                  </li>
                ))}
              </ul>
            )}

            {!task.deleted_at && (task.status === "active" || task.status === "todo") ? (
              <form className="mt-3 flex gap-2" onSubmit={submitSubtask}>
                <Input
                  className="min-w-0 flex-1"
                  aria-label="新子任务"
                  placeholder="添加子任务…"
                  maxLength={200}
                  value={subtaskTitle}
                  onChange={(event) => setSubtaskTitle(event.target.value)}
                />
                <Button
                  type="submit"
                  size="sm"
                  variant="secondary"
                  isDisabled={
                    !subtaskTitle.trim() || addSubtask.isPending || task.subtask_total >= 50
                  }
                >
                  {addSubtask.isPending ? "添加中…" : "添加"}
                </Button>
              </form>
            ) : null}
          </section>

          <section>
            <h2 className="text-sm font-semibold">变更记录</h2>
            {logsQuery.isLoading ? (
              <p className="mt-2 text-xs text-muted">加载中…</p>
            ) : logsQuery.data && logsQuery.data.items.length > 0 ? (
              <ul className="mt-2 space-y-1.5">
                {logsQuery.data.items.map((log) => (
                  <li
                    key={log.id}
                    className="flex flex-wrap items-baseline gap-x-2 text-xs text-muted"
                  >
                    <span className="font-mono tabular-nums">
                      {formatDateTime(log.created_at)}
                    </span>
                    <span className={log.actor === "ai" ? "text-accent" : ""}>
                      {log.actor === "ai" ? "AI" : log.actor === "system" ? "系统" : "我"}
                    </span>
                    <span className="text-foreground/80">{log.detail}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="mt-2 text-xs text-muted">暂无记录。</p>
            )}
          </section>
        </div>
      )}
    </PageShell>
  );
}

function TaskEditor({
  task,
  saving,
  onSave,
}: {
  task: Task;
  saving: boolean;
  onSave: (input: TaskPatchInput) => void;
}) {
  const [title, setTitle] = useState(task.title);
  const [nextStep, setNextStep] = useState(task.next_step);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const input: TaskPatchInput = {};
    const trimmedTitle = title.trim();
    const trimmedNext = nextStep.trim();
    if (!trimmedTitle) return;
    if (trimmedTitle !== task.title) input.title = trimmedTitle;
    if (trimmedNext !== task.next_step) input.next_step = trimmedNext;
    if (Object.keys(input).length > 0) {
      input.expected_updated_at = task.updated_at;
      onSave(input);
    }
  }

  return (
    <form
      className="space-y-3 rounded-xl border border-border bg-surface p-4"
      onSubmit={submit}
    >
      <div>
        <label className="mb-1.5 block text-sm font-medium" htmlFor="task-title">
          标题
        </label>
        <Input
          id="task-title"
          className="w-full"
          maxLength={200}
          value={title}
          onChange={(event) => setTitle(event.target.value)}
        />
      </div>
      <div>
        <label className="mb-1.5 block text-sm font-medium" htmlFor="task-next">
          下一步
        </label>
        <textarea
          id="task-next"
          rows={2}
          maxLength={500}
          className="w-full resize-y rounded-lg border border-border bg-surface px-3 py-2 text-sm text-foreground outline-none transition focus:border-accent"
          placeholder="下一步做什么？"
          value={nextStep}
          onChange={(event) => setNextStep(event.target.value)}
        />
      </div>
      <div className="flex items-center gap-2">
        <Button
          type="submit"
          size="sm"
          variant="primary"
          isDisabled={
            !title.trim() || saving || (title.trim() === task.title && nextStep.trim() === task.next_step)
          }
        >
          {saving ? "保存中…" : "保存"}
        </Button>
      </div>
    </form>
  );
}
