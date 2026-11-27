import { STATUS_LABELS, type TaskStatus } from "../lib/api";

const STYLES: Record<TaskStatus, string> = {
  active: "bg-success-soft text-success-soft-foreground",
  todo: "bg-warning-soft text-warning-soft-foreground",
  done: "bg-accent-soft text-accent-soft-foreground",
  cancelled: "bg-surface-tertiary text-muted",
};

export default function StatusPill({ status }: { status: TaskStatus }) {
  return (
    <span
      className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${STYLES[status]}`}
    >
      {STATUS_LABELS[status]}
    </span>
  );
}
