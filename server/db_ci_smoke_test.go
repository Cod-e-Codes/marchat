package server

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/Cod-e-Codes/marchat/shared"
)

// CI sets MARCHAT_CI_POSTGRES_URL and MARCHAT_CI_MYSQL_URL when Postgres / MySQL (or MariaDB)
// service containers are available. Local runs skip unless those variables are set.
// MySQL DSNs must start with mysql: or mysql:// (see detectDriver in db.go); otherwise InitDB uses SQLite.

func TestPostgresInitDBAndSchemaSmoke(t *testing.T) {
	dsn := os.Getenv("MARCHAT_CI_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set MARCHAT_CI_POSTGRES_URL to run Postgres smoke (see .github/workflows/go.yml)")
	}
	db, err := InitDB(dsn)
	if err != nil {
		t.Fatalf("InitDB postgres: %v", err)
	}
	defer CloseDB(db)

	if getDBDialect(db) != DialectPostgres {
		t.Fatalf("dialect = %v, want postgres", getDBDialect(db))
	}
	// SQLite-only: InitDB must not force MaxOpenConns(1) on remote backends.
	if db.Stats().MaxOpenConnections == 1 {
		t.Fatal("postgres MaxOpenConnections unexpectedly 1 (SQLite-only pool limit)")
	}

	CreateSchema(db)
	assertCISmokeTables(t, db, "postgres")
	assertCIHandshakeReplaySmoke(t, db)
	assertCISearchAndPinSmoke(t, db)
}

func TestMySQLInitDBAndSchemaSmoke(t *testing.T) {
	dsn := os.Getenv("MARCHAT_CI_MYSQL_URL")
	if dsn == "" {
		t.Skip("set MARCHAT_CI_MYSQL_URL to run MySQL/MariaDB smoke (see .github/workflows/go.yml)")
	}
	db, err := InitDB(dsn)
	if err != nil {
		t.Fatalf("InitDB mysql: %v", err)
	}
	defer CloseDB(db)

	if getDBDialect(db) != DialectMySQL {
		t.Fatalf("dialect = %v, want mysql", getDBDialect(db))
	}
	// SQLite-only: InitDB must not force MaxOpenConns(1) on remote backends.
	if db.Stats().MaxOpenConnections == 1 {
		t.Fatal("mysql MaxOpenConnections unexpectedly 1 (SQLite-only pool limit)")
	}

	CreateSchema(db)
	assertCISmokeTables(t, db, "mysql")
	assertCIHandshakeReplaySmoke(t, db)
	assertCISearchAndPinSmoke(t, db)
}

func assertCISmokeTables(t *testing.T, db *sql.DB, kind string) {
	t.Helper()
	tables := []string{"messages", "user_message_state", "ban_history"}
	for _, name := range tables {
		var n int
		var err error
		switch kind {
		case "postgres":
			err = dbQueryRow(db, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = ?`, name).Scan(&n)
		case "mysql":
			err = dbQueryRow(db, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?`, name).Scan(&n)
		default:
			t.Fatalf("unknown kind %q", kind)
		}
		if err != nil {
			t.Fatalf("table %q lookup: %v", name, err)
		}
		if n != 1 {
			t.Fatalf("expected table %q to exist (count=%d)", name, n)
		}
	}
}

func assertCIHandshakeReplaySmoke(t *testing.T, db *sql.DB) {
	t.Helper()
	invalidateRecentMessagesCache()

	now := time.Now()
	if _, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Content:   "ci-smoke-public",
		CreatedAt: now,
	}); err != nil {
		t.Fatalf("InsertMessage public: %v", err)
	}
	if _, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Recipient: "carol",
		Type:      shared.DirectMessage,
		Content:   "ci-smoke-dm",
		CreatedAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("InsertMessage dm: %v", err)
	}

	bobMsgs := GetRecentMessagesForUser(db, "bob", HandshakeReplayLimit, false)
	if len(bobMsgs) != 1 {
		t.Fatalf("bob visible replay len = %d, want 1", len(bobMsgs))
	}
	if bobMsgs[0].Content != "ci-smoke-public" {
		t.Fatalf("bob visible replay content = %q, want ci-smoke-public", bobMsgs[0].Content)
	}

	carolMsgs := GetRecentMessagesForUser(db, "carol", HandshakeReplayLimit, false)
	if len(carolMsgs) != 2 {
		t.Fatalf("carol visible replay len = %d, want 2", len(carolMsgs))
	}
}

func assertCISearchAndPinSmoke(t *testing.T, db *sql.DB) {
	t.Helper()
	invalidateRecentMessagesCache()

	now := time.Now()
	activeID, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Content:   "ci-smoke-searchable-term",
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("InsertMessage active: %v", err)
	}
	delID, err := InsertMessage(db, shared.Message{
		Sender:    "bob",
		Content:   "ci-smoke-searchable-term",
		CreatedAt: now.Add(time.Second),
	})
	if err != nil {
		t.Fatalf("InsertMessage deletable: %v", err)
	}
	if err := DeleteMessage(db, delID, "bob", false); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}

	dmID, err := InsertMessage(db, shared.Message{
		Sender:    "alice",
		Recipient: "bob",
		Content:   "ci-smoke-searchable-term dm-only",
		CreatedAt: now.Add(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("InsertMessage DM: %v", err)
	}

	found := SearchMessages(db, "carol", "ci-smoke-searchable-term", 10)
	if len(found) != 1 {
		t.Fatalf("search len = %d, want 1", len(found))
	}
	if found[0].MessageID != activeID {
		t.Fatalf("search message_id = %d, want %d", found[0].MessageID, activeID)
	}
	party := SearchMessages(db, "alice", "ci-smoke-searchable-term", 10)
	if len(party) != 2 {
		t.Fatalf("party search len = %d, want 2", len(party))
	}

	pinned, err := TogglePinMessage(db, activeID)
	if err != nil {
		t.Fatalf("TogglePinMessage: %v", err)
	}
	if !pinned {
		t.Fatal("expected pinned true after toggle")
	}
	if _, err := TogglePinMessage(db, dmID); err == nil {
		t.Fatal("expected error pinning direct message")
	}
	if _, err := dbExec(db, `UPDATE messages SET pinned = ? WHERE message_id = ?`, true, dmID); err != nil {
		t.Fatalf("force pin DM: %v", err)
	}
	pinnedList := GetPinnedMessages(db, "carol")
	if len(pinnedList) != 1 {
		t.Fatalf("pinned list len = %d, want 1", len(pinnedList))
	}
	if pinnedList[0].MessageID != activeID {
		t.Fatalf("pinned message_id = %d, want %d", pinnedList[0].MessageID, activeID)
	}
	partyPins := GetPinnedMessages(db, "bob")
	if len(partyPins) != 2 {
		t.Fatalf("party pinned list len = %d, want 2", len(partyPins))
	}
}
