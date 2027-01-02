# shopping-list

Telegram bot for shared shopping list.

![workflow](./doc/assets/workflow.gif)

## Usage

Run app in docker-compose

```bash
cp config.example.yaml config.yaml
vim  config.yaml # update config.yaml with your values
make start-env # start app with docker-compose
```
## Claude connector

With the `MCP` section in the config, the app serves `PublicURL/mcp` for Claude. One Google account can connect it.

1. In [Google Cloud](https://console.cloud.google.com/auth/clients) create an OAuth client of type "Web application"
   with the redirect URI `PublicURL/google/callback`, and put its ID and secret in the config.
2. In Claude, open Settings, Connectors, add a custom connector with the address `PublicURL/mcp`, and sign in.

The voice assistant signs in with the same Google account (`task login` in its repository) and uses `PublicURL/device/mcp`.
That address is open to any network, its access does not expire, and a token from one client does not work for the other.

The app must be reachable only through a reverse proxy that sets `X-Forwarded-For`.

To end all access, stop the app and run it once with `-signout` next to the usual `-config`.
