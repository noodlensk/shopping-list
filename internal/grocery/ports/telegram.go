package ports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/noodlensk/shopping-list/internal/grocery/app"
	"github.com/noodlensk/shopping-list/internal/grocery/app/command"
	"github.com/noodlensk/shopping-list/internal/grocery/app/query"
	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
	"go.uber.org/zap"
)

// ListMessages remembers the list message id of each chat, and which chats lost the old reply keyboard.
type ListMessages interface {
	Get(chatID int64) (int, bool, error)
	Set(chatID int64, msgID int) error
	All() (map[int64]int, error)
	KeyboardRemoved(chatID int64) (bool, error)
	SetKeyboardRemoved(chatID int64) error
}

type telegram struct {
	bot    *tgbotapi.BotAPI
	app    *app.Application
	lists  ListMessages
	logger *zap.SugaredLogger
}

func NewTelegram(
	token string,
	allowedUsersID []int64,
	application *app.Application,
	lists ListMessages,
	refresh Refresh,
	logger *zap.SugaredLogger,
) error {
	bot, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return fmt.Errorf("new bot api: %w", err)
	}

	logger.Infof("Authorized on account %s", bot.Self.UserName)

	t := telegram{bot: bot, app: application, lists: lists, logger: logger}

	t.removeOldKeyboards()

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	t.loop(bot.GetUpdatesChan(u), refresh, allowedUsersID)

	return nil
}

// Refresh asks the Telegram loop to show a list that was changed elsewhere.
type Refresh chan struct{}

// NewRefresh returns a Refresh that remembers one request, which is enough for any number of changes.
func NewRefresh() Refresh { return make(Refresh, 1) }

// Ask never waits for Telegram.
func (r Refresh) Ask() {
	select {
	case r <- struct{}{}:
	default: // the one already waiting will show this change too
	}
}

// loop is the only place that touches list messages, so edits and reposts cannot overtake each other.
func (t telegram) loop(updates <-chan tgbotapi.Update, refresh <-chan struct{}, allowedUsersID []int64) {
	for {
		select {
		case update, ok := <-updates:
			if !ok {
				return
			}

			t.handleUpdate(update, allowedUsersID)
		case <-refresh:
			t.refreshAll(0)
		}
	}
}

func (t telegram) handleUpdate(update tgbotapi.Update, allowedUsersID []int64) {
	from := update.SentFrom()
	if from == nil || (update.Message == nil && update.CallbackQuery == nil) {
		return // edited messages and other update kinds
	}

	start := time.Now()
	log := t.logger.With("user_name", from.String(), "user_id", from.ID)

	if !slices.Contains(allowedUsersID, from.ID) {
		log.Warn("Not allowed user, ignoring")

		if update.CallbackQuery != nil {
			t.answer(update.CallbackQuery.ID, "")
		}

		return
	}

	var err error

	if update.Message != nil {
		log = log.With("msg", update.Message.Text, "tg_lag", start.Sub(update.Message.Time()).String())
		err = t.handleMessage(update.Message)
	} else {
		log = log.With("data", update.CallbackQuery.Data)
		err = t.handleCallback(update.CallbackQuery)
	}

	if err != nil {
		log.Errorw("Handle update", "error", err)

		return
	}

	log.Infow("Handled", "duration", time.Since(start).String())
}

func (t telegram) handleMessage(msg *tgbotapi.Message) error {
	chatID := msg.Chat.ID

	if msg.IsCommand() {
		if msg.Command() == "clear" {
			return t.clear()
		}

		return t.repost(chatID, "") // /start, /refresh and anything else
	}

	name := strings.TrimSpace(msg.Text)
	if name == "" {
		return nil // stickers, photos
	}

	added, err := t.app.Commands.AddItem.Handle(context.Background(), command.AddItem{Name: name})
	if errors.Is(err, command.ErrInvalidName) {
		return t.repost(chatID, "Слишком длинное название")
	}

	if err != nil {
		return fmt.Errorf("add item: %w", err)
	}

	if added.Outcome == command.AlreadyListed {
		return t.repost(chatID, fmt.Sprintf("«%s» уже в списке", added.Name))
	}

	if err := t.repost(chatID, ""); err != nil {
		return err
	}

	t.refreshAll(chatID)

	return nil
}

func (t telegram) handleCallback(cb *tgbotapi.CallbackQuery) error {
	toast := ""
	defer func() { t.answer(cb.ID, toast) }() // stops the button spinner

	if cb.Data == callbackClear {
		return t.clear()
	}

	id, ok := strings.CutPrefix(cb.Data, callbackToggle)
	if !ok {
		return fmt.Errorf("unknown callback data %q", cb.Data)
	}

	items, err := t.items()
	if err != nil {
		return err
	}

	item, found := findByCallbackID(items, id)
	if !found {
		toast = "Уже нет в списке"

		if cb.Message == nil {
			return nil
		}

		// Refresh the chat's live list, never the tapped message: that one may be an old list.
		chatID := cb.Message.Chat.ID

		msgID, ok, err := t.lists.Get(chatID)
		if err != nil {
			return fmt.Errorf("get list message: %w", err)
		}

		if !ok {
			return t.repost(chatID, "")
		}

		return t.edit(chatID, msgID)
	}

	if err := t.app.Commands.CompleteItem.Handle(context.Background(), command.CompleteItem{Name: item.Name}); err != nil {
		return fmt.Errorf("toggle item: %w", err)
	}

	t.refreshAll(0)

	return nil
}

func (t telegram) clear() error {
	if _, err := t.app.Commands.RemoveCompletedItems.Handle(context.Background(), command.RemoveCompetedItems{}); err != nil {
		return fmt.Errorf("clear completed: %w", err)
	}

	t.refreshAll(0)

	return nil
}

func (t telegram) items() ([]list.Item, error) {
	items, err := t.app.Queries.GetItems.Handle(context.Background(), query.GetItems{})
	if err != nil {
		return nil, fmt.Errorf("get items: %w", err)
	}

	return items, nil
}

// repost replaces the chat's list message with a new one at the bottom of the chat.
// The new list is sent before the old one goes, so a failed send never leaves the chat without a list.
func (t telegram) repost(chatID int64, note string) error {
	items, err := t.items()
	if err != nil {
		return err
	}

	old, hadOld, err := t.lists.Get(chatID)
	if err != nil {
		return fmt.Errorf("get list message: %w", err)
	}

	keyboardRemoved, err := t.lists.KeyboardRemoved(chatID)
	if err != nil {
		return fmt.Errorf("get keyboard state: %w", err)
	}

	if !keyboardRemoved {
		t.removeReplyKeyboard(chatID)
	}

	text, kb := renderList(items, note)

	msg := tgbotapi.NewMessage(chatID, text)
	msg.DisableNotification = true

	if kb != nil {
		msg.ReplyMarkup = *kb
	}

	sent, err := t.bot.Send(msg)
	if err != nil {
		return fmt.Errorf("send list: %w", err)
	}

	if err := t.lists.Set(chatID, sent.MessageID); err != nil {
		return fmt.Errorf("store list message: %w", err)
	}

	if hadOld {
		t.retire(chatID, old)
	}

	return nil
}

// retire removes an old list message. Bots cannot delete messages older than 48 h but can still
// edit them, so such a message loses its buttons and points to the new list instead.
func (t telegram) retire(chatID int64, msgID int) {
	if _, err := t.bot.Request(tgbotapi.NewDeleteMessage(chatID, msgID)); err == nil {
		return
	}

	if _, err := t.bot.Request(tgbotapi.NewEditMessageText(chatID, msgID, "Список ниже ⬇️")); err != nil {
		t.logger.Warnw("Retire old list", "chat_id", chatID, "msg_id", msgID, "error", err)
	}
}

// removeOldKeyboards reposts the list in chats that may still show the reply keyboard of the first
// bot version, so that it goes away without anyone writing first.
func (t telegram) removeOldKeyboards() {
	chats, err := t.lists.All()
	if err != nil {
		t.logger.Errorw("List chats", "error", err)

		return
	}

	for chatID := range chats {
		removed, err := t.lists.KeyboardRemoved(chatID)
		if err == nil && !removed {
			err = t.repost(chatID, "")
		}

		if err != nil {
			t.logger.Errorw("Remove old keyboard", "chat_id", chatID, "error", err)
		}
	}
}

// removeReplyKeyboard drops the reply keyboard of the first bot version. A message carries one
// keyboard, so the list itself cannot do it. The message stays: a phone that is offline now would
// never see a deleted one. It must not be selective, which limits it to mentioned people.
func (t telegram) removeReplyKeyboard(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, "Список теперь в одном сообщении ⬇️")
	msg.DisableNotification = true
	msg.ReplyMarkup = tgbotapi.NewRemoveKeyboard(false)

	_, err := t.bot.Send(msg)
	if err == nil {
		err = t.lists.SetKeyboardRemoved(chatID)
	}

	if err != nil {
		t.logger.Warnw("Remove reply keyboard", "chat_id", chatID, "error", err)
	}
}

// edit updates a list message in place, reposting when it cannot be edited.
func (t telegram) edit(chatID int64, msgID int) error {
	items, err := t.items()
	if err != nil {
		return err
	}

	text, kb := renderList(items, "")

	edit := tgbotapi.NewEditMessageText(chatID, msgID, text)
	edit.ReplyMarkup = kb // nil drops the buttons of an emptied list

	_, err = t.bot.Request(edit)
	if err == nil || strings.Contains(err.Error(), "message is not modified") {
		return nil
	}

	t.logger.Warnw("Edit list, reposting", "chat_id", chatID, "error", err)

	return t.repost(chatID, "")
}

// refreshAll edits the list message in every known chat except one (0 = none).
func (t telegram) refreshAll(except int64) {
	chats, err := t.lists.All()
	if err != nil {
		t.logger.Errorw("List chats", "error", err)

		return
	}

	for chatID, msgID := range chats {
		if chatID == except {
			continue
		}

		if err := t.edit(chatID, msgID); err != nil {
			t.logger.Errorw("Refresh list", "chat_id", chatID, "error", err)
		}
	}
}

func (t telegram) answer(callbackID, text string) {
	if _, err := t.bot.Request(tgbotapi.NewCallback(callbackID, text)); err != nil {
		t.logger.Warnw("Answer callback", "error", err)
	}
}
