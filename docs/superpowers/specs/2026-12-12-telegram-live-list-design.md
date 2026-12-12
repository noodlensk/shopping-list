# Telegram: one live list message

Date: 2026-12-12
Status: draft, awaiting review

## Why

Two people (Dmitry, Kristina) share one list, each in a private chat with the bot. Today:

1. Every action sends a new list message. The chat fills with stale lists that look current.
2. One person's change is invisible to the other until they send something themselves.
3. Typing a name that is already on the list marks it bought instead of saying it is there.
4. A mis-tap marks an item bought and removes it from the keyboard; undoing needs the exact name typed.
   `/clear` cannot be undone.

Goal: each chat has exactly one list message, always current for both people, where a tap toggles an
item and a second tap undoes it.

## Goals

- One list message per chat, edited in place on every change, in every chat that has one.
- Inline buttons: tap toggles bought, bought items stay visible with ✅ until cleared.
- Typing text only adds; never toggles.
- The bot survives errors (log and continue) instead of exiting.

## Non-goals

- Splitting one message into several items ("молоко, хлеб"); Alice phase 2 parser may cover it later.
- Undo for "Убрать купленные".
- Telegram updates when Alice adds items (keep the refresh function reusable so Alice can call it later).
- Mini App or any web UI.
- Deleting the user's own typed messages.

## Anti-goals

- A notification message to the partner per change (that is the spam this removes).
- Two list messages visible in one chat after any action.

## Approaches

| Approach | Trade-off | Picked |
|---|---|---|
| A. One live message with inline keyboard, edited in all chats | Needs callback handling and per-chat message ids in storage | Yes |
| B. Keep reply keyboard, include bought items, message partner on change | Smallest diff, but every action still posts a new message; partner gets spammed | No |
| C. Telegram Mini App | Best UI; new frontend, auth, hosting. Too much for two users | No |

## Behaviour

List message:

```
🛒 Купить: 2
[ Молоко ]
[ Хлеб ]
[ ✅ Яйца ]
[ 🧹 Убрать купленные ]
```

- Text: `🛒 Купить: N` (N = unbought count). Empty list: `🛒 Список пуст`, no buttons.
- One button per item, one per row. Unbought first, alphabetical; bought after, `✅ ` prefix (existing
  repository order).
- `🧹 Убрать купленные` row only when at least one item is bought.

Events:

| Event | Effect |
|---|---|
| Tap item | Toggle `Bought`. Edit list in all chats. Answer callback (stops spinner). |
| Tap 🧹 | Remove bought items. Edit list in all chats. |
| Text, not on list | Add. In sender's chat: delete old list message, send new one at bottom. Other chats: edit in place. |
| Text, on list and unbought | Nothing changes. Repost list in sender's chat with an "already there" note (see below). Other chats untouched. |
| Text, on list and bought | Set unbought. Repost in sender's chat, edit others. |
| `/start`, `/refresh` | Repost list in sender's chat. |
| `/clear` | Same as 🧹 (kept for habit). |
| Callback for an item that no longer exists (stale message) | Answer callback with `Уже нет в списке`, edit that chat's list to current. |

"On list" match is case-insensitive (`strings.EqualFold`) after trimming spaces. Typing an existing
unbought item reposts the list with text prefixed `«Молоко» уже в списке\n\n🛒 Купить: N`, so there is
still one message, and the confirmation lives in it until the next change.

"Repost" = delete stored list message in that chat (ignore errors: older than 48 h or already gone),
send a new one, store its id. "Edit" = edit stored message; on `message is not modified` do nothing; on
any other error fall back to repost.

All list messages are sent with `DisableNotification` (no pings, including fallback reposts in the
partner's chat). *Builder call, Claude's proposal.*

Migration: today's chats carry a reply keyboard, and a message holds only one keyboard. When a chat
has no stored list id (first post after deploy, or a new person), first send a short message with
`ReplyKeyboardRemove`, delete it right away, then send the list. Removal applies on receipt, so the
old buttons disappear. If one client keeps them, hiding by hand is fine. *Claude's call.*

"All chats" = every chat that has a stored list message id. A person who never wrote to the bot has
none and gets nothing.

## Design

### Callback data

Telegram limits callback data to 64 bytes; Cyrillic names exceed it. Data is:

- `t:<id>` toggle, where `<id>` is the first 8 hex chars of sha1 of the item name;
- `c` clear bought.

The handler lists items and finds the one whose hash matches. No stored item ids, no migration.
Collision risk at a few dozen items is negligible.

### Storage

New Bolt bucket `telegram_lists`: key chat id (decimal string), value message id (decimal string).
Lives in a small adapter in `internal/grocery/adapters/`; the Telegram port uses it through a
two-method interface (`Get(chatID) (msgID, ok)`, `Set(chatID, msgID)`, `Delete` not needed).

### Domain / app

- `CompleteItem` keeps toggling (buttons need toggle).
- New command `UncompleteItem` or reuse: text for a bought item sets `Bought=false`. Builder may
  implement as a `SetBought(name, bool)` command and have the button path read the current value;
  either is fine.
- Case-insensitive lookup happens in the Telegram port over `GetItems`, so stored names keep the case
  first typed.

### Telegram port

- `update.Message` and `update.CallbackQuery` both handled; allowlist check on `From.ID` of whichever is
  set, after the nil checks (today's code dereferences `update.Message` before checking nil).
- Errors inside one update are logged with context and the loop continues. Only `NewBotAPI` failure
  ends `NewTelegram`.
- All user-facing text Russian.
- Update loop stays single goroutine, so storage reads and edits for different chats do not race.

## Testing

- Pure function test: building text and inline keyboard from an item list (order, ✅, 🧹 row
  presence, empty list, callback data ≤ 64 bytes for a long Cyrillic name).
- Callback data parse + hash lookup test.
- Manual on the real bot with two accounts: add from one, see the other edit in place; toggle,
  untoggle; clear; type existing item in both states; tap a button on a message from before a clear.

## Left to the builder

- Exact file split inside `ports` and `adapters`.
- Whether to wrap the bot client in an interface for tests (only if the pure-function tests above
  are not enough).
