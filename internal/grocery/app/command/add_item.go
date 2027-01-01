package command

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
)

const maxNameLength = 200

// ErrInvalidName means a blank or too long name.
var ErrInvalidName = fmt.Errorf("an item name must have 1 to %d characters", maxNameLength)

type AddItem struct {
	Name string
}

// AddOutcome is what adding a name did to the list.
type AddOutcome string

const (
	Added         AddOutcome = "added"
	AlreadyListed AddOutcome = "already_listed"
	BackOnList    AddOutcome = "back_on_list" // it was there, marked as bought
)

// AddResult holds the name as the list spells it.
type AddResult struct {
	Name    string
	Outcome AddOutcome
}

type AddItemHandler struct {
	repository list.Repository
}

func NewAddItemHandler(repository list.Repository) AddItemHandler {
	return AddItemHandler{repository: repository}
}

// CleanName returns the name without surrounding spaces, or ErrInvalidName.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength {
		return "", ErrInvalidName
	}

	return name, nil
}

func (h AddItemHandler) Handle(ctx context.Context, c AddItem) (AddResult, error) {
	name, err := CleanName(c.Name)
	if err != nil {
		return AddResult{}, err
	}

	items, err := h.repository.ListItems(ctx)
	if err != nil {
		return AddResult{}, fmt.Errorf("list items: %w", err)
	}

	item, found := list.Find(items, name)

	switch {
	case !found:
		return AddResult{Name: name, Outcome: Added}, h.repository.AddItem(ctx, name)
	case !item.Bought:
		return AddResult{Name: item.Name, Outcome: AlreadyListed}, nil
	default:
		return AddResult{Name: item.Name, Outcome: BackOnList}, setBought(ctx, h.repository, item.Name, false)
	}
}
