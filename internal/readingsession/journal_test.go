package readingsession

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	cachepkg "github.com/amg-rfid/amg-rfid-gateway/internal/cache"
	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

type fakeJournal struct {
	mu       sync.Mutex
	opened   [][]models.Reading
	closed   []models.Reading
	closeErr error
}

func (j *fakeJournal) OpenSessions(ids []int64, rs []models.Reading) error {
	if len(ids) != len(rs) {
		panic("ids/sessions mismatch")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.opened = append(j.opened, append([]models.Reading(nil), rs...))
	return nil
}

func (j *fakeJournal) CloseSessions(ids []int64, rs []models.Reading) error {
	if len(ids) != len(rs) {
		panic("ids/sessions mismatch")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closeErr != nil {
		return j.closeErr
	}
	j.closed = append(j.closed, rs...)
	return nil
}

func (j *fakeJournal) openCalls() [][]models.Reading {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([][]models.Reading(nil), j.opened...)
}

func newCache(t *testing.T, path string) *cachepkg.SQLite {
	t.Helper()
	c, err := cachepkg.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Issue #156 acceptance: a session open at shutdown (crash, no clean
// shutdown) is recovered and closed after restart with its last checkpoint.
func TestRestart_RecoversSessionOpenAtCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	cache := newCache(t, path)
	a := New(cache, 5*time.Second, time.Minute).WithJournal(cache)
	now := time.Now()
	for i := 0; i < 3; i++ {
		mustStore(t, a, models.Reading{AntennaID: "almacen", GatewayID: "gw", EPC: "E1", RSSI: -62 + i, Timestamp: now.Add(time.Duration(i) * time.Second)})
	}
	if err := a.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	// Read after the last checkpoint: lost by the crash (at most one interval).
	mustStore(t, a, models.Reading{AntennaID: "almacen", GatewayID: "gw", EPC: "E1", RSSI: -50, Timestamp: now.Add(3 * time.Second)})

	// Crash: no ShutdownQueue.
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := newCache(t, path)
	defer restarted.Close()
	n, err := restarted.RecoverOpenSessions()
	if err != nil || n != 1 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 1", n, err)
	}
	got, err := restarted.GetUnsynced(10)
	if err != nil || len(got) != 1 {
		t.Fatalf("GetUnsynced = %v, %v; want 1 session", got, err)
	}
	r := got[0]
	if r.ReadCount != 3 || r.RSSI != -60 {
		t.Errorf("recovered count %d rssi %d; want 3, -60", r.ReadCount, r.RSSI)
	}
	if !r.Timestamp.Equal(now.Round(0)) || !r.LastSeen.Equal(now.Add(2*time.Second).Round(0)) {
		t.Errorf("recovered times %v..%v; want first read..third read", r.Timestamp, r.LastSeen)
	}
}

// A session persisted on open survives a crash before any checkpoint.
func TestRestart_RecoversSessionOpenedBeforeAnyCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	cache := newCache(t, path)
	a := New(cache, 5*time.Second, time.Minute).WithJournal(cache)
	mustStore(t, a, models.Reading{AntennaID: "almacen", GatewayID: "gw", EPC: "E1", RSSI: -62, Timestamp: time.Now()})
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := newCache(t, path)
	defer restarted.Close()
	if n, err := restarted.RecoverOpenSessions(); err != nil || n != 1 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 1", n, err)
	}
	if got, _ := restarted.GetUnsynced(10); len(got) != 1 || got[0].ReadCount != 1 {
		t.Fatalf("GetUnsynced = %+v; want 1 session with 1 read", got)
	}
}

// Clean shutdown keeps emitting open sessions and leaves nothing to recover,
// so the session is queued exactly once.
func TestCleanShutdown_WithJournal_QueuesOnceAndLeavesNothingOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	cache := newCache(t, path)
	a := New(cache, 5*time.Second, time.Minute).WithJournal(cache)
	now := time.Now()
	for i := 0; i < 3; i++ {
		mustStore(t, a, models.Reading{AntennaID: "almacen", GatewayID: "gw", EPC: "E1", RSSI: -62 + i, Timestamp: now.Add(time.Duration(i) * time.Millisecond)})
	}
	if err := ShutdownQueue(a, cache); err != nil {
		t.Fatalf("ShutdownQueue: %v", err)
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := newCache(t, path)
	defer restarted.Close()
	if n, err := restarted.RecoverOpenSessions(); err != nil || n != 0 {
		t.Fatalf("RecoverOpenSessions = %d, %v; want 0", n, err)
	}
	got, _ := restarted.GetUnsynced(10)
	if len(got) != 1 || got[0].ReadCount != 3 || got[0].RSSI != -60 {
		t.Fatalf("GetUnsynced = %+v; want one session, 3 reads, rssi -60", got)
	}
}

// With a journal, closed sessions go through CloseSessions; a failure keeps
// them for the next flush, which then closes each exactly once.
func TestJournal_CloseFailureKeepsSessionsForRetry(t *testing.T) {
	next := &recordingStore{}
	j := &fakeJournal{closeErr: errors.New("disk busy")}
	a := New(next, 5*time.Second, time.Minute).WithJournal(j)
	mustStore(t, a, read("E1", "almacen", 0, -60))
	mustStore(t, a, read("E2", "almacen", 0, -61))

	if err := a.FlushIdle(t0.Add(10 * time.Second)); err == nil {
		t.Fatal("FlushIdle with failing journal = nil; want error")
	}
	j.mu.Lock()
	j.closeErr = nil
	j.mu.Unlock()
	if err := a.FlushIdle(t0.Add(11 * time.Second)); err != nil {
		t.Fatalf("retry FlushIdle: %v", err)
	}
	if len(j.closed) != 2 {
		t.Fatalf("closed = %+v; want E1 and E2 once", j.closed)
	}
	if got := next.all(); len(got) != 0 {
		t.Fatalf("next.Store got %+v; want closes only through the journal", got)
	}
}

// A new session is journaled on open; a checkpoint writes only sessions that
// changed since the last write.
func TestJournal_OpenThenCheckpointOnlyChanged(t *testing.T) {
	j := &fakeJournal{}
	a := New(&recordingStore{}, 5*time.Second, time.Minute).WithJournal(j)
	mustStore(t, a, read("E1", "almacen", 0, -60))
	mustStore(t, a, read("E2", "almacen", 0, -61))
	if calls := j.openCalls(); len(calls) != 2 || calls[0][0].ReadCount != 1 {
		t.Fatalf("open calls = %+v; want one per new session", calls)
	}

	mustStore(t, a, read("E1", "almacen", time.Second, -55))
	if err := a.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	calls := j.openCalls()
	if len(calls) != 3 || len(calls[2]) != 1 || calls[2][0].EPC != "E1" || calls[2][0].ReadCount != 2 || calls[2][0].RSSI != -55 {
		t.Fatalf("checkpoint call = %+v; want only E1 with 2 reads, rssi -55", calls[len(calls)-1])
	}

	if err := a.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	if calls := j.openCalls(); len(calls) != 3 {
		t.Fatalf("checkpoint without changes wrote %+v; want no write", calls[3:])
	}
}
