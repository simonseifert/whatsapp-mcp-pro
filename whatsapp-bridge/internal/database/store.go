package database

import (
	"database/sql"
	"fmt"

	_ "github.com/mattn/go-sqlite3"

	"whatsapp-bridge/internal/security"
)

// MessageStore handles database operations for storing message history and webhook configurations
type MessageStore struct {
	db *sql.DB
}

// NewMessageStore initializes a new message store with SQLite database
func NewMessageStore() (*MessageStore, error) {
	// Create directory for database if it doesn't exist
	if err := security.MkdirPrivate("store"); err != nil {
		return nil, fmt.Errorf("failed to create store directory: %w", err)
	}
	if err := security.CreatePrivateFile("store/messages.db"); err != nil {
		return nil, fmt.Errorf("failed to create message database: %w", err)
	}

	// WAL mode: allows concurrent readers + one writer, preventing SQLITE_BUSY when
	// the MCP server and bridge access the same file simultaneously.
	db, err := sql.Open("sqlite3", "file:store/messages.db?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("failed to open message database: %v", err)
	}

	// Create tables if they don't exist
	err = createTables(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to create tables: %v", err)
	}

	// The identity directory carries its own indexes, so it is built separately
	// from the plain CREATE TABLE block above.
	if err = createIdentityTable(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to create identity table: %v", err)
	}

	// Run migrations for existing databases
	if err = runMigrations(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to run migrations: %v", err)
	}

	// Idempotency keys + persisted bridge state (migrations/005).
	if err = createSendStateTables(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &MessageStore{db: db}, nil
}

// runMigrations applies database migrations for schema updates
func runMigrations(db *sql.DB) error {
	migrations := []struct {
		name string
		sql  string
	}{
		{
			name: "sender_name",
			sql:  `ALTER TABLE messages ADD COLUMN sender_name TEXT`,
		},
		{
			name: "quoted_message_id",
			sql:  `ALTER TABLE messages ADD COLUMN quoted_message_id TEXT`,
		},
		{
			name: "quoted_sender_name",
			sql:  `ALTER TABLE messages ADD COLUMN quoted_sender_name TEXT`,
		},
		{
			name: "quoted_text_preview",
			sql:  `ALTER TABLE messages ADD COLUMN quoted_text_preview TEXT`,
		},
		{
			name: "reply_to_message_id",
			sql:  `ALTER TABLE messages ADD COLUMN reply_to_message_id TEXT`,
		},
		{
			name: "edit_count",
			sql:  `ALTER TABLE messages ADD COLUMN edit_count INTEGER DEFAULT 0`,
		},
		{
			name: "is_edited",
			sql:  `ALTER TABLE messages ADD COLUMN is_edited BOOLEAN DEFAULT 0`,
		},
		{
			name: "is_forwarded",
			sql:  `ALTER TABLE messages ADD COLUMN is_forwarded BOOLEAN DEFAULT 0`,
		},
		{
			name: "forwarded_from",
			sql:  `ALTER TABLE messages ADD COLUMN forwarded_from TEXT`,
		},
		{
			name: "is_system_message",
			sql:  `ALTER TABLE messages ADD COLUMN is_system_message BOOLEAN DEFAULT 0`,
		},
		{
			name: "system_message_type",
			sql:  `ALTER TABLE messages ADD COLUMN system_message_type TEXT`,
		},
		{
			name: "direct_path",
			sql:  `ALTER TABLE messages ADD COLUMN direct_path TEXT`,
		},
		{
			// Set when a chat has been folded into another identity's chat; see
			// MessageStore.MergeChat. Readers should skip rows where it is set.
			name: "merged_into",
			sql:  `ALTER TABLE chats ADD COLUMN merged_into TEXT`,
		},
		{
			// Edit history and revokes (migrations/009_edits_calls.sql).
			name: "edited_at",
			sql:  `ALTER TABLE messages ADD COLUMN edited_at TIMESTAMP`,
		},
		{
			name: "deleted_at",
			sql:  `ALTER TABLE messages ADD COLUMN deleted_at TIMESTAMP`,
		},
		{
			name: "deleted_by",
			sql:  `ALTER TABLE messages ADD COLUMN deleted_by TEXT`,
		},
		{
			// Community links and own admin status on identities (migrations/013).
			name: "is_community",
			sql:  `ALTER TABLE identities ADD COLUMN is_community INTEGER NOT NULL DEFAULT 0`,
		},
		{
			name: "community_jid",
			sql:  `ALTER TABLE identities ADD COLUMN community_jid TEXT`,
		},
		{
			name: "is_default_subgroup",
			sql:  `ALTER TABLE identities ADD COLUMN is_default_subgroup INTEGER NOT NULL DEFAULT 0`,
		},
		{
			name: "i_am_admin",
			sql:  `ALTER TABLE identities ADD COLUMN i_am_admin INTEGER NOT NULL DEFAULT 0`,
		},
		{
			// JSON array of bare user JIDs a message mentioned (migrations/015).
			name: "mentioned_jids",
			sql:  `ALTER TABLE messages ADD COLUMN mentioned_jids TEXT`,
		},
		{
			// How many options one person may pick (migrations/016).
			name: "selectable_count",
			sql:  `ALTER TABLE poll_options ADD COLUMN selectable_count INTEGER`,
		},
		{
			// Phone-offline tracking; see PhoneStatus. CREATE IF NOT EXISTS is
			// idempotent, so it never hits the duplicate-column check below.
			name: "phone_status",
			sql:  phoneStatusTableSQL,
		},
	}

	for _, m := range migrations {
		_, err := db.Exec(m.sql)
		if err != nil && err.Error() != fmt.Sprintf("duplicate column name: %s", m.name) {
			// Unexpected migration error - log but don't fail
			fmt.Printf("Warning: migration error (%s column): %v\n", m.name, err)
		}
	}
	// Edit history and the call log (migrations/009_edits_calls.sql). After
	// the ALTERs above, which add the messages columns it relies on.
	if err := createEditsCallsTables(db); err != nil {
		return err
	}
	// Persistent media retry queue (migrations/006 and 010).
	if err := createMediaRequestTable(db); err != nil {
		return err
	}
	// Reactions linked to their message (migrations/011).
	if err := createReactionsTable(db); err != nil {
		return err
	}
	// Pinned, muted, archived and read state per chat (migrations/012).
	if err := createChatStateTable(db); err != nil {
		return err
	}
	// Delivery and read receipts from other people (migrations/014).
	if err := createMessageReceiptsTable(db); err != nil {
		return err
	}
	// Messages somebody scheduled, until their key arrives (migrations/017).
	if err := createScheduledTables(db); err != nil {
		return err
	}
	// Starred messages (migrations/015).
	return createStarredMessagesTable(db)
}

// createTables creates all necessary database tables
func createTables(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS chats (
			jid TEXT PRIMARY KEY,
			name TEXT,
			last_message_time TIMESTAMP,
			merged_into TEXT
		);

		CREATE TABLE IF NOT EXISTS messages (
			id TEXT,
			chat_jid TEXT,
			sender TEXT,
			sender_name TEXT,
			content TEXT,
			timestamp TIMESTAMP,
			is_from_me BOOLEAN,
			media_type TEXT,
			filename TEXT,
			url TEXT,
			media_key BLOB,
			file_sha256 BLOB,
			file_enc_sha256 BLOB,
			file_length INTEGER,
			direct_path TEXT,
			quoted_message_id TEXT,
			quoted_sender_name TEXT,
			quoted_text_preview TEXT,
			reply_to_message_id TEXT,
			edit_count INTEGER DEFAULT 0,
			is_edited BOOLEAN DEFAULT 0,
			is_forwarded BOOLEAN DEFAULT 0,
			forwarded_from TEXT,
			is_system_message BOOLEAN DEFAULT 0,
			system_message_type TEXT,
			PRIMARY KEY (id, chat_jid),
			FOREIGN KEY (chat_jid) REFERENCES chats(jid)
		);

		CREATE TABLE IF NOT EXISTS poll_options (
			message_id TEXT NOT NULL,
			chat_jid TEXT NOT NULL,
			option_index INTEGER NOT NULL,
			option_name TEXT NOT NULL,
			selectable_count INTEGER,
			PRIMARY KEY (message_id, chat_jid, option_index)
		);

		CREATE TABLE IF NOT EXISTS poll_current_votes (
			poll_message_id TEXT NOT NULL,
			chat_jid TEXT NOT NULL,
			voter_jid TEXT NOT NULL,
			selected_options TEXT NOT NULL,
			vote_timestamp_ms INTEGER NOT NULL,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (poll_message_id, chat_jid, voter_jid)
		);

		CREATE TABLE IF NOT EXISTS contact_nicknames (
			jid TEXT PRIMARY KEY,
			nickname TEXT NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE IF NOT EXISTS webhook_configs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			webhook_url TEXT NOT NULL,
			secret_token TEXT,
			enabled BOOLEAN DEFAULT 1,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE IF NOT EXISTS webhook_triggers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			webhook_config_id INTEGER REFERENCES webhook_configs(id),
			trigger_type TEXT NOT NULL,
			trigger_value TEXT,
			match_type TEXT DEFAULT 'exact',
			enabled BOOLEAN DEFAULT 1
		);

		CREATE TABLE IF NOT EXISTS webhook_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			webhook_config_id INTEGER REFERENCES webhook_configs(id),
			message_id TEXT,
			chat_jid TEXT,
			trigger_type TEXT,
			trigger_value TEXT,
			payload TEXT,
			response_status INTEGER,
			response_body TEXT,
			attempt_count INTEGER DEFAULT 1,
			delivered_at TIMESTAMP,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);
	`)
	return err
}

// Close the database connection
func (store *MessageStore) Close() error {
	return store.db.Close()
}

// GetDB returns the underlying database connection for direct access
func (store *MessageStore) GetDB() *sql.DB {
	return store.db
}
