package server

import (
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Cod-e-Codes/marchat/shared"

	"github.com/gorilla/websocket"
)

// CheckOrigin policy (see checkWebSocketOrigin in request_context.go):
//   - Empty Origin is allowed because terminal/TUI clients do not send one.
//   - Same-host and loopback hostnames are allowed for dev and browser-based admin panels.
//   - All other origins are rejected unless listed in MARCHAT_ALLOWED_ORIGINS.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     checkWebSocketOrigin,
}

// HandshakeReplayLimit is the scrollback window sent on every successful WebSocket handshake.
const HandshakeReplayLimit = 50

var (
	recentMessagesCache      []shared.Message
	recentMessagesCachedAt   time.Time
	recentMessagesCacheTTL   = 2 * time.Second
	recentMessagesCacheMutex sync.RWMutex
)

func invalidateRecentMessagesCache() {
	recentMessagesCacheMutex.Lock()
	defer recentMessagesCacheMutex.Unlock()
	recentMessagesCache = nil
	recentMessagesCachedAt = time.Time{}
}

func maxMessageRetention() int {
	maxMsgs := 1000
	if raw := strings.TrimSpace(os.Getenv("MARCHAT_MESSAGE_RETENTION_MAX")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			maxMsgs = n
		}
	}
	return maxMsgs
}

func messageTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("MARCHAT_MESSAGE_TTL_HOURS"))
	if raw == "" {
		return 0
	}
	h, err := strconv.Atoi(raw)
	if err != nil || h <= 0 {
		return 0
	}
	return time.Duration(h) * time.Hour
}

type WSMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type UserList struct {
	Users []string `json:"users"`
}

func InsertMessage(db *sql.DB, msg shared.Message) (int64, error) {
	var id int64
	channel := strings.ToLower(strings.TrimSpace(msg.Channel))
	if channel == "" {
		channel = "general"
	}
	if supportsLastInsertID(db) {
		result, err := dbExec(db, `INSERT INTO messages (sender, content, created_at, is_encrypted, recipient, channel) VALUES (?, ?, ?, ?, ?, ?)`,
			msg.Sender, msg.Content, msg.CreatedAt, msg.Encrypted, msg.Recipient, channel)
		if err != nil {
			log.Println("Insert error:", err)
			return 0, fmt.Errorf("insert message: %w", err)
		}
		var errID error
		id, errID = result.LastInsertId()
		if errID != nil {
			log.Println("Error getting last insert ID:", errID)
			return 0, fmt.Errorf("last insert id: %w", errID)
		}
	} else {
		err := dbQueryRow(db, `INSERT INTO messages (sender, content, created_at, is_encrypted, recipient, channel) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			msg.Sender, msg.Content, msg.CreatedAt, msg.Encrypted, msg.Recipient, channel).Scan(&id)
		if err != nil {
			log.Println("Insert returning error:", err)
			return 0, fmt.Errorf("insert message returning: %w", err)
		}
	}

	_, err := dbExec(db, `UPDATE messages SET message_id = ? WHERE id = ?`, id, id)
	if err != nil {
		log.Println("Error updating message_id:", err)
	}

	enforceMessageRetention(db)
	invalidateRecentMessagesCache()
	return id, nil
}

// InsertEncryptedMessage stores an encrypted message in the database
func InsertEncryptedMessage(db *sql.DB, encryptedMsg *shared.EncryptedMessage) error {
	var id int64
	if supportsLastInsertID(db) {
		result, err := dbExec(db, `INSERT INTO messages (sender, content, created_at, is_encrypted, encrypted_data, nonce, recipient) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			encryptedMsg.Sender, encryptedMsg.Content, encryptedMsg.CreatedAt,
			encryptedMsg.IsEncrypted, encryptedMsg.Encrypted, encryptedMsg.Nonce, encryptedMsg.Recipient)
		if err != nil {
			log.Println("Insert encrypted message error:", err)
			return fmt.Errorf("insert encrypted message: %w", err)
		}
		var errID error
		id, errID = result.LastInsertId()
		if errID != nil {
			log.Println("Error getting last insert ID for encrypted message:", errID)
		}
	} else {
		err := dbQueryRow(db, `INSERT INTO messages (sender, content, created_at, is_encrypted, encrypted_data, nonce, recipient) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			encryptedMsg.Sender, encryptedMsg.Content, encryptedMsg.CreatedAt,
			encryptedMsg.IsEncrypted, encryptedMsg.Encrypted, encryptedMsg.Nonce, encryptedMsg.Recipient).Scan(&id)
		if err != nil {
			log.Println("Insert encrypted message returning error:", err)
			return fmt.Errorf("insert encrypted message: %w", err)
		}
	}

	if id > 0 {
		_, err := dbExec(db, `UPDATE messages SET message_id = ? WHERE id = ?`, id, id)
		if err != nil {
			log.Println("Error updating message_id for encrypted message:", err)
		}
	}

	enforceMessageRetention(db)
	invalidateRecentMessagesCache()
	return nil
}

func normalizeMessageChannel(channel string) string {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch == "" {
		return "general"
	}
	return ch
}

func scanMessagesFromRows(rows *sql.Rows) []shared.Message {
	var messages []shared.Message
	for rows.Next() {
		var msg shared.Message
		var isEncrypted, edited, deleted bool
		if err := rows.Scan(&msg.Sender, &msg.Content, &msg.CreatedAt, &isEncrypted, &msg.MessageID, &edited, &deleted, &msg.Recipient, &msg.Channel); err != nil {
			continue
		}
		msg.Encrypted = isEncrypted
		msg.Edited = edited
		msg.Type = shared.TextMessage
		if strings.TrimSpace(msg.Recipient) != "" {
			msg.Type = shared.DirectMessage
		}
		msg.Channel = normalizeMessageChannel(msg.Channel)
		if deleted {
			msg.Type = shared.DeleteMessage
		}
		messages = append(messages, msg)
	}
	return messages
}

// GetRecentMessages returns the newest messages up to HandshakeReplayLimit (admin/utility path).
func GetRecentMessages(db *sql.DB) []shared.Message {
	return GetRecentMessagesWithLimit(db, HandshakeReplayLimit)
}

func GetRecentMessagesWithLimit(db *sql.DB, limit int) []shared.Message {
	if limit <= 0 {
		limit = HandshakeReplayLimit
	}

	if limit == HandshakeReplayLimit {
		recentMessagesCacheMutex.RLock()
		if time.Since(recentMessagesCachedAt) <= recentMessagesCacheTTL && len(recentMessagesCache) > 0 {
			out := make([]shared.Message, len(recentMessagesCache))
			copy(out, recentMessagesCache)
			recentMessagesCacheMutex.RUnlock()
			return out
		}
		recentMessagesCacheMutex.RUnlock()
	}

	rows, err := dbQuery(dbRead(db), fmt.Sprintf(`SELECT %s FROM messages ORDER BY created_at DESC LIMIT ?`, messageHistoryRowSelectColumns(db)), limit)
	if err != nil {
		log.Println("Query error:", err)
		return nil
	}
	defer rows.Close()

	messages := scanMessagesFromRows(rows)
	sortMessagesByTimestamp(messages)

	if limit == HandshakeReplayLimit {
		recentMessagesCacheMutex.Lock()
		recentMessagesCache = make([]shared.Message, len(messages))
		copy(recentMessagesCache, messages)
		recentMessagesCachedAt = time.Now()
		recentMessagesCacheMutex.Unlock()
	}

	return messages
}

func queryVisibleMessagesForUser(db *sql.DB, lowerUsername string, limit int) []shared.Message {
	if limit <= 0 {
		limit = HandshakeReplayLimit
	}
	rows, err := dbQuery(dbRead(db), visibleMessagesForUserSQL(db), lowerUsername, lowerUsername, limit)
	if err != nil {
		log.Printf("Query error in queryVisibleMessagesForUser for %s: %v", lowerUsername, err)
		return nil
	}
	defer rows.Close()
	return scanMessagesFromRows(rows)
}

func enforceMessageRetention(db *sql.DB) {
	maxMessages := maxMessageRetention()
	ttl := messageTTL()

	if ttl > 0 {
		for {
			// Nested subquery keeps MySQL happy (LIMIT inside IN/NOT IN is invalid otherwise).
			result, err := dbExec(db, `DELETE FROM messages WHERE id IN (
				SELECT id FROM (
					SELECT id FROM messages WHERE created_at < ? ORDER BY id ASC LIMIT 500
				) AS ttl_batch
			)`, time.Now().Add(-ttl))
			if err != nil {
				log.Printf("Error enforcing TTL retention: %v", err)
				break
			}
			rows, _ := result.RowsAffected()
			if rows == 0 {
				break
			}
		}
	}

	_, err := dbExec(db, `DELETE FROM messages WHERE id NOT IN (
		SELECT id FROM (
			SELECT id FROM messages ORDER BY id DESC LIMIT ?
		) AS keep_batch
	)`, maxMessages)
	if err != nil {
		log.Printf("Error enforcing message cap: %v", err)
	}
}

// GetRecentMessagesForUser returns up to limit messages visible to username for handshake replay.
func GetRecentMessagesForUser(db *sql.DB, username string, limit int, banGapsHistory bool) []shared.Message {
	lowerUsername := strings.ToLower(strings.TrimSpace(username))
	if limit <= 0 {
		limit = HandshakeReplayLimit
	}

	messages := queryVisibleMessagesForUser(db, lowerUsername, limit)
	sortMessagesByTimestamp(messages)

	if banGapsHistory {
		banPeriods, err := getUserBanPeriods(db, lowerUsername)
		if err != nil {
			log.Printf("Warning: failed to get ban periods for user %s: %v", username, err)
		} else if len(banPeriods) > 0 {
			filteredMessages := make([]shared.Message, 0, len(messages))
			for _, msg := range messages {
				if !isMessageInBanPeriod(msg.CreatedAt, banPeriods) {
					filteredMessages = append(filteredMessages, msg)
				}
			}
			messages = filteredMessages
		}
	}

	return messages
}

// touchUserLastSeen records a successful handshake in user_message_state (last_seen only).
func touchUserLastSeen(db *sql.DB, username string) error {
	lowerUsername := strings.ToLower(strings.TrimSpace(username))
	_, err := dbExec(db, touchUserLastSeenSQL(db), lowerUsername)
	return err
}

// clearUserMessageState deletes user's record from user_message_state
func clearUserMessageState(db *sql.DB, username string) error {
	_, err := dbExec(db, `DELETE FROM user_message_state WHERE username = ?`, username)
	return err
}

// recordBanEvent records a ban or kick in ban_history.
// expiresAt nil means a permanent ban; non-nil is the temporary kick expiry.
// Any previously open rows for the username are closed first so at most one
// open (unbanned_at IS NULL) row remains - the current moderation state.
func recordBanEvent(db *sql.DB, username, bannedBy string, expiresAt *time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin ban_history tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	closeQ := rebindQuery(db, `UPDATE ban_history SET unbanned_at = CURRENT_TIMESTAMP WHERE username = ? AND unbanned_at IS NULL`)
	if _, err := tx.Exec(closeQ, username); err != nil {
		return fmt.Errorf("close open ban_history rows: %w", err)
	}
	insertQ := rebindQuery(db, `INSERT INTO ban_history (username, banned_by, expires_at) VALUES (?, ?, ?)`)
	if _, err := tx.Exec(insertQ, username, bannedBy, expiresAt); err != nil {
		return fmt.Errorf("insert ban_history row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit ban_history tx: %w", err)
	}
	return nil
}

// recordUnbanEvent closes all open ban_history rows for username.
func recordUnbanEvent(db *sql.DB, username string) error {
	_, err := dbExec(db, `UPDATE ban_history SET unbanned_at = CURRENT_TIMESTAMP WHERE username = ? AND unbanned_at IS NULL`, username)
	return err
}

// getUserBanPeriods retrieves all ban periods for a user
func getUserBanPeriods(db *sql.DB, username string) ([]struct {
	BannedAt   time.Time
	UnbannedAt *time.Time
}, error) {
	rows, err := dbQuery(db, `SELECT banned_at, unbanned_at FROM ban_history WHERE username = ? ORDER BY banned_at ASC`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var periods []struct {
		BannedAt   time.Time
		UnbannedAt *time.Time
	}

	for rows.Next() {
		var bannedAt time.Time
		var unbannedAt *time.Time
		err := rows.Scan(&bannedAt, &unbannedAt)
		if err != nil {
			log.Printf("Warning: failed to scan ban period for user %s: %v", username, err)
			continue
		}
		periods = append(periods, struct {
			BannedAt   time.Time
			UnbannedAt *time.Time
		}{bannedAt, unbannedAt})
	}

	return periods, nil
}

// isMessageInBanPeriod checks if a message was sent during a user's ban period
func isMessageInBanPeriod(messageTime time.Time, banPeriods []struct {
	BannedAt   time.Time
	UnbannedAt *time.Time
}) bool {
	for _, period := range banPeriods {
		// If unbanned_at is nil, the user is still banned
		if period.UnbannedAt == nil {
			if messageTime.After(period.BannedAt) {
				return true
			}
		} else {
			// Check if message was sent during the ban period
			if messageTime.After(period.BannedAt) && messageTime.Before(*period.UnbannedAt) {
				return true
			}
		}
	}
	return false
}

// sortMessagesByTimestamp ensures messages are displayed in chronological order
// This provides server-side protection against ordering issues
func sortMessagesByTimestamp(messages []shared.Message) {
	sort.Slice(messages, func(i, j int) bool {
		// Primary sort: by timestamp
		if !messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].CreatedAt.Before(messages[j].CreatedAt)
		}
		// Secondary sort: by sender for deterministic ordering when timestamps are identical
		if messages[i].Sender != messages[j].Sender {
			return messages[i].Sender < messages[j].Sender
		}
		// Tertiary sort: by content for full deterministic ordering
		return messages[i].Content < messages[j].Content
	})
}

func ClearMessages(db *sql.DB) error {
	_, err := dbExec(db, `DELETE FROM messages`)
	if err != nil {
		invalidateRecentMessagesCache()
		return err
	}
	_, err = dbExec(db, `DELETE FROM user_message_state`)
	invalidateRecentMessagesCache()
	return err
}

// messageParties returns the stored sender and recipient for messageID.
// recipient is empty for channel/public rows (including whitespace-only values).
// Uses the writer handle (not dbRead) so edit/delete/reaction routing cannot
// disagree with a concurrent writer due to reader-pool lag.
func messageParties(db *sql.DB, messageID int64) (sender, recipient string, err error) {
	var rawRecipient string
	err = dbQueryRow(db, `SELECT sender, COALESCE(recipient, '') FROM messages WHERE message_id = ?`, messageID).Scan(&sender, &rawRecipient)
	if err != nil {
		return "", "", err
	}
	return sender, strings.TrimSpace(rawRecipient), nil
}

func isMessageParty(username, sender, recipient string) bool {
	u := strings.ToLower(strings.TrimSpace(username))
	if u == "" {
		return false
	}
	if u == strings.ToLower(strings.TrimSpace(sender)) {
		return true
	}
	if recipient != "" && u == strings.ToLower(recipient) {
		return true
	}
	return false
}

func EditMessage(db *sql.DB, messageID int64, sender, newContent string, encrypted bool) error {
	result, err := dbExec(db, editMessageUpdateSQL(db),
		newContent, encrypted, messageID, sender)
	if err != nil {
		return fmt.Errorf("edit message: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("message not found or you are not the sender")
	}
	invalidateRecentMessagesCache()
	return nil
}

func DeleteMessage(db *sql.DB, messageID int64, sender string, isAdmin bool) error {
	var query string
	var args []interface{}
	if isAdmin {
		query = deleteMessageUpdateSQL(db, false)
		args = []interface{}{messageID}
	} else {
		query = deleteMessageUpdateSQL(db, true)
		args = []interface{}{messageID, sender}
	}
	result, err := dbExec(db, query, args...)
	if err != nil {
		return fmt.Errorf("delete message: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("message not found or you are not the sender")
	}
	invalidateRecentMessagesCache()
	return nil
}

func SearchMessages(db *sql.DB, username, query string, limit int) []shared.Message {
	if limit <= 0 {
		limit = 20
	}
	lowerUsername := strings.ToLower(strings.TrimSpace(username))
	rows, err := dbQuery(dbRead(db), searchMessagesSQL(db),
		"%"+query+"%", lowerUsername, lowerUsername, limit)
	if err != nil {
		log.Println("Search query error:", err)
		return nil
	}
	defer rows.Close()
	var messages []shared.Message
	for rows.Next() {
		var msg shared.Message
		var isEncrypted bool
		err := rows.Scan(&msg.Sender, &msg.Content, &msg.CreatedAt, &isEncrypted, &msg.MessageID)
		if err == nil {
			msg.Encrypted = isEncrypted
			messages = append(messages, msg)
		}
	}
	return messages
}

func TogglePinMessage(db *sql.DB, messageID int64) (bool, error) {
	var currentlyPinned bool
	var recipient string
	err := dbQueryRow(db, fmt.Sprintf(`SELECT %s, COALESCE(recipient, '') FROM messages WHERE message_id = ?`, coalesceBoolSQL(db, "pinned")), messageID).Scan(&currentlyPinned, &recipient)
	if err != nil {
		return false, fmt.Errorf("message not found: %w", err)
	}
	if !currentlyPinned && strings.TrimSpace(recipient) != "" {
		return false, fmt.Errorf("cannot pin a direct message")
	}
	newPinned := !currentlyPinned
	_, err = dbExec(db, `UPDATE messages SET pinned = ? WHERE message_id = ?`, newPinned, messageID)
	if err != nil {
		return false, fmt.Errorf("toggle pin: %w", err)
	}
	return newPinned, nil
}

func GetPinnedMessages(db *sql.DB, username string) []shared.Message {
	lowerUsername := strings.ToLower(strings.TrimSpace(username))
	rows, err := dbQuery(dbRead(db), pinnedMessagesSQL(db), lowerUsername, lowerUsername)
	if err != nil {
		log.Println("Pinned messages query error:", err)
		return nil
	}
	defer rows.Close()
	var messages []shared.Message
	for rows.Next() {
		var msg shared.Message
		err := rows.Scan(&msg.Sender, &msg.Content, &msg.CreatedAt, &msg.MessageID)
		if err == nil {
			messages = append(messages, msg)
		}
	}
	return messages
}

// BackupDatabase creates a backup of the current database. In-process backup is
// supported for SQLite only; other dialects require native backup tools.
func BackupDatabase(db *sql.DB, dbPath string) (string, error) {
	if db == nil {
		return "", fmt.Errorf("database connection required for backup")
	}
	if getDBDialect(db) != DialectSQLite {
		return "", fmt.Errorf("automatic backup via :backup is supported for SQLite only; for %s use native backup tools with MARCHAT_DB_PATH", getDBDialect(db))
	}
	// Generate backup filename with timestamp
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	backupFilename := fmt.Sprintf("marchat_backup_%s.db", timestamp)

	// Get directory of the original database
	dbDir := filepath.Dir(dbPath)
	backupPath := filepath.Join(dbDir, backupFilename)

	// Open the database connection for backup
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return "", fmt.Errorf("failed to open database for backup: %v", err)
	}
	defer db.Close()

	// For WAL mode, we need to checkpoint the WAL file to ensure all data is in the main file
	// This is safe to do while the database is in use
	_, err = dbExec(db, "PRAGMA wal_checkpoint(FULL);")
	if err != nil {
		log.Printf("Warning: WAL checkpoint failed during backup: %v", err)
		// Continue with backup even if checkpoint fails
	}

	// Use SQLite's built-in backup functionality
	// This ensures we get a consistent snapshot even with WAL mode
	backupDB, err := sql.Open("sqlite", backupPath)
	if err != nil {
		return "", fmt.Errorf("failed to create backup database: %v", err)
	}
	defer backupDB.Close()

	// Execute VACUUM INTO to create a clean backup
	// This creates a complete, consistent copy of the database
	stmt := "VACUUM INTO " + sqliteQuoteLiteral(backupPath) + ";"
	_, err = dbExec(db, stmt)
	if err != nil {
		return "", fmt.Errorf("failed to create database backup: %v", err)
	}

	return backupFilename, nil
}

// sqliteQuoteLiteral returns s as a single-quoted SQLite string literal (embedded ' doubled).
func sqliteQuoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// GetDatabaseStats returns statistics about the database
func GetDatabaseStats(db *sql.DB) (string, error) {
	var stats strings.Builder
	read := dbRead(db)

	// Count messages
	var messageCount int
	err := dbQueryRow(read, "SELECT COUNT(*) FROM messages").Scan(&messageCount)
	if err != nil {
		return "", fmt.Errorf("failed to count messages: %v", err)
	}

	// Count unique users
	var userCount int
	err = dbQueryRow(read, "SELECT COUNT(DISTINCT sender) FROM messages WHERE sender != 'System'").Scan(&userCount)
	if err != nil {
		return "", fmt.Errorf("failed to count users: %v", err)
	}

	// Get oldest and newest message dates
	var oldestDate, newestDate sql.NullString
	err = dbQueryRow(read, "SELECT MIN(created_at), MAX(created_at) FROM messages").Scan(&oldestDate, &newestDate)
	if err != nil {
		return "", fmt.Errorf("failed to get date range: %v", err)
	}

	stats.WriteString("Database Statistics:\n")
	stats.WriteString(fmt.Sprintf("  Total Messages: %d\n", messageCount))
	stats.WriteString(fmt.Sprintf("  Unique Users: %d\n", userCount))
	if oldestDate.Valid && newestDate.Valid {
		stats.WriteString(fmt.Sprintf("  Date Range: %s to %s\n", oldestDate.String, newestDate.String))
	}

	return stats.String(), nil
}

func (h *Hub) broadcastUserList() {
	h.clientsMutex.RLock()
	usernames := []string{}
	for client := range h.clients {
		if client.username != "" {
			usernames = append(usernames, client.username)
		}
	}
	sort.Strings(usernames)
	userList := UserList{Users: usernames}
	payload, _ := json.Marshal(userList)
	msg := WSMessage{Type: "userlist", Data: payload}
	for client := range h.clients {
		select {
		case client.send <- msg:
		default:
			log.Printf("Dropping user list update for client %s (send buffer full)", client.username)
		}
	}
	h.clientsMutex.RUnlock()
}

// formatWSClose returns RFC 6455 close frame application data: 2-byte status (big-endian)
// plus optional UTF-8 reason, total length at most 123 bytes.
func formatWSClose(code int, text string) []byte {
	const maxPayload = 123
	maxText := maxPayload - 2
	if maxText < 0 {
		maxText = 0
	}
	text = truncateUTF8CloseReason(text, maxText)
	return websocket.FormatCloseMessage(code, text)
}

func truncateUTF8CloseReason(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

type adminAuth struct {
	admins   map[string]struct{}
	adminKey string
}

func ServeWs(hub *Hub, db *sql.DB, adminList []string, adminKey string, banGapsHistory bool, maxFileBytes, maxMessageBytes int64, dbPath string) http.HandlerFunc {
	auth := adminAuth{admins: make(map[string]struct{}), adminKey: adminKey}
	for _, u := range adminList {
		auth.admins[strings.ToLower(u)] = struct{}{}
	}

	// Parse allowed users from environment variable (username allowlist)
	var allowedUsers map[string]struct{}
	if allowedUsersEnv := os.Getenv("MARCHAT_ALLOWED_USERS"); allowedUsersEnv != "" {
		allowedUsers = make(map[string]struct{})
		for _, u := range strings.Split(allowedUsersEnv, ",") {
			username := strings.TrimSpace(u)
			if username != "" {
				allowedUsers[strings.ToLower(username)] = struct{}{}
			}
		}
		log.Printf("Username allowlist enabled with %d allowed users", len(allowedUsers))
	}

	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Println("WebSocket upgrade error:", err)
			return
		}
		// Expect handshake as first message
		var hs shared.Handshake
		err = conn.ReadJSON(&hs)
		if err != nil {
			if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.CloseProtocolError, "Invalid handshake")); err != nil {
				log.Printf("WriteMessage error: %v", err)
			}
			conn.Close()
			return
		}
		username := strings.TrimSpace(hs.Username)
		if username == "" {
			if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Username required")); err != nil {
				log.Printf("WriteMessage error: %v", err)
			}
			conn.Close()
			return
		}

		// Validate username format
		if err := validateUsername(username); err != nil {
			SecurityLogger.Warn("Invalid username attempt", map[string]interface{}{
				"username": username,
				"error":    err.Error(),
				"ip":       getClientIP(r),
			})
			if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Invalid username: "+err.Error())); err != nil {
				log.Printf("WriteMessage error: %v", err)
			}
			conn.Close()
			return
		}

		lu := strings.ToLower(username)

		// Check username allowlist if enabled
		if allowedUsers != nil {
			if _, allowed := allowedUsers[lu]; !allowed {
				SecurityLogger.Warn("Username not in allowlist", map[string]interface{}{
					"username": username,
					"ip":       getClientIP(r),
				})
				log.Printf("User '%s' (IP: %s) rejected - not in allowed users list", username, getClientIP(r))
				if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Username not allowed on this server")); err != nil {
					log.Printf("WriteMessage error: %v", err)
				}
				conn.Close()
				return
			}
		}
		isAdmin := false
		if hs.Admin {
			if _, ok := auth.admins[lu]; !ok {
				if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Not an admin user")); err != nil {
					log.Printf("WriteMessage error: %v", err)
				}
				conn.Close()
				return
			}
			if !hmac.Equal([]byte(hs.AdminKey), []byte(auth.adminKey)) {
				failMsg, _ := json.Marshal(map[string]string{"reason": "invalid admin key"})
				if err := conn.WriteJSON(WSMessage{Type: "auth_failed", Data: failMsg}); err != nil {
					log.Printf("WriteMessage error: %v", err)
				}
				if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Invalid admin key")); err != nil {
					log.Printf("WriteMessage error: %v", err)
				}
				conn.Close()
				return
			}
			isAdmin = true
		}

		// Extract IP address
		ipAddr := getClientIP(r)

		// Atomically reserve username before creating client/session state.
		if !hub.TryReserveUsername(username) {
			log.Printf("Duplicate username attempt blocked: '%s' (IP: %s)", username, ipAddr)
			if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "Username already taken - please choose a different username")); err != nil {
				log.Printf("WriteMessage error: %v", err)
			}
			conn.Close()
			return
		}
		usernameReserved := true
		defer func() {
			if usernameReserved {
				hub.ReleaseUsername(username)
			}
		}()

		// Check if user is banned
		if hub.IsUserBanned(username) {
			log.Printf("Banned user '%s' (IP: %s) attempted to connect", username, ipAddr)
			if err := conn.WriteMessage(websocket.CloseMessage, formatWSClose(websocket.ClosePolicyViolation, "You are banned from this server")); err != nil {
				log.Printf("WriteMessage error: %v", err)
			}
			conn.Close()
			return
		}

		client := &Client{
			hub:                  hub,
			conn:                 conn,
			send:                 make(chan interface{}, 256),
			db:                   db,
			username:             username,
			isAdmin:              isAdmin,
			ipAddr:               ipAddr,
			pluginCommandHandler: hub.pluginCommandHandler,
			maxFileBytes:         maxFileBytes,
			maxMessageBytes:      maxMessageBytes,
			dbPath:               dbPath,
		}
		log.Printf("Client %s connected (admin=%v, IP: %s)", username, isAdmin, ipAddr)
		hub.register <- client
		usernameReserved = false

		if persistedChannel := LoadUserChannel(db, username); persistedChannel != "" && persistedChannel != "general" {
			hub.leaveChannel(client, "general")
			hub.joinChannel(client, persistedChannel)
		}

		// Start writePump before enqueuing history so the channel has a
		// consumer.  Without this, replaying messages + reactions + receipts
		// into the 256-capacity channel can block the handler goroutine
		// indefinitely when total items exceed the buffer.
		go client.writePump()

		msgs := GetRecentMessagesForUser(db, username, HandshakeReplayLimit, banGapsHistory)
		if err := touchUserLastSeen(db, username); err != nil {
			log.Printf("Warning: failed to record last_seen for user %s: %v", username, err)
		}
		messageIDs := make([]int64, 0, len(msgs))
		for _, msg := range msgs {
			select {
			case client.send <- msg:
			default:
				log.Printf("Dropping history message for new client %s (send buffer full)", username)
			}
			if msg.MessageID > 0 {
				messageIDs = append(messageIDs, msg.MessageID)
			}
		}
		for _, reactionMsg := range LoadReactionsForMessages(db, messageIDs) {
			select {
			case client.send <- reactionMsg:
			default:
				log.Printf("Dropping reaction replay for new client %s (send buffer full)", username)
			}
		}
		for _, receiptMsg := range LoadReadReceiptsForMessages(db, username, messageIDs) {
			select {
			case client.send <- receiptMsg:
			default:
				log.Printf("Dropping read receipt replay for new client %s (send buffer full)", username)
			}
		}
		hub.broadcastUserList()

		go client.readPump()
	}
}
