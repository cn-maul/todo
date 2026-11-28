import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Chip, Checkbox, Input, Tabs, Tooltip } from "@heroui/react";
import { errorMessage, type APIClient, type Task } from "../lib/api";
import { InboxIcon, PencilIcon, PlusIcon, SubtaskIcon, TrashIcon } from "../components/icons";

type TaskPatch = { id: number; patch: { title?: string; done?: boolean } };
type Filter = "all" | "open" | "done";

export default function TasksPage({ client }: { client: APIClient }) {
  const queryClient = useQueryClient();
  const [title, setTitle] = useState("");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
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
    onSuccess: () => {
      setError("");
      void invalidate();
    },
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
  const openCount = items.reduce(
    (sum, t) => sum + (t.done ? 0 : 1) + (t.subtasks?.filter((st) => !st.done).length ?? 0),
    0,
  );
  const doneCount = total - openCount;

  const visible = items.filter((task) => {
    if (filter === "open") return !task.done;
    if (filter === "done") return task.done;
    return true;
  });

  return (
    <div className="space-y-6">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">任务</h1>
        <p className="text-sm text-muted">
          {items.length === 0
            ? "手动添加，或直接在右侧和 AI 说"
            : openCount > 0
              ? `还有 ${openCount} 条未完成，加把劲`
              : "全部完成，干得漂亮"}
        </p>
      </div>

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
          size="lg"
          isDisabled={!title.trim() || addMutation.isPending}
        >
          <PlusIcon className="size-4" />
          {addMutation.isPending ? "添加中" : "添加"}
        </Button>
      </form>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <Tabs
          selectedKey={filter}
          onSelectionChange={(key) => setFilter(key as Filter)}
          className="min-w-0"
        >
          <Tabs.ListContainer>
            <Tabs.List aria-label="筛选任务">
              <Tabs.Tab id="all" className="whitespace-nowrap">
                全部 <Chip className="scale-90" variant="secondary">{total}</Chip>
                <Tabs.Indicator />
              </Tabs.Tab>
              <Tabs.Tab id="open" className="whitespace-nowrap">
                未完成 <Chip className="scale-90" variant="secondary">{openCount}</Chip>
                <Tabs.Indicator />
              </Tabs.Tab>
              <Tabs.Tab id="done" className="whitespace-nowrap">
                已完成 <Chip className="scale-90" variant="secondary">{doneCount}</Chip>
                <Tabs.Indicator />
              </Tabs.Tab>
            </Tabs.List>
          </Tabs.ListContainer>
        </Tabs>
        <Input
          placeholder="按关键词筛选"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          className="w-56"
        />
      </div>

      {error ? (
        <p className="rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-sm text-danger">
          {error}
        </p>
      ) : null}

      {tasksQuery.isLoading ? (
        <div className="space-y-3">
          {[0, 1, 2].map((i) => (
            <div key={i} className="h-16 animate-pulse rounded-2xl bg-surface ring-1 ring-border/60" />
          ))}
        </div>
      ) : visible.length === 0 ? (
        <div className="flex flex-col items-center gap-3 rounded-2xl border border-dashed border-border py-16 text-center">
          <div className="flex size-12 items-center justify-center rounded-2xl bg-surface text-muted">
            <InboxIcon className="size-6" />
          </div>
          <p className="text-sm text-muted">
            {query ? "没有匹配的任务" : filter === "done" ? "还没有完成的任务" : "这里空空如也"}
          </p>
        </div>
      ) : (
        <ul className="space-y-3">
          {visible.map((task) => (
            <li key={task.id}>
              <div className="rounded-2xl border border-border bg-surface shadow-[0_1px_2px_rgba(0,0,0,0.03)] transition hover:shadow-[0_2px_8px_rgba(0,0,0,0.05)]">
                <TaskRow
                  task={task}
                  onUpdate={updateMutation.mutate}
                  onDelete={() => remove(task)}
                  onRename={() => rename(task)}
                  onAddSubtask={() => addSubtask(task)}
                />
                {task.subtasks?.length ? (
                  <ul className="space-y-1 border-t border-border/70 px-4 py-2.5 pl-12">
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
              </div>
            </li>
          ))}
        </ul>
      )}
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
    <div className={`group flex items-center gap-3 ${compact ? "py-1.5" : "px-4 py-3"}`}>
      <Checkboxish
        checked={task.done}
        onToggle={() => onUpdate({ id: task.id, patch: { done: !task.done } })}
      />
      <span
        className={`min-w-0 flex-1 break-words text-sm leading-6 transition ${
          task.done ? "text-muted line-through" : ""
        }`}
      >
        {task.title}
        <span className="ml-2 select-none text-xs text-muted/70">#{task.id}</span>
      </span>
      <div className="flex items-center gap-0.5 opacity-0 transition group-hover:opacity-100 focus-within:opacity-100">
        {onAddSubtask ? (
          <Tooltip>
            <Button isIconOnly size="sm" variant="ghost" aria-label="添加子任务" onPress={onAddSubtask}>
              <SubtaskIcon className="size-4" />
            </Button>
            <Tooltip.Content>添加子任务</Tooltip.Content>
          </Tooltip>
        ) : null}
        <Tooltip>
          <Button isIconOnly size="sm" variant="ghost" aria-label="改名" onPress={onRename}>
            <PencilIcon className="size-4" />
          </Button>
          <Tooltip.Content>改名</Tooltip.Content>
        </Tooltip>
        <Tooltip>
          <Button
            isIconOnly
            size="sm"
            variant="ghost"
            aria-label="删除"
            className="text-danger hover:bg-danger/10"
            onPress={onDelete}
          >
            <TrashIcon className="size-4" />
          </Button>
          <Tooltip.Content>删除</Tooltip.Content>
        </Tooltip>
      </div>
    </div>
  );
}

// Thin wrapper so the task row gets HeroUI's polished checkbox visuals while
// keeping plain-span layout for the title.
function Checkboxish({ checked, onToggle }: { checked: boolean; onToggle: () => void }) {
  return (
    <Checkbox isSelected={checked} onChange={onToggle} aria-label="标记完成">
      <Checkbox.Content>
        <Checkbox.Control>
          <Checkbox.Indicator />
        </Checkbox.Control>
      </Checkbox.Content>
    </Checkbox>
  );
}
