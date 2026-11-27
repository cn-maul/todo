package store

import (
	"path/filepath"
	"testing"
)

func TestMigrateCreatesSchemaAndIsIdempotent(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var tables int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name IN
			('tasks','subtasks','audit_logs','chat_sessions','chat_messages',
			 'pending_actions','llm_settings','llm_usage')`,
	).Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 8 {
		t.Errorf("created %d expected tables, want 8", tables)
	}

	var seq string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'task_seq'`).Scan(&seq); err != nil {
		t.Fatalf("read task_seq: %v", err)
	}
	if seq != "0" {
		t.Errorf("task_seq = %q, want 0", seq)
	}

	// Running again must be a no-op, not an error.
	if err := Migrate(db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}
