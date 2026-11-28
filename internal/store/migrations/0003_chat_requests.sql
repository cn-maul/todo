-- Client-supplied request ids make chat sends idempotent: a retry after a
-- timeout reuses the same id and is rejected instead of writing a duplicate
-- user message or re-running tools.

CREATE TABLE chat_requests (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id INTEGER NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	request_id TEXT    NOT NULL,
	message_id INTEGER NOT NULL,
	created_at TEXT    NOT NULL
);

CREATE UNIQUE INDEX idx_chat_requests_unique ON chat_requests(session_id, request_id);
CREATE INDEX idx_chat_requests_created ON chat_requests(created_at);
