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

	a, err := s.Create(ctx, "  买牛奶 ")
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "买牛奶" || a.Done || a.ID < 1 {
		t.Fatalf("unexpected task: %+v", a)
	}
	if _, err := s.Create(ctx, "写周报"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "遛狗"); err != nil {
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

	if _, err := s.Create(ctx, ""); err == nil {
		t.Fatal("empty title must fail")
	}
	if _, err := s.Create(ctx, string(make([]byte, 300))); err == nil {
		t.Fatal("overlong title must fail")
	}

	tk, _ := s.Create(ctx, "原始标题")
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
	tk, _ := s.Create(ctx, "待删除")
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
