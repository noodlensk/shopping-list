package command

import (
	"context"
	"fmt"

	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
)

type SetBought struct {
	Name   string
	Bought bool
}

type SetBoughtHandler struct {
	repository list.Repository
}

func NewSetBoughtHandler(repository list.Repository) SetBoughtHandler {
	return SetBoughtHandler{repository: repository}
}

func (h SetBoughtHandler) Handle(ctx context.Context, c SetBought) error {
	items, err := h.repository.ListItems(ctx)
	if err != nil {
		return fmt.Errorf("list items: %w", err)
	}

	item, found := list.Find(items, c.Name)
	if !found {
		return list.NotFoundError{Item: c.Name}
	}

	return setBought(ctx, h.repository, item.Name, c.Bought)
}

func setBought(ctx context.Context, repository list.Repository, name string, bought bool) error {
	return repository.UpdateItem(ctx, name, func(_ context.Context, i *list.Item) (*list.Item, error) {
		i.Bought = bought

		return i, nil
	})
}
