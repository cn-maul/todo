package httpapi

import "github.com/cn-maul/todo/internal/task"

type subtaskJSON struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Done      bool   `json:"done"`
	SortOrder int    `json:"sort_order"`
}

type taskSummaryJSON struct {
	ID            int64       `json:"id"`
	Ref           string      `json:"ref"`
	Title         string      `json:"title"`
	Status        task.Status `json:"status"`
	NextStep      string      `json:"next_step"`
	BlockedReason string      `json:"blocked_reason"`
	CancelReason  string      `json:"cancel_reason"`
	SubtaskTotal  int         `json:"subtask_total"`
	SubtaskDone   int         `json:"subtask_done"`
	CreatedAt     string      `json:"created_at"`
	UpdatedAt     string      `json:"updated_at"`
	CompletedAt   *string     `json:"completed_at"`
	DeletedAt     *string     `json:"deleted_at"`
}

type taskJSON struct {
	taskSummaryJSON
	Subtasks []subtaskJSON `json:"subtasks"`
}

type taskListJSON struct {
	Items      []taskSummaryJSON `json:"items"`
	Count      int               `json:"count"`
	ServerTime string            `json:"server_time"`
}

type auditLogJSON struct {
	ID        int64  `json:"id"`
	TaskID    *int64 `json:"task_id"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}

type auditLogListJSON struct {
	Items   []auditLogJSON `json:"items"`
	Count   int            `json:"count"`
	HasMore bool           `json:"has_more"`
}

func toSubtaskJSON(st task.Subtask) subtaskJSON {
	return subtaskJSON{
		ID:        st.ID,
		Title:     st.Title,
		Done:      st.Done,
		SortOrder: st.SortOrder,
	}
}

func toTaskSummaryJSON(t task.Task) taskSummaryJSON {
	return taskSummaryJSON{
		ID:            t.ID,
		Ref:           t.Ref,
		Title:         t.Title,
		Status:        t.Status,
		NextStep:      t.NextStep,
		BlockedReason: t.BlockedReason,
		CancelReason:  t.CancelReason,
		SubtaskTotal:  t.SubtaskTotal,
		SubtaskDone:   t.SubtaskDone,
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
		CompletedAt:   t.CompletedAt,
		DeletedAt:     t.DeletedAt,
	}
}

func toTaskJSON(t task.Task) taskJSON {
	out := taskJSON{
		taskSummaryJSON: toTaskSummaryJSON(t),
		Subtasks:        make([]subtaskJSON, 0, len(t.Subtasks)),
	}
	for _, st := range t.Subtasks {
		out.Subtasks = append(out.Subtasks, toSubtaskJSON(st))
	}
	return out
}

func toAuditLogJSON(l task.AuditLog) auditLogJSON {
	return auditLogJSON{
		ID:        l.ID,
		TaskID:    l.TaskID,
		Action:    l.Action,
		Detail:    l.Detail,
		Actor:     l.Actor,
		CreatedAt: l.CreatedAt,
	}
}
