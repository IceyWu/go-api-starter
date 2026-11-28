# 远程 MCP 接入

[English](mcp.md)

模板通过 Streamable HTTP 将选定的业务操作开放为 MCP 工具。入口是 `server.base_path` 下的 `/mcp`，默认关闭。

## 启用服务

启用前先执行项目的版本化数据库迁移。开发环境运行 `task migrate`，生产环境沿用部署流程的 Atlas 迁移步骤。SQLite 和 MySQL 都提供 Token 表迁移。

在 `config/config.yaml` 的目标环境段配置工具白名单：

```yaml
mcp:
  enabled: true
  tools:
    - get_my_profile
    - list_users
```

也可以用 `GO_API_MCP__ENABLED=true` 和 `GO_API_MCP__TOOLS=get_my_profile,list_users` 覆盖。修改名单后重启服务。启用 MCP 时，空名单、未知工具名或重复工具名都会使启动失败。

| 工具 | 对应 REST 操作 | 权限与返回 |
| --- | --- | --- |
| `get_my_profile` | `GET /api/v1/users/me` | 无参数。返回 Token 绑定账号的 UID、用户名及可用的头像 URL。 |
| `list_users` | `GET /api/v1/users` | 需要 `user.read`，分页返回同样的公开字段子集。`page` 和 `page_size` 可选，默认分别为 1 和 10。每页最多 100 条。 |

## 签发和撤销 Token

在项目根目录运行 Token 命令，并使用与 API 相同的配置和数据库。Task 默认使用开发环境，生产环境使用 `task mcp-token ENVIRONMENT=production -- ...`。部署环境也可用与服务端相同的环境变量和工作目录直接运行 `mcp-token`。单独编译该命令可用 `task build COMMAND=mcp-token`。

```sh
task mcp-token -- issue -user-uid YOUR_USER_UID -name external-integration -ttl 720h
task mcp-token -- list -user-uid YOUR_USER_UID
task mcp-token -- revoke -id TOKEN_UID
```

如果使用模板的 Docker Compose 且服务已启动，可以执行 `docker compose exec api /app/mcp-token issue ...`，其他子命令用法相同。

签发时明文只从标准输出展示一次，公开 Token UID 和到期时间输出到标准错误。请把明文保存到密码管理器或集成的密钥存储，数据库只存 SHA-256 哈希和 Token 元数据。默认有效期是 720 小时。每个集成可以单独发一个 Token，并绑定具有所需权限的账号。轮换时先签发新 Token，客户端切换完成后，再按公开 UID 撤销旧 Token。

每次 MCP HTTP 请求都会检查 Token 是否到期、撤销及账号是否可用。工具发现与受保护工具的调用从数据库读取当前生效的 RBAC 授权。账号冻结或删除后会失去 MCP 访问权限。签发操作应在有数据库访问权的受信任环境运行，避免明文进入共享 CI 日志。

## 在管理后台操作

配套 `icey-admin-react` 的「MCP 管理」页面使用 `/api/v1/mcp` 下的 REST API。它要求登录 Access JWT 和 `mcp.manage` 权限。默认管理员角色会由权限种子授予该权限。接口只处理本人 Token，所有响应都带 `Cache-Control: private, no-store`。 连接区提供 VS Code、Cursor、Claude Code 和 OpenCode 的完整 JSON，以及 Codex 的 TOML。OpenCode 配置兼容 1 和 2。签发成功时，同一格式可以直接填入刚签发的 Token。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/api/v1/mcp` | 获取连接路径、部署已启用工具和本人的 Token 元数据。 |
| POST | `/api/v1/mcp/tokens` | 服务开启时签发。提交 `name` 和 `ttl_days`（1–90），明文只在本次响应返回。 |
| DELETE | `/api/v1/mcp/tokens/{uid}` | 按 UID 撤销本人的 Token，重复调用也可安全处理。 |

## 外部客户端连接

对外提供部署后的 HTTPS 地址和该集成的 Bearer Token。客户端需要支持 Streamable HTTP 和自定义 `Authorization` 请求头。以 VS Code 为例，将以下配置保存到 `.vscode/mcp.json`，并替换示例地址：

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

如果配置了基础路径，地址需要包含前缀，例如 `https://api.example.com/service/mcp`。反向代理需要转发 `Authorization` 和 MCP 协议请求头，并避免缓存这个端点。代理连接回环地址时，将发往 Go 服务的 `Host` 设为回环主机（例如 `127.0.0.1:9527`），以符合 SDK 的本地 DNS 重绑定保护。模板工具使用无状态 HTTP 和 JSON 响应。只支持 OAuth 登录的客户端需要单独集成。

## 派生项目新增工具

1. 在 `internal/mcp` 对应模块定义类型化输入、有边界的输出和清晰的工具说明。
2. 把工具定义加入 `NewHandler` 使用的目录。复用 Service。如果校验或资源权限目前写在 REST Handler 中，先提取成两种入口共用的业务逻辑。
3. 需要权限的工具应声明现有 RBAC code。MCP 专用权限要先加入项目启动时使用的权限种子。涉及本人数据时从认证身份取用户，涉及指定资源时校验资源访问范围。
4. 将名称加入部署白名单，分别用有权限和无权限的账号验证工具发现及直接调用，并验证关闭工具和撤销 Token 后的行为。
