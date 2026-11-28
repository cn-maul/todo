// Package task implements the task domain: two-level tasks (a top-level
// task may have subtasks) with a title and a done flag.
package task

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Task is a single todo item. Subtasks are tasks with a ParentID; a
// subtask may not have children of its own (two levels max).
type Task struct {
	ID        int64  `json:"id"`
	ParentID  *int64 `json:"parent_id,omitempty"`
	Title     string `json:"title"`
	Done      bool   `json:"done"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`

	// Subtasks is populated for top-level tasks by List/Get.
	Subtasks []Task `json:"subtasks,omitempty"`
}

// MaxTitle is the title length limit in runes.
const MaxTitle = 200

var (
	// ErrNotFound is returned when the task does not exist.
	ErrNotFound = errors.New("not found")
	// ErrOpenSubtasks means a parent cannot be marked done while its
	// subtasks are unfinished. It carries the count.
	ErrOpenSubtasks = errors.New("unfinished subtasks")
	// ErrDepthLimit means the requested nesting exceeds two levels.
	ErrDepthLimit = errors.New("subtasks cannot have subtasks")
)

// ValidationError maps to HTTP 400.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// OpenSubtasksError maps to HTTP 409.
type OpenSubtasksError struct{ Count int }

func (e *OpenSubtasksError) Error() string {
	return fmt.Sprintf("%d 个未完成的子任务", e.Count)
}

// Now returns the canonical timestamp used in storage.
func Now() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// NormalizeTitle trims and validates a task title.
func NormalizeTitle(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", &ValidationError{Field: "title", Message: "title is required"}
	}
	if utf8.RuneCountInString(v) > MaxTitle {
		return "", &ValidationError{
			Field:   "title",
			Message: "title must be at most 200 characters",
		}
	}
	return v, nil
}
