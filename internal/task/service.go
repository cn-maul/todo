package task

import (
	"context"
	"database/sql"
	"strings"
)

// Service stores tasks (two levels) in SQLite.
type Service struct {
	db *sql.DB
}

// NewService builds a task service on the given database.
func NewService(db *sql.DB) *Service { return &Service{db: db} }

// Create inserts a task. When parentID is non-nil it becomes a subtask of
// that task; nesting beyond two levels is rejected.
func (s *Service) Create(ctx context.Context, title string, parentID *int64) (*Task, error) {
	title, err := NormalizeTitle(title)
	if err != nil {
		return nil, err
	}
	if parentID != nil {
		parent, err := s.Get(ctx, *parentID)
		if err != nil {
			return nil, err
		}
		if parent.ParentID != nil {
			return nil, ErrDepthLimit
		}
	}
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO tasks (parent_id, title, done, created_at, updated_at) VALUES (?, ?, 0, ?, ?)`,
		parentID, title, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Task{ID: id, ParentID: parentID, Title: title, CreatedAt: now, UpdatedAt: now}, nil
}

// List returns top-level tasks with their subtasks nested, incomplete
// first, most recently updated first. A non-empty query filters by
// case-insensitive title substring (parents only).
func (s *Service) List(ctx context.Context, query string) ([]Task, error) {
	q := strings.TrimSpace(query)
	sqlStr := `SELECT id, parent_id, title, done, created_at, updated_at FROM tasks WHERE parent_id IS NULL`
	args := []any{}
	if q != "" {
		sqlStr += ` AND title LIKE ? ESCAPE '\'`
		args = append(args, "%"+escapeLike(q)+"%")
	}
	sqlStr += ` ORDER BY done ASC, updated_at DESC`
	parents, err := s.queryTasks(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}

	for i := range parents {
		subtasks, err := s.listChildren(ctx, parents[i].ID)
		if err != nil {
			return nil, err
		}
		if len(subtasks) > 0 {
			parents[i].Subtasks = subtasks
		}
	}
	return parents, nil
}

// Get returns one task by id, with subtasks for top-level tasks.
func (s *Service) Get(ctx context.Context, id int64) (*Task, error) {
	tasks, err := s.queryTasks(ctx,
		`SELECT id, parent_id, title, done, created_at, updated_at FROM tasks WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, ErrNotFound
	}
	t := tasks[0]
	if t.ParentID == nil {
		subtasks, err := s.listChildren(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if len(subtasks) > 0 {
			t.Subtasks = subtasks
		}
	}
	return &t, nil
}

// Update modifies title and/or done. Nil fields are left unchanged.
// Marking a parent done is rejected while any subtask is unfinished.
func (s *Service) Update(ctx context.Context, id int64, title *string, done *bool) (*Task, error) {
	sets := []string{}
	args := []any{}
	if title != nil {
		v, err := NormalizeTitle(*title)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "title = ?")
		args = append(args, v)
	}
	if done != nil {
		if *done {
			open, err := s.countOpenSubtasks(ctx, id)
			if err != nil {
				return nil, err
			}
			if open > 0 {
				return nil, &OpenSubtasksError{Count: open}
			}
		}
		sets = append(sets, "done = ?")
		args = append(args, *done)
	}
	if len(sets) == 0 {
		return s.Get(ctx, id)
	}
	sets = append(sets, "updated_at = ?")
	args = append(args, Now())
	args = append(args, id)

	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes a task permanently, cascading to its subtasks. It reports
// ErrNotFound when the task does not exist.
func (s *Service) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// countOpenSubtasks counts unfinished subtasks of a parent task.
func (s *Service) countOpenSubtasks(ctx context.Context, parentID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tasks WHERE parent_id = ? AND done = 0`, parentID,
	).Scan(&n)
	return n, err
}

func (s *Service) listChildren(ctx context.Context, parentID int64) ([]Task, error) {
	return s.queryTasks(ctx,
		`SELECT id, parent_id, title, done, created_at, updated_at
		 FROM tasks WHERE parent_id = ? ORDER BY id ASC`, parentID)
}

func (s *Service) queryTasks(ctx context.Context, sqlStr string, args ...any) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []Task{}
	for rows.Next() {
		var t Task
		var parent sql.NullInt64
		if err := rows.Scan(&t.ID, &parent, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		if parent.Valid {
			v := parent.Int64
			t.ParentID = &v
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return v
}
