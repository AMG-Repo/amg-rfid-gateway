package cache

import (
	"context"
	"database/sql"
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

// A configured `file:` URI data path must get the same per-connection pragmas
// (issue #156, S6): synchronous=FULL on every pooled connection.
func TestNewSQLite_FileURIConnectionsSyncCommits(t *testing.T) {
	// Relative URI from a temp working dir: filepath.Dir("file:cache.db") is
	// ".", so NewSQLite creates no stray "file:" directory.
	t.Chdir(t.TempDir())
	for _, path := range []string{"file:cache.db", "file:cache2.db?cache=private"} {
		c, err := NewSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		var conns []*sql.Conn
		for i := 0; i < 3; i++ {
			conn, err := c.GetDB().Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, conn)
			var mode, busy int
			if err := conn.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&mode); err != nil {
				t.Fatal(err)
			}
			if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
				t.Fatal(err)
			}
			if mode != 2 {
				t.Errorf("%s connection %d: PRAGMA synchronous = %d; want 2 (FULL)", path, i, mode)
			}
			if busy != sqliteBusyTimeoutMs {
				t.Errorf("%s connection %d: PRAGMA busy_timeout = %d; want %d", path, i, busy, sqliteBusyTimeoutMs)
			}
		}
		for _, conn := range conns {
			conn.Close()
		}
		c.Close()
	}
}

// A URI's own synchronous pragma must not win over FULL (L7 a): the driver
// sorts _pragma values, so FULL is enforced by a connection hook.
func TestNewSQLite_FileURIOwnSynchronousIsOverridden(t *testing.T) {
	t.Chdir(t.TempDir())
	c, err := NewSQLite("file:cache.db?_pragma=synchronous(NORMAL)")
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

func TestSQLiteDSN_MemoryUnchanged(t *testing.T) {
	if got := sqliteDSN(":memory:"); got != ":memory:" {
		t.Errorf("sqliteDSN(:memory:) = %q", got)
	}
}
