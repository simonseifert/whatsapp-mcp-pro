-- Migration 017: Scheduled messages
-- Target: store/messages.db
-- Date: 2026-12-31
-- Backward compatible: YES (adds two tables)
--
-- A message somebody scheduled arrives encrypted at once; WhatsApp sends its
-- key when it is due. scheduled_messages keeps the encrypted part, scheduled_keys
-- a key that came first. Both rows go once the message is stored.
-- Mirrors createScheduledTables in internal/database/scheduled.go, which the
-- bridge runs at startup.

CREATE TABLE IF NOT EXISTS scheduled_messages (
    chat_jid    TEXT NOT NULL,
    message_id  TEXT NOT NULL,
    sender      TEXT NOT NULL,
    sender_alt  TEXT NOT NULL DEFAULT '',
    push_name   TEXT NOT NULL DEFAULT '',
    is_from_me  BOOLEAN NOT NULL DEFAULT 0,
    key_id      TEXT NOT NULL,
    envelope    BLOB NOT NULL,
    created_at  INTEGER NOT NULL,
    from_history BOOLEAN NOT NULL DEFAULT 0,
    PRIMARY KEY (chat_jid, message_id, sender)
);
CREATE INDEX IF NOT EXISTS idx_scheduled_messages_key ON scheduled_messages(key_id);
CREATE TABLE IF NOT EXISTS scheduled_keys (
    key_id       TEXT NOT NULL,
    reveal_key   BLOB NOT NULL,
    scheduled_at INTEGER NOT NULL,
    received_at  INTEGER NOT NULL,
    PRIMARY KEY (key_id, reveal_key)
);
