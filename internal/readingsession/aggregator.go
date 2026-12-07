// Package readingsession merges repeated reads of the same tag into one
// reading session before they reach the upload queue.
//
// A reader reports a tag tens of times per second while it stays in range.
// The Aggregator keeps one open session per (gateway, antenna, EPC): the first
// read sets Timestamp, later reads move LastSeen, raise ReadCount and keep the
// highest RSSI. A session is closed once the tag has not been read for the
// idle window, once it has been open for the max window, or on shutdown, and
// is then handed to the queue.
//
// With a Journal (WithJournal), open sessions are also persisted on open and
// every CheckpointInterval, so the caller can recover them after an unclean
// exit (cache.SQLite.RecoverOpenSessions).
package readingsession

import (
	"context"
	"errors"
	"log"
	"math"
	"sync"
	"time"

	"github.com/amg-rfid/amg-rfid-gateway/internal/logx"
	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

// maxReadCount is the highest read_count the VPS accepts; a session closes
// before exceeding it. A variable so tests can lower it.
var maxReadCount = math.MaxInt32

// maxClosing caps the sessions waiting for a queue retry; beyond it the
// oldest are dropped (logged). A variable so tests can lower it.
var maxClosing = 10000

// Store is the queue that receives closed sessions (antenna.Cache).
type Store interface {
	Store(r models.Reading) error
}

// Flusher is the queue's write buffer (cache.SQLite.Flush).
type Flusher interface {
	Flush() error
}

// Journal persists open sessions so an unclean exit does not lose them
// (cache.SQLite, issue #156). Rows are keyed by a session id unique per
// session (ids[i] belongs to rs[i]). OpenSessions inserts or updates the rows
// of open sessions; CloseSessions queues closed sessions and removes their
// rows atomically.
type Journal interface {
	OpenSessions(ids []int64, rs []models.Reading) error
	CloseSessions(ids []int64, rs []models.Reading) error
}

// CheckpointInterval is how often Run journals the open sessions that changed
// since their last write: at most one interval of a session's reads is lost
// on an unclean exit.
var CheckpointInterval = 5 * time.Second

type key struct {
	gateway, antenna, epc string
}

// session is one open session. reading carries wall-clock times only, as
// stored and sent; firstAt and lastAt keep the original read times, whose
// monotonic readings (time.Now) make the idle and max ages immune to wall
// clock steps.
type session struct {
	id      int64 // journal key, unique per session
	reading models.Reading
	firstAt time.Time
	lastAt  time.Time
	dirty   bool // changed since its last journal write
}

// Aggregator implements antenna.Cache in front of the upload queue.
type Aggregator struct {
	next    Store
	journal Journal
	idle    time.Duration
	max     time.Duration

	// flushMu serializes flushes, so a final flush waits for an in-flight
	// tick and retries keep their order. Store never takes it.
	flushMu sync.Mutex

	mu      sync.Mutex
	open    map[key]*session
	closing []closedSession // closed, waiting to be queued (or queue retry)
	stopped bool
	lastID  int64 // last session id handed out
}

// closedSession is a closed session waiting to be queued, with its journal id.
type closedSession struct {
	id      int64
	reading models.Reading
}

// New returns an Aggregator that closes a session after idle without reads or
// after max since its first read, whichever comes first.
func New(next Store, idle, max time.Duration) *Aggregator {
	// Session ids start at the wall clock in nanoseconds, so they do not repeat
	// ids a previous run may have left in the journal if its recovery failed.
	return &Aggregator{next: next, idle: idle, max: max, open: map[key]*session{}, lastID: time.Now().UnixNano()}
}

// WithJournal persists open sessions in j: on open, on every Checkpoint, and
// closed sessions are queued through j.CloseSessions instead of next. Call it
// before the first Store.
func (a *Aggregator) WithJournal(j Journal) *Aggregator {
	a.journal = j
	// Rows left by a failed recovery may hold ids at or above the wall-clock
	// seed: start above the largest one so a new session never reuses it.
	if m, ok := j.(maxSessionIDer); ok {
		max, err := m.MaxOpenSessionID()
		if err != nil {
			log.Printf("[Sessions] failed to read the largest journaled session id, keeping the clock seed: %v", err)
		} else if max > a.lastID {
			a.lastID = max
		}
	}
	return a
}

// maxSessionIDer is an optional Journal that reports its largest session id.
type maxSessionIDer interface {
	MaxOpenSessionID() (int64, error)
}

// Store adds one raw read to its session. It only fails for an invalid
// reading, or after shutdown when the read goes straight to the queue:
// closing a session never queues inline, so a failing queue cannot reject the
// read that triggered the close.
func (a *Aggregator) Store(r models.Reading) error {
	if err := r.Validate(); err != nil {
		return err
	}
	at := r.Timestamp
	r.Timestamp = r.Timestamp.Round(0)
	k := key{r.GatewayID, r.AntennaID, r.EPC}

	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return a.next.Store(r)
	}
	defer a.mu.Unlock()
	if s, ok := a.open[k]; ok {
		if at.Sub(s.firstAt) < a.max && at.Sub(s.lastAt) < a.idle && s.reading.ReadCount < maxReadCount {
			if at.After(s.lastAt) {
				s.lastAt = at
			}
			// The wire needs last_seen >= timestamp even if the wall clock
			// stepped back, so LastSeen only moves forward.
			if r.Timestamp.After(s.reading.LastSeen) {
				s.reading.LastSeen = r.Timestamp
			}
			s.reading.ReadCount++
			// RSSI is signed dBm with 0 = unknown: keep the strongest known
			// read, and never let an unknown read replace a known one.
			if r.RSSI != 0 && (s.reading.RSSI == 0 || r.RSSI > s.reading.RSSI) {
				s.reading.RSSI = r.RSSI
			}
			s.dirty = true
			return nil
		}
		a.addClosing(closedSession{s.id, s.reading})
		delete(a.open, k)
	}
	r.LastSeen = r.Timestamp
	r.ReadCount = 1
	a.lastID++
	s := &session{id: a.lastID, reading: r, firstAt: at, lastAt: at}
	a.open[k] = s
	if a.journal != nil {
		// Under mu so the row exists before any flush can close it. Opens are
		// rare (one per tag pass); a failure only defers the write to the
		// next checkpoint, it never rejects the read. A unique id per session
		// keeps a late close of the previous session of the same tag from
		// deleting this row.
		if err := a.journal.OpenSessions([]int64{s.id}, []models.Reading{r}); err != nil {
			log.Printf("[Sessions] failed to journal open session EPC=%s: %v", r.EPC, err)
			s.dirty = true
		}
	}
	return nil
}

// Checkpoint journals every open session that changed since its last write.
// It does nothing without a journal. Sessions whose write fails stay marked
// for the next checkpoint.
func (a *Aggregator) Checkpoint() error {
	if a.journal == nil {
		return nil
	}
	// flushMu keeps a close (which deletes the row) from running between the
	// snapshot and the write, which would re-create a closed session's row.
	a.flushMu.Lock()
	defer a.flushMu.Unlock()

	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return nil
	}
	var batch []models.Reading
	var ids []int64
	var keys []key
	for k, s := range a.open {
		if s.dirty {
			s.dirty = false
			batch = append(batch, s.reading)
			ids = append(ids, s.id)
			keys = append(keys, k)
		}
	}
	a.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}

	err := a.journal.OpenSessions(ids, batch)
	if err != nil {
		a.mu.Lock()
		for i, k := range keys {
			if s, ok := a.open[k]; ok && s.id == ids[i] {
				s.dirty = true
			}
		}
		a.mu.Unlock()
	}
	return err
}

// addClosing appends a closed session to the retry list, dropping the oldest
// beyond maxClosing. Callers hold mu. With a journal, a dropped session keeps
// its journal row if it has one (its open write or a checkpoint succeeded),
// so the next start recovers it at its last journaled read; a session never
// journaled is lost.
func (a *Aggregator) addClosing(rs ...closedSession) {
	a.closing = append(a.closing, rs...)
	if over := len(a.closing) - maxClosing; over > 0 {
		if a.journal != nil {
			log.Printf("[Sessions] retry list full: dropping %d oldest sessions from memory; those already journaled are recovered on the next start", over)
		} else {
			log.Printf("[Sessions] retry list full: dropping %d oldest sessions", over)
		}
		a.closing = append([]closedSession(nil), a.closing[over:]...)
	}
}

// FlushIdle queues every closed session plus every open session whose tag has
// not been read for idle, or that has been open for max, as of now. Sessions
// the queue rejects are kept and retried on the next call. After
// ShutdownQueue it does nothing: only the final flush may touch the queue.
func (a *Aggregator) FlushIdle(now time.Time) error {
	return a.flush(false, func(s *session) bool {
		return now.Sub(s.lastAt) >= a.idle || now.Sub(s.firstAt) >= a.max
	})
}

// FlushAll queues every session (shutdown).
func (a *Aggregator) FlushAll() error {
	return a.flush(true, func(*session) bool { return true })
}

func (a *Aggregator) flush(final bool, closed func(*session) bool) error {
	a.flushMu.Lock()
	defer a.flushMu.Unlock()

	a.mu.Lock()
	if a.stopped && !final {
		a.mu.Unlock()
		return nil
	}
	batch := a.closing
	a.closing = nil
	for k, s := range a.open {
		if closed(s) {
			batch = append(batch, closedSession{s.id, s.reading})
			delete(a.open, k)
		}
	}
	a.mu.Unlock()

	// Queue outside mu: a slow queue must not block Store on every antenna.
	var errs []error
	var failed []closedSession
	if a.journal != nil {
		// One transaction queues the batch and forgets its journal rows.
		if len(batch) > 0 {
			ids := make([]int64, len(batch))
			rs := make([]models.Reading, len(batch))
			for i, c := range batch {
				ids[i], rs[i] = c.id, c.reading
			}
			if err := a.journal.CloseSessions(ids, rs); err != nil {
				errs = append(errs, err)
				failed = batch
			} else {
				for _, s := range rs {
					logx.Infof("[Sessions] closed EPC=%s antenna=%s reads=%d RSSI=%d", s.EPC, s.AntennaID, s.ReadCount, s.RSSI)
				}
			}
		}
		batch = nil
	}
	for _, c := range batch {
		s := c.reading
		if err := a.next.Store(s); err != nil {
			errs = append(errs, err)
			failed = append(failed, c)
			continue
		}
		logx.Infof("[Sessions] closed EPC=%s antenna=%s reads=%d RSSI=%d", s.EPC, s.AntennaID, s.ReadCount, s.RSSI)
	}
	if len(failed) > 0 {
		a.mu.Lock()
		rest := a.closing
		a.closing = nil
		a.addClosing(failed...)
		a.addClosing(rest...)
		a.mu.Unlock()
	}
	return errors.Join(errs...)
}

// Run closes idle sessions every tick, and journals changed open sessions
// every CheckpointInterval, until ctx ends.
func (a *Aggregator) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	var lastCheckpoint time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := a.FlushIdle(now); err != nil {
				log.Printf("[Sessions] failed to queue closed sessions: %v", err)
			}
			if now.Sub(lastCheckpoint) >= CheckpointInterval {
				// Advance only on success: a failed checkpoint is retried on the
				// next tick instead of one full interval later.
				if err := a.Checkpoint(); err != nil {
					log.Printf("[Sessions] failed to checkpoint open sessions: %v", err)
				} else {
					lastCheckpoint = now
				}
			}
		}
	}
}

// ShutdownQueue stops session tracking (later reads go straight to the
// queue), queues every session after any in-flight tick, and always flushes
// the queue's write buffer, so a following Close persists what was queued.
// Call it after the antennas stopped and before closing the queue.
// shutdownFlushAttempts bounds the final FlushAll tries; a transient
// failure (e.g. a lock beyond busy_timeout) is retried after
// shutdownRetryBackoff, like the async writer (issue #156, S5).
const shutdownFlushAttempts = 3

var shutdownRetryBackoff = 100 * time.Millisecond

func ShutdownQueue(a *Aggregator, queue Flusher) error {
	a.mu.Lock()
	a.stopped = true
	a.mu.Unlock()
	var errs []error
	for i := 0; i < shutdownFlushAttempts; i++ {
		if i > 0 {
			time.Sleep(shutdownRetryBackoff)
		}
		err := a.FlushAll()
		if err == nil {
			errs = nil
			break
		}
		errs = append(errs, err)
	}
	return errors.Join(append(errs, queue.Flush())...)
}
