package cache

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

func openSession(epc string, first time.Time, last time.Time, count, rssi int) models.Reading {
	return models.Reading{AntennaID: "almacen", GatewayID: "gw", EPC: epc, RSSI: rssi, Timestamp: first, LastSeen: last, ReadCount: count}
}

func reopen(t *testing.T, c *SQLite, path string) *SQLite {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// A session persisted on open and updated by a checkpoint is recovered after a
// restart as a closed reading with its last checkpointed state, once.
func TestOpenSessions_RecoveredAfterRestartWithLastCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	c, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)
	if err := c.OpenSessions([]int64{1}, []models.Reading{openSession("E1", first, first, 1, -70)}); err != nil {
		t.Fatalf("OpenSessions(open): %v", err)
	}
	if err := c.OpenSessions([]int64{1}, []models.Reading{openSession("E1", first, first.Add(4*time.Second), 9, -55)}); err != nil {
		t.Fatalf("OpenSessions(checkpoint): %v", err)
	}

	c = reopen(t, c, path)
	n, err := c.RecoverOpenSessions()
	if err != nil || n != 1 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 1, nil", n, err)
	}
	got, err := c.GetUnsynced(10)
	if err != nil || len(got) != 1 {
		t.Fatalf("GetUnsynced = %v, %v; want 1 reading", got, err)
	}
	r := got[0]
	if r.EPC != "E1" || r.AntennaID != "almacen" || r.GatewayID != "gw" || r.ReadCount != 9 || r.RSSI != -55 {
		t.Errorf("recovered = %+v; want E1/almacen/gw count 9 rssi -55", r)
	}
	if !r.Timestamp.Equal(first) || !r.LastSeen.Equal(first.Add(4*time.Second)) {
		t.Errorf("recovered times = %v..%v; want %v..%v", r.Timestamp, r.LastSeen, first, first.Add(4*time.Second))
	}

	if n, err := c.RecoverOpenSessions(); err != nil || n != 0 {
		t.Errorf("second RecoverOpenSessions = %d, %v; want 0, nil", n, err)
	}
	if got, _ := c.GetUnsynced(10); len(got) != 1 {
		t.Errorf("after second recover GetUnsynced has %d; want 1 (no duplicate)", len(got))
	}
}

// Closing a session queues it and forgets the open row in one step, so a
// restart recovers nothing extra.
func TestCloseSessions_QueuesAndRemovesOpenRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	c, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)
	open := openSession("E1", first, first, 1, -70)
	other := openSession("E2", first, first, 1, -60)
	if err := c.OpenSessions([]int64{1, 2}, []models.Reading{open, other}); err != nil {
		t.Fatal(err)
	}
	closed := openSession("E1", first, first.Add(2*time.Second), 4, -61)
	if err := c.CloseSessions([]int64{1}, []models.Reading{closed}); err != nil {
		t.Fatalf("CloseSessions: %v", err)
	}
	if got, _ := c.GetUnsynced(10); len(got) != 1 || got[0].EPC != "E1" || got[0].ReadCount != 4 {
		t.Fatalf("queued after close = %+v; want only E1 with 4 reads", got)
	}

	c = reopen(t, c, path)
	n, err := c.RecoverOpenSessions()
	if err != nil || n != 1 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 1 (only E2 still open)", n, err)
	}
	got, _ := c.GetUnsynced(10)
	if len(got) != 2 {
		t.Fatalf("GetUnsynced = %+v; want E1 and E2", got)
	}
}

// A database without open sessions recovers nothing.
func TestRecoverOpenSessions_EmptyIsNoop(t *testing.T) {
	c, err := NewSQLite(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if n, err := c.RecoverOpenSessions(); err != nil || n != 0 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 0, nil", n, err)
	}
	if got, _ := c.GetUnsynced(10); len(got) != 0 {
		t.Fatalf("GetUnsynced = %+v; want none", got)
	}
}

// Two sessions of the same tag with the same first read time (wall clock
// stepped back) keep separate rows: closing the older one must not delete the
// newer one's row.
func TestCloseSessions_SameFirstReadDifferentSessionsKeepSeparateRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	c, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)
	older := openSession("E1", first, first.Add(time.Second), 3, -60)
	newer := openSession("E1", first, first, 1, -58)
	if err := c.OpenSessions([]int64{1, 2}, []models.Reading{older, newer}); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseSessions([]int64{1}, []models.Reading{older}); err != nil {
		t.Fatal(err)
	}

	c = reopen(t, c, path)
	n, err := c.RecoverOpenSessions()
	if err != nil || n != 1 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 1 (the newer session)", n, err)
	}
	got, _ := c.GetUnsynced(10)
	if len(got) != 2 {
		t.Fatalf("GetUnsynced = %+v; want the closed older session and the recovered newer one", got)
	}
}

// Mismatched ids and sessions are rejected without writing anything.
func TestOpenAndCloseSessions_RejectMismatchedIDs(t *testing.T) {
	c, err := NewSQLite(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := openSession("E1", time.Now(), time.Now(), 1, -60)
	if err := c.OpenSessions([]int64{1, 2}, []models.Reading{r}); err == nil {
		t.Error("OpenSessions with 2 ids for 1 session = nil; want error")
	}
	if err := c.CloseSessions(nil, []models.Reading{r}); err == nil {
		t.Error("CloseSessions with 0 ids for 1 session = nil; want error")
	}
	if got, _ := c.GetUnsynced(10); len(got) != 0 {
		t.Errorf("GetUnsynced = %+v; want nothing queued", got)
	}
	if n, _ := c.RecoverOpenSessions(); n != 0 {
		t.Errorf("RecoverOpenSessions = %d; want 0", n)
	}
}

// MaxOpenSessionID reports the largest journaled session id, 0 when empty.
func TestMaxOpenSessionID(t *testing.T) {
	c, err := NewSQLite(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got, err := c.MaxOpenSessionID(); err != nil || got != 0 {
		t.Fatalf("empty MaxOpenSessionID = %d, %v; want 0, nil", got, err)
	}
	now := time.Now()
	if err := c.OpenSessions([]int64{7, 42}, []models.Reading{openSession("A", now, now, 1, -60), openSession("B", now, now, 1, -60)}); err != nil {
		t.Fatal(err)
	}
	if got, err := c.MaxOpenSessionID(); err != nil || got != 42 {
		t.Fatalf("MaxOpenSessionID = %d, %v; want 42, nil", got, err)
	}
}
