package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Service owns task writes. Every mutation runs in one SQLite transaction and
// appends an audit row in the same transaction.
type Service struct {
	db *sql.DB
}

// NewService builds a Service over an open database.
func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Create allocates the next T-number and inserts a task.
func (s *Service) Create(ctx context.Context, in CreateInput, actor string) (*Task, error) {
	title, err := validText("title", in.Title, MaxTitle, true)
	if err != nil {
		return nil, err
	}
	nextStep, err := validText("next_step", in.NextStep, MaxNextStep, false)
	if err != nil {
		return nil, err
	}
	status := in.Status
	if status == "" {
		status = StatusTodo
	}
	if status != StatusTodo && status != StatusActive {
		return nil, &ValidationError{Field: "status", Message: "status must be todo or active on create"}
	}
	actor, err = validActor(actor)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	seq, err := allocSeq(ctx, tx)
	if err != nil {
		return nil, err
	}
	now := Now()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO tasks (seq, title, status, next_step, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 0, ?, ?)`,
		seq, title, status, nextStep, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := writeAudit(ctx, tx, &id, "created", fmt.Sprintf("创建任务「%s」", title), actor, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Task{
		ID:        id,
		Seq:       seq,
		Ref:       taskRef(seq),
		Title:     title,
		Status:    status,
		NextStep:  nextStep,
		CreatedAt: now,
		UpdatedAt: now,
		Subtasks:  []Subtask{},
	}, nil
}

// Get returns a task with its subtasks. Deleted tasks are still readable so
// clients can offer restore.
func (s *Service) Get(ctx context.Context, ref string) (*Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	t, err := loadTask(ctx, tx, ref, true)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// GetByID returns a task by its internal numeric id. Unlike Get, it never
// interprets the value as a T-number, which matters after a task is deleted
// and its seq and id no longer line up with client-visible refs.
func (s *Service) GetByID(ctx context.Context, id int64) (*Task, error) {
	if id <= 0 {
		return nil, ErrNotFound
	}
	return loadTaskByID(ctx, s.db, id, true)
}

// List returns tasks filtered by status, free text and updated_since.
func (s *Service) List(ctx context.Context, f ListFilter) ([]Task, error) {
	where := []string{"1=1"}
	args := make([]any, 0, 4)
	if !f.IncludeDeleted {
		where = append(where, "t.deleted_at IS NULL")
	}
	if f.Status != "" {
		if !f.Status.Valid() {
			return nil, &ValidationError{Field: "status", Message: "invalid status"}
		}
		where = append(where, "t.status = ?")
		args = append(args, string(f.Status))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		if utf8.RuneCountInString(q) > MaxQueryLength {
			return nil, &ValidationError{
				Field:   "q",
				Message: fmt.Sprintf("q must be at most %d characters", MaxQueryLength),
			}
		}
		where = append(where, "(instr(lower(t.title), lower(?)) > 0 OR instr(lower(t.next_step), lower(?)) > 0)")
		args = append(args, q, q)
	}
	if f.UpdatedSince != "" {
		since, err := NormalizeTimestamp(f.UpdatedSince)
		if err != nil {
			return nil, err
		}
		where = append(where, "t.updated_at >= ?")
		args = append(args, since)
	}

	query := `SELECT t.id, t.seq, t.title, t.status, t.next_step, t.blocked_reason,
	                 t.cancel_reason, t.sort_order, t.created_at, t.updated_at,
	                 t.completed_at, t.deleted_at,
	                 COALESCE(sc.total, 0), COALESCE(sc.done_count, 0)
	          FROM tasks t
	          LEFT JOIN (
	              SELECT task_id, COUNT(*) AS total,
	                     SUM(CASE WHEN done = 1 THEN 1 ELSE 0 END) AS done_count
	              FROM subtasks GROUP BY task_id
	          ) sc ON sc.task_id = t.id
	          WHERE ` + strings.Join(where, " AND ") + `
	          ORDER BY t.sort_order ASC, t.seq ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Task, 0, 16)
	for rows.Next() {
		var t Task
		var status string
		var completed, deleted sql.NullString
		if err := rows.Scan(
			&t.ID, &t.Seq, &t.Title, &status, &t.NextStep, &t.BlockedReason,
			&t.CancelReason, &t.SortOrder, &t.CreatedAt, &t.UpdatedAt,
			&completed, &deleted, &t.SubtaskTotal, &t.SubtaskDone,
		); err != nil {
			return nil, err
		}
		t.Status = Status(status)
		t.Ref = taskRef(t.Seq)
		t.CompletedAt = nullStringPtr(completed)
		t.DeletedAt = nullStringPtr(deleted)
		out = append(out, t)
	}
	return out, rows.Err()
}

// Update patches editable fields. Status may only move between active and todo;
// done/cancelled go through Complete/Cancel so the confirmation rules hold.
func (s *Service) Update(ctx context.Context, ref string, in UpdateInput, actor string) (*Task, error) {
	actor, err := validActor(actor)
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
	if in.ExpectedUpdatedAt != nil && *in.ExpectedUpdatedAt != "" && *in.ExpectedUpdatedAt != t.UpdatedAt {
		return nil, ErrStale
	}

	changes := make([]string, 0, 4)
	if in.Title != nil {
		v, err := validText("title", *in.Title, MaxTitle, true)
		if err != nil {
			return nil, err
		}
		if v != t.Title {
			t.Title = v
			changes = append(changes, "标题")
		}
	}
	if in.NextStep != nil {
		v, err := validText("next_step", *in.NextStep, MaxNextStep, false)
		if err != nil {
			return nil, err
		}
		if v != t.NextStep {
			t.NextStep = v
			changes = append(changes, "下一步")
		}
	}
	if in.SortOrder != nil && *in.SortOrder != t.SortOrder {
		t.SortOrder = *in.SortOrder
		changes = append(changes, "排序")
	}
	if in.Status != nil {
		st := *in.Status
		if !st.Valid() {
			return nil, &ValidationError{Field: "status", Message: "invalid status"}
		}
		if st != t.Status {
			if st != StatusActive && st != StatusTodo {
				return nil, &ValidationError{
					Field:   "status",
					Message: "use /complete or /cancel to change done or cancelled",
				}
			}
			if t.Status != StatusActive && t.Status != StatusTodo {
				return nil, ErrConflict
			}
			changes = append(changes, fmt.Sprintf("状态 %s → %s", t.Status, st))
			t.Status = st
		}
	}

	if len(changes) > 0 {
		t.UpdatedAt = nextTimestamp(t.UpdatedAt)
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET title = ?, next_step = ?, status = ?, sort_order = ?, updated_at = ? WHERE id = ?`,
			t.Title, t.NextStep, t.Status, t.SortOrder, t.UpdatedAt, t.ID,
		); err != nil {
			return nil, err
		}
		if err := writeAudit(ctx, tx, &t.ID, "updated", "修改："+strings.Join(changes, "、"), actor, t.UpdatedAt); err != nil {
			return nil, err
		}
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Complete marks a task done. If open subtasks exist, force must be true;
// otherwise OpenSubtasksError is returned and nothing is written.
func (s *Service) Complete(ctx context.Context, ref string, force bool, actor string) (*Task, error) {
	actor, err := validActor(actor)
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
	if t.Status == StatusCancelled {
		return nil, ErrConflict
	}
	if t.Status == StatusDone {
		if err := loadSubtasks(ctx, tx, t); err != nil {
			return nil, err
		}
		return t, nil
	}

	open, err := countOpenSubtasks(ctx, tx, t.ID)
	if err != nil {
		return nil, err
	}
	if open > 0 && !force {
		return nil, &OpenSubtasksError{Count: open}
	}

	now := nextTimestamp(t.UpdatedAt)
	completed := now
	t.Status = StatusDone
	t.CompletedAt = &completed
	t.BlockedReason = ""
	t.UpdatedAt = now
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET status = 'done', completed_at = ?, blocked_reason = '', updated_at = ? WHERE id = ?`,
		now, now, t.ID,
	); err != nil {
		return nil, err
	}
	detail := "完成"
	if open > 0 {
		detail = fmt.Sprintf("完成（含未完成子任务 %d 条，已确认）", open)
	}
	if err := writeAudit(ctx, tx, &t.ID, "completed", detail, actor, now); err != nil {
		return nil, err
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Block records a blocking reason without changing the status.
func (s *Service) Block(ctx context.Context, ref, reason, actor string) (*Task, error) {
	actor, err := validActor(actor)
	if err != nil {
		return nil, err
	}
	reason, err = validText("reason", reason, MaxReason, true)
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
	if t.BlockedReason != reason {
		now := nextTimestamp(t.UpdatedAt)
		t.BlockedReason = reason
		t.UpdatedAt = now
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET blocked_reason = ?, updated_at = ? WHERE id = ?`,
			reason, now, t.ID,
		); err != nil {
			return nil, err
		}
		if err := writeAudit(ctx, tx, &t.ID, "blocked", "受阻："+reason, actor, now); err != nil {
			return nil, err
		}
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Unblock clears the blocking reason.
func (s *Service) Unblock(ctx context.Context, ref, actor string) (*Task, error) {
	actor, err := validActor(actor)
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
	if t.BlockedReason != "" {
		now := nextTimestamp(t.UpdatedAt)
		t.BlockedReason = ""
		t.UpdatedAt = now
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET blocked_reason = '', updated_at = ? WHERE id = ?`,
			now, t.ID,
		); err != nil {
			return nil, err
		}
		if err := writeAudit(ctx, tx, &t.ID, "unblocked", "解除受阻", actor, now); err != nil {
			return nil, err
		}
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Cancel closes a task as cancelled and records the reason.
func (s *Service) Cancel(ctx context.Context, ref, reason, actor string) (*Task, error) {
	actor, err := validActor(actor)
	if err != nil {
		return nil, err
	}
	reason, err = validText("reason", reason, MaxReason, true)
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
	if t.Status == StatusDone {
		return nil, ErrConflict
	}
	if t.Status == StatusCancelled && t.CancelReason == reason {
		if err := loadSubtasks(ctx, tx, t); err != nil {
			return nil, err
		}
		return t, nil
	}

	now := nextTimestamp(t.UpdatedAt)
	t.Status = StatusCancelled
	t.CancelReason = reason
	t.BlockedReason = ""
	t.CompletedAt = nil
	t.UpdatedAt = now
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET status = 'cancelled', cancel_reason = ?, blocked_reason = '',
		 completed_at = NULL, updated_at = ? WHERE id = ?`,
		reason, now, t.ID,
	); err != nil {
		return nil, err
	}
	if err := writeAudit(ctx, tx, &t.ID, "cancelled", "取消："+reason, actor, now); err != nil {
		return nil, err
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Reopen returns a done or cancelled task to the todo state. It clears the
// terminal markers so the task can be worked on again; subtask checkboxes are
// untouched. Reopening a deleted task is not allowed (restore first).
func (s *Service) Reopen(ctx context.Context, ref, actor string) (*Task, error) {
	actor, err := validActor(actor)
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
	if t.Status != StatusDone && t.Status != StatusCancelled {
		return nil, ErrConflict
	}

	previous := t.Status
	now := nextTimestamp(t.UpdatedAt)
	t.Status = StatusTodo
	t.CompletedAt = nil
	t.CancelReason = ""
	t.BlockedReason = ""
	t.UpdatedAt = now
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET status = 'todo', completed_at = NULL, cancel_reason = '',
		 blocked_reason = '', updated_at = ? WHERE id = ?`,
		now, t.ID,
	); err != nil {
		return nil, err
	}
	if err := writeAudit(ctx, tx, &t.ID, "reopened",
		fmt.Sprintf("重新打开（原状态 %s）", previous), actor, now); err != nil {
		return nil, err
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Delete soft-deletes a task. The T-number is never reused.
func (s *Service) Delete(ctx context.Context, ref, actor string) error {
	return s.DeleteWithReason(ctx, ref, "", actor)
}

// DeleteWithReason soft-deletes a task and records why. The HTTP path leaves
// the reason empty; AI tools pass the user's stated reason.
func (s *Service) DeleteWithReason(ctx context.Context, ref, reason, actor string) error {
	actor, err := validActor(actor)
	if err != nil {
		return err
	}
	reason, err = validText("reason", reason, MaxReason, false)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := loadTask(ctx, tx, ref, false)
	if err != nil {
		return err
	}
	if t.DeletedAt != nil {
		return nil
	}
	now := nextTimestamp(t.UpdatedAt)
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET deleted_at = ?, updated_at = ? WHERE id = ?`,
		now, now, t.ID,
	); err != nil {
		return err
	}
	detail := "删除"
	if reason != "" {
		detail = "删除：" + reason
	}
	if err := writeAudit(ctx, tx, &t.ID, "deleted", detail, actor, now); err != nil {
		return err
	}
	return tx.Commit()
}

// Restore clears the soft-delete marker.
func (s *Service) Restore(ctx context.Context, ref, actor string) (*Task, error) {
	actor, err := validActor(actor)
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
		now := nextTimestamp(t.UpdatedAt)
		t.DeletedAt = nil
		t.UpdatedAt = now
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET deleted_at = NULL, updated_at = ? WHERE id = ?`,
			now, t.ID,
		); err != nil {
			return nil, err
		}
		if err := writeAudit(ctx, tx, &t.ID, "restored", "恢复", actor, now); err != nil {
			return nil, err
		}
	}
	if err := loadSubtasks(ctx, tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return t, nil
}

// Purge permanently removes a task that is already soft-deleted. Its subtasks
// are deleted with it. Audit history is kept, detached from the deleted task,
// and a final "purged" entry records the irreversible action. T-numbers are
// never reused.
func (s *Service) Purge(ctx context.Context, ref, actor string) error {
	actor, err := validActor(actor)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := loadTask(ctx, tx, ref, false)
	if err != nil {
		return err
	}
	if t.DeletedAt == nil {
		return ErrConflict
	}
	now := nextTimestamp(t.UpdatedAt)
	if _, err := tx.ExecContext(ctx,
		`UPDATE audit_logs SET task_id = NULL WHERE task_id = ?`, t.ID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subtasks WHERE task_id = ?`, t.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, t.ID); err != nil {
		return err
	}
	if err := writeAudit(ctx, tx, nil, "purged",
		fmt.Sprintf("永久删除 %s「%s」", t.Ref, t.Title), actor, now); err != nil {
		return err
	}
	return tx.Commit()
}

func loadTask(ctx context.Context, q dbtx, ref string, withSubtasks bool) (*Task, error) {
	id, err := resolveTaskID(ctx, q, ref)
	if err != nil {
		return nil, err
	}
	return loadTaskByID(ctx, q, id, withSubtasks)
}

func loadTaskByID(ctx context.Context, q dbtx, id int64, withSubtasks bool) (*Task, error) {
	var t Task
	var status string
	var completed, deleted sql.NullString
	err := q.QueryRowContext(ctx,
		`SELECT id, seq, title, status, next_step, blocked_reason, cancel_reason,
		        sort_order, created_at, updated_at, completed_at, deleted_at
		 FROM tasks WHERE id = ?`, id,
	).Scan(
		&t.ID, &t.Seq, &t.Title, &status, &t.NextStep, &t.BlockedReason,
		&t.CancelReason, &t.SortOrder, &t.CreatedAt, &t.UpdatedAt, &completed, &deleted,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Status = Status(status)
	t.Ref = taskRef(t.Seq)
	t.CompletedAt = nullStringPtr(completed)
	t.DeletedAt = nullStringPtr(deleted)
	if withSubtasks {
		if err := loadSubtasks(ctx, q, &t); err != nil {
			return nil, err
		}
	}
	return &t, nil
}

func loadSubtasks(ctx context.Context, q dbtx, t *Task) error {
	rows, err := q.QueryContext(ctx,
		`SELECT id, task_id, title, done, sort_order
		 FROM subtasks WHERE task_id = ? ORDER BY sort_order ASC, id ASC`, t.ID,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	t.Subtasks = make([]Subtask, 0, 4)
	t.SubtaskTotal = 0
	t.SubtaskDone = 0
	for rows.Next() {
		var st Subtask
		var done int
		if err := rows.Scan(&st.ID, &st.TaskID, &st.Title, &done, &st.SortOrder); err != nil {
			return err
		}
		st.Done = done != 0
		t.Subtasks = append(t.Subtasks, st)
		t.SubtaskTotal++
		if st.Done {
			t.SubtaskDone++
		}
	}
	return rows.Err()
}

func countOpenSubtasks(ctx context.Context, q dbtx, taskID int64) (int, error) {
	var n int
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM subtasks WHERE task_id = ? AND done = 0`, taskID,
	).Scan(&n)
	return n, err
}

func allocSeq(ctx context.Context, q dbtx) (int64, error) {
	var raw string
	if err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'task_seq'`).Scan(&raw); err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		n = 0
	}
	n++
	if _, err := q.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = 'task_seq'`, strconv.FormatInt(n, 10)); err != nil {
		return 0, err
	}
	return n, nil
}

// resolveTaskID accepts T009, 9 (preferring seq) and the internal numeric id.
func resolveTaskID(ctx context.Context, q dbtx, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, ErrNotFound
	}
	if ref[0] == 'T' || ref[0] == 't' {
		n, err := strconv.ParseInt(ref[1:], 10, 64)
		if err != nil || n <= 0 {
			return 0, ErrNotFound
		}
		return taskIDBySeq(ctx, q, n)
	}
	n, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || n <= 0 {
		return 0, ErrNotFound
	}
	id, err := taskIDBySeq(ctx, q, n)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	var byID int64
	err = q.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id = ?`, n).Scan(&byID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return byID, err
}

func taskIDBySeq(ctx context.Context, q dbtx, seq int64) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM tasks WHERE seq = ?`, seq).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func writeAudit(ctx context.Context, q dbtx, taskID *int64, action, detail, actor, at string) error {
	runes := []rune(detail)
	if len(runes) > auditDetailMaxRunes {
		detail = string(runes[:auditDetailMaxRunes])
	}
	var id any
	if taskID != nil {
		id = *taskID
	}
	_, err := q.ExecContext(ctx,
		`INSERT INTO audit_logs (task_id, action, detail, actor, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, action, detail, actor, at,
	)
	return err
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}
