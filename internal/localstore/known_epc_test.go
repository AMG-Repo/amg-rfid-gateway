package localstore

import (
	"path/filepath"
	"testing"

	"github.com/amg-rfid/amg-rfid-gateway/internal/cache"
)

// An EPC is known when the synced map has it as a tool tag or a user badge.
func TestIsKnownEPC(t *testing.T) {
	c, err := cache.NewSQLite(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer c.Close()
	store := New(c.GetDB())

	if err := store.UpsertToolsFromSync([]SyncDataItem{
		{ID: 1, ToolID: 1, UII: "AE0100000000001E00000000", SKU: "S", Name: "N", Active: true},
		{ID: 2, ToolID: 2, UII: "AE0100000000001F00000000", SKU: "S2", Name: "N2", Active: false},
	}); err != nil {
		t.Fatalf("upsert tools: %v", err)
	}
	if err := store.UpsertUsers([]User{
		{ID: 1, CompanyID: "amg", Name: "Op", Role: "operator", RFIDTag: "BADGE-1", Active: true},
		{ID: 2, CompanyID: "amg", Name: "NoTag", Role: "operator", Active: true},
	}); err != nil {
		t.Fatalf("upsert users: %v", err)
	}

	tests := []struct {
		epc  string
		want bool
	}{
		{"AE0100000000001E00000000", true},
		{"AE0100000000001F00000000", true}, // inactive tags are in the map too
		{"BADGE-1", true},
		{"AE0100000000002000000000", false},
		{"E2806894000000000000ABCD", false},
		{"", false},
	}
	for _, tc := range tests {
		got, err := store.IsKnownEPC(tc.epc)
		if err != nil {
			t.Fatalf("IsKnownEPC(%q): %v", tc.epc, err)
		}
		if got != tc.want {
			t.Errorf("IsKnownEPC(%q) = %v, want %v", tc.epc, got, tc.want)
		}
	}
}
