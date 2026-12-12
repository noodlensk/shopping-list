package command

import (
	"context"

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
	return h.repository.UpdateItem(ctx, c.Name, func(_ context.Context, i *list.Item) (*list.Item, error) {
		i.Bought = c.Bought

		return i, nil
	})
}
