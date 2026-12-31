package database

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// createScheduledTables mirrors migrations/017_scheduled_messages.sql.
func createScheduledTables(db *sql.DB) error {
	_, err := db.Exec(`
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
	`)
	if err != nil {
		return fmt.Errorf("create scheduled message tables: %w", err)
	}
	return nil
}

// ScheduledMessage is a message somebody scheduled: it arrives encrypted right
// away and WhatsApp hands out the key when it is due.
type ScheduledMessage struct {
	ChatJID, MessageID, Sender, SenderAlt, PushName string
	IsFromMe                                        bool
	KeyID                                           string
	Envelope                                        []byte
	CreatedAt                                       time.Time
	FromHistory                                     bool // no webhook for it
}

// ScheduledKey opens the messages scheduled under KeyID.
type ScheduledKey struct {
	KeyID       string
	Key         []byte
	ScheduledAt time.Time
}

const (
	scheduledKeyDays     = 30
	scheduledMessageDays = 400
)

// AddScheduledMessage keeps an encrypted message until its key arrives. A
// rescheduled message replaces the earlier version, never the other way round.
func (store *MessageStore) AddScheduledMessage(m ScheduledMessage) error {
	if _, err := store.db.Exec(`DELETE FROM scheduled_messages WHERE created_at < ?`,
		time.Now().AddDate(0, 0, -scheduledMessageDays).Unix()); err != nil {
		return err
	}
	_, err := store.db.Exec(`
		INSERT INTO scheduled_messages (chat_jid, message_id, sender, sender_alt, push_name, is_from_me, key_id, envelope, created_at, from_history)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(chat_jid, message_id, sender) DO UPDATE SET
			sender_alt = excluded.sender_alt, push_name = excluded.push_name, key_id = excluded.key_id,
			envelope = excluded.envelope, created_at = excluded.created_at,
			from_history = MIN(from_history, excluded.from_history)
		WHERE excluded.created_at >= scheduled_messages.created_at`,
		m.ChatJID, m.MessageID, m.Sender, m.SenderAlt, m.PushName, m.IsFromMe, m.KeyID, m.Envelope, m.CreatedAt.Unix(), m.FromHistory)
	return err
}

// AddScheduledKey keeps a key, for a message that arrives after it.
func (store *MessageStore) AddScheduledKey(k ScheduledKey) error {
	if _, err := store.db.Exec(`DELETE FROM scheduled_keys WHERE received_at < ?`,
		time.Now().AddDate(0, 0, -scheduledKeyDays).Unix()); err != nil {
		return err
	}
	_, err := store.db.Exec(`INSERT INTO scheduled_keys (key_id, reveal_key, scheduled_at, received_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(key_id, reveal_key) DO NOTHING`, k.KeyID, k.Key, k.ScheduledAt.Unix(), time.Now().Unix())
	return err
}

// ScheduledByKey returns the waiting messages and the known keys under keyID.
func (store *MessageStore) ScheduledByKey(keyID string) (msgs []ScheduledMessage, keys []ScheduledKey, err error) {
	rows, err := store.db.Query(`SELECT chat_jid, message_id, sender, sender_alt, push_name, is_from_me, key_id, envelope, created_at, from_history
		FROM scheduled_messages WHERE key_id = ?`, keyID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m ScheduledMessage
		var created int64
		if err := rows.Scan(&m.ChatJID, &m.MessageID, &m.Sender, &m.SenderAlt, &m.PushName, &m.IsFromMe, &m.KeyID, &m.Envelope, &created, &m.FromHistory); err != nil {
			return nil, nil, err
		}
		m.CreatedAt = time.Unix(created, 0)
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	keyRows, err := store.db.Query(`SELECT key_id, reveal_key, scheduled_at FROM scheduled_keys WHERE key_id = ?`, keyID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = keyRows.Close() }()
	for keyRows.Next() {
		var k ScheduledKey
		var at int64
		if err := keyRows.Scan(&k.KeyID, &k.Key, &at); err != nil {
			return nil, nil, err
		}
		k.ScheduledAt = time.Unix(at, 0)
		keys = append(keys, k)
	}
	return msgs, keys, keyRows.Err()
}

// ScheduledReady lists the key IDs that have both a waiting message and a key.
func (store *MessageStore) ScheduledReady() ([]string, error) {
	rows, err := store.db.Query(`SELECT DISTINCT m.key_id FROM scheduled_messages m JOIN scheduled_keys k ON k.key_id = m.key_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FinishScheduled forgets a message that was opened, and the key that did it.
func (store *MessageStore) FinishScheduled(m ScheduledMessage, k ScheduledKey) error {
	if _, err := store.db.Exec(`DELETE FROM scheduled_messages WHERE chat_jid = ? AND message_id = ? AND sender = ? AND key_id = ?`,
		m.ChatJID, m.MessageID, m.Sender, m.KeyID); err != nil {
		return err
	}
	_, err := store.db.Exec(`DELETE FROM scheduled_keys WHERE key_id = ? AND reveal_key = ?`, k.KeyID, k.Key)
	return err
}

// CancelScheduled drops a waiting message its own sender cancelled or deleted.
func (store *MessageStore) CancelScheduled(messageID string, chats, senders []string) (bool, error) {
	if messageID == "" || len(chats) == 0 || len(senders) == 0 {
		return false, nil
	}
	args := []any{messageID}
	for _, v := range append(append([]string{}, chats...), senders...) {
		args = append(args, v)
	}
	marks := func(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
	res, err := store.db.Exec(`DELETE FROM scheduled_messages WHERE message_id = ? AND chat_jid IN (`+marks(len(chats))+
		`) AND sender IN (`+marks(len(senders))+`)`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
