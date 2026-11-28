import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Input } from "@heroui/react";
import { errorMessage, type APIClient, type Task } from "../lib/api";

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
    mutationFn: () => client.createTask(title),
    onSuccess: () => {
      setTitle("");
      setError("");
      void invalidate();
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  const updateMutation = useMutation({
    mutationFn: ({ id, patch }: { id: number; patch: { title?: string; done?: boolean } }) =>
      client.updateTask(id, patch),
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
    addMutation.mutate();
  }

  function toggle(task: Task) {
    updateMutation.mutate({ id: task.id, patch: { done: !task.done } });
  }

  function rename(task: Task) {
    const next = prompt("修改标题", task.title)?.trim();
    if (!next || next === task.title) return;
    updateMutation.mutate({ id: task.id, patch: { title: next } });
  }

  function remove(task: Task) {
    if (!confirm(`永久删除「${task.title}」？`)) return;
    deleteMutation.mutate(task.id);
  }

  const items = tasksQuery.data?.items ?? [];
  const open = items.filter((t) => !t.done).length;

  return (
    <div className="space-y-5">
      <form className="flex gap-2" onSubmit={submit}>
        <Input
          className="flex-1"
          placeholder="要做什么？回车添加"
          value={title}
          onChange={(event) => setTitle(event.target.value)}
        />
        <Button type="submit" variant="primary" isDisabled={!title.trim() || addMutation.isPending}>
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
        <ul className="divide-y divide-border rounded-xl border border-border bg-surface">
          {items.map((task) => (
            <li key={task.id} className="flex items-center gap-3 px-4 py-3">
              <input
                type="checkbox"
                checked={task.done}
                onChange={() => toggle(task)}
                className="size-4 accent-[var(--heroui-primary)]"
                aria-label={task.done ? "标记为未完成" : "标记为已完成"}
              />
              <span
                className={`flex-1 break-words text-sm ${
                  task.done ? "text-muted line-through" : ""
                }`}
              >
                {task.title}
              </span>
              <span className="text-xs text-muted">#{task.id}</span>
              <Button size="sm" variant="ghost" onPress={() => rename(task)}>
                改名
              </Button>
              <Button size="sm" variant="ghost" onPress={() => remove(task)}>
                删除
              </Button>
            </li>
          ))}
        </ul>
      )}

      {items.length > 0 ? (
        <p className="text-xs text-muted">
          共 {items.length} 条，未完成 {open} 条
        </p>
      ) : null}
    </div>
  );
}
