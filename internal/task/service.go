package task

import (
	"context"
	"database/sql"
	"strings"
)

// Service stores tasks in SQLite.
type Service struct {
	db *sql.DB
}

// NewService builds a task service on the given database.
func NewService(db *sql.DB) *Service { return &Service{db: db} }

// Create inserts a new task with the given title.
func (s *Service) Create(ctx context.Context, title string) (*Task, error) {
	title, err := NormalizeTitle(title)
	if err != nil {
		return nil, err
	}
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO tasks (title, done, created_at, updated_at) VALUES (?, 0, ?, ?)`,
		title, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Task{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}, nil
}

// List returns tasks, incomplete first, most recently updated first.
// A non-empty query filters by case-insensitive title substring.
func (s *Service) List(ctx context.Context, query string) ([]Task, error) {
	q := strings.TrimSpace(query)
	sqlStr := `SELECT id, title, done, created_at, updated_at FROM tasks`
	args := []any{}
	if q != "" {
		sqlStr += ` WHERE title LIKE ? ESCAPE '\'`
		args = append(args, "%"+escapeLike(q)+"%")
	}
	sqlStr += ` ORDER BY done ASC, updated_at DESC`
	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []Task{}
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

// Get returns one task by id.
func (s *Service) Get(ctx context.Context, id int64) (*Task, error) {
	var t Task
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, done, created_at, updated_at FROM tasks WHERE id = ?`, id,
	).Scan(&t.ID, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Update modifies title and/or done. Nil fields are left unchanged.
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

// Delete removes a task permanently. It reports ErrNotFound when the task
// does not exist.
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

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return v
}
