package store_test

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/archfill/tsumugi/v2/internal/store"
)

func openTemp(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrationIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	for i := 0; i < 2; i++ {
		s, err := store.Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open #%d: %v", i, err)
		}
		s.Close()
	}
}

func TestNewIDSortsByTime(t *testing.T) {
	ids := make([]string, 2000)
	for i := range ids {
		ids[i] = store.NewID()
		if len(ids[i]) != 26 {
			t.Fatalf("len = %d", len(ids[i]))
		}
	}
	if !sort.StringsAreSorted(ids) {
		t.Fatal("ids not increasing")
	}
}
