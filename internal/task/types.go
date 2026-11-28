// Package task implements the task/subtask domain: validation, the state
// machine, numbering and the append-only audit log.
package task

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Status is a task lifecycle state.
type Status string

const (
	StatusActive    Status = "active"
	StatusTodo      Status = "todo"
	StatusDone      Status = "done"
	StatusCancelled Status = "cancelled"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusActive, StatusTodo, StatusDone, StatusCancelled:
		return true
	}
	return false
}

// Task is the domain representation. Ref (T001-style) is derived from Seq.
type Task struct {
	ID            int64
	Seq           int64
	Ref           string
	Title         string
	Status        Status
	NextStep      string
	BlockedReason string
	CancelReason  string
	SortOrder     int
	CreatedAt     string
	UpdatedAt     string
	CompletedAt   *string
	DeletedAt     *string

	Subtasks     []Subtask
	SubtaskTotal int
	SubtaskDone  int
}

// Subtask is a single checklist item. It has no status beyond Done.
type Subtask struct {
	ID        int64
	TaskID    int64
	Title     string
	Done      bool
	SortOrder int
}

// AuditLog is one append-only entry.
type AuditLog struct {
	ID        int64
	TaskID    *int64
	Action    string
	Detail    string
	Actor     string
	CreatedAt string
}

// CreateInput is the validated input for Create.
type CreateInput struct {
	Title    string
	Status   Status
	NextStep string
}

// UpdateInput uses pointers so "not provided" is distinguishable from "empty".
// ExpectedUpdatedAt enables optimistic concurrency: when set, the write is
// rejected with ErrStale unless it still matches the stored updated_at.
type UpdateInput struct {
	Title             *string
	NextStep          *string
	Status            *Status
	SortOrder         *int
	ExpectedUpdatedAt *string
}

// SubtaskInput is the input for AddSubtask.
type SubtaskInput struct {
	Title     string
	SortOrder *int
}

// SubtaskUpdate is the input for UpdateSubtask.
type SubtaskUpdate struct {
	Title     *string
	Done      *bool
	SortOrder *int
}

// ListFilter narrows List.
type ListFilter struct {
	Status         Status
	Query          string
	UpdatedSince   string
	IncludeDeleted bool
}

// LogFilter narrows Logs.
type LogFilter struct {
	TaskRef string
	Limit   int
	Before  int64
}

// LogPage is one page of audit entries plus a pagination signal.
type LogPage struct {
	Items   []AuditLog
	HasMore bool
}

const (
	MaxTitle            = 200
	MaxNextStep         = 500
	MaxReason           = 500
	MaxSubtaskTitle     = 200
	MaxQueryLength      = 200
	MaxSubtasksPerTask  = 50
	DefaultLogLimit     = 50
	MaxLogLimit         = 200
	defaultActor        = "user"
	timestampLayout     = "2006-01-02T15:04:05.000000000Z"
	auditDetailMaxRunes = 500
)

var (
	// ErrNotFound is returned when the task or subtask does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict means the operation is invalid for the current state.
	ErrConflict = errors.New("conflict")
	// ErrSubtaskLimit means the per-task subtask cap has been reached.
	ErrSubtaskLimit = errors.New("subtask limit reached")
	// ErrStale means the client edited a version of the task that has since
	// changed; the caller should reload instead of silently overwriting.
	ErrStale = errors.New("task was modified by someone else")
)

// ValidationError maps to HTTP 400.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// OpenSubtasksError maps to HTTP 409 open_subtasks.
type OpenSubtasksError struct {
	Count int
}

func (e *OpenSubtasksError) Error() string {
	return fmt.Sprintf("%d unfinished subtasks", e.Count)
}

// Now returns the canonical timestamp used in storage.
func Now() string {
	return time.Now().UTC().Format(timestampLayout)
}

// nextTimestamp returns a timestamp strictly after prev, so updated_at is
// monotonic and incremental sync cannot miss a write.
func nextTimestamp(prev string) string {
	now := time.Now().UTC()
	if prev != "" {
		if p, err := time.Parse(timestampLayout, prev); err == nil && !now.After(p) {
			now = p.Add(time.Microsecond)
		}
	}
	return now.Format(timestampLayout)
}

// NormalizeTimestamp converts an RFC3339 string to the storage layout.
func NormalizeTimestamp(value string) (string, error) {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return "", &ValidationError{
			Field:   "updated_since",
			Message: "updated_since must be an RFC3339 timestamp",
		}
	}
	return t.UTC().Format(timestampLayout), nil
}

func taskRef(seq int64) string {
	return fmt.Sprintf("T%03d", seq)
}

func validText(field, value string, max int, required bool) (string, error) {
	v := strings.TrimSpace(value)
	if required && v == "" {
		return "", &ValidationError{Field: field, Message: field + " is required"}
	}
	if utf8.RuneCountInString(v) > max {
		return "", &ValidationError{
			Field:   field,
			Message: fmt.Sprintf("%s must be at most %d characters", field, max),
		}
	}
	return v, nil
}

func validActor(actor string) (string, error) {
	if actor == "" {
		return defaultActor, nil
	}
	switch actor {
	case "user", "ai", "system":
		return actor, nil
	}
	return "", &ValidationError{Field: "actor", Message: "actor must be user, ai or system"}
}
