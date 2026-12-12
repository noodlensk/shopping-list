package adapters_test

import (
	"maps"
	"path/filepath"
	"testing"

	"github.com/boltdb/bolt"
	"github.com/noodlensk/shopping-list/internal/grocery/adapters"
)

func TestTelegramListsBoltDB(t *testing.T) {
	t.Parallel()

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store, err := adapters.NewTelegramListsBoltDB(db)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok, err := store.Get(1); err != nil || ok {
		t.Fatalf("fresh Get(1) = ok %v, err %v; want not found", ok, err)
	}

	for _, s := range []struct {
		chat int64
		msg  int
	}{{1, 10}, {2, 20}, {1, 11}} {
		if err := store.Set(s.chat, s.msg); err != nil {
			t.Fatal(err)
		}
	}

	if msg, ok, err := store.Get(1); err != nil || !ok || msg != 11 {
		t.Fatalf("Get(1) = %d, %v, %v; want 11, true, nil", msg, ok, err)
	}

	all, err := store.All()
	if err != nil {
		t.Fatal(err)
	}

	if want := map[int64]int{1: 11, 2: 20}; !maps.Equal(all, want) {
		t.Fatalf("All() = %v, want %v", all, want)
	}
}
