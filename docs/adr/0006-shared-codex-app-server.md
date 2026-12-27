# 多个会话共享一个 Codex app-server

ADR 0004 选择了每会话一个 `codex app-server`：实现简单、互不干扰，但每个活跃会话各占
约 150–200 MB 内存，默认常驻上限 8 条时开销明显。当时记录「`app-server daemon` /
`app-server proxy` 的共享链路尚未验证通过，等它稳定后再收敛」。

2026-12-27 在 Codex 0.180.0 上完成了一轮隔离环境验证（临时 `CODEX_HOME` 与进程已清理），
当时先落决策记录；生产实现与端到端验收随后完成，见下文「实施状态」与「端到端验收结果」。

## 验证结果

### 可行的部分

- `codex app-server --listen unix://...` 支持多个客户端通过 Unix socket 上的 **WebSocket**
  并发连接；每个客户端各自 `initialize`、创建与操作自己的 Thread。
- `thread/start` / `thread/resume` / `thread/fork` 接受 `config` 对象做 per-thread 配置覆盖。
  实测两个 Thread 分别配置不同的 `model_providers.<id>`（不同 `base_url` 与
  `http_headers.x-api-key`），`turn/start` 的请求分别命中对应的假服务并携带各自密钥。
- per-thread `mcp_servers` 配置同样隔离：Thread A 只看到 `spike-a`，Thread B 只看到
  `spike-b`（经 `mcpServerStatus/list` 验证）。
- 审批类服务端请求（`item/commandExecution/requestApproval`、
  `item/fileChange/requestApproval`、`item/permissions/requestApproval`、
  `item/tool/requestUserInput`、`mcpServer/elicitation/request`）的参数都必带 `threadId`。

### 需要注意的限制

- **通知是广播的**：多个连接都能收到 `thread/started` 等通知；部分通知的 threadId 嵌在
  `params.thread.id` 而不是顶层字段。共享后每个 shim 必须按自己的 `threadId` 过滤通知与
  审批请求，不能直接照搬现在「单连接独占通知」的处理。
- **`codex app-server proxy` 不是 JSON-RPC 代理**：它只把 stdio 的原始字节转发到控制
  socket，stdio 上传输的是 WebSocket 帧；现有 shim 的 NDJSON 客户端不能直接使用，必须实现
  WebSocket 客户端（或直连 Unix socket）。
- **Codex 原生 managed daemon 代价偏高**：`codex app-server daemon start` 会在
  `CODEX_HOME/packages/app-server-daemon` 安装约 417 MB 托管包，并额外运行 updater /
  pid-update-loop 进程（实测 daemon 约 196 MB RSS、loop 约 49 MB RSS，4 个 Thread）。
- **自管直接进程更轻**：直接运行 `codex app-server --listen unix://...` 实测空载约 87 MB
  RSS、4 个 Thread 后约 142 MB；单会话 stdio app-server 约 137 MB（均含 0.180.0 基线）。
  共享在单会话时已不高于独立进程，多会话时节省明显。

### 端到端验收结果（2026-12-27，Codex 0.180.0）

`make test-codex-e2e`（本地 mock Responses provider，真实 Codex 二进制）已通过：

- **共享连接下的真实工具审批**：两个并发 Thread 同时触发 `exec_command` 审批，审批只路由到
  所属 shim，允许/拒绝互不串线；命令按决策执行或拒绝。
- **Thread 级配置隔离**：两个并发 Thread 的 provider base_url / 密钥头、模型、上下文窗口、
  cwd 与项目级 MCP 配置均互相隔离；上下文窗口通过 `result.modelUsage.<model>.contextWindow` 验证。
- **daemon 崩溃恢复**：SIGKILL 共享 daemon 后，新 PID 被拉起，活跃 Thread 经 `thread/resume`
  恢复且保留首回合历史；同时管理服务并发 `Snapshot` / `Account` / `PluginInstalled` 请求全部成功。
- **应急回退**：共享 daemon 关闭后，后续回合回落本会话独立 app-server 并恢复该 Thread。
- **内存基准**（`CODEXUI_CODEX_E2E_BENCH=1`，单次采样中位数，app-server 进程 RSS）：
  - 共享 daemon（最终一次验收）：0 Thread 88.4 MB / 1 Thread 129.5 MB / 4 Thread 133.2 MB / 8 Thread 140.5 MB；
  - 每会话独立进程 RSS 总和（最终一次验收）：1 Thread 127.3 MB / 4 Thread 507.8 MB / 8 Thread 1017.5 MB；
  - 前一轮采样为共享 8 Thread 132.4 MB / 每会话 8 进程 1027.3 MB，趋势一致。

验证边界：网络策略修订与旧版拒绝理由回传由协议级 shim 测试覆盖（按 Codex 0.180 schema 构造），
真实验收环境未启用 managed-network，因此未由真实 Codex 触发 `proposedNetworkPolicyAmendments`。
管理服务的插件/市场写配置未单独做 E2E，但共用同一共享连接请求路径与并发/重连测试。

## Decision

- **由 CodexUI 主进程自管唯一 `codex app-server --listen unix://...`**，不用 Codex 原生
  managed daemon 包与 updater；管理用 `codex.Service` 与所有会话都合并到这一个进程（每个
  `CODEX_HOME` 只留一个 app-server）。主进程退出即停止；切换 Codex 版本时重启 daemon 并
  按 `thread/resume` 恢复会话。
- **连接拓扑**：每个 `codex-shim` 与管理服务各自直连 daemon 的 Unix socket，使用
  WebSocket-over-Unix（复用 `internal/wsframe` 的帧读写规则，补客户端掩码写）；每个 shim
  只处理自己 `threadId` 的通知与审批，非本 Thread 的服务端请求不回包。
- **会话级配置隔离**：提供商（`model_providers`、base URL、密钥、`wire_api`、上下文窗口）、
  MCP 服务器、cwd、模型、审批与沙箱通过 thread/turn 级参数或 `config` 覆盖传入；daemon 只在
  Codex 版本或全局配置变化时重启，不因单会话切换提供商/MCP 而重启。
- **安全边界**：socket 放在 `CODEXUI_DATA_DIR` 下，目录 `0700`、socket `0600`，沿用
  「同用户本机可信」边界，不额外引入 capability token；不监听 TCP。
- **开关与回退**：新增设置项「会话 app-server：共享 / 每会话」；端到端验收与内存基准通过后
  默认已切为「共享」，保留每会话 app-server 作为应急回退。
- **故障处理**：daemon 崩溃后主进程自动重启；活跃会话先尝试 `thread/resume` 恢复，恢复失败
  再回落独立 app-server；新会话在设置允许时也回落旧路径。彻底失败时给用户明确错误，不假
  装会话仍活着。

## 实施状态

2026-12-27 已按本 ADR 落地：

- `internal/codex` 增加 Unix WebSocket 客户端（`wsclient.go`）与自管
  `SharedServer`（`shared.go`：启动 `--listen unix://`、`Pdeathsig`、异常退出自动重启、
  退出清理；管理 `codex.Service` 与会话共享该进程）。
- `codex-shim` 支持 `CODEXUI_CODEX_APP_SERVER_MODE=shared` 直连共享 daemon；
  提供商/密钥、上下文窗口、MCP 配置通过 thread 级 `config` 传入；按 `threadId` 过滤广播
  通知与服务端请求；共享连接失效时尝试重连并 `thread/resume`，失败回落本会话进程；
  会话关闭/收到 SIGTERM 时先发 `turn/interrupt`（共享连接断开本身不会取消 daemon 里的回合）。
- 新增 `codex_app_server_mode` 设置（`shared` 默认 / `per-session` 应急回退）及「设置 → 通用 →
  会话 app-server」控件；部署页切换 Codex 版本时重启共享 daemon，共享模式下按原 id 恢复
  活跃会话。
- 测试覆盖 WebSocket 帧/回调、SharedServer 启动/权限/自动重启/关闭、共享 Service 连接、
  thread 配置与 threadId 过滤、设置持久化/校验、版本切换重启钩子，以及 `make test-codex-e2e`
  的真实 Codex 端到端与内存基准（详见上方验收结果）；默认已切为共享模式。

## Consequences

- 需要重写 shim 的传输层：`codex.Client` 现在只支持 stdio NDJSON，需要增加 WebSocket 客户端
  与 threadId 过滤；服务端请求（审批/MCP elicitation）必须按 `threadId` 路由。
- 共享 daemon 是单点故障：所有会话共享进程，崩溃会影响全部活跃会话，必须依赖自动重启 +
  `thread/resume` + 每会话回退；需要测试 socket 清理、旧进程残留、版本切换与并发启动。
- 管理服务与插件配置写入要和会话 daemon 共享连接；插件/全局配置变化是否需要重启或重载
  daemon，按 Codex 配置热更新行为单独验证。
- 实现清单（1–6 均已完成，2026-12-27）：
  1. `codex` 包增加 Unix socket WebSocket 客户端与 transport 抽象，保留 stdio 实现用于回退。
  2. 主进程增加单 daemon 生命周期管理、socket 路径/权限、版本切换重启与崩溃恢复。
  3. shim 改为直连 daemon，按 threadId 过滤通知/服务端请求；将设置里的 provider/MCP/cwd/
     审批/沙箱迁到 thread/turn 级覆盖。
  4. 设置项与前端文案、默认值切换；保留每会话 app-server 回退开关。
  5. 测试矩阵：双客户端并发回合、通知/审批路由、跨提供商密钥隔离、MCP 隔离、daemon 重启
     恢复、版本切换、单会话回退、内存基准（空载 / 4 会话 / 8 会话）。
  6. 验收通过后更新 README 已知限制并把默认值切到共享。
