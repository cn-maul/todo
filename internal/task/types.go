// Package task implements the task domain: a flat todo list with a title
// and a done flag.
package task

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Task is a single todo item.
type Task struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Done      bool   `json:"done"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// MaxTitle is the title length limit in runes.
const MaxTitle = 200

var (
	// ErrNotFound is returned when the task does not exist.
	ErrNotFound = errors.New("not found")
)

// ValidationError maps to HTTP 400.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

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
