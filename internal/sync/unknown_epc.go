package sync

import (
	"log"
	gosync "sync"
	"time"

	"github.com/amg-rfid/amg-rfid-shared-go/models"
)

// UnknownEPCMinInterval is the minimum time between tools syncs requested by
// readings of unknown EPCs. The periodic sync stays as the fallback.
const UnknownEPCMinInterval = time.Minute

// unknownEPCMaxTracked bounds the EPCs remembered by an UnknownEPCTrigger;
// past it they are forgotten and looked up again.
const unknownEPCMaxTracked = 10000

// ReadingSink receives a reading (the next stage of the read path).
type ReadingSink interface {
	Store(r models.Reading) error
}

// KnownEPCs tells whether an EPC is in the local synced map.
type KnownEPCs interface {
	IsKnownEPC(epc string) (bool, error)
}

// SyncRequester asks for a tools sync without blocking.
type SyncRequester interface {
	RequestSync()
}

// epcState is what an UnknownEPCTrigger remembers of an EPC.
type epcState struct {
	known     bool
	firstSeen time.Time
}

// UnknownEPCTrigger forwards every reading to the next sink and asks for a
// tools sync when a reading's EPC is not in the local map, so a card
// confirmed on the web after the last sync is known within about a minute.
// Requests are at least UnknownEPCMinInterval apart. An unknown EPC asks at
// most once: once a sync was requested after its first read, it never asks
// again (a foreign tag read continuously costs one sync), and is left to the
// periodic sync. Each EPC is looked up once; a failed lookup is retried on
// its next read. Readings are always forwarded.
type UnknownEPCTrigger struct {
	next  ReadingSink
	known KnownEPCs
	sync  SyncRequester
	// Now is the clock; time.Now by default.
	Now func() time.Time

	mu          gosync.Mutex
	seen        map[string]epcState
	requested   bool
	lastRequest time.Time
}

// NewUnknownEPCTrigger wraps next.
func NewUnknownEPCTrigger(next ReadingSink, known KnownEPCs, requester SyncRequester) *UnknownEPCTrigger {
	return &UnknownEPCTrigger{
		next:  next,
		known: known,
		sync:  requester,
		Now:   time.Now,
		seen:  make(map[string]epcState),
	}
}

// Store checks the reading's EPC, then forwards the reading unchanged.
func (t *UnknownEPCTrigger) Store(r models.Reading) error {
	t.check(r.EPC)
	return t.next.Store(r)
}

func (t *UnknownEPCTrigger) check(epc string) {
	if epc == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	st, ok := t.seen[epc]
	if ok && st.known {
		return
	}
	if ok && t.requested && !t.lastRequest.Before(st.firstSeen) {
		// A sync was requested after its first read.
		return
	}
	if !ok {
		known, err := t.known.IsKnownEPC(epc)
		if err != nil {
			log.Printf("[ToolsSync] Failed to look up EPC %s: %v", epc, err)
			return
		}
		if len(t.seen) >= unknownEPCMaxTracked {
			t.seen = make(map[string]epcState)
		}
		st = epcState{known: known, firstSeen: now}
		t.seen[epc] = st
		if known {
			return
		}
	}
	if t.requested && now.Sub(t.lastRequest) < UnknownEPCMinInterval {
		return
	}
	t.requested = true
	t.lastRequest = now
	log.Printf("[ToolsSync] Unknown EPC %s read: requesting a tools sync", epc)
	t.sync.RequestSync()
}
