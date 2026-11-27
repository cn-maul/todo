-- Initial schema. Timestamps are RFC3339 UTC strings.

CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

INSERT INTO meta(key, value) VALUES ('task_seq', '0');

CREATE TABLE tasks (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	seq            INTEGER NOT NULL UNIQUE,
	title          TEXT    NOT NULL,
	status         TEXT    NOT NULL DEFAULT 'todo'
	                       CHECK (status IN ('active','todo','done','cancelled')),
	next_step      TEXT    NOT NULL DEFAULT '',
	blocked_reason TEXT    NOT NULL DEFAULT '',
	cancel_reason  TEXT    NOT NULL DEFAULT '',
	sort_order     INTEGER NOT NULL DEFAULT 0,
	created_at     TEXT    NOT NULL,
	updated_at     TEXT    NOT NULL,
	completed_at   TEXT,
	deleted_at     TEXT
);

CREATE INDEX idx_tasks_status ON tasks(status, sort_order)
	WHERE deleted_at IS NULL;
CREATE INDEX idx_tasks_updated ON tasks(updated_at);

CREATE TABLE subtasks (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	title      TEXT    NOT NULL,
	done       INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0,1)),
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at TEXT    NOT NULL,
	updated_at TEXT    NOT NULL
);

CREATE INDEX idx_subtasks_task ON subtasks(task_id, sort_order);

CREATE TABLE audit_logs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id    INTEGER REFERENCES tasks(id),
	action     TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	actor      TEXT NOT NULL CHECK (actor IN ('user','ai','system')),
	created_at TEXT NOT NULL
);

CREATE INDEX idx_audit_task ON audit_logs(task_id, id);
CREATE INDEX idx_audit_created ON audit_logs(created_at);

CREATE TABLE chat_sessions (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	title      TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE chat_messages (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id   INTEGER NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	role         TEXT NOT NULL CHECK (role IN ('user','assistant','tool')),
	content      TEXT NOT NULL DEFAULT '',
	tool_calls   TEXT NOT NULL DEFAULT '[]',
	tool_call_id TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT 'done'
	             CHECK (status IN ('done','pending_confirm')),
	created_at   TEXT NOT NULL
);

CREATE INDEX idx_chat_messages_session ON chat_messages(session_id, id);

CREATE TABLE pending_actions (
	id           TEXT PRIMARY KEY,
	session_id   INTEGER NOT NULL,
	tool_name    TEXT NOT NULL,
	args         TEXT NOT NULL,
	tool_call_id TEXT NOT NULL,
	summary      TEXT NOT NULL,
	status       TEXT NOT NULL DEFAULT 'pending'
	             CHECK (status IN ('pending','confirmed','rejected','expired')),
	created_at   TEXT NOT NULL,
	expires_at   TEXT NOT NULL
);

CREATE INDEX idx_pending_status ON pending_actions(status, expires_at);

CREATE TABLE llm_settings (
	id           INTEGER PRIMARY KEY CHECK (id = 1),
	provider     TEXT NOT NULL DEFAULT 'custom',
	endpoint     TEXT NOT NULL,
	model        TEXT NOT NULL,
	protocol     TEXT NOT NULL DEFAULT '',
	api_key_enc  BLOB NOT NULL,
	api_key_hint TEXT NOT NULL DEFAULT '',
	updated_at   TEXT NOT NULL
);

CREATE TABLE llm_usage (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id        INTEGER,
	message_id        INTEGER,
	model             TEXT NOT NULL,
	protocol          TEXT NOT NULL,
	prompt_tokens     INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	created_at        TEXT NOT NULL
);

CREATE INDEX idx_llm_usage_created ON llm_usage(created_at);
