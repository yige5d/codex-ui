# MCP 配置迁到 Codex 原生 config.toml

2026-12-28。Step 4 的 MCP 兼容项已完成。此前 codex-ui 沿用了 ccweb 的 Claude 配置形状：
用户级 `$CODEXUI_CLAUDE_HOME/.claude.json` 的 `mcpServers`、项目级 `<cwd>/.mcp.json`，
由 shim 在每次启动时翻成 Codex 的 `mcp_servers.*` 覆盖；停用则把配置搬去应用私有的
`mcp-disabled.json`。这套中间层与 Codex 自身能力逐渐分叉：Codex 0.180 已经原生读取
`config.toml`，支持更丰富的字段、`enabled=false` 与 `config/mcpServer/reload`，并且
`alwaysLoad` / `sse` 在 Codex 侧没有等价语义。

## Decision

- **真源改为 Codex 原生 TOML**：用户级 `$CODEXUI_CODEX_HOME/config.toml`，项目级
  `<cwd>/.codex/config.toml`，配置表为 `[mcp_servers.<name>]`。`internal/mcp` 只改写
  `mcp_servers` 区间，保留其余配置、注释与未知字段；写入沿用符号链接逐层拒绝与原子替换。
- **旧配置一次性导入**：首次访问用户级配置时导入 `<ClaudeHome>/.claude.json` 与旧
  `mcp-disabled.json`；项目级在首次打开 MCP 页或会话启动前按工作区导入 `<cwd>/.mcp.json`。
  迁移状态写 `CODEXUI_DATA_DIR/mcp-migration.json`，旧文件保留；Codex 已有同名条目优先；
  旧 `sse` 归一为 `http`，旧 `alwaysLoad` 丢弃。项目级只在旧 `.mcp.json` 真有可导入条目时
  才创建 `.codex/config.toml`。
- **停用使用原生 `enabled=false`**：不再写应用私有暂存文件；内置服务的 `Ensure*MCP`
  更新内容时保留用户停用状态。
- **不自动信任工作区**：Codex 在未信任工作区忽略项目 `.codex/config.toml` 层，codexui
  不修改信任状态；shim 读取项目配置并通过 thread 级 `mcp_servers` 覆盖注入，使应用会话
  仍能使用项目 MCP 服务。外部直接用 Codex CLI 时仍按 Codex 自己的信任规则。
- **暴露 Codex 原生高级字段**：`env_vars`、`cwd`、`bearer_token_env_var`、
  `env_http_headers`、`enabled_tools`、`disabled_tools`、`startup_timeout_sec`、
  `tool_timeout_sec`，以及手动 OAuth 客户端配置 `oauth.client_id` /
  `client_secret` / `callback_url` 与 `oauth_resource`。`client_secret` 与 headers / env /
  URL query 同一套掩码与还原语义。
- **热重载**：保存、删除、启停后异步调用共享 app-server 的 `config/mcpServer/reload`；
  用户级变更可被已打开的 thread 看到，项目级覆盖在 thread 启动时注入，已有会话未更新时
  需要重开会话。
- **官方连接器目录不扩张**：保持 Notion / Linear / 企业微信 / 腾讯会议 / 飞书五个已实测
  连接器；钉钉与腾讯文档因回调地址白名单或回调限制不自动加入。
- **MCP elicitation 兼容**：`openai/form` / `openaiForm` 可转换时走结构化表单，复杂
  schema 回落原始 JSON 表单卡片（`McpForm`）；`openai/userVerification` 仍明确自动拒绝并
  提示。app-server `initialize` 声明 `mcpServerOpenaiFormElicitation` 与
  `extensions["openai/form"]`。

## Validation

- `make vet`、`make test-backend`、`make test-frontend` 通过；真实 Codex 0.180.0 的
  `codex mcp list --json` 接受 `internal/mcp` 生成的全部字段（stdio/http、停用、OAuth、
  超时、工具列表、环境变量透传与工作目录）。
- `make test-codex-e2e` 新增 `TestSharedE2EMCPCodexNativeConfig`：用 `internal/mcp` 写入
  用户级与项目级配置，真实共享 app-server 下 thread 同时看到两级服务；`--allowedTools`
  只叠加审批模式覆盖不会冲掉用户级服务本体；保存新用户级服务并触发重载后，已打开的
  thread 立即看到新服务。

## Consequences

- 旧 Claude 配置不再作为运行期真源；只保留一次性迁移读取。后续功能不再往 `.claude.json`
  或 `.mcp.json` 写 MCP 配置。
- 项目级配置的生效依赖 shim 注入，而不是自动信任工作区；这是应用会话与外部 Codex CLI
  行为的一处有意差异。
- `mcp_servers = {...}` 顶层内联表会被明确拒绝（要求改用 `[mcp_servers.<name>]` 表），
  避免不完整的 TOML 重写损坏用户配置。
