package task

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cn-maul/todo/internal/store"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return NewService(db)
}

func TestCreateAndList(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	a, err := s.Create(ctx, "  买牛奶 ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "买牛奶" || a.Done || a.ID < 1 {
		t.Fatalf("unexpected task: %+v", a)
	}
	if _, err := s.Create(ctx, "写周报", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "遛狗", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, a.ID, nil, boolPtr(true)); err != nil {
		t.Fatal(err)
	}

	items, err := s.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("want 3 tasks, got %d", len(items))
	}
	if items[0].Done {
		t.Fatalf("incomplete tasks must come first: %+v", items[0])
	}

	items, err = s.List(ctx, "牛奶")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Title != "买牛奶" {
		t.Fatalf("query filter failed: %+v", items)
	}
}

func TestUpdateValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	if _, err := s.Create(ctx, "", nil); err == nil {
		t.Fatal("empty title must fail")
	}
	if _, err := s.Create(ctx, string(make([]byte, 300)), nil); err == nil {
		t.Fatal("overlong title must fail")
	}

	tk, _ := s.Create(ctx, "原始标题", nil)
	got, err := s.Update(ctx, tk.ID, strPtr("新标题"), boolPtr(true))
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "新标题" || !got.Done {
		t.Fatalf("update failed: %+v", got)
	}
	if _, err := s.Update(ctx, tk.ID, strPtr(""), nil); err == nil {
		t.Fatal("empty update title must fail")
	}
	if _, err := s.Update(ctx, 999, strPtr("x"), nil); err != ErrNotFound {
		t.Fatalf("missing task must be ErrNotFound, got %v", err)
	}
}

func TestDelete(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	tk, _ := s.Create(ctx, "待删除", nil)
	if err := s.Delete(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, tk.ID); err != ErrNotFound {
		t.Fatalf("double delete must be ErrNotFound, got %v", err)
	}
	if _, err := s.Get(ctx, tk.ID); err != ErrNotFound {
		t.Fatalf("get after delete must be ErrNotFound, got %v", err)
	}
}

func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }

func TestSubtasks(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	parent, err := s.Create(ctx, "装修", nil)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := s.Create(ctx, "刷墙", &parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ParentID == nil || *sub.ParentID != parent.ID {
		t.Fatalf("subtask parent not set: %+v", sub)
	}

	// Two levels max.
	if _, err := s.Create(ctx, "太深", &sub.ID); err != ErrDepthLimit {
		t.Fatalf("want ErrDepthLimit, got %v", err)
	}

	// Parent cannot be done while subtask is open.
	if _, err := s.Update(ctx, parent.ID, nil, boolPtr(true)); err == nil {
		t.Fatal("parent done with open subtask must fail")
	}

	got, err := s.Get(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Subtasks) != 1 || got.Subtasks[0].Title != "刷墙" {
		t.Fatalf("subtasks not nested: %+v", got)
	}

	if _, err := s.Update(ctx, sub.ID, nil, boolPtr(true)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, parent.ID, nil, boolPtr(true)); err != nil {
		t.Fatalf("parent done after subtasks done: %v", err)
	}

	// Deleting the parent cascades.
	if err := s.Delete(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, sub.ID); err != ErrNotFound {
		t.Fatalf("subtask must cascade-delete, got %v", err)
	}
}
