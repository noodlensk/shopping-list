package command_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boltdb/bolt"
	"github.com/noodlensk/shopping-list/internal/grocery/app"
	"github.com/noodlensk/shopping-list/internal/grocery/app/command"
	"github.com/noodlensk/shopping-list/internal/grocery/app/query"
	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
	"github.com/noodlensk/shopping-list/internal/grocery/service"
)

const milk = "Молоко"

func newApp(t *testing.T) *app.Application {
	t.Helper()

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	a, err := service.NewApplication(db)
	if err != nil {
		t.Fatal(err)
	}

	return a
}

func wantItems(t *testing.T, a *app.Application, want ...list.Item) {
	t.Helper()

	got, err := a.Queries.GetItems.Handle(t.Context(), query.GetItems{})
	if err != nil || !slices.Equal(got, query.Items(want)) {
		t.Fatalf("items = %v, %v; want %v", got, err, want)
	}
}

func TestAddItemOutcomes(t *testing.T) {
	t.Parallel()

	a := newApp(t)

	add := func(name string, want command.AddOutcome) {
		t.Helper()

		got, err := a.Commands.AddItem.Handle(t.Context(), command.AddItem{Name: name})
		if err != nil || got != (command.AddResult{Name: milk, Outcome: want}) {
			t.Fatalf("add %q = %v, %v; want %v", name, got, err, want)
		}
	}

	add(" "+milk+"\n", command.Added)
	add("молоко", command.AlreadyListed)

	if err := a.Commands.SetBought.Handle(t.Context(), command.SetBought{Name: " МОЛОКО ", Bought: true}); err != nil {
		t.Fatal(err)
	}

	wantItems(t, a, list.Item{Name: milk, Bought: true})
	add("молоко", command.BackOnList)
	wantItems(t, a, list.Item{Name: milk})
}

func TestInvalidNamesAreRefused(t *testing.T) {
	t.Parallel()

	a := newApp(t)

	for _, name := range []string{"", " \n ", strings.Repeat("ё", 201)} {
		if _, err := a.Commands.AddItem.Handle(t.Context(), command.AddItem{Name: name}); !errors.Is(err, command.ErrInvalidName) {
			t.Fatalf("add %q: %v, want ErrInvalidName", name, err)
		}
	}

	wantItems(t, a)

	if _, err := a.Commands.AddItem.Handle(t.Context(), command.AddItem{Name: strings.Repeat("ё", 200)}); err != nil {
		t.Fatal(err)
	}
}

func TestSetBoughtUnknownName(t *testing.T) {
	t.Parallel()

	var notFound list.NotFoundError
	if err := newApp(t).Commands.SetBought.Handle(t.Context(), command.SetBought{Name: "кефир", Bought: true}); !errors.As(err, &notFound) {
		t.Fatalf("err = %v, want NotFoundError", err)
	}
}

func TestRemoveCompletedItemsReturnsNames(t *testing.T) {
	t.Parallel()

	a := newApp(t)

	for _, name := range []string{milk, "Хлеб"} {
		if _, err := a.Commands.AddItem.Handle(t.Context(), command.AddItem{Name: name}); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.Commands.SetBought.Handle(t.Context(), command.SetBought{Name: milk, Bought: true}); err != nil {
		t.Fatal(err)
	}

	removed, err := a.Commands.RemoveCompletedItems.Handle(t.Context(), command.RemoveCompetedItems{})
	if err != nil || !slices.Equal(removed, []string{milk}) {
		t.Fatalf("removed = %v, %v", removed, err)
	}

	wantItems(t, a, list.Item{Name: "Хлеб"})
}
