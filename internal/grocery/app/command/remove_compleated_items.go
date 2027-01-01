package command

import (
	"context"
	"fmt"

	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
)

type RemoveCompetedItems struct{}

type RemoveCompetedItemsHandler struct {
	repository list.Repository
}

func NewRemoveCompetedItemsHandler(repository list.Repository) RemoveCompetedItemsHandler {
	return RemoveCompetedItemsHandler{repository: repository}
}

// Handle returns the names of the removed items.
func (h RemoveCompetedItemsHandler) Handle(ctx context.Context, _ RemoveCompetedItems) ([]string, error) {
	items, err := h.repository.ListItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}

	var removed []string

	for _, i := range items {
		if !i.Bought {
			continue
		}

		if err := h.repository.DeleteItem(ctx, i.Name); err != nil {
			return removed, fmt.Errorf("delete item %q: %w", i.Name, err)
		}

		removed = append(removed, i.Name)
	}

	return removed, nil
}
