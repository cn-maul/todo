package maintenance

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cn-maul/todo/internal/store"
)

func TestPruneOnlyRemovesExpiredRows(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}

	old := time.Now().UTC().AddDate(0, 0, -200).Format(timestampLayout)
	recent := time.Now().UTC().AddDate(0, 0, -1).Format(timestampLayout)

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	mustExec(`INSERT INTO chat_sessions (title, created_at, updated_at) VALUES ('old', ?, ?)`, old, old)
	mustExec(`INSERT INTO chat_sessions (title, created_at, updated_at) VALUES ('new', ?, ?)`, recent, recent)
	mustExec(`INSERT INTO chat_messages (session_id, role, content, created_at) VALUES (1, 'user', 'old', ?)`, old)
	mustExec(`INSERT INTO chat_messages (session_id, role, content, created_at) VALUES (2, 'user', 'new', ?)`, recent)
	mustExec(`INSERT INTO pending_actions (id, session_id, tool_name, args, tool_call_id, summary, created_at, expires_at)
	          VALUES ('a1', 1, 'delete_task', '{}', 'c1', 'old', ?, ?)`, old, old)
	mustExec(`INSERT INTO llm_usage (model, protocol, prompt_tokens, created_at) VALUES ('m', 'p', 1, ?)`, old)
	mustExec(`INSERT INTO llm_usage (model, protocol, prompt_tokens, created_at) VALUES ('m', 'p', 2, ?)`, recent)
	mustExec(`INSERT INTO audit_logs (action, detail, actor, created_at) VALUES ('a', 'old', 'user', ?)`, old)
	mustExec(`INSERT INTO audit_logs (action, detail, actor, created_at) VALUES ('a', 'new', 'user', ?)`, recent)

	opt := Options{ChatBefore: Cutoff(100), AuditBefore: Cutoff(100), DryRun: true}
	dry, err := Prune(context.Background(), db, opt)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Sessions != 1 || dry.Messages != 1 || dry.PendingActions != 1 || dry.Usage != 1 || dry.AuditLogs != 1 {
		t.Fatalf("dry-run result = %+v", dry)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_sessions`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("dry run deleted rows: count=%d err=%v", count, err)
	}

	opt.DryRun = false
	res, err := Prune(context.Background(), db, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res != dry {
		t.Fatalf("real result = %+v, dry = %+v", res, dry)
	}
	checks := []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM chat_sessions`, 1},
		{`SELECT COUNT(*) FROM chat_messages`, 1},
		{`SELECT COUNT(*) FROM pending_actions`, 0},
		{`SELECT COUNT(*) FROM llm_usage`, 1},
		{`SELECT COUNT(*) FROM audit_logs`, 1},
	}
	for _, check := range checks {
		if err := db.QueryRow(check.query).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != check.want {
			t.Errorf("%s = %d, want %d", check.query, count, check.want)
		}
	}
}

func TestPruneRejectsZeroCutoff(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Prune(context.Background(), db, Options{}); err == nil {
		t.Fatal("expected an error for zero cutoffs")
	}
}
