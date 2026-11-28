-- Two-level subtasks: a top-level task may have children; children cannot
-- nest further (enforced in the task service).
ALTER TABLE tasks ADD COLUMN parent_id INTEGER REFERENCES tasks(id) ON DELETE CASCADE;
CREATE INDEX idx_tasks_parent ON tasks(parent_id);
