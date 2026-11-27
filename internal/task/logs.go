package task

import (
	"context"
	"database/sql"
	"strings"
)

// Logs returns audit entries newest first, optionally scoped to one task.
func (s *Service) Logs(ctx context.Context, f LogFilter) ([]AuditLog, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLogLimit
	}
	if limit > MaxLogLimit {
		limit = MaxLogLimit
	}

	where := []string{"1=1"}
	args := make([]any, 0, 3)
	if f.TaskRef != "" {
		id, err := resolveTaskID(ctx, s.db, f.TaskRef)
		if err != nil {
			return nil, err
		}
		where = append(where, "task_id = ?")
		args = append(args, id)
	}
	if f.Before > 0 {
		where = append(where, "id < ?")
		args = append(args, f.Before)
	}
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, task_id, action, detail, actor, created_at
		 FROM audit_logs
		 WHERE `+strings.Join(where, " AND ")+`
		 ORDER BY id DESC LIMIT ?`, args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AuditLog, 0, 16)
	for rows.Next() {
		var l AuditLog
		var taskID sql.NullInt64
		if err := rows.Scan(&l.ID, &taskID, &l.Action, &l.Detail, &l.Actor, &l.CreatedAt); err != nil {
			return nil, err
		}
		if taskID.Valid {
			id := taskID.Int64
			l.TaskID = &id
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
