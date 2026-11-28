import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Input } from "@heroui/react";
import { errorMessage, type APIClient, type Task } from "../lib/api";

type TaskPatch = { id: number; patch: { title?: string; done?: boolean } };

export default function TasksPage({ client }: { client: APIClient }) {
  const queryClient = useQueryClient();
  const [title, setTitle] = useState("");
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");

  const tasksQuery = useQuery({
    queryKey: ["tasks", query],
    queryFn: () => client.listTasks(query),
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["tasks"] });

  const addMutation = useMutation({
    mutationFn: ({ title, parentId }: { title: string; parentId?: number }) =>
      client.createTask(title, parentId),
    onSuccess: () => {
      setTitle("");
      setError("");
      void invalidate();
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  const updateMutation = useMutation({
    mutationFn: ({ id, patch }: TaskPatch) => client.updateTask(id, patch),
    onSuccess: () => setError(""),
    onError: (err: unknown) => {
      setError(errorMessage(err));
      void invalidate();
    },
  });

  const deleteMutation = useMutation({
    mutationFn: (id: number) => client.deleteTask(id),
    onSuccess: () => void invalidate(),
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!title.trim()) return;
    addMutation.mutate({ title });
  }

  function rename(task: Task) {
    const next = prompt("修改标题", task.title)?.trim();
    if (!next || next === task.title) return;
    updateMutation.mutate({ id: task.id, patch: { title: next } });
  }

  function addSubtask(task: Task) {
    const next = prompt(`给「${task.title}」添加子任务`)?.trim();
    if (!next) return;
    addMutation.mutate({ title: next, parentId: task.id });
  }

  function remove(task: Task) {
    const label = task.parent_id ? "子任务" : "任务（含其全部子任务）";
    if (!confirm(`永久删除${label}「${task.title}」？`)) return;
    deleteMutation.mutate(task.id);
  }

  const items = tasksQuery.data?.items ?? [];
  const countAll = (t: Task): number => 1 + (t.subtasks?.length ?? 0);
  const total = items.reduce((sum, t) => sum + countAll(t), 0);
  const open =
    items.reduce(
      (sum, t) =>
        sum + (t.done ? 0 : 1) + (t.subtasks?.filter((st) => !st.done).length ?? 0),
      0,
    );

  return (
    <div className="space-y-5">
      <form className="flex gap-2" onSubmit={submit}>
        <Input
          className="flex-1"
          placeholder="要做什么？回车添加"
          value={title}
          onChange={(event) => setTitle(event.target.value)}
        />
        <Button
          type="submit"
          variant="primary"
          isDisabled={!title.trim() || addMutation.isPending}
        >
          {addMutation.isPending ? "添加中…" : "添加"}
        </Button>
      </form>

      <Input
        placeholder="按关键词筛选（可选）"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        className="max-w-sm"
      />

      {error ? (
        <p className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
          {error}
        </p>
      ) : null}

      {tasksQuery.isLoading ? (
        <p className="py-8 text-center text-sm text-muted">加载中…</p>
      ) : items.length === 0 ? (
        <p className="py-8 text-center text-sm text-muted">
          {query ? "没有匹配的任务" : "还没有任务，先添加一个吧"}
        </p>
      ) : (
        <ul className="space-y-2">
          {items.map((task) => (
            <li
              key={task.id}
              className="rounded-xl border border-border bg-surface"
            >
              <TaskRow
                task={task}
                onUpdate={updateMutation.mutate}
                onDelete={() => remove(task)}
                onRename={() => rename(task)}
                onAddSubtask={() => addSubtask(task)}
              />
              {task.subtasks?.length ? (
                <ul className="space-y-1 border-t border-border px-3 py-2 pl-8">
                  {task.subtasks.map((sub) => (
                    <li key={sub.id}>
                      <TaskRow
                        task={sub}
                        compact
                        onUpdate={updateMutation.mutate}
                        onDelete={() => remove(sub)}
                        onRename={() => rename(sub)}
                      />
                    </li>
                  ))}
                </ul>
              ) : null}
            </li>
          ))}
        </ul>
      )}

      {items.length > 0 ? (
        <p className="text-xs text-muted">
          共 {total} 条，未完成 {open} 条
        </p>
      ) : null}
    </div>
  );
}

function TaskRow({
  task,
  compact = false,
  onUpdate,
  onDelete,
  onRename,
  onAddSubtask,
}: {
  task: Task;
  compact?: boolean;
  onUpdate: (input: TaskPatch) => void;
  onDelete: () => void;
  onRename: () => void;
  onAddSubtask?: () => void;
}) {
  return (
    <div className={`flex items-center gap-3 ${compact ? "py-1.5" : "px-3 py-2.5"}`}>
      <input
        type="checkbox"
        checked={task.done}
        onChange={() => onUpdate({ id: task.id, patch: { done: !task.done } })}
        className="size-4 accent-[var(--heroui-primary)]"
        aria-label={task.done ? "标记为未完成" : "标记为已完成"}
      />
      <span
        className={`flex-1 break-words text-sm ${task.done ? "text-muted line-through" : ""}`}
      >
        {task.title}
        <span className="ml-2 text-xs text-muted">#{task.id}</span>
      </span>
      {onAddSubtask ? (
        <Button size="sm" variant="ghost" onPress={onAddSubtask}>
          + 子任务
        </Button>
      ) : null}
      <Button size="sm" variant="ghost" onPress={onRename}>
        改名
      </Button>
      <Button size="sm" variant="ghost" onPress={onDelete}>
        删除
      </Button>
    </div>
  );
}
