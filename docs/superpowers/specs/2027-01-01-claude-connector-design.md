# Claude connector with Google login

Date: 2027-01-01
Status: approved

## Why

Read and change the shopping list from Claude, through a remote MCP connector like the ones for
second-brain, blocket and swedish-news.

## Goals

- `https://shopping-list.noodlensk.dev/mcp` works as a custom connector in Claude.
- Access through Google login, for exactly one Google account (Dmitry).
- Changes made in Claude show up in every Telegram list message, as Telegram changes do.

## Non-goals

- Access for a second person. Kristina keeps using Telegram and sees Claude's changes there.
- MCP clients other than Claude's hosted connectors.
- Quantities, categories, several lists.
- Google login for blocket and swedish-news (they use fixed tokens today).

## Approaches

| Approach | Trade-off | Picked |
|---|---|---|
| A. Copy second-brain's login into this app, store it in BoltDB | Same behaviour as a login already in use. About 650 lines of login code live in two repos, and storage is rewritten | Yes |
| B. Shared Go module for both apps | No copy, but second-brain has to be refactored and released first. Worth it once a third app needs it | No |
| C. Fixed token, as in blocket and swedish-news | Smallest, but it is not Google login | No |

Decided by Dmitry: Google login, only him, Alice webhook removed. The rest is Claude's proposal.

## Tools

| Tool | Does |
|---|---|
| `get_list` | All items with their bought state |
| `add_items` | Adds one or more names. Reports for each: added, already on the list, or back on the list (it was bought) |
| `set_bought` | Marks one or more items bought or not bought. Reports names that are not on the list |
| `clear_bought` | Removes all bought items and returns their names. Marked as destructive, since there is no undo |

Names match as in Telegram: trimmed, ignoring case. Today that rule sits in the Telegram port; it moves
to the application layer so that both use the same one.

## Login

Copied from second-brain (`internal/access`, `internal/auth`), with its behaviour unchanged:

- A page with "Continue with Google", then Google, then back to Claude.
- Only the configured, verified email gets in. The first login also pins the Google account itself.
- Access tokens last 1 hour, refresh tokens 90 days and rotate. Only hashes of secrets are stored.
- `/mcp` and `/token` accept only Anthropic's published addresses. Login attempts are rate limited.

Storage is new: Bolt buckets in the existing database file, with each step in one transaction.

Signing out everywhere is a `-signout` flag. BoltDB allows one process at a time, so the app has to be
stopped first; the flag fails with a clear message instead of hanging.

## Telegram refresh

After a change, the MCP port signals the Telegram loop, which edits all list messages. The loop stays
the only goroutine that touches them, so a change from Claude cannot race with a repost. Signals that
pile up become one refresh. Claude's answer does not wait for Telegram.

## Old Telegram keyboard

The reply keyboard of the first bot version is still shown in chats that already have a live list. The
message that should remove it is sent with `selective`, which limits it to mentioned people (nobody),
and it is deleted at once, so a phone that is offline at that moment may never get it.

Once per chat the bot sends a silent message that removes the keyboard for everyone, leaves it in place
and posts the list below it. Chats that already have a list get it at the next start, without anyone
writing first. Storage remembers which chats are done.

## Configuration

New optional `MCP` section: `Listen`, `PublicURL`, `AllowedEmail`, `GoogleClientID`,
`GoogleClientSecret`. Without `Listen` there is no web server. With it, all the others are required.

Go moves from 1.24 to 1.27, in `go.mod` and the `Dockerfile`, as in second-brain (the MCP SDK needs at
least 1.25).

## Rollout

1. Dmitry creates a Google OAuth client with the return address
   `https://shopping-list.noodlensk.dev/google/callback`.
2. Dmitry adds the `MCP` section to the `SHOPPING_LIST_CONFIG` secret and drops `Alice`.
3. Homelab: give shopping-list its own network shared only with Caddy, because the app trusts
   `X-Forwarded-For`. Add smoke checks like second-brain's.
4. Ship the Alice removal and this together, or the address answers 502 in between.
5. Dmitry adds the connector in Claude.

## Testing

- Second-brain's login tests, ported to run against a temporary Bolt file and a fake Google: other
  accounts, forged requests, reused codes and refresh tokens, sign out.
- Each tool through a real MCP client, including Cyrillic names in a different case.
- A change through MCP signals a Telegram refresh; reading does not.
- After deploy, by hand: connect Claude, add an item, see it appear in Telegram.
