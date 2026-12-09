package server

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Cod-e-Codes/marchat/shared"
	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

func TestInsertMessage(t *testing.T) {
	// Create a real in-memory database for testing
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	// Create schema
	CreateSchema(db)

	msg := shared.Message{
		Sender:    "testuser",
		Content:   "Hello, World!",
		CreatedAt: time.Now(),
		Encrypted: false,
	}

	if _, err := InsertMessage(db, msg); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	// Verify message was inserted
	recentMessages := GetRecentMessages(db)
	if len(recentMessages) != 1 {
		t.Errorf("Expected 1 message, got %d", len(recentMessages))
	}

	if recentMessages[0].Sender != msg.Sender {
		t.Errorf("Expected sender %s, got %s", msg.Sender, recentMessages[0].Sender)
	}

	if recentMessages[0].Content != msg.Content {
		t.Errorf("Expected content %s, got %s", msg.Content, recentMessages[0].Content)
	}

	if recentMessages[0].Encrypted != msg.Encrypted {
		t.Errorf("Expected encrypted %v, got %v", msg.Encrypted, recentMessages[0].Encrypted)
	}
}

func TestInsertEncryptedMessage(t *testing.T) {
	// Create a real in-memory database for testing
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	// Create schema
	CreateSchema(db)

	encryptedMsg := &shared.EncryptedMessage{
		Sender:      "testuser",
		Content:     "encrypted content",
		CreatedAt:   time.Now(),
		IsEncrypted: true,
		Encrypted:   []byte("encrypted data"),
		Nonce:       []byte("nonce"),
		Recipient:   "recipient",
	}

	// Insert encrypted message
	if err := InsertEncryptedMessage(db, encryptedMsg); err != nil {
		t.Fatalf("InsertEncryptedMessage failed: %v", err)
	}

	// Verify message was inserted
	recentMessages := GetRecentMessages(db)
	if len(recentMessages) != 1 {
		t.Errorf("Expected 1 message, got %d", len(recentMessages))
	}

	if recentMessages[0].Sender != encryptedMsg.Sender {
		t.Errorf("Expected sender %s, got %s", encryptedMsg.Sender, recentMessages[0].Sender)
	}

	if !recentMessages[0].Encrypted {
		t.Error("Expected message to be marked as encrypted")
	}
}

func TestInsertMessageEncryptedDM(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	msg := shared.Message{
		Sender:    "alice",
		Recipient: "bob",
		Content:   "opaque-base64-ciphertext",
		CreatedAt: time.Now(),
		Type:      shared.DirectMessage,
		Encrypted: true,
	}

	if _, err := InsertMessage(db, msg); err != nil {
		t.Fatalf("InsertMessage encrypted DM: %v", err)
	}

	recent := GetRecentMessages(db)
	if len(recent) != 1 {
		t.Fatalf("expected 1 message, got %d", len(recent))
	}
	got := recent[0]
	if got.Type != shared.DirectMessage {
		t.Errorf("type = %q, want dm", got.Type)
	}
	if got.Recipient != "bob" {
		t.Errorf("recipient = %q, want bob", got.Recipient)
	}
	if !got.Encrypted {
		t.Error("expected encrypted flag on persisted DM")
	}
	if got.Content != msg.Content {
		t.Errorf("content = %q, want opaque ciphertext preserved", got.Content)
	}
}

func TestGetRecentMessages(t *testing.T) {
	// Create a real database for this test
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	// Create schema
	CreateSchema(db)

	// Insert test messages
	now := time.Now()
	messages := []shared.Message{
		{Sender: "user1", Content: "First message", CreatedAt: now.Add(-2 * time.Hour), Encrypted: false},
		{Sender: "user2", Content: "Second message", CreatedAt: now.Add(-1 * time.Hour), Encrypted: false},
		{Sender: "user1", Content: "Third message", CreatedAt: now, Encrypted: false},
	}

	for _, msg := range messages {
		if _, err := InsertMessage(db, msg); err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
	}

	// Get recent messages
	recentMessages := GetRecentMessages(db)

	if len(recentMessages) != 3 {
		t.Errorf("Expected 3 messages, got %d", len(recentMessages))
	}

	// Messages should be sorted chronologically (oldest first)
	if recentMessages[0].Content != "First message" {
		t.Errorf("Expected first message 'First message', got '%s'", recentMessages[0].Content)
	}

	if recentMessages[1].Content != "Second message" {
		t.Errorf("Expected second message 'Second message', got '%s'", recentMessages[1].Content)
	}

	if recentMessages[2].Content != "Third message" {
		t.Errorf("Expected third message 'Third message', got '%s'", recentMessages[2].Content)
	}

	for i, msg := range recentMessages {
		if msg.Type != shared.TextMessage {
			t.Errorf("message %d: type = %q, want %q", i, msg.Type, shared.TextMessage)
		}
	}
}

func TestQueryVisibleMessagesForUserRespectsLimit(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)
	CreateSchema(db)

	now := time.Now()
	for i := 0; i < 60; i++ {
		if _, err := InsertMessage(db, shared.Message{
			Sender:    "alice",
			Content:   fmt.Sprintf("public-%d", i),
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage public: %v", err)
		}
	}
	for i := 0; i < 100; i++ {
		if _, err := InsertMessage(db, shared.Message{
			Sender:    "alice",
			Recipient: "carol",
			Type:      shared.DirectMessage,
			Content:   "dm noise",
			CreatedAt: now.Add(time.Duration(60+i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage dm: %v", err)
		}
	}

	msgs := GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false)
	if len(msgs) != HandshakeReplayLimit {
		t.Fatalf("got %d visible messages, want %d", len(msgs), HandshakeReplayLimit)
	}
	for _, msg := range msgs {
		if msg.Type == shared.DirectMessage {
			t.Fatalf("bob should not receive dm in visible query: %+v", msg)
		}
	}
}

func TestGetRecentMessagesForUserFiltersDMs(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)
	CreateSchema(db)

	now := time.Now()
	seed := []shared.Message{
		{Sender: "alice", Content: "public 1", CreatedAt: now.Add(-5 * time.Minute)},
		{Sender: "alice", Recipient: "bob", Type: shared.DirectMessage, Content: "dm to bob", CreatedAt: now.Add(-4 * time.Minute)},
		{Sender: "alice", Recipient: "carol", Type: shared.DirectMessage, Content: "dm to carol", CreatedAt: now.Add(-3 * time.Minute)},
		{Sender: "bob", Content: "public 2", CreatedAt: now.Add(-2 * time.Minute)},
	}
	for _, msg := range seed {
		if _, err := InsertMessage(db, msg); err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
	}

	bobMessages := GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false)
	for _, msg := range bobMessages {
		if msg.Type == shared.DirectMessage {
			if !strings.EqualFold(msg.Sender, "bob") && !strings.EqualFold(msg.Recipient, "bob") {
				t.Fatalf("bob received unrelated dm: %+v", msg)
			}
		}
	}

	carolMessages := GetRecentMessagesForUser(db, "carol", HandshakeReplayLimit, false)
	foundCarolDM := false
	for _, msg := range carolMessages {
		if msg.Type == shared.DirectMessage && strings.EqualFold(msg.Recipient, "carol") {
			foundCarolDM = true
		}
		if msg.Type == shared.DirectMessage && strings.EqualFold(msg.Recipient, "bob") {
			t.Fatalf("carol should not receive bob dm: %+v", msg)
		}
	}
	if !foundCarolDM {
		t.Fatal("expected carol to receive her direct message")
	}
}

func TestGetRecentMessagesForUserReconnectReplay(t *testing.T) {
	tests := []struct {
		name         string
		seed         func(t *testing.T, db *sql.DB, now time.Time)
		username     string
		wantContents []string
	}{
		{
			name: "first connect gets recent general history",
			seed: func(t *testing.T, db *sql.DB, now time.Time) {
				for i, content := range []string{"alpha", "beta", "gamma"} {
					if _, err := InsertMessage(db, shared.Message{
						Sender:    "alice",
						Content:   content,
						CreatedAt: now.Add(time.Duration(i) * time.Minute),
					}); err != nil {
						t.Fatalf("InsertMessage: %v", err)
					}
				}
			},
			username:     "alice",
			wantContents: []string{"alpha", "beta", "gamma"},
		},
		{
			name: "reconnect with no new traffic replays same window",
			seed: func(t *testing.T, db *sql.DB, now time.Time) {
				for i, content := range []string{"one", "two", "three"} {
					if _, err := InsertMessage(db, shared.Message{
						Sender:    "bob",
						Content:   content,
						CreatedAt: now.Add(time.Duration(i) * time.Minute),
					}); err != nil {
						t.Fatalf("InsertMessage: %v", err)
					}
				}
				GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false) // first connect
			},
			username:     "bob",
			wantContents: []string{"one", "two", "three"},
		},
		{
			name: "reconnect after cleardb does not leave stale high-water mark",
			seed: func(t *testing.T, db *sql.DB, now time.Time) {
				if _, err := InsertMessage(db, shared.Message{
					Sender:    "dana",
					Content:   "before clear",
					CreatedAt: now,
				}); err != nil {
					t.Fatalf("InsertMessage: %v", err)
				}
				GetRecentMessagesForUser(db, "dana", HandshakeReplayLimit, false)
				if err := ClearMessages(db); err != nil {
					t.Fatalf("ClearMessages: %v", err)
				}
				if _, err := InsertMessage(db, shared.Message{
					Sender:    "dana",
					Content:   "after clear",
					CreatedAt: now.Add(time.Minute),
				}); err != nil {
					t.Fatalf("InsertMessage: %v", err)
				}
			},
			username:     "dana",
			wantContents: []string{"after clear"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			defer CloseDB(db)
			CreateSchema(db)

			now := time.Now()
			tt.seed(t, db, now)

			msgs := GetRecentMessagesForUser(db, tt.username, HandshakeReplayLimit, false)
			if len(msgs) != len(tt.wantContents) {
				t.Fatalf("got %d messages, want %d", len(msgs), len(tt.wantContents))
			}
			for i, want := range tt.wantContents {
				if msgs[i].Content != want {
					t.Fatalf("message[%d] content = %q, want %q", i, msgs[i].Content, want)
				}
			}
		})
	}
}

func TestGetRecentMessagesForUserReconnectWithNewMessages(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer CloseDB(db)
	CreateSchema(db)

	now := time.Now()
	base := []string{"old-1", "old-2"}
	for i, content := range base {
		if _, err := InsertMessage(db, shared.Message{
			Sender:    "erin",
			Content:   content,
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage: %v", err)
		}
	}

	first := GetRecentMessagesForUser(db, "erin", HandshakeReplayLimit, false)
	if len(first) != 2 {
		t.Fatalf("first connect: got %d messages, want 2", len(first))
	}

	if _, err := InsertMessage(db, shared.Message{
		Sender:    "erin",
		Content:   "new-after-quit",
		CreatedAt: now.Add(10 * time.Minute),
	}); err != nil {
		t.Fatalf("InsertMessage new: %v", err)
	}

	second := GetRecentMessagesForUser(db, "erin", HandshakeReplayLimit, false)
	if len(second) != 3 {
		t.Fatalf("reconnect: got %d messages, want 3", len(second))
	}

	seen := make(map[string]int)
	for _, msg := range second {
		seen[msg.Content]++
	}
	for _, content := range []string{"old-1", "old-2", "new-after-quit"} {
		if seen[content] != 1 {
			t.Fatalf("content %q appears %d times, want 1", content, seen[content])
		}
	}
}

func TestGetRecentMessagesForUserInvisibleDMsDoNotSuppressScrollback(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer CloseDB(db)
	CreateSchema(db)

	now := time.Now()
	public := []string{"general-a", "general-b", "general-c"}
	for i, content := range public {
		if _, err := InsertMessage(db, shared.Message{
			Sender:    "alice",
			Content:   content,
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage public: %v", err)
		}
	}
	GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false)

	// Many DMs between other users after bob's high-water mark; bob must still see general scrollback.
	for i := 0; i < 30; i++ {
		if _, err := InsertMessage(db, shared.Message{
			Sender:    "alice",
			Recipient: "carol",
			Type:      shared.DirectMessage,
			Content:   "dm batch",
			CreatedAt: now.Add(time.Duration(10+i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage dm: %v", err)
		}
	}

	msgs := GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false)
	if len(msgs) < 3 {
		t.Fatalf("bob reconnect got %d messages, want at least 3 general lines", len(msgs))
	}
	for _, msg := range msgs {
		if msg.Type == shared.DirectMessage {
			t.Fatalf("bob should not receive carol dm: %+v", msg)
		}
	}
	found := 0
	for _, msg := range msgs {
		if msg.Content == "general-a" || msg.Content == "general-b" || msg.Content == "general-c" {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("expected all three general messages in replay, found %d", found)
	}
}

func TestSortMessagesByTimestamp(t *testing.T) {
	now := time.Now()
	messages := []shared.Message{
		{Sender: "user1", Content: "Third", CreatedAt: now, Encrypted: false},
		{Sender: "user2", Content: "First", CreatedAt: now.Add(-2 * time.Hour), Encrypted: false},
		{Sender: "user1", Content: "Second", CreatedAt: now.Add(-1 * time.Hour), Encrypted: false},
	}

	// Sort the messages
	sortMessagesByTimestamp(messages)

	// Check order
	if messages[0].Content != "First" {
		t.Errorf("Expected first message 'First', got '%s'", messages[0].Content)
	}

	if messages[1].Content != "Second" {
		t.Errorf("Expected second message 'Second', got '%s'", messages[1].Content)
	}

	if messages[2].Content != "Third" {
		t.Errorf("Expected third message 'Third', got '%s'", messages[2].Content)
	}
}

func TestSortMessagesByTimestampWithSameTime(t *testing.T) {
	now := time.Now()
	messages := []shared.Message{
		{Sender: "user2", Content: "Second", CreatedAt: now, Encrypted: false},
		{Sender: "user1", Content: "First", CreatedAt: now, Encrypted: false},
	}

	// Sort the messages
	sortMessagesByTimestamp(messages)

	// With same timestamp, should sort by sender alphabetically
	if messages[0].Sender != "user1" {
		t.Errorf("Expected first message sender 'user1', got '%s'", messages[0].Sender)
	}

	if messages[1].Sender != "user2" {
		t.Errorf("Expected second message sender 'user2', got '%s'", messages[1].Sender)
	}
}

func TestClearMessages(t *testing.T) {
	// Create a real database for this test
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	// Create schema
	CreateSchema(db)

	// Insert test message
	msg := shared.Message{
		Sender:    "testuser",
		Content:   "Test message",
		CreatedAt: time.Now(),
		Encrypted: false,
	}
	if _, err := InsertMessage(db, msg); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	if err := touchUserLastSeen(db, "testuser"); err != nil {
		t.Fatalf("touchUserLastSeen: %v", err)
	}

	// Verify message exists
	recentMessages := GetRecentMessages(db)
	if len(recentMessages) != 1 {
		t.Errorf("Expected 1 message before clear, got %d", len(recentMessages))
	}

	// Clear messages
	err = ClearMessages(db)
	if err != nil {
		t.Fatalf("ClearMessages failed: %v", err)
	}

	// Verify messages are cleared
	recentMessages = GetRecentMessages(db)
	if len(recentMessages) != 0 {
		t.Errorf("Expected 0 messages after clear, got %d", len(recentMessages))
	}

	var stateRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM user_message_state`).Scan(&stateRows); err != nil {
		t.Fatalf("count user_message_state: %v", err)
	}
	if stateRows != 0 {
		t.Errorf("Expected user_message_state cleared, got %d rows", stateRows)
	}
}

func TestBackupDatabase(t *testing.T) {
	// Create a temporary file for the test database
	tempDB := t.TempDir() + "/test.db"

	// Create a test database
	db, err := sql.Open("sqlite", tempDB)
	if err != nil {
		t.Fatalf("Failed to create test database: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	// Insert test data
	msg := shared.Message{
		Sender:    "testuser",
		Content:   "Backup test message",
		CreatedAt: time.Now(),
		Encrypted: false,
	}
	if _, err := InsertMessage(db, msg); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	backupFilename, err := BackupDatabase(db, tempDB)
	if err != nil {
		t.Fatalf("BackupDatabase failed: %v", err)
	}

	if backupFilename == "" {
		t.Error("Expected backup filename, got empty string")
	}

	// Verify backup file exists
	if !strings.Contains(backupFilename, "marchat_backup_") {
		t.Errorf("Expected backup filename to contain 'marchat_backup_', got '%s'", backupFilename)
	}

	if !strings.HasSuffix(backupFilename, ".db") {
		t.Errorf("Expected backup filename to end with '.db', got '%s'", backupFilename)
	}
}

func TestBackupDatabaseRejectsNonSQLite(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer CloseDB(db)
	setDBDialect(db, DialectPostgres)

	_, err = BackupDatabase(db, "postgres://example")
	if err == nil {
		t.Fatal("expected error for non-sqlite dialect")
	}
	if !strings.Contains(err.Error(), "SQLite only") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSQLiteQuoteLiteral(t *testing.T) {
	input := "/tmp/ma'rchat.db"
	got := sqliteQuoteLiteral(input)
	want := "'/tmp/ma''rchat.db'"
	if got != want {
		t.Fatalf("sqliteQuoteLiteral() = %q, want %q", got, want)
	}
}

func TestGetDatabaseStats(t *testing.T) {
	// Create a real database for this test
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	defer CloseDB(db)

	// Create schema
	CreateSchema(db)

	// Insert test messages
	now := time.Now()
	messages := []shared.Message{
		{Sender: "user1", Content: "Message 1", CreatedAt: now.Add(-2 * time.Hour), Encrypted: false},
		{Sender: "user2", Content: "Message 2", CreatedAt: now.Add(-1 * time.Hour), Encrypted: false},
		{Sender: "System", Content: "System message", CreatedAt: now, Encrypted: false},
	}

	for _, msg := range messages {
		if _, err := InsertMessage(db, msg); err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
	}

	// Get database stats
	stats, err := GetDatabaseStats(db)
	if err != nil {
		t.Fatalf("GetDatabaseStats failed: %v", err)
	}

	if !strings.Contains(stats, "Total Messages: 3") {
		t.Errorf("Expected stats to contain 'Total Messages: 3', got: %s", stats)
	}

	if !strings.Contains(stats, "Unique Users: 2") {
		t.Errorf("Expected stats to contain 'Unique Users: 2', got: %s", stats)
	}

	if !strings.Contains(stats, "Database Statistics:") {
		t.Errorf("Expected stats to contain 'Database Statistics:', got: %s", stats)
	}
}

func TestEditMessage(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	now := time.Now()
	id, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Content:   "original",
		CreatedAt: now,
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	t.Run("success", func(t *testing.T) {
		if err := EditMessage(db, id, "alice", "updated", false); err != nil {
			t.Fatalf("EditMessage failed: %v", err)
		}
		var content string
		var edited bool
		var isEnc bool
		if err := db.QueryRow(`SELECT content, edited, is_encrypted FROM messages WHERE message_id = ?`, id).Scan(&content, &edited, &isEnc); err != nil {
			t.Fatalf("query row: %v", err)
		}
		if content != "updated" {
			t.Errorf("content = %q, want updated", content)
		}
		if !edited {
			t.Error("edited flag not set")
		}
		if isEnc {
			t.Error("plain message edit should leave is_encrypted false")
		}
	})

	t.Run("encrypted_content_flag", func(t *testing.T) {
		eid, err := InsertMessage(db, shared.Message{
			Sender:    "alice",
			Content:   "original-cipher",
			CreatedAt: now.Add(2 * time.Minute),
			Encrypted: true,
		})
		if err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
		if err := EditMessage(db, eid, "alice", "updated-cipher", true); err != nil {
			t.Fatalf("EditMessage failed: %v", err)
		}
		var content string
		var isEnc bool
		if err := db.QueryRow(`SELECT content, is_encrypted FROM messages WHERE message_id = ?`, eid).Scan(&content, &isEnc); err != nil {
			t.Fatalf("query row: %v", err)
		}
		if content != "updated-cipher" {
			t.Errorf("content = %q, want updated-cipher", content)
		}
		if !isEnc {
			t.Error("encrypted edit should set is_encrypted true in DB")
		}
	})

	t.Run("wrong user", func(t *testing.T) {
		id2, err := InsertMessage(db, shared.Message{
			Sender:    "bob",
			Content:   "bob says",
			CreatedAt: now.Add(time.Minute),
			Encrypted: false,
		})
		if err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
		err = EditMessage(db, id2, "alice", "hijack", false)
		if err == nil {
			t.Fatal("expected error for wrong sender")
		}
		if !strings.Contains(err.Error(), "message not found or you are not the sender") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestDeleteMessage(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	now := time.Now()
	id, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Content:   "to delete",
		CreatedAt: now,
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	t.Run("by sender", func(t *testing.T) {
		if err := DeleteMessage(db, id, "alice", false); err != nil {
			t.Fatalf("DeleteMessage failed: %v", err)
		}
		var content string
		var deleted bool
		if err := db.QueryRow(`SELECT content, deleted FROM messages WHERE message_id = ?`, id).Scan(&content, &deleted); err != nil {
			t.Fatalf("query row: %v", err)
		}
		if content != "[deleted]" {
			t.Errorf("content = %q, want [deleted]", content)
		}
		if !deleted {
			t.Error("deleted flag not set")
		}
	})

	id2, err := InsertMessage(db, shared.Message{
		Sender:    "bob",
		Content:   "admin deletes me",
		CreatedAt: now.Add(2 * time.Minute),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	t.Run("by admin", func(t *testing.T) {
		if err := DeleteMessage(db, id2, "moderator", true); err != nil {
			t.Fatalf("DeleteMessage failed: %v", err)
		}
		var content string
		if err := db.QueryRow(`SELECT content FROM messages WHERE message_id = ?`, id2).Scan(&content); err != nil {
			t.Fatalf("query row: %v", err)
		}
		if content != "[deleted]" {
			t.Errorf("content = %q, want [deleted]", content)
		}
	})

	id3, err := InsertMessage(db, shared.Message{
		Sender:    "carol",
		Content:   "hands off",
		CreatedAt: now.Add(3 * time.Minute),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	t.Run("wrong user", func(t *testing.T) {
		err := DeleteMessage(db, id3, "dave", false)
		if err == nil {
			t.Fatal("expected error for non-sender")
		}
		if !strings.Contains(err.Error(), "message not found or you are not the sender") {
			t.Errorf("unexpected error: %v", err)
		}
		var content string
		if err := db.QueryRow(`SELECT content FROM messages WHERE message_id = ?`, id3).Scan(&content); err != nil {
			t.Fatalf("query row: %v", err)
		}
		if content != "hands off" {
			t.Errorf("content was changed: %q", content)
		}
	})
}

func TestSearchMessages(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	now := time.Now()
	msgs := []shared.Message{
		{Sender: "u1", Content: "hello world alpha", CreatedAt: now.Add(-3 * time.Hour), Encrypted: false},
		{Sender: "u2", Content: "other text", CreatedAt: now.Add(-2 * time.Hour), Encrypted: false},
		{Sender: "u1", Content: "alpha beta", CreatedAt: now.Add(-1 * time.Hour), Encrypted: false},
	}
	for _, m := range msgs {
		if _, err := InsertMessage(db, m); err != nil {
			t.Fatalf("InsertMessage failed: %v", err)
		}
	}
	if _, err := InsertMessage(db, shared.Message{
		Sender:    "Alice",
		Recipient: "Bob",
		Content:   "secret alpha dm",
		CreatedAt: now.Add(-30 * time.Minute),
		Encrypted: false,
	}); err != nil {
		t.Fatalf("InsertMessage DM failed: %v", err)
	}
	if _, err := InsertMessage(db, shared.Message{
		Sender:    "u3",
		Recipient: "   ",
		Content:   "whitespace recipient alpha",
		CreatedAt: now.Add(-20 * time.Minute),
		Encrypted: false,
	}); err != nil {
		t.Fatalf("InsertMessage whitespace recipient failed: %v", err)
	}

	tests := []struct {
		name      string
		username  string
		query     string
		limit     int
		wantCount int
		wantSub   string
	}{
		{
			name:      "public matching for any user",
			username:  "carol",
			query:     "alpha",
			limit:     10,
			wantCount: 3,
			wantSub:   "alpha",
		},
		{
			name:      "empty query matches visible non-deleted",
			username:  "carol",
			query:     "",
			limit:     10,
			wantCount: 4,
			wantSub:   "",
		},
		{
			name:      "no results",
			username:  "carol",
			query:     "zzzznonexistent999",
			limit:     10,
			wantCount: 0,
			wantSub:   "",
		},
		{
			name:      "dm party alice sees secret",
			username:  "alice",
			query:     "secret alpha",
			limit:     10,
			wantCount: 1,
			wantSub:   "secret alpha dm",
		},
		{
			name:      "dm party bob sees secret",
			username:  "bob",
			query:     "secret alpha",
			limit:     10,
			wantCount: 1,
			wantSub:   "secret alpha dm",
		},
		{
			name:      "bystander excluded from dm",
			username:  "carol",
			query:     "secret alpha",
			limit:     10,
			wantCount: 0,
			wantSub:   "",
		},
		{
			name:      "bystander wildcard excludes dm",
			username:  "carol",
			query:     "%",
			limit:     50,
			wantCount: 4,
			wantSub:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SearchMessages(db, tt.username, tt.query, tt.limit)
			if len(got) != tt.wantCount {
				t.Fatalf("len = %d, want %d", len(got), tt.wantCount)
			}
			if tt.wantSub != "" {
				for _, m := range got {
					if !strings.Contains(m.Content, tt.wantSub) {
						t.Errorf("result %q should contain %q", m.Content, tt.wantSub)
					}
				}
			}
		})
	}

	t.Run("deleted excluded", func(t *testing.T) {
		res := SearchMessages(db, "carol", "other", 10)
		if len(res) != 1 {
			t.Fatalf("before delete: len = %d, want 1", len(res))
		}
		if err := DeleteMessage(db, res[0].MessageID, "u2", false); err != nil {
			t.Fatalf("DeleteMessage: %v", err)
		}
		res = SearchMessages(db, "carol", "other", 10)
		if len(res) != 0 {
			t.Errorf("after delete: len = %d, want 0", len(res))
		}
		res = SearchMessages(db, "alice", "secret alpha", 10)
		if len(res) != 1 {
			t.Fatalf("dm party after unrelated delete: len = %d, want 1", len(res))
		}
		if err := DeleteMessage(db, res[0].MessageID, "Alice", false); err != nil {
			t.Fatalf("DeleteMessage DM: %v", err)
		}
		res = SearchMessages(db, "alice", "secret alpha", 10)
		if len(res) != 0 {
			t.Errorf("dm after delete: len = %d, want 0", len(res))
		}
		res = SearchMessages(db, "bob", "secret alpha", 10)
		if len(res) != 0 {
			t.Errorf("dm recipient after delete: len = %d, want 0", len(res))
		}
	})
}

func TestTogglePinMessage(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	id, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Content:   "pin me",
		CreatedAt: time.Now(),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	dmID, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Recipient: "bob",
		Content:   "private pin",
		CreatedAt: time.Now(),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage DM failed: %v", err)
	}

	t.Run("pin", func(t *testing.T) {
		pinned, err := TogglePinMessage(db, id)
		if err != nil {
			t.Fatalf("TogglePinMessage: %v", err)
		}
		if !pinned {
			t.Error("expected pinned true")
		}
		var dbPinned bool
		if err := dbQueryRow(db, fmt.Sprintf(`SELECT %s FROM messages WHERE message_id = ?`, coalesceBoolSQL(db, "pinned")), id).Scan(&dbPinned); err != nil {
			t.Fatalf("query: %v", err)
		}
		if !dbPinned {
			t.Error("db pinned not set")
		}
	})

	t.Run("unpin", func(t *testing.T) {
		pinned, err := TogglePinMessage(db, id)
		if err != nil {
			t.Fatalf("TogglePinMessage: %v", err)
		}
		if pinned {
			t.Error("expected pinned false after toggle")
		}
	})

	t.Run("reject pin on dm", func(t *testing.T) {
		pinned, err := TogglePinMessage(db, dmID)
		if err == nil {
			t.Fatal("expected error pinning direct message")
		}
		if !strings.Contains(err.Error(), "cannot pin a direct message") {
			t.Fatalf("error = %q, want cannot pin a direct message", err.Error())
		}
		if pinned {
			t.Error("expected pinned false on rejected pin")
		}
		var dbPinned bool
		if err := dbQueryRow(db, fmt.Sprintf(`SELECT %s FROM messages WHERE message_id = ?`, coalesceBoolSQL(db, "pinned")), dmID).Scan(&dbPinned); err != nil {
			t.Fatalf("query: %v", err)
		}
		if dbPinned {
			t.Error("dm should remain unpinned")
		}
	})

	t.Run("allow unpin of already pinned dm", func(t *testing.T) {
		if _, err := dbExec(db, `UPDATE messages SET pinned = ? WHERE message_id = ?`, true, dmID); err != nil {
			t.Fatalf("force pin DM: %v", err)
		}
		pinned, err := TogglePinMessage(db, dmID)
		if err != nil {
			t.Fatalf("TogglePinMessage unpin DM: %v", err)
		}
		if pinned {
			t.Error("expected pinned false after unpin")
		}
	})
}

func TestGetPinnedMessages(t *testing.T) {
	db, err := InitDB(":memory:")
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer CloseDB(db)

	CreateSchema(db)

	now := time.Now()
	idOld, err := InsertMessage(db, shared.Message{
		Sender:    "a",
		Content:   "older",
		CreatedAt: now.Add(-time.Hour),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	idNew, err := InsertMessage(db, shared.Message{
		Sender:    "b",
		Content:   "newer",
		CreatedAt: now,
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	dmID, err := InsertMessage(db, shared.Message{
		Sender:    "Alice",
		Recipient: "Bob",
		Content:   "pinned dm secret",
		CreatedAt: now.Add(-30 * time.Minute),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage DM failed: %v", err)
	}
	wsID, err := InsertMessage(db, shared.Message{
		Sender:    "u3",
		Recipient: "   ",
		Content:   "whitespace pinned",
		CreatedAt: now.Add(-45 * time.Minute),
		Encrypted: false,
	})
	if err != nil {
		t.Fatalf("InsertMessage whitespace recipient failed: %v", err)
	}

	if _, err := TogglePinMessage(db, idOld); err != nil {
		t.Fatalf("TogglePinMessage: %v", err)
	}
	if _, err := TogglePinMessage(db, idNew); err != nil {
		t.Fatalf("TogglePinMessage: %v", err)
	}
	if _, err := TogglePinMessage(db, wsID); err != nil {
		t.Fatalf("TogglePinMessage whitespace: %v", err)
	}
	if _, err := dbExec(db, `UPDATE messages SET pinned = ? WHERE message_id = ?`, true, dmID); err != nil {
		t.Fatalf("force pin DM: %v", err)
	}

	pinned := GetPinnedMessages(db, "carol")
	if len(pinned) != 3 {
		t.Fatalf("bystander len = %d, want 3", len(pinned))
	}
	if pinned[0].Content != "newer" || pinned[1].Content != "whitespace pinned" || pinned[2].Content != "older" {
		t.Errorf("order: got [%q, %q, %q], want [newer, whitespace pinned, older]", pinned[0].Content, pinned[1].Content, pinned[2].Content)
	}
	for _, m := range pinned {
		if m.MessageID == dmID {
			t.Errorf("bystander should not see pinned DM %d", m.MessageID)
		}
	}

	for _, caller := range []string{"alice", "bob", "Alice", "Bob"} {
		got := GetPinnedMessages(db, caller)
		foundDM := false
		for _, m := range got {
			if m.MessageID == dmID {
				foundDM = true
				break
			}
		}
		if !foundDM {
			t.Errorf("caller %q should see pinned DM", caller)
		}
	}
}

func TestFormatWSClose(t *testing.T) {
	t.Run("policy violation reason", func(t *testing.T) {
		const reason = "Username not allowed on this server"
		p := formatWSClose(websocket.ClosePolicyViolation, reason)
		if len(p) < 2 || len(p) > 123 {
			t.Fatalf("payload len %d, want 2..123", len(p))
		}
		code := int(binary.BigEndian.Uint16(p[:2]))
		if code != websocket.ClosePolicyViolation {
			t.Fatalf("close code %d, want %d", code, websocket.ClosePolicyViolation)
		}
		if got := string(p[2:]); got != reason {
			t.Fatalf("reason %q, want %q", got, reason)
		}
	})

	t.Run("truncates long reason to RFC 6455 limit", func(t *testing.T) {
		long := strings.Repeat("a", 200)
		p := formatWSClose(websocket.ClosePolicyViolation, long)
		if len(p) > 123 {
			t.Fatalf("payload len %d, want <= 123", len(p))
		}
	})

	t.Run("utf8 truncation does not split code points", func(t *testing.T) {
		s := strings.Repeat("世", 50)
		p := formatWSClose(websocket.ClosePolicyViolation, s)
		if len(p) > 123 {
			t.Fatalf("payload len %d", len(p))
		}
		reason := string(p[2:])
		if !utf8.ValidString(reason) {
			t.Fatal("truncated reason is not valid UTF-8")
		}
	})
}
