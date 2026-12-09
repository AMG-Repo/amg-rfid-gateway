package sync

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

type fakeKnown struct {
	known   map[string]bool
	err     error
	lookups int
}

func (f *fakeKnown) IsKnownEPC(epc string) (bool, error) {
	f.lookups++
	return f.known[epc], f.err
}

type countRequests struct{ n atomic.Int32 }

func (c *countRequests) RequestSync() { c.n.Add(1) }

type countSink struct{ got []string }

func (s *countSink) Store(r models.Reading) error {
	s.got = append(s.got, r.EPC)
	return nil
}

type triggerEnv struct {
	trigger *UnknownEPCTrigger
	known   *fakeKnown
	syncs   *countRequests
	sink    *countSink
	now     time.Time
}

var tt0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func newTriggerEnv(known ...string) *triggerEnv {
	e := &triggerEnv{known: &fakeKnown{known: map[string]bool{}}, syncs: &countRequests{}, sink: &countSink{}, now: tt0}
	for _, k := range known {
		e.known.known[k] = true
	}
	e.trigger = NewUnknownEPCTrigger(e.sink, e.known, e.syncs)
	e.trigger.Now = func() time.Time { return e.now }
	return e
}

// read stores a reading of epc at offset after tt0 and fails on error.
func (e *triggerEnv) read(t *testing.T, epc string, offset time.Duration) {
	t.Helper()
	e.now = tt0.Add(offset)
	if err := e.trigger.Store(models.Reading{EPC: epc, AntennaID: "almacen", Timestamp: e.now}); err != nil {
		t.Fatalf("Store(%s): %v", epc, err)
	}
}

func (e *triggerEnv) wantSyncs(t *testing.T, want int32) {
	t.Helper()
	if n := e.syncs.n.Load(); n != want {
		t.Errorf("sync requests = %d, want %d", n, want)
	}
}

func TestUnknownEPC_TriggersSync(t *testing.T) {
	e := newTriggerEnv()
	e.read(t, "AE0100000000001E00000000", 0)
	e.wantSyncs(t, 1)
	if len(e.sink.got) != 1 || e.sink.got[0] != "AE0100000000001E00000000" {
		t.Errorf("forwarded = %v, want the reading", e.sink.got)
	}
}

func TestUnknownEPC_KnownTriggersNothing(t *testing.T) {
	e := newTriggerEnv("AE0100000000001E00000000")
	for i := 0; i < 5; i++ {
		e.read(t, "AE0100000000001E00000000", time.Duration(i)*time.Minute)
	}
	e.wantSyncs(t, 0)
	if e.known.lookups != 1 {
		t.Errorf("lookups = %d, want 1 (a known EPC is remembered)", e.known.lookups)
	}
	if len(e.sink.got) != 5 {
		t.Errorf("forwarded %d readings, want 5", len(e.sink.got))
	}
}

// Several unknown EPCs within one minute ask for a single sync. One first read
// after that sync was requested is still pending: it asks for one more sync
// on its first read once the minute is over.
func TestUnknownEPC_OneSyncPerMinute(t *testing.T) {
	e := newTriggerEnv()
	e.read(t, "A1", 0)
	e.read(t, "A2", 10*time.Second)
	e.read(t, "A3", 59*time.Second)
	e.read(t, "A1", 30*time.Second)
	e.wantSyncs(t, 1)

	e.read(t, "A2", 61*time.Second)
	e.wantSyncs(t, 2)
	// A3 was first read before the second request: covered.
	e.read(t, "A3", 3*time.Minute)
	e.wantSyncs(t, 2)
}

// An EPC still unknown after the sync it asked for (a foreign tag read
// continuously) never asks again; the periodic sync covers it.
func TestUnknownEPC_ForeignTagTriggersOnce(t *testing.T) {
	e := newTriggerEnv()
	for i := 0; i < 120; i++ {
		e.read(t, "E2806894000000000000ABCD", time.Duration(i)*30*time.Second)
	}
	e.wantSyncs(t, 1)
	if e.known.lookups != 1 {
		t.Errorf("lookups = %d, want 1", e.known.lookups)
	}
}

func TestUnknownEPC_EmptyEPCIgnored(t *testing.T) {
	e := newTriggerEnv()
	e.read(t, "", 0)
	e.wantSyncs(t, 0)
	if e.known.lookups != 0 || len(e.sink.got) != 1 {
		t.Errorf("lookups = %d, forwarded %d; want 0 and 1", e.known.lookups, len(e.sink.got))
	}
}

// A failed lookup asks for nothing and is retried on the next read; the
// reading is still forwarded and the error is not returned.
func TestUnknownEPC_LookupErrorRetried(t *testing.T) {
	e := newTriggerEnv()
	e.known.err = errors.New("db down")
	e.read(t, "A1", 0)
	e.wantSyncs(t, 0)
	e.known.err = nil
	e.read(t, "A1", time.Second)
	e.wantSyncs(t, 1)
	if len(e.sink.got) != 2 {
		t.Errorf("forwarded %d readings, want 2", len(e.sink.got))
	}
}

// The sink's error is returned unchanged.
func TestUnknownEPC_ForwardsSinkError(t *testing.T) {
	sinkErr := errors.New("cache full")
	trigger := NewUnknownEPCTrigger(errSink{sinkErr}, &fakeKnown{}, &countRequests{})
	if err := trigger.Store(models.Reading{EPC: "A1"}); !errors.Is(err, sinkErr) {
		t.Errorf("Store err = %v, want %v", err, sinkErr)
	}
}

type errSink struct{ err error }

func (s errSink) Store(models.Reading) error { return s.err }
