# Telegram Live List Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Each Telegram chat shows exactly one list message with inline toggle buttons, edited in place in every chat on every change.

**Architecture:** New `SetBought` command for "typed a bought item". New Bolt bucket `telegram_lists` maps chat id to list message id. Pure render/lookup functions in `ports` build text, inline keyboard and callback data; the Telegram loop handles messages and callback queries, updates the list, then edits (or reposts) the list in every known chat.

**Tech Stack:** Go, `github.com/go-telegram-bot-api/telegram-bot-api/v5` v5.5.1, `github.com/boltdb/bolt`, zap.

**Spec:** `docs/superpowers/specs/2026-12-12-telegram-live-list-design.md`

## Global Constraints

- All user-facing text Russian. Exact strings: `🛒 Купить: %d`, `🛒 Список пуст`, `✅ ` prefix, `🧹 Убрать купленные`, `«%s» уже в списке`, `Уже нет в списке`.
- Callback data: `t:<first 8 hex chars of sha1(name)>` toggle, `c` clear. Must be ≤ 64 bytes.
- Every list message sent with `DisableNotification: true`.
- Errors inside one update: log with context, continue. Only `NewBotAPI` failure returns from `NewTelegram`.
- Item order comes from repository (unbought alphabetical, then bought). Do not re-sort.
- Run `task test` and `task lint` before each commit.

## Review Focus

1. Long Cyrillic item name (e.g. 60 chars): callback data still ≤ 64 bytes — test in Task 3.
2. Item typed with different case / surrounding spaces (`" молоко "` vs `Молоко`): treated as same item — test in Task 3.
3. Tap on a button from a stale message after the item was cleared: callback answered `Уже нет в списке`, no crash — covered by `findByCallbackID` miss test in Task 3, manual check in Task 4.
4. Last item cleared: edit to `🛒 Список пуст` with no buttons (nil markup) — test in Task 3.
5. Update with neither `Message` nor `CallbackQuery` (edited message, etc.): ignored, no panic — manual check in Task 4 (edit a sent message).

---

### Task 1: `SetBought` command

**Files:**
- Create: `internal/grocery/app/command/set_bought.go`
- Create: `internal/grocery/app/command/set_bought_test.go`
- Modify: `internal/grocery/app/app.go` (add field to `Commands`)
- Modify: `internal/grocery/service/application.go` (wire it)

**Interfaces:**
- Produces: `command.SetBought{Name string; Bought bool}`, `command.SetBoughtHandler.Handle(ctx, SetBought) error`, `app.Commands.SetBought`.

- [ ] **Step 1: Write failing test** `TestSetBought` using a real Bolt DB in `t.TempDir()` with `adapters.NewListBoltDBRepository`: add `Молоко`, toggle via `CompleteItem` (now bought), `SetBought{Name:"Молоко", Bought:false}`, assert `ListItems` returns `Bought == false`; call `SetBought{..., Bought:false}` again, still false (idempotent, unlike toggle).
- [ ] **Step 2: Run** `go test ./internal/grocery/app/command/ -run TestSetBought` — expect FAIL (undefined).
- [ ] **Step 3: Implement** `NewSetBoughtHandler(repository list.Repository) SetBoughtHandler` and `Handle` via `repository.UpdateItem` setting `i.Bought = c.Bought`. Add `SetBought command.SetBoughtHandler` to `app.Commands` and wire in `NewApplication`.
- [ ] **Step 4: Run** `task test` — PASS.
- [ ] **Step 5: Commit** `feat: add SetBought command`.

### Task 2: List message id store

**Files:**
- Create: `internal/grocery/adapters/telegram_lists_boltdb.go`
- Create: `internal/grocery/adapters/telegram_lists_boltdb_test.go`

**Interfaces:**
- Produces: `adapters.NewTelegramListsBoltDB(db *bolt.DB) (*TelegramListsBoltDB, error)` (creates bucket `telegram_lists`), `Get(chatID int64) (msgID int, ok bool, err error)`, `Set(chatID int64, msgID int) error`, `All() (map[int64]int, error)`. Keys and values decimal strings (`strconv`).

- [ ] **Step 1: Write failing test** `TestTelegramListsBoltDB`: fresh store `Get(1)` → `ok == false`; `Set(1, 10)`, `Set(2, 20)`, `Set(1, 11)`; `Get(1)` → `11, true`; `All()` → `map[int64]int{1: 11, 2: 20}`.
- [ ] **Step 2: Run** `go test ./internal/grocery/adapters/ -run TestTelegramListsBoltDB` — FAIL.
- [ ] **Step 3: Implement** the store.
- [ ] **Step 4: Run** `task test` — PASS.
- [ ] **Step 5: Commit** `feat: store Telegram list message ids`.

### Task 3: Render and lookup functions

**Files:**
- Create: `internal/grocery/ports/telegram_list.go`
- Create: `internal/grocery/ports/telegram_list_test.go`

**Interfaces:**
- Produces:
  - `callbackID(name string) string` — 8 hex chars of sha1.
  - `renderList(items []list.Item, note string) (text string, kb *tgbotapi.InlineKeyboardMarkup)` — `kb == nil` when list is empty. `note != ""` → text is `note + "\n\n" + header`.
  - `findByName(items []list.Item, name string) (list.Item, bool)` — `strings.EqualFold(strings.TrimSpace(name), item.Name)`.
  - `findByCallbackID(items []list.Item, id string) (list.Item, bool)`.
- Removes: old `text`, `keyboard`, `List`, `ListItem`, `Toggle` from `telegram.go` (dead after Task 4; delete here only if unused, else in Task 4).

- [ ] **Step 1: Write failing tests**
  - `TestRenderList`: items `[{Молоко,false},{Хлеб,false},{Яйца,true}]`, note `""` → text `🛒 Купить: 2`; 4 rows, one button each: `Молоко`/`t:`+callbackID("Молоко"), `Хлеб`, `✅ Яйца`, `🧹 Убрать купленные`/`c`.
  - `TestRenderListNoBought`: `[{Хлеб,false}]` → 1 row, no 🧹 row.
  - `TestRenderListEmpty`: `nil` → text `🛒 Список пуст`, `kb == nil`.
  - `TestRenderListNote`: note `«Хлеб» уже в списке` → text `«Хлеб» уже в списке\n\n🛒 Купить: 1`.
  - `TestCallbackDataFits`: name `strings.Repeat("Сгущёнка", 8)` → `len("t:"+callbackID(name)) <= 64`.
  - `TestFindByName`: `" молоко "` finds `Молоко`; `"кефир"` → false.
  - `TestFindByCallbackID`: hit returns item; unknown id `"deadbeef"` → false.
- [ ] **Step 2: Run** `go test ./internal/grocery/ports/ -run 'TestRenderList|TestCallback|TestFind'` — FAIL.
- [ ] **Step 3: Implement** the four functions in `telegram_list.go`.
- [ ] **Step 4: Run** `task test` — PASS.
- [ ] **Step 5: Commit** `feat: render Telegram list with inline buttons`.

### Task 4: Telegram loop with live list

**Files:**
- Modify: `internal/grocery/ports/telegram.go` (rewrite loop)
- Modify: `main.go` (build store, pass it)

**Interfaces:**
- Consumes: Task 1 `Commands.SetBought`; Task 2 store; Task 3 functions.
- Produces: `NewTelegram(token string, allowedUsersID []int64, application *app.Application, lists ListMessages, logger *zap.SugaredLogger) error` where in `ports`:
  ```go
  type ListMessages interface {
      Get(chatID int64) (int, bool, error)
      Set(chatID int64, msgID int) error
      All() (map[int64]int, error)
  }
  ```
- Internal helpers (signatures fixed so later Alice work can reuse `refreshAll`):
  - `repost(chatID int64, note string) error` — if no stored id: send `ReplyKeyboardRemove` message (text `Обновляю список…`, silent), delete it. Else delete stored message (ignore error). Send list (silent), `Set` new id.
  - `edit(chatID int64, msgID int) error` — `NewEditMessageTextAndMarkup` (or `NewEditMessageText` when kb is nil); error containing `message is not modified` → nil; other error → `repost(chatID, "")`.
  - `refreshAll(except int64) ` — `edit` every chat from `All()` except `except`; log errors per chat.

- [ ] **Step 1: Rewrite loop.** Per update, in this order:
  1. Pick `from`, `chatID` from `update.Message` or `update.CallbackQuery`; neither → skip.
  2. Allowlist check on `from.ID`; reject → log warn, skip (answer callback with empty text if it was a callback).
  3. Dispatch per spec table:
     - `/start`, `/refresh` → `repost(chat, "")`.
     - `/clear` or callback `c` → `RemoveCompletedItems`, `refreshAll(0)`.
     - callback `t:<id>` → `findByCallbackID`; miss → answer `Уже нет в списке`, `edit(chat, stored)`; hit → `CompleteItem` (toggle), `refreshAll(0)`.
     - text → `findByName`: miss → `AddItem(TrimSpace(text))`, `repost(chat, "")`, `refreshAll(chat)`; hit unbought → `repost(chat, fmt.Sprintf("«%s» уже в списке", item.Name))`; hit bought → `SetBought(false)`, `repost(chat, "")`, `refreshAll(chat)`.
  4. Every callback gets `bot.Request(tgbotapi.NewCallback(id, text))` (empty text when no message).
  5. Any error: `logger.Errorw(...)` with `chat_id`, `msg`/`data`, continue. Keep existing timing log fields.
- [ ] **Step 2: Wire** in `main.go`: `lists, err := adapters.NewTelegramListsBoltDB(db)`; pass to `NewTelegram`.
- [ ] **Step 3: Run** `task test && task lint` — PASS.
- [ ] **Step 4: Manual check** with two allowed accounts against a test bot token (`task run` with local `config.yaml`):
  - A types `Молоко`: A sees one list at bottom, old reply keyboard gone; B's list edits in place, no notification.
  - A taps `Молоко` → `✅ Молоко` in both; tap again → back.
  - A types `молоко` (unbought) → list reposted with `«Молоко» уже в списке`.
  - Mark bought, type `Молоко` → unbought in both.
  - Tap 🧹 → bought gone in both; last item cleared → `🛒 Список пуст`.
  - Clear item on B, tap its button on an old A message → toast `Уже нет в списке`.
  - Edit a sent text message in Telegram → bot logs nothing fatal, keeps running.
- [ ] **Step 5: Commit** `feat: live Telegram list with inline buttons`.
