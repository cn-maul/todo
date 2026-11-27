package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// AddSubtask appends a checklist item to an open task.
func (s *Service) AddSubtask(ctx context.Context, ref string, in SubtaskInput, actor string) (*Subtask, error) {
	actor, err := validActor(actor)
	if err != nil {
		return nil, err
	}
	title, err := validText("title", in.Title, MaxSubtaskTitle, true)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := loadTask(ctx, tx, ref, false)
	if err != nil {
		return nil, err
	}
	if t.DeletedAt != nil {
		return nil, ErrConflict
	}
	if t.Status != StatusActive && t.Status != StatusTodo {
		return nil, ErrConflict
	}

	var count int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM subtasks WHERE task_id = ?`, t.ID,
	).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxSubtasksPerTask {
		return nil, ErrSubtaskLimit
	}

	sortOrder := 0
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	} else {
		var max sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			`SELECT MAX(sort_order) FROM subtasks WHERE task_id = ?`, t.ID,
		).Scan(&max); err != nil {
			return nil, err
		}
		if max.Valid {
			sortOrder = int(max.Int64) + 1
		}
	}

	now := nextTimestamp(t.UpdatedAt)
	res, err := tx.ExecContext(ctx,
		`INSERT INTO subtasks (task_id, title, done, sort_order, created_at, updated_at)
		 VALUES (?, ?, 0, ?, ?, ?)`,
		t.ID, title, sortOrder, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, t.ID,
	); err != nil {
		return nil, err
	}
	if err := writeAudit(ctx, tx, &t.ID, "subtask_created", fmt.Sprintf("添加子任务「%s」", title), actor, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Subtask{
		ID:        id,
		TaskID:    t.ID,
		Title:     title,
		SortOrder: sortOrder,
	}, nil
}

// UpdateSubtask edits, ticks or reorders a checklist item.
func (s *Service) UpdateSubtask(ctx context.Context, id int64, in SubtaskUpdate, actor string) (*Subtask, error) {
	actor, err := validActor(actor)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	st, t, err := loadSubtask(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if t.DeletedAt != nil {
		return nil, ErrConflict
	}
	if t.Status != StatusActive && t.Status != StatusTodo {
		return nil, ErrConflict
	}

	changes := make([]string, 0, 3)
	action := "subtask_updated"
	if in.Title != nil {
		v, err := validText("title", *in.Title, MaxSubtaskTitle, true)
		if err != nil {
			return nil, err
		}
		if v != st.Title {
			st.Title = v
			changes = append(changes, "标题")
		}
	}
	if in.Done != nil && *in.Done != st.Done {
		st.Done = *in.Done
		if st.Done {
			action = "subtask_completed"
			changes = append(changes, "勾选")
		} else {
			action = "subtask_reopened"
			changes = append(changes, "取消勾选")
		}
	}
	if in.SortOrder != nil && *in.SortOrder != st.SortOrder {
		st.SortOrder = *in.SortOrder
		changes = append(changes, "排序")
	}
	if len(changes) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return st, nil
	}

	now := nextTimestamp(t.UpdatedAt)
	if _, err := tx.ExecContext(ctx,
		`UPDATE subtasks SET title = ?, done = ?, sort_order = ?, updated_at = ? WHERE id = ?`,
		st.Title, boolToInt(st.Done), st.SortOrder, now, st.ID,
	); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, st.TaskID,
	); err != nil {
		return nil, err
	}

	var detail string
	switch action {
	case "subtask_completed":
		detail = fmt.Sprintf("子任务「%s」勾选", st.Title)
	case "subtask_reopened":
		detail = fmt.Sprintf("子任务「%s」取消勾选", st.Title)
	default:
		detail = fmt.Sprintf("修改子任务「%s」：%s", st.Title, strings.Join(changes, "、"))
	}
	if err := writeAudit(ctx, tx, &st.TaskID, action, detail, actor, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return st, nil
}

// DeleteSubtask removes one checklist item.
func (s *Service) DeleteSubtask(ctx context.Context, id int64, actor string) error {
	actor, err := validActor(actor)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	st, t, err := loadSubtask(ctx, tx, id)
	if err != nil {
		return err
	}
	if t.DeletedAt != nil {
		return ErrConflict
	}
	if t.Status != StatusActive && t.Status != StatusTodo {
		return ErrConflict
	}

	now := nextTimestamp(t.UpdatedAt)
	if _, err := tx.ExecContext(ctx, `DELETE FROM subtasks WHERE id = ?`, st.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, st.TaskID,
	); err != nil {
		return err
	}
	if err := writeAudit(ctx, tx, &st.TaskID, "subtask_deleted", fmt.Sprintf("删除子任务「%s」", st.Title), actor, now); err != nil {
		return err
	}
	return tx.Commit()
}

func loadSubtask(ctx context.Context, q dbtx, id int64) (*Subtask, *Task, error) {
	var st Subtask
	var done int
	var status string
	var deleted sql.NullString
	var taskUpdated string
	var taskID int64
	err := q.QueryRowContext(ctx,
		`SELECT s.id, s.task_id, s.title, s.done, s.sort_order,
		        t.status, t.deleted_at, t.updated_at
		 FROM subtasks s JOIN tasks t ON t.id = s.task_id
		 WHERE s.id = ?`, id,
	).Scan(
		&st.ID, &taskID, &st.Title, &done, &st.SortOrder,
		&status, &deleted, &taskUpdated,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	st.TaskID = taskID
	st.Done = done != 0
	t := &Task{
		ID:        taskID,
		Status:    Status(status),
		DeletedAt: nullStringPtr(deleted),
		UpdatedAt: taskUpdated,
	}
	return &st, t, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
