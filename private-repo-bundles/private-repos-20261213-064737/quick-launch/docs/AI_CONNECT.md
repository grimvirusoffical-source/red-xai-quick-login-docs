# Accounts, Secrets & Variables, and letting an AI connect

QuickLaunch keeps **accounts** (saved logins for other services: username, URL, password; not your
Red-XAI Account, see docs/NAMING.md), **secrets** (API keys, tokens) and
**variables** (non-secret settings such as `REGION`) in the same encrypted store as everything else
(AES-256-GCM file vault, or the macOS Keychain / Windows Credential Manager / Secret Service).
Values are stored under `asv.item.<name>`; `asv-items.json` holds only metadata (kind, username,
URL, note, env name, length, times).

## Desktop / web page

Open **Accounts, Secrets & Variables** in the QuickLaunch window (or `quicklaunch ui`).

- Values are always covered (`••••`). **Copy** puts a value on the clipboard without showing it;
  the clipboard is cleared after 30 seconds (the desktop app clears it only if it still holds that
  value; in a browser tab it is cleared if the tab is focused).
- **Reveal mode** shows values. It needs an **API token with the read scope**, typed into the page.
  It locks when you press Lock, after **5 minutes without activity**, when you leave the page, when
  the token is revoked or expires, and whenever QuickLaunch restarts (sessions are kept in memory
  only).
- **API tokens**: create (name, scopes, expiry ≤ 366 days), see last use, revoke. The token is shown
  once; only its SHA-256 hash is stored (in the encrypted store).
- **Audit log**: every value read (get, copy, reveal, run), write, delete, unlock/lock and token
  change, with who did it. Never values.

## CLI

```
printf '%s' "$PW" | quicklaunch env set github - --kind account --username josh --url https://github.com
quicklaunch env set OPENAI_API_KEY             # hidden prompt
printf eu-west-1 | quicklaunch env set REGION - --kind variable
quicklaunch env list                           # masked
quicklaunch env copy OPENAI_API_KEY            # clipboard, cleared after 30 s
quicklaunch env get OPENAI_API_KEY | some-tool # raw value to stdout, for piping
quicklaunch env run -- npm test                # secrets + variables as env vars
quicklaunch env run --only github -- ./deploy  # accounts give GITHUB_USERNAME / GITHUB_PASSWORD
quicklaunch tokens create "Claude Desktop" --scope read --expires 30d > ~/.ql-claude-token
quicklaunch tokens list | tokens revoke tok_…
quicklaunch audit
```

Values are never accepted as command-line arguments (they would end up in shell history and `ps`).

## Scopes

| Scope | Allows |
|---|---|
| `read` | `list_items`, `get_item` (values), unlocking reveal mode |
| `write` | `set_item`, `delete_item` |

Give an AI the least it needs: `read` for "use my keys", `read,write` only if it should store things.
A token is checked on **every** call, so revoking it cuts off a client that is already connected.

## Connecting an AI

### MCP over stdio (Claude Desktop, Cursor, any MCP client)

`quicklaunch mcp` speaks MCP (JSON-RPC 2.0, protocol 2025-06-18 / 2025-03-26 / 2024-11-05) on
stdin/stdout. It works without the QuickLaunch window open.

Claude Desktop, `claude_desktop_config.json` (macOS: `~/Library/Application Support/Claude/`,
Windows: `%APPDATA%\Claude\`):

```json
{
  "mcpServers": {
    "quicklaunch": {
      "command": "quicklaunch",
      "args": ["mcp", "--token-file", "/Users/you/.ql-claude-token"]
    }
  }
}
```

Cursor, `~/.cursor/mcp.json` (or `.cursor/mcp.json` in a project):

```json
{
  "mcpServers": {
    "quicklaunch": {
      "command": "quicklaunch",
      "args": ["mcp"],
      "env": { "QUICKLAUNCH_API_TOKEN": "qlat_…" }
    }
  }
}
```

Prefer `--token-file` (a file only you can read) over putting the token in a config file that may be
synced. Use the full path to the `quicklaunch` binary if it is not on the client's `PATH`.

### MCP over HTTP

While QuickLaunch runs (`quicklaunch serve` or the desktop app), `POST http://127.0.0.1:47821/mcp`
takes one JSON-RPC message per request with `Authorization: Bearer qlat_…` and answers with JSON
(no server-sent events; notifications get `202`). For clients that support URL servers:

```json
{ "mcpServers": { "quicklaunch": { "url": "http://127.0.0.1:47821/mcp", "headers": { "Authorization": "Bearer qlat_…" } } } }
```

### Plain REST

```
curl -H "Authorization: Bearer $QL_TOKEN" http://127.0.0.1:47821/v1/asv/items            # list (read)
curl -H "Authorization: Bearer $QL_TOKEN" http://127.0.0.1:47821/v1/asv/items/REGION     # get (read)
curl -X PUT -H "Authorization: Bearer $QL_TOKEN" -d '{"value":"…","kind":"secret"}' \
     http://127.0.0.1:47821/v1/asv/items/NEW_KEY                                          # set (write)
curl -X DELETE -H "Authorization: Bearer $QL_TOKEN" http://127.0.0.1:47821/v1/asv/items/NEW_KEY
curl -H "Authorization: Bearer $QL_TOKEN" http://127.0.0.1:47821/v1/asv/whoami
```

`get` returns `{"item": {...}, "value": "…", "encoding": "utf-8"|"base64"}`. Errors: 401 bad, expired
or revoked token; 403 missing scope or a browser origin; 404 no such item.

## Safety

- Listens on **127.0.0.1 only**; requests with any other `Host` are refused (DNS rebinding).
- Requests with an `Origin` header other than the service's own are refused, so a web page in your
  browser cannot call the API even with a token.
- The UI token (for the QuickLaunch page) does not work on the AI API, and API tokens do not work on
  the page's routes; extensions cannot reach either.
- Port 47821 is the default; if it is busy QuickLaunch picks a free one and prints it.

## Decisions (documented)

- Items are a separate namespace (`asv.`) in the store. Older secrets on the **Secrets** page (for
  example `Didit_Primary_API`) are not exposed to AI tools unless you add them here.
- Copy works with the page's own session (no reveal needed), because it never displays the value;
  it is audit-logged as `copy`.
- Tokens are bearer secrets with about 256 bits of randomness (43 base62 characters); SHA-256 (no salt) is enough to store them.
- Two processes writing the store at the same moment (for example `quicklaunch mcp` and the desktop
  app) can race on the file vault; the last write wins. Keychain backends do not have this issue.
