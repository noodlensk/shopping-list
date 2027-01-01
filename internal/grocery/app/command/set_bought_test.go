package command_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/boltdb/bolt"
	"github.com/noodlensk/shopping-list/internal/grocery/adapters"
	"github.com/noodlensk/shopping-list/internal/grocery/app/command"
)

func TestSetBought(t *testing.T) {
	t.Parallel()

	const milk = "Молоко"

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo, err := adapters.NewListBoltDBRepository(db)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	if _, err := command.NewAddItemHandler(repo).Handle(ctx, command.AddItem{Name: milk}); err != nil {
		t.Fatal(err)
	}

	if err := command.NewCompleteItemHandler(repo).Handle(ctx, command.CompleteItem{Name: milk}); err != nil {
		t.Fatal(err)
	}

	h := command.NewSetBoughtHandler(repo)

	for range 2 { // idempotent, unlike toggle
		if err := h.Handle(ctx, command.SetBought{Name: milk, Bought: false}); err != nil {
			t.Fatal(err)
		}

		items, err := repo.ListItems(ctx)
		if err != nil {
			t.Fatal(err)
		}

		if len(items) != 1 || items[0].Bought {
			t.Fatalf("got %+v, want one unbought item", items)
		}
	}
}
