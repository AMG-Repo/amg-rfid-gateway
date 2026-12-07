package cache

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

// Open reading sessions (issue #156) are journaled in open_sessions so a
// power cut, SIGKILL or crash does not lose them: a row is written when a
// session opens, updated by the aggregator's periodic checkpoint, and removed
// in the same transaction that queues the closed session. On startup,
// RecoverOpenSessions queues every remaining row closed at its last
// checkpointed read and removes it.

// migrateOpenSessionsTable creates the open session journal. It is additive.
// A session is keyed by the aggregator's session id, unique per session: a
// closed session still waiting to be queued and the next open session of the
// same tag never share a row, even with the same first read time.
func migrateOpenSessionsTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS open_sessions (
			session_id INTEGER PRIMARY KEY,
			gateway_id TEXT NOT NULL,
			antenna_id TEXT NOT NULL,
			epc TEXT NOT NULL,
			first_ns INTEGER NOT NULL,
			last_ns INTEGER NOT NULL,
			read_count INTEGER NOT NULL,
			rssi INTEGER NOT NULL
		)
	`)
	if err != nil {
		return fmt.Errorf("failed to create open_sessions table: %w", err)
	}
	return nil
}

// OpenSessions inserts or updates the journal rows of open sessions (ids[i]
// is the session id of rs[i]), in one transaction.
func (c *SQLite) OpenSessions(ids []int64, rs []models.Reading) error {
	if len(ids) != len(rs) {
		return fmt.Errorf("open sessions: %d ids for %d sessions", len(ids), len(rs))
	}
	if len(rs) == 0 {
		return nil
	}
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		INSERT INTO open_sessions (session_id, gateway_id, antenna_id, epc, first_ns, last_ns, read_count, rssi)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (session_id)
		DO UPDATE SET last_ns = excluded.last_ns, read_count = excluded.read_count, rssi = excluded.rssi
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()
	for i, r := range rs {
		last := r.LastSeen
		if last.IsZero() {
			last = r.Timestamp
		}
		if _, err := stmt.Exec(ids[i], r.GatewayID, r.AntennaID, r.EPC, r.Timestamp.UnixNano(), last.UnixNano(), r.ReadCount, r.RSSI); err != nil {
			return fmt.Errorf("failed to journal open session: %w", err)
		}
	}
	return tx.Commit()
}

// CloseSessions queues closed sessions and removes their journal rows (ids[i]
// is the session id of rs[i]) in one transaction, so a crash can neither lose
// nor duplicate them. It writes directly, not through the async buffer.
func (c *SQLite) CloseSessions(ids []int64, rs []models.Reading) error {
	if len(ids) != len(rs) {
		return fmt.Errorf("close sessions: %d ids for %d sessions", len(ids), len(rs))
	}
	if len(rs) == 0 {
		return nil
	}
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()
	if err := queueSessions(tx, rs); err != nil {
		return err
	}
	del, err := tx.Prepare(`DELETE FROM open_sessions WHERE session_id = ?`)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer del.Close()
	for _, id := range ids {
		if _, err := del.Exec(id); err != nil {
			return fmt.Errorf("failed to remove open session: %w", err)
		}
	}
	return tx.Commit()
}

// RecoverOpenSessions queues every journaled session left by an unclean exit,
// closed at its last journaled read, and clears the journal, in one
// transaction. Call it on startup before the aggregator receives reads.
func (c *SQLite) RecoverOpenSessions() (int, error) {
	tx, err := c.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT gateway_id, antenna_id, epc, first_ns, last_ns, read_count, rssi FROM open_sessions ORDER BY first_ns, session_id`)
	if err != nil {
		return 0, fmt.Errorf("failed to read open sessions: %w", err)
	}
	var rs []models.Reading
	for rows.Next() {
		var r models.Reading
		var first, last int64
		if err := rows.Scan(&r.GatewayID, &r.AntennaID, &r.EPC, &first, &last, &r.ReadCount, &r.RSSI); err != nil {
			rows.Close()
			return 0, fmt.Errorf("failed to scan open session: %w", err)
		}
		r.Timestamp = time.Unix(0, first).UTC()
		r.LastSeen = time.Unix(0, last).UTC()
		rs = append(rs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("failed to read open sessions: %w", err)
	}
	if len(rs) == 0 {
		return 0, nil
	}
	if err := queueSessions(tx, rs); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM open_sessions`); err != nil {
		return 0, fmt.Errorf("failed to clear open sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit recovered sessions: %w", err)
	}
	return len(rs), nil
}

// queueSessions inserts closed sessions into pending_readings like flushOnce.
func queueSessions(tx *sql.Tx, rs []models.Reading) error {
	stmt, err := tx.Prepare(`
		INSERT INTO pending_readings
		(antenna_id, gateway_id, epc, rssi, timestamp, synced, retry_count, last_seen, read_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()
	for _, r := range rs {
		if _, err := stmt.Exec(r.AntennaID, r.GatewayID, r.EPC, r.RSSI, r.Timestamp, false, 0, sessionLastSeen(r), r.ReadCount); err != nil {
			return fmt.Errorf("failed to queue session: %w", err)
		}
	}
	return nil
}

// MaxOpenSessionID returns the largest journaled session id, or 0 when the
// journal is empty. The aggregator starts its ids above it, so a row left by
// a failed recovery is never reused by a new session.
func (c *SQLite) MaxOpenSessionID() (int64, error) {
	var id int64
	if err := c.db.QueryRow(`SELECT COALESCE(MAX(session_id), 0) FROM open_sessions`).Scan(&id); err != nil {
		return 0, fmt.Errorf("failed to read max open session id: %w", err)
	}
	return id, nil
}
