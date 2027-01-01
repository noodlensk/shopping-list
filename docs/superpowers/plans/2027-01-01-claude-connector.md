# Claude Connector Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Claude can read and change the shopping list through a remote MCP connector that only Dmitry's Google account can connect.

**Architecture:** One process. `internal/access` and `internal/auth` are copied from second-brain; a Bolt store replaces its Postgres one. A new MCP port calls the same application commands as Telegram and signals the Telegram loop to refresh.

**Tech Stack:** Go 1.27, `modelcontextprotocol/go-sdk` v1.9.1, `golang.org/x/time`, `boltdb/bolt`, `testify` (tests).

**Spec:** `docs/superpowers/specs/2027-01-01-claude-connector-design.md`

## Global Constraints

- Public URL `https://shopping-list.noodlensk.dev`, endpoint `/mcp`, Google return address `/google/callback`.
- Only the verified `AllowedEmail`; the first login pins the Google account.
- Only hashes of secrets are stored. No secret is logged.
- `/mcp` and `/token` only from `160.79.104.0/21` and `153.61.216.0/21`.
- Only the Telegram loop goroutine touches Telegram list messages.
- Text shown in Telegram is Russian.

## Review Focus

- The same name twice in one `add_items` call, in different case: one item, second reported as already there (Task 2).
- Blank names: refused with a clear error, nothing is added (Task 2).
- A name that is too long for a Bolt key: an error for the caller, not a crash (Task 2).
- Telegram down or slow while Claude changes the list: the tool still answers at once (Task 4).
- `-signout` while the app runs: an error within seconds, not a hang (Task 5).

---

### Task 1: Remove the old keyboard, drop Alice

**Files:** Modify `internal/grocery/ports/telegram.go`, `internal/grocery/adapters/telegram_lists_boltdb.go` and its test. Create `internal/grocery/ports/telegram_test.go`. Alice removal is already in the working tree.

**Interfaces:** `ListMessages` gains `KeyboardRemoved(chatID int64) (bool, error)` and `SetKeyboardRemoved(chatID int64) error` (bucket `telegram_keyboard_removed`).

- [ ] Test with a fake Bot API server: a chat with a stored list and no mark gets, on start, `sendMessage` with `{"remove_keyboard":true}` and no `selective`, then the list; that message is never deleted; a second start sends nothing.
- [ ] Test: if sending the removal fails, the list is still posted and the chat stays unmarked.
- [ ] Implement: `repost` calls `removeReplyKeyboard` when unmarked; `removeOldKeyboards()` runs once before the update loop. Text: `Список теперь в одном сообщении ⬇️`.
- [ ] `task test`; commit the Alice removal and this fix separately.

### Task 2: Name rules in the application layer

**Files:** Modify `domain/list/item.go`, `app/command/add_item.go`, `app/command/set_bought.go`, `app/command/remove_compleated_items.go`, `ports/telegram.go`, `ports/telegram_list.go`. Test `app/command/*_test.go`.

**Interfaces:**
- `list.Find(items []Item, name string) (Item, bool)`: trimmed, ignores case. Replaces `findByName`.
- `AddItemHandler.Handle(ctx, AddItem) (AddResult, error)`; `AddResult{Name string; Outcome AddOutcome}`; outcomes `Added`, `AlreadyListed`, `BackOnList`. `Name` is the stored spelling.
- `command.ErrInvalidName` for a blank name or one over 200 characters.
- `SetBoughtHandler` finds names by the same rule; unknown gives `list.NotFoundError`.
- `RemoveCompetedItemsHandler.Handle` returns `([]string, error)`, the removed names.

- [ ] Tests: each outcome, case and spaces, blank, 201 Cyrillic characters, unknown name, removed names.
- [ ] Implement, switch Telegram over, `task test`, commit.

### Task 3: Login

**Files:** Create `internal/access/*` and `internal/auth/*` (copied, page text and cookie name changed), `internal/auth/boltstore/store.go`, `internal/auth/auth_flow_test.go`. Modify `go.mod`, `Dockerfile`, `.golangci.yml` (Go 1.27).

**Interfaces:**
- `auth.Store` interface with second-brain's store methods: `AddLogin`, `Login`, `TakeLogin`, `Grant`, `RedeemCode`, `RotateRefreshToken`, `AccessTokenExpiry`.
- `boltstore.New(db *bolt.DB) (*Store, error)`, plus `SignOut(ctx) error`.
- A refusal with `access.ErrEnded` deletes the grant and commits; the error is returned after the transaction.
- Deleting a grant deletes its codes and tokens. Expired logins, codes and tokens are removed when new ones are added.

- [ ] Port second-brain's login tests; time-dependent ones change the stored expiry through the Bolt file.
- [ ] Implement, `task test`, commit.

### Task 4: MCP port

**Files:** Create `internal/grocery/ports/mcp.go`, `mcp_test.go`. Modify `ports/telegram.go`.

**Interfaces:**
- `NewMCPHandler(app *app.Application, login *auth.Server, networks []netip.Prefix, changed func(), logger) http.Handler` serves `/mcp`, `/healthz` and the login endpoints.
- `NewTelegram(..., refresh <-chan struct{}, logger)`; the loop selects between updates and `refresh`.
- `changed` never blocks: a send on a channel of size 1 that is skipped when full.

- [ ] Tests through a real MCP client: four tools listed with the right annotations; add, set, clear, list with Cyrillic names; `changed` is called on writes and not on reads; a full signal channel does not block.
- [ ] Implement, `task test`, commit.

### Task 5: Configuration, start and docs

**Files:** Modify `internal/common/config/config.go`, `main.go`, `config.example.yaml`, `README.md`, `CLAUDE.md`. Test `config_test.go`, `main_test.go`.

- [ ] Tests: no `MCP` section is valid; `Listen` without any one of the others is refused; `-signout` on a locked file fails within seconds.
- [ ] Implement: `MCP{Listen, PublicURL, AllowedEmail, GoogleClientID, GoogleClientSecret}`, HTTP timeouts as in second-brain, Bolt open timeout 5 s.
- [ ] `task test`, `task lint`, a local run of the built binary, commit.

### Task 6: Homelab

In the homelab repo, on its own branch from `origin/main`: a network shared only by Caddy and shopping-list, smoke checks for `/healthz`, `/mcp` and `/token`, README row.

- [ ] `docker compose config` passes; commit. Not pushed: a push to `main` deploys.
