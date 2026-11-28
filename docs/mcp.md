# Remote MCP

[简体中文](mcp.zh-CN.md)

The template can expose selected service operations as MCP tools over Streamable HTTP. The endpoint is `/mcp` under the configured `server.base_path`. MCP is disabled by default.

## Enable the endpoint

Apply the project's versioned database migrations before enabling MCP. Use `task migrate` for local development and the deployment's normal Atlas migration step for production. SQLite and MySQL both include the token table.

Set the allowlist in `config/config.yaml` under the desired profile:

```yaml
mcp:
  enabled: true
  tools:
    - get_my_profile
    - list_users
```

Equivalent environment overrides are `GO_API_MCP__ENABLED=true` and `GO_API_MCP__TOOLS=get_my_profile,list_users`. Restart the server after changing the allowlist. An empty allowlist, an unknown tool name, or a duplicate name stops startup when MCP is enabled.

| Tool | Corresponding REST operation | Authorization and output |
| --- | --- | --- |
| `get_my_profile` | `GET /api/v1/users/me` | Returns the token account's UID, username and avatar URL when available. Takes no arguments. |
| `list_users` | `GET /api/v1/users` | Requires `user.read`. Returns the same basic fields with pagination. Optional `page` and `page_size` default to 1 and 10. The maximum page size is 100. |

## Issue and revoke tokens

Run the token command from the project root with the same configuration and database as the API. The default Task environment is development. For production, use `task mcp-token ENVIRONMENT=production -- ...`. In a deployment with built binaries, run `mcp-token` with the server's environment and working directory. Build the command with `task build COMMAND=mcp-token`.

```sh
task mcp-token -- issue -user-uid YOUR_USER_UID -name external-integration -ttl 720h
task mcp-token -- list -user-uid YOUR_USER_UID
task mcp-token -- revoke -id TOKEN_UID
```

With the bundled Docker Compose stack already running, use `docker compose exec api /app/mcp-token issue ...` and the same subcommands.

The issue command writes the secret to stdout once and the public token UID and expiration to stderr. Store the secret in a password manager or integration secret store. The database stores a SHA-256 hash and token metadata. The default lifetime is 720 hours. Use a separate token per integration and bind it to an account with the permissions that integration needs. To rotate, issue a new token, switch the client, and revoke the old token by its public UID.

The server checks expiry, revocation and account state on each MCP HTTP request. It reads active RBAC grants from the database for tool discovery and protected execution. A frozen or deleted account loses MCP access. Keep token issuance on trusted hosts with database access and keep token output out of shared CI logs.

## Manage tokens in the admin UI

The matching `icey-admin-react` MCP Management page uses the REST API under `/api/v1/mcp`. It requires the account’s Access JWT and the `mcp.manage` permission. The seeded administrator role receives this permission. The API manages only the signed-in account’s tokens and sends `Cache-Control: private, no-store` on its responses. The connection card copies JSON for VS Code, Cursor, Claude Code or OpenCode, and TOML for Codex. The OpenCode entry supports versions 1 and 2. The issuance dialog can copy the same format with the new token filled in.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/api/v1/mcp` | Read the endpoint path, the deployment’s enabled tools, and the signed-in account’s token metadata. |
| POST | `/api/v1/mcp/tokens` | Issue a token while MCP is enabled. Send `name` and `ttl_days` (1–90). The secret appears in this response once. |
| DELETE | `/api/v1/mcp/tokens/{uid}` | Revoke one of the signed-in account’s tokens. The operation is idempotent. |

## Connect a client

Give the caller the deployed HTTPS URL and their bearer token. The client must support remote Streamable HTTP and a configurable `Authorization` header. In VS Code, put this in `.vscode/mcp.json` and replace the sample URL with your endpoint:

```json
{
  "inputs": [
    {
      "type": "promptString",
      "id": "mcp-token",
      "description": "Go API Starter MCP token",
      "password": true
    }
  ],
  "servers": {
    "go-api-starter": {
      "type": "http",
      "url": "https://api.example.com/mcp",
      "headers": {
        "Authorization": "Bearer ${input:mcp-token}"
      }
    }
  }
}
```

Include the base path if configured, for example `https://api.example.com/service/mcp`. Configure reverse proxies to forward `Authorization` and MCP protocol headers and to avoid caching this endpoint. When proxying to a loopback address, set the upstream `Host` header to the loopback host (for example `127.0.0.1:9527`) so the SDK’s local DNS rebinding protection accepts the request. The template uses stateless HTTP and JSON responses for these tools. Clients that require OAuth login need a separate integration.

## Add a tool to a derived project

1. Define a typed input, a bounded output and a clear tool description in the corresponding module under `internal/mcp`.
2. Register the definition in the catalog used by `NewHandler`. Reuse the shared Service or extract business validation and resource-access checks into a shared operation when they currently live in a REST Handler.
3. Declare an existing RBAC code when the operation requires one. For MCP-only permission codes, include them in the project's startup permission seeding before enabling the tool. Use the authenticated identity for caller-scoped data and check access to any requested resource.
4. Add the tool name to the deployment allowlist. Verify discovery and direct invocation for a permitted account and a denied account. Check that a disabled tool and a revoked token cannot be used.
