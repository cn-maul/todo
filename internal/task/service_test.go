package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cn-maul/todo/internal/store"
)

func newTestService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db), db
}

func TestCreateAllocatesNeverReusedNumbers(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	a, err := svc.Create(ctx, CreateInput{Title: "  第一个任务  "}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if a.Ref != "T001" || a.Title != "第一个任务" || a.Status != StatusTodo {
		t.Fatalf("unexpected task: %+v", a)
	}
	if _, err := time.Parse(timestampLayout, a.CreatedAt); err != nil {
		t.Fatalf("created_at is not canonical RFC3339: %q", a.CreatedAt)
	}
	if a.Subtasks == nil || len(a.Subtasks) != 0 {
		t.Fatalf("new task should have an empty subtask slice: %#v", a.Subtasks)
	}

	b, err := svc.Create(ctx, CreateInput{Title: "第二个", Status: StatusActive}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if b.Ref != "T002" {
		t.Fatalf("expected T002, got %s", b.Ref)
	}

	if err := svc.Delete(ctx, "T001", "user"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	c, err := svc.Create(ctx, CreateInput{Title: "第三个"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.Ref != "T003" {
		t.Fatalf("deleted number was reused: got %s", c.Ref)
	}

	list, err := svc.List(ctx, ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 live tasks, got %d", len(list))
	}
	all, err := svc.List(ctx, ListFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 tasks including deleted, got %d", len(all))
	}
}

func TestCreateConcurrentNumbersAreUnique(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	const n = 20
	var wg sync.WaitGroup
	refs := make(chan string, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			task, err := svc.Create(ctx, CreateInput{Title: fmt.Sprintf("task-%d", i)}, "user")
			if err != nil {
				errs <- err
				return
			}
			refs <- task.Ref
		}(i)
	}
	wg.Wait()
	close(refs)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent create: %v", err)
	}
	seen := map[string]bool{}
	for ref := range refs {
		if seen[ref] {
			t.Fatalf("duplicate ref %s", ref)
		}
		seen[ref] = true
	}
	if len(seen) != n {
		t.Fatalf("expected %d refs, got %d", n, len(seen))
	}
}

func TestUpdateBlockCancelTransitions(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, CreateInput{Title: "任务"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	before := created.UpdatedAt

	active := StatusActive
	updated, err := svc.Update(ctx, "T001", UpdateInput{
		Title:    strptr("新标题"),
		NextStep: strptr("先做这个"),
		Status:   &active,
	}, "user")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Title != "新标题" || updated.NextStep != "先做这个" || updated.Status != StatusActive {
		t.Fatalf("unexpected update: %+v", updated)
	}
	if updated.UpdatedAt <= before {
		t.Fatalf("updated_at did not advance: %s <= %s", updated.UpdatedAt, before)
	}

	blocked, err := svc.Block(ctx, "T001", "等对方回复", "user")
	if err != nil {
		t.Fatalf("block: %v", err)
	}
	if blocked.BlockedReason != "等对方回复" || blocked.Status != StatusActive {
		t.Fatalf("unexpected blocked task: %+v", blocked)
	}

	unblocked, err := svc.Unblock(ctx, "T001", "user")
	if err != nil {
		t.Fatalf("unblock: %v", err)
	}
	if unblocked.BlockedReason != "" {
		t.Fatalf("blocked reason not cleared: %+v", unblocked)
	}

	done, err := svc.Complete(ctx, "T001", false, "user")
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if done.Status != StatusDone || done.CompletedAt == nil {
		t.Fatalf("not completed: %+v", done)
	}

	if _, err := svc.Cancel(ctx, "T001", "反悔", "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancelling a done task should conflict, got %v", err)
	}
	if _, err := svc.Update(ctx, "T001", UpdateInput{Status: &active}, "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("reopening a done task should conflict, got %v", err)
	}

	second, err := svc.Create(ctx, CreateInput{Title: "第二个"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	cancelled, err := svc.Cancel(ctx, second.Ref, "不需要了", "user")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled.Status != StatusCancelled || cancelled.CancelReason != "不需要了" {
		t.Fatalf("unexpected cancelled task: %+v", cancelled)
	}
	if _, err := svc.Complete(ctx, second.Ref, true, "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("completing a cancelled task should conflict, got %v", err)
	}
}

func TestValidation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.Create(ctx, CreateInput{Title: "   "}, "user"); err == nil {
		t.Fatal("empty title should fail")
	}
	long := make([]rune, MaxTitle+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := svc.Create(ctx, CreateInput{Title: string(long)}, "user"); err == nil {
		t.Fatal("long title should fail")
	}
	if _, err := svc.Create(ctx, CreateInput{Title: "x", Status: StatusDone}, "user"); err == nil {
		t.Fatal("creating a done task should fail")
	}
	if _, err := svc.Create(ctx, CreateInput{Title: "x"}, "robot"); err == nil {
		t.Fatal("invalid actor should fail")
	}
	if _, err := svc.List(ctx, ListFilter{UpdatedSince: "yesterday"}); err == nil {
		t.Fatal("invalid updated_since should fail")
	}
	if _, err := svc.List(ctx, ListFilter{Status: "unknown"}); err == nil {
		t.Fatal("invalid status filter should fail")
	}
}

func TestSubtasksAndCompletionConfirmation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	task, err := svc.Create(ctx, CreateInput{Title: "带子任务"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	a, err := svc.AddSubtask(ctx, task.Ref, SubtaskInput{Title: "A"}, "user")
	if err != nil {
		t.Fatalf("add subtask: %v", err)
	}
	b, err := svc.AddSubtask(ctx, task.Ref, SubtaskInput{Title: "B"}, "user")
	if err != nil {
		t.Fatalf("add subtask: %v", err)
	}
	if a.SortOrder != 0 || b.SortOrder != 1 {
		t.Fatalf("unexpected sort order: %d %d", a.SortOrder, b.SortOrder)
	}
	if _, err := svc.UpdateSubtask(ctx, a.ID, SubtaskUpdate{Done: boolPtr(true)}, "user"); err != nil {
		t.Fatalf("tick subtask: %v", err)
	}

	_, err = svc.Complete(ctx, task.Ref, false, "user")
	var open *OpenSubtasksError
	if !errors.As(err, &open) || open.Count != 1 {
		t.Fatalf("expected open_subtasks=1, got %v", err)
	}

	done, err := svc.Complete(ctx, task.Ref, true, "user")
	if err != nil {
		t.Fatalf("force complete: %v", err)
	}
	if done.Status != StatusDone || done.SubtaskTotal != 2 || done.SubtaskDone != 1 {
		t.Fatalf("unexpected completed task: %+v", done)
	}

	if _, err := svc.AddSubtask(ctx, task.Ref, SubtaskInput{Title: "太晚了"}, "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("adding to a done task should conflict, got %v", err)
	}
	if _, err := svc.UpdateSubtask(ctx, b.ID, SubtaskUpdate{Done: boolPtr(true)}, "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("editing a done task's subtask should conflict, got %v", err)
	}
}

func TestSubtaskLimitAndDelete(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	task, err := svc.Create(ctx, CreateInput{Title: "上限"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for i := 0; i < MaxSubtasksPerTask; i++ {
		if _, err := svc.AddSubtask(ctx, task.Ref, SubtaskInput{Title: fmt.Sprintf("s%d", i)}, "user"); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if _, err := svc.AddSubtask(ctx, task.Ref, SubtaskInput{Title: "too many"}, "user"); !errors.Is(err, ErrSubtaskLimit) {
		t.Fatalf("expected subtask limit, got %v", err)
	}

	detail, err := svc.Get(ctx, task.Ref)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := svc.DeleteSubtask(ctx, detail.Subtasks[0].ID, "user"); err != nil {
		t.Fatalf("delete subtask: %v", err)
	}
	detail, err = svc.Get(ctx, task.Ref)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if detail.SubtaskTotal != MaxSubtasksPerTask-1 {
		t.Fatalf("unexpected subtask total: %d", detail.SubtaskTotal)
	}
}

func TestDeleteRestoreAndIncrementalSync(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	a, err := svc.Create(ctx, CreateInput{Title: "A"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Create(ctx, CreateInput{Title: "B"}, "user"); err != nil {
		t.Fatalf("create: %v", err)
	}

	time.Sleep(2 * time.Millisecond)
	since := Now()
	time.Sleep(2 * time.Millisecond)
	if err := svc.Delete(ctx, a.Ref, "user"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	deleted, err := svc.Get(ctx, a.Ref)
	if err != nil {
		t.Fatalf("get deleted: %v", err)
	}
	if deleted.DeletedAt == nil {
		t.Fatal("deleted_at not set")
	}
	if deleted.UpdatedAt <= since {
		t.Fatalf("delete did not advance updated_at: %s <= %s", deleted.UpdatedAt, since)
	}

	synced, err := svc.List(ctx, ListFilter{UpdatedSince: since, IncludeDeleted: true})
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(synced) != 1 || synced[0].Ref != a.Ref || synced[0].DeletedAt == nil {
		t.Fatalf("unexpected incremental result: %+v", synced)
	}

	restored, err := svc.Restore(ctx, a.Ref, "user")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.DeletedAt != nil {
		t.Fatalf("deleted_at not cleared: %+v", restored)
	}
	live, err := svc.List(ctx, ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("expected 2 live tasks, got %d", len(live))
	}
}

func TestListFiltersAndLogs(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	a, _ := svc.Create(ctx, CreateInput{Title: "买牛奶", NextStep: "去超市"}, "user")
	b, _ := svc.Create(ctx, CreateInput{Title: "写代码", NextStep: "买牛奶之后"}, "user")
	active := StatusActive
	if _, err := svc.Update(ctx, b.Ref, UpdateInput{Status: &active}, "user"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := svc.Block(ctx, a.Ref, "下雨", "ai"); err != nil {
		t.Fatalf("block: %v", err)
	}

	byQuery, err := svc.List(ctx, ListFilter{Query: "牛奶"})
	if err != nil || len(byQuery) != 2 {
		t.Fatalf("query should match title and next_step: %v %+v", err, byQuery)
	}
	byStatus, err := svc.List(ctx, ListFilter{Status: StatusActive})
	if err != nil || len(byStatus) != 1 || byStatus[0].Ref != b.Ref {
		t.Fatalf("status filter failed: %v %+v", err, byStatus)
	}

	logs, err := svc.Logs(ctx, LogFilter{TaskRef: a.Ref})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) < 2 {
		t.Fatalf("expected create+block logs, got %d", len(logs))
	}
	if logs[0].Action != "blocked" || logs[0].Actor != "ai" {
		t.Fatalf("newest log should be the AI block: %+v", logs[0])
	}
	if logs[0].TaskID == nil || *logs[0].TaskID != a.ID {
		t.Fatalf("log task id missing: %+v", logs[0])
	}

	page, err := svc.Logs(ctx, LogFilter{TaskRef: a.Ref, Limit: 1})
	if err != nil || len(page) != 1 {
		t.Fatalf("limit failed: %v %+v", err, page)
	}
	nextPage, err := svc.Logs(ctx, LogFilter{TaskRef: a.Ref, Limit: 1, Before: page[0].ID})
	if err != nil || len(nextPage) != 1 || nextPage[0].ID >= page[0].ID {
		t.Fatalf("before pagination failed: %v %+v", err, nextPage)
	}

	first, err := svc.LogsPage(ctx, LogFilter{TaskRef: a.Ref, Limit: 1})
	if err != nil || !first.HasMore || len(first.Items) != 1 {
		t.Fatalf("first page has_more failed: %+v err=%v", first, err)
	}
	last, err := svc.LogsPage(ctx, LogFilter{TaskRef: a.Ref, Limit: 100})
	if err != nil || last.HasMore || len(last.Items) < 2 {
		t.Fatalf("last page has_more failed: %+v err=%v", last, err)
	}
}

func TestRefResolution(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	a, err := svc.Create(ctx, CreateInput{Title: "A"}, "user")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, ref := range []string{"T001", "t001", "1", fmt.Sprint(a.ID)} {
		got, err := svc.Get(ctx, ref)
		if err != nil {
			t.Fatalf("get %q: %v", ref, err)
		}
		if got.ID != a.ID {
			t.Fatalf("get %q returned id %d", ref, got.ID)
		}
	}
	if _, err := svc.Get(ctx, "T999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task should be ErrNotFound, got %v", err)
	}
}

func strptr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestPurgeRequiresSoftDeleteAndRemovesTaskData(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()

	item, err := svc.Create(ctx, CreateInput{Title: "待彻底删除"}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddSubtask(ctx, item.Ref, SubtaskInput{Title: "子任务"}, "user"); err != nil {
		t.Fatal(err)
	}

	// Purging a live task is refused: the user must soft-delete it first.
	if err := svc.Purge(ctx, item.Ref, "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("purge live task error = %v, want ErrConflict", err)
	}
	if err := svc.Delete(ctx, item.Ref, "user"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Purge(ctx, item.Ref, "user"); err != nil {
		t.Fatalf("purge: %v", err)
	}

	if _, err := svc.Get(ctx, item.Ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purged task still readable: %v", err)
	}
	all, err := svc.List(ctx, ListFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("purged task still listed: %+v", all)
	}

	var subtasks, purged, detached int
	if err := db.QueryRow(`SELECT COUNT(*) FROM subtasks WHERE task_id = ?`, item.ID).Scan(&subtasks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = 'purged' AND task_id IS NULL`).Scan(&purged); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE task_id IS NULL`).Scan(&detached); err != nil {
		t.Fatal(err)
	}
	if subtasks != 0 || purged != 1 || detached < 2 {
		t.Fatalf("subtasks=%d purged=%d detached=%d", subtasks, purged, detached)
	}
}
