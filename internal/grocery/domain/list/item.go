package list

import (
	"context"
	"fmt"
	"strings"
)

type Item struct {
	Name   string
	Bought bool
}

// Find looks an item up the way people write names: case and surrounding spaces do not matter.
func Find(items []Item, name string) (Item, bool) {
	name = strings.TrimSpace(name)

	for _, item := range items {
		if strings.EqualFold(item.Name, name) {
			return item, true
		}
	}

	return Item{}, false
}

type Repository interface {
	AddItem(ctx context.Context, name string) error
	UpdateItem(
		ctx context.Context,
		name string,
		updateFn func(ctx context.Context, i *Item) (*Item, error),
	) error
	DeleteItem(ctx context.Context, name string) error
	ListItems(ctx context.Context) (items []Item, err error)
}

type NotFoundError struct{ Item string }

func (e NotFoundError) Error() string {
	return fmt.Sprintf("item %q not found", e.Item)
}
