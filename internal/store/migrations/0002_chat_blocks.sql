-- Assistant content blocks are replayed verbatim on the next turn so
-- provider-sealed reasoning (OpenAI Responses, Anthropic thinking) survives
-- a tool round-trip. tool_calls stays as the normalized executable view.
ALTER TABLE chat_messages ADD COLUMN content_blocks TEXT NOT NULL DEFAULT '[]';
