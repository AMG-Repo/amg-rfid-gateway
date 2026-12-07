package cache

import (
	"context"
	"path/filepath"
	"testing"
)

// Every pooled connection must sync each commit (synchronous=FULL = 2), so a
// committed open-session journal row or queued reading survives a power cut
// (issue #156). The pragma is per connection, so check several at once.
func TestNewSQLite_EveryConnectionSyncsCommits(t *testing.T) {
	c, err := NewSQLite(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx := context.Background()
	for i := 0; i < 3; i++ {
		conn, err := c.GetDB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var mode int
		if err := conn.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if mode != 2 {
			t.Errorf("connection %d: PRAGMA synchronous = %d; want 2 (FULL)", i, mode)
		}
	}
}
