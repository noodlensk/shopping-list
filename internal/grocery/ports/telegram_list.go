package ports

import (
	"crypto/sha1" //nolint:gosec // short stable id for callback data, not security
	"encoding/hex"
	"fmt"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
)

const (
	callbackToggle = "t:"
	callbackClear  = "c"
)

// callbackID fits an item name into Telegram's 64-byte callback data.
func callbackID(name string) string {
	sum := sha1.Sum([]byte(name)) //nolint:gosec // see import

	return hex.EncodeToString(sum[:])[:8]
}

// renderList builds the list message; the keyboard is nil for an empty list.
func renderList(items []list.Item, note string) (string, *tgbotapi.InlineKeyboardMarkup) {
	text := "🛒 Список пуст"

	var (
		rows       [][]tgbotapi.InlineKeyboardButton
		toBuy      int
		haveBought bool
	)

	for _, item := range items {
		label := item.Name

		if item.Bought {
			label = "✅ " + label
			haveBought = true
		} else {
			toBuy++
		}

		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(label, callbackToggle+callbackID(item.Name))))
	}

	if haveBought {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🧹 Убрать купленные", callbackClear)))
	}

	if len(items) > 0 {
		text = fmt.Sprintf("🛒 Купить: %d", toBuy)
	}

	if note != "" {
		text = note + "\n\n" + text
	}

	if rows == nil {
		return text, nil
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(rows...)

	return text, &kb
}

func findByName(items []list.Item, name string) (list.Item, bool) {
	name = strings.TrimSpace(name)

	for _, item := range items {
		if strings.EqualFold(item.Name, name) {
			return item, true
		}
	}

	return list.Item{}, false
}

func findByCallbackID(items []list.Item, id string) (list.Item, bool) {
	for _, item := range items {
		if callbackID(item.Name) == id {
			return item, true
		}
	}

	return list.Item{}, false
}
