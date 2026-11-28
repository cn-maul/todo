// Package maintenance implements offline data-retention tasks.
package maintenance

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const timestampLayout = "2006-01-02T15:04:05.000000000Z"

// Options chooses the retention cutoffs. Zero times are rejected so a caller
// cannot accidentally delete everything.
type Options struct {
	ChatBefore  time.Time
	AuditBefore time.Time
	DryRun      bool
}

// Result reports how many rows were (or would be) removed.
type Result struct {
	Sessions       int64
	Messages       int64
	PendingActions int64
	Usage          int64
	AuditLogs      int64
}

// Prune removes chat sessions (with their messages and pending actions), LLM
// usage rows and audit entries older than the cutoffs. It runs in a single
// transaction so a failure leaves the database unchanged.
func Prune(ctx context.Context, db *sql.DB, opt Options) (Result, error) {
	if opt.ChatBefore.IsZero() || opt.AuditBefore.IsZero() {
		return Result{}, fmt.Errorf("prune cutoffs must be set")
	}
	chatCutoff := opt.ChatBefore.UTC().Format(timestampLayout)
	auditCutoff := opt.AuditBefore.UTC().Format(timestampLayout)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var out Result
	oldSessions := `SELECT id FROM chat_sessions WHERE updated_at < ?`

	out.Messages, err = countOrDelete(ctx, tx,
		`SELECT COUNT(*) FROM chat_messages WHERE session_id IN (`+oldSessions+`)`,
		`DELETE FROM chat_messages WHERE session_id IN (`+oldSessions+`)`,
		opt.DryRun, chatCutoff)
	if err != nil {
		return Result{}, fmt.Errorf("prune chat messages: %w", err)
	}
	out.PendingActions, err = countOrDelete(ctx, tx,
		`SELECT COUNT(*) FROM pending_actions
		 WHERE session_id IN (`+oldSessions+`) OR created_at < ?`,
		`DELETE FROM pending_actions
		 WHERE session_id IN (`+oldSessions+`) OR created_at < ?`,
		opt.DryRun, chatCutoff, chatCutoff)
	if err != nil {
		return Result{}, fmt.Errorf("prune pending actions: %w", err)
	}
	out.Sessions, err = countOrDelete(ctx, tx,
		`SELECT COUNT(*) FROM chat_sessions WHERE updated_at < ?`,
		`DELETE FROM chat_sessions WHERE updated_at < ?`,
		opt.DryRun, chatCutoff)
	if err != nil {
		return Result{}, fmt.Errorf("prune chat sessions: %w", err)
	}
	out.Usage, err = countOrDelete(ctx, tx,
		`SELECT COUNT(*) FROM llm_usage WHERE created_at < ?`,
		`DELETE FROM llm_usage WHERE created_at < ?`,
		opt.DryRun, chatCutoff)
	if err != nil {
		return Result{}, fmt.Errorf("prune llm usage: %w", err)
	}
	out.AuditLogs, err = countOrDelete(ctx, tx,
		`SELECT COUNT(*) FROM audit_logs WHERE created_at < ?`,
		`DELETE FROM audit_logs WHERE created_at < ?`,
		opt.DryRun, auditCutoff)
	if err != nil {
		return Result{}, fmt.Errorf("prune audit logs: %w", err)
	}

	if opt.DryRun {
		return out, nil
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return out, nil
}

func countOrDelete(ctx context.Context, tx *sql.Tx, countQuery, deleteQuery string, dryRun bool, args ...any) (int64, error) {
	if dryRun {
		var n int64
		if err := tx.QueryRowContext(ctx, countQuery, args...).Scan(&n); err != nil {
			return 0, err
		}
		return n, nil
	}
	res, err := tx.ExecContext(ctx, deleteQuery, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Cutoff returns now minus days, in UTC.
func Cutoff(days int) time.Time {
	return time.Now().UTC().AddDate(0, 0, -days)
}
