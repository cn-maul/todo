import { Link } from "react-router";
import type { TaskSummary } from "../lib/api";
import StatusPill from "./StatusPill";

export default function TaskCard({ task }: { task: TaskSummary }) {
  const progress = task.subtask_total > 0 ? `${task.subtask_done}/${task.subtask_total}` : null;
  const muted = task.status === "done" || task.status === "cancelled";

  return (
    <Link
      to={`/tasks/${task.ref}`}
      className="block rounded-xl border border-border bg-surface p-4 transition hover:border-accent/40 hover:bg-surface-secondary"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-xs text-muted">{task.ref}</span>
            <StatusPill status={task.status} />
            {task.blocked_reason ? (
              <span className="rounded-full bg-danger-soft px-2 py-0.5 text-xs text-danger-soft-foreground">
                受阻：{task.blocked_reason}
              </span>
            ) : null}
          </div>
          <h3 className={`mt-1.5 truncate text-base font-medium ${muted ? "text-muted" : ""}`}>
            {task.title}
          </h3>
          {task.next_step ? (
            <p className="mt-1 line-clamp-1 text-sm text-muted">下一步：{task.next_step}</p>
          ) : null}
          {task.status === "cancelled" && task.cancel_reason ? (
            <p className="mt-1 line-clamp-1 text-sm text-muted">原因：{task.cancel_reason}</p>
          ) : null}
        </div>
        {progress ? (
          <span
            className="shrink-0 rounded-full border border-border px-2 py-0.5 text-xs tabular-nums text-muted"
            title="已完成子任务 / 全部子任务"
          >
            {progress}
          </span>
        ) : null}
      </div>
    </Link>
  );
}
