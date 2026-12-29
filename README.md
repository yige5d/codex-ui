# Codex UI（codexui）

[![CI](https://github.com/yige5d/codex-ui/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/yige5d/codex-ui/actions/workflows/ci.yml)

把本地 Codex CLI 包成可视化 Web 控制台：**单 Go 二进制**（前端产物 `go:embed` 打进去），
后端用常驻 `codex app-server` 驱动对话，主对话区结构化渲染（消息流 / thinking / 工具卡片 /
diff / 审批面板），不做终端模拟。

本项目是 [`shuangji66/claudecode-webui`](https://github.com/shuangji66/claudecode-webui)（ccweb，
Apache-2.0）的 fork：保留了它的界面、右侧栏、飞牛宿主集成、MCP 服务、调度、BOT 等外围能力，
把后端「驱动代理进程」那一层换成了 Codex。

> 声明：本项目是独立开源项目，不是 OpenAI、Anthropic 或飞牛 fnOS 的官方产品，也未获得其背书；
> Codex、OpenAI、Claude、Anthropic、fnOS 等名称与标识归各自权利人所有。原上游项目及其贡献者的
> 版权与许可声明保留在 [`LICENSE`](LICENSE)、[`NOTICE`](NOTICE) 与
> [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) 中。

## 工作原理

```
浏览器 (React)
   │  WebSocket /ws?id=<会话>
   ▼
gateway ── manager ── codexui（作为 claude CLI 拉起）
                         │  stdin/stdout: claude stream-json（兼容层）
                         ▼
                    codex-shim  ──Unix WebSocket──▶  codex app-server（默认共享 daemon）
                         │                           ├─ Thread / Turn / Item
                         │                           └─ MCP servers（Codex config.toml 原生配置）
                         └─ 追加 claude 格式转录到 $CODEXUI_CLAUDE_HOME/.claude/projects/
```

- **会话进程**：`manager` 照旧按 claude CLI 的方式拉起子进程、说 `stream-json`；实际拉起的
  是 `codexui` 自己的 `codex-shim` 子命令，它把 claude 协议翻成 Codex `app-server` 调用
  （`thread/start` / `thread/resume` / `turn/start` / `turn/steer` / `turn/interrupt` /
  `thread/compact/start` / `thread/delete` 等）。
- **会话 app-server 模式**：默认使用**共享 daemon**：由主进程托管唯一一个
  `codex app-server --listen unix://...`，管理服务（账号/插件/状态）与所有会话 shim 经
  Unix WebSocket 连接同一进程。提供商/密钥、MCP、cwd、模型、上下文窗口、审批与沙箱通过
  thread/turn 级参数或 `config` 覆盖隔离，广播通知与审批请求按 `threadId` 过滤；daemon 异常
  退出自动重启并尝试 `thread/resume` 恢复，恢复失败回落本会话独立进程。可在
  「设置 → 通用 → 会话 app-server」切回**每会话**模式作为应急回退（只影响之后新建的会话，
  见 [ADR 0006](docs/adr/0006-shared-codex-app-server.md)）。
- **Thread 映射**：会话 UUID ↔ Codex thread id 存在 `$CODEXUI_CODEX_HOME/codexui/threads/<id>.json`；
  续聊用 `thread/resume`，删除对话时同步 `thread/delete` 清掉 Codex rollout。shim 会在
  本轮转录行上标 `codex_turn_id`，分叉到某条回复时据此带 `thread/fork` 的 `lastTurnId`
  只保留到那一轮（找不到映射时退回整条 fork）。
- **转录**：shim 按 claude jsonl 格式追加记录，侧栏列表、刷新回放、分叉/删除、用量统计继续工作。
- **外部 Thread 导入**：同一个 `CODEX_HOME` 下、外部 Codex CLI / 其他客户端创建且未被 CodexUI
  映射的顶层交互式 Thread（至少有 1 条用户消息、`cwd` 在授权目录内）会在列表请求时被后台扫描
  导入（30 秒节流，见 [ADR 0008](docs/adr/0008-import-external-codex-threads.md)）：一次性把历史
  物化成 claude 格式转录（对话 id 沿用 Codex thread id）、写映射与 `conversations.json` 记录，
  之后按普通对话对待。导入后不持续镜像外部的改名 / 归档 / 删除 / 新增轮次；本地改名 / 归档 /
  删除仍尽力同步回 Codex。外部已归档的 Thread 导为已归档；模型 / 权限尽量继承原 Thread
  （approval / sandbox 读 rollout 元数据 best-effort，读不到回落默认），原提供商在 CodexUI 无
  对应项时沿用 Codex 原生配置。外部删除已导入 Thread 后扫描会标记 `thread_missing`：本地历史
  仍可查看 / 续期 / 删除，但禁止续聊；`thread/resume` 失败也不再静默新建 Thread。
- **MCP**：配置真源是 Codex 原生 TOML——用户级 `$CODEXUI_CODEX_HOME/config.toml` 与
  项目级 `<cwd>/.codex/config.toml` 里的 `[mcp_servers.<name>]`。用户级由 Codex 直接读取；
  项目级即使工作区未信任也由 shim 作为 thread 级覆盖注入（同名项目级优先，且不自动信任工作区）。
  旧 Claude 配置（`.claude.json` / `<cwd>/.mcp.json` / `mcp-disabled.json`）首次访问或会话启动前
  一次性导入，旧文件保留、Codex 已有同名配置优先；旧 `sse` 归一为 `http`，旧 `alwaysLoad` 丢弃。
  停用使用 Codex 原生 `enabled = false`。`--allowedTools` 里的
  `mcp__<server>__<tool>` 只叠加 `approval_mode="approve"` 覆盖；保存/删除/启停后调用
  `config/mcpServer/reload`，用户级变更可热重载。
- **模型 / 提供商**：沿用「模型」页的提供商配置（base URL、密钥、模型、上下文窗口）与逐对话
  选择：shim 用 `ANTHROPIC_BASE_URL` / `ANTHROPIC_MODEL` / `ANTHROPIC_*KEY` 生成 Codex 的
  `-c model_providers.ui.*` 覆盖（`wire_api` 逐提供商可选 `responses` / `chat`，未设置时默认
  `responses`；也可用全局 `CODEXUI_CODEX_WIRE_API=chat` 覆盖；密钥认 Bearer 与 `x-api-key`）。
  未选提供商时回落到 `$CODEXUI_CODEX_HOME/config.toml`。
- **权限**：Codex 原生两轴 —— Approval Policy（`untrusted` / `on-request` / `never`）×
  Sandbox Mode（`read-only` / `workspace-write` / `danger-full-access`），持久化为
  `codex:<approval>:<sandbox>`；旧的 Claude 档位名按映射表自动迁移。输入框工具条与
  「设置 → 通用 → 默认权限」都可选这两轴。
- **协议映射**：除文本 / 思考 / 命令 / 文件改动 / MCP 工具外，还映射了模型提问
  （`item/tool/requestUserInput` → 提问卡片）、额外权限申请、旧版审批协议、原生 webSearch
  与 plan 条目、标准 MCP `form` 表单（含布尔/数字/枚举/多选）、`openai/form` / `openaiForm`
  （可转换时走结构化表单，否则回落原始 JSON 表单卡片）、`url` 授权（可点链接 +
  允许/拒绝）；`openai/userVerification` 无对应界面，明确自动拒绝并提示。`/compact` 转
  `thread/compact/start`、`/goal` 转 `thread/goal/*` 并把
  `thread/goal/updated` 折成目标状态横条（complete / blocked / paused / usageLimited /
  budgetLimited），`/context` 用 Codex 的 tokenUsage 在本地生成摘要；`/usage` 输出会话 token
  统计，并在官方账号接口可用时补充当前对话费用与额度（见下）；同一提供商内
  切换模型会作为下一轮 `turn/start` 的 override 生效，无需重启会话。会话重命名（含自动标题）
  / 归档也会尽力同步到 Codex Thread（`thread/name/set`、`thread/archive|unarchive`）。
- **官方账号**：模型页提供 ChatGPT 设备码登录（`account/login/start` 的
  `chatgptDeviceCode`，远程浏览器输入一次性码即可）、账号状态、额度概要（`account/rateLimits/read`）
  与登出；仅在未选择第三方提供商、使用默认 Codex 配置时生效。`/usage` 在官方账号接口可用时
  还会并发查询当前对话费用估算与账号额度窗口，失败或第三方提供商下自动降级。
- **语音朗读**：通用设置提供免费语音朗读开关，使用浏览器自带语音逐段朗读最终回答，不调用额外服务。
- **插件市场**：通过 Codex app-server 的原生 `plugin/*` / `marketplace/*` / `plugin/share/*` / `app/*` 协议管理插件与市场来源；支持已安装列表、用户级/当前工作区市场与 `shared-with-me` 浏览、详情、搜索、安装/卸载、启用/禁用、市场添加/移除/刷新、插件分享（创建/更新/可见范围与共享对象/删除）、共享插件检出，以及基于 `app/list` 与安全外链的应用授权引导。插件在会话启动时加载，变更后需重开对话；写入操作采用单槽后台任务并需要确认。远程分享、共享市场与应用状态查询依赖 ChatGPT 官方账号，未登录或旧版 Codex 时只降级对应入口。
- **托管工作树**：Git 面板 / 新对话的托管工作树统一建在 `<主仓>/.codex/worktrees/`。
- **实时输出与用量**：命令执行输出增量（`item/commandExecution/outputDelta`）、MCP 进度与
  文件补丁流（`item/fileChange/patchUpdated`）实时更新到工具卡片；Codex 每次请求的 tokenUsage
  折成 claude 的 usage 帧与只带 usage 的
  转录行，实时与刷新后的会话用量/上下文占用由 host 投影正确重建（含 `modelContextWindow`）。
- **Codex 版本**：「设置 → 部署」按版本从 npm 平台包（`@openai/codex@<版本>-<平台>`）下载
  `bin/codex` 到 `$CODEXUI_DATA_DIR/codex/versions/<版本>/`，校验 sha512、试运行后启用。

## 与 ccweb（Claude 版）的差异

| 项目 | 处理 |
|---|---|
| 会话模式（标准 / 极简 / 聊天） | 移除（Codex 没有 `--bare` / `--tools` 等价语义） |
| 设置 → CLI 页（沙箱/bwrap、子代理并发、免审批前缀等 Claude 专属项） | 移除 |
| 权限档位（Claude 的 default/acceptEdits/dontAsk/bypassPermissions/workspaceEdit/readOnly） | 改为 Codex 两轴 `codex:<approval>:<sandbox>`，旧值自动映射展示 |
| 插件市场（`claude plugin`） | 改为 Codex 原生 `plugin/*` / `marketplace/*` 管理；旧 Claude 实现已移除 |
| 技能中心 | 保留，目录改为 `$CODEXUI_CODEX_HOME/skills` 与 `<cwd>/.codex/skills` |
| MCP 管理（Claude JSON 配置） | 改用 Codex 原生 `config.toml` / `.codex/config.toml`；旧配置一次性导入，停用写 `enabled = false` |
| `CLAUDE.md` | 由 Codex 自己读 `AGENTS.md`（本仓库根目录有 `AGENTS.md`） |
| 定时任务 / BOT / 脚本表单 | 保留；会话模式下拉已移除 |
| 右侧栏（文件 / Git / 终端 / 执行轨迹 / 本轮改动 / 浏览器） | 继承自 ccweb，已用 Codex 会话做浏览器回归 |
| 飞牛宿主集成（授权目录、目录选择器、网关入口） | 继承自 ccweb；fpk 骨架与构建脚本见 `packaging/fnos/` |

## 快速开始

```bash
# 依赖：Go 1.27+（仓库本地工具链在 .toolchain/go 时 make 会自动使用）、Node.js 22+
make dev                 # 构建前端 → 内嵌 → 产出 bin/codexui
make release V=1.0.0     # 发布构建（-s -w）
make fpk-local V=0.1.18   # 个人自用未签名飞牛包（见 packaging/fnos/README.md）
make test                # 后端 go test + 前端 vitest
make vet && make fmt
```

启动（本机开发示例）：

```bash
CODEXUI_DATA_DIR="$PWD/.devdata/data" \
CODEXUI_CODEX_HOME="$PWD/.devdata/codex/home" \
CODEXUI_PROJECTS_ROOT="$PWD/.devdata/ws" \
CODEXUI_CLAUDE_HOME="$PWD/.devdata/claude" \
CODEXUI_ADMIN_SOCK="$PWD/.devdata/codexui.sock" \
./bin/codexui --debug=127.0.0.1:3456
```

首次打开后到「设置 → 部署」安装一个 Codex 版本；到左侧栏「模型」页添加提供商（需支持
OpenAI Chat Completions/Responses 的 Anthropic 兼容配置字段，Codex 侧默认走 Responses API）
并选好模型即可对话。

## 环境变量（主要项）

| 变量 | 默认 | 说明 |
|---|---|---|
| `CODEXUI_ADMIN_SOCK` | `$DATA_DIR/codexui.sock` | unix socket 入口（网关反代） |
| `CODEXUI_BASEURL` | 空 | 网关路径前缀（如 `/app/CodexUI`） |
| `CODEXUI_DATA_DIR` | `$TMPDIR/codexui` | 数据目录（设置、对话元数据、附件、部署版本等） |
| `CODEXUI_CODEX_HOME` | `$DATA_DIR/codex/home` | 传给 Codex 的 `CODEX_HOME`（config.toml、登录态、rollout、技能） |
| `CODEXUI_CODEX_VERSIONS` | `$DATA_DIR/codex/versions` | 托管 Codex 版本目录 |
| `CODEXUI_CODEX_BIN` | 空 | 显式指定 codex 二进制；空则用生效版本 |
| `CODEXUI_CODEX_WIRE_API` | `responses` | 全局回退；模型页提供商可逐项选择 `responses` / `chat`（选中提供商的设置优先） |
| `CODEXUI_CLAUDE_HOME` | `$DATA_DIR/claude` | 会话 shim 的 HOME；claude 格式转录落在这里 |
| `CODEXUI_PROJECTS_ROOT` | `$HOME` | 首次启动默认授权的工作区根 |
| `CODEXUI_SETTINGS_FILE` | `$DATA_DIR/settings.json` | 设置（提供商/密钥等，0600） |
| `CODEXUI_CONVERSATIONS_FILE` | `$DATA_DIR/conversations.json` | 对话元数据 |
| `CODEXUI_WORKSPACES_FILE` | `$DATA_DIR/workspaces.json` | 授权目录 |
| `CODEXUI_SCHEDULES_FILE` | `$DATA_DIR/schedules.json` | 自动化任务 |
| `CODEXUI_AUTH_TOKEN` | 空 | Bearer 鉴权（两条入口都校验） |
| `CODEXUI_TCP_HOST` | 空 | 直连 TCP 入口绑定地址（端口在设置页配） |
| `CODEXUI_DEBUG_ADDR` / `--debug` | 空 | 调试通道（只绑回环、免访问密码） |
| `CODEXUI_TRIM_SOCKET` | `/var/run/trim_open_gateway_apiscope.socket` | 飞牛应用开放 API socket |

> 运行期设置（提供商、模型、推理档位、权限默认、代理、TCP 访问密码等）在面板设置页里，
> 不再逐一列环境变量。完整旧量见 `backend/internal/config/config.go`。

## 目录结构（关键部分）

- `backend/cmd/codexui/`：入口、子命令（`mcp-*`）、`codex-shim` 识别
- `backend/internal/codex/`：`codex app-server` JSON-RPC 客户端与服务
- `backend/internal/codexshim/`：claude stream-json 兼容层（会话协议的翻译）
- `backend/internal/codexbin/`：Codex 版本下载 / 校验 / 切换
- `backend/internal/codexpolicy/`：权限两轴令牌与旧档位迁移
- `backend/internal/agent/`、`gateway/`、`conversation/` 等：继承自 ccweb
- `frontend/`：React 19 + TS + Tailwind v4 前端
- `packaging/fnos/`：飞牛 fnOS 的 fpk 打包骨架与 `build.sh`（见该目录 README）
- `docs/adr/`：架构决策（fork、shim 模型、权限轴等）；`GLOSSARY.md`：领域术语

## 已知限制 / 待办

- 右栏（文件 / Git / 终端 / 执行轨迹 / 本轮改动）、MCP、设置、技能、自动化任务、BOT 与历史回放已做浏览器回归；自动化任务到 Codex 会话的真实投递已验证，BOT 实际投递仍待 IM 测试凭据后专项验证。
- 文件补丁流（`patchUpdated`）已实时更新工具卡片；工具输出过长时会被 Codex 截断。
- 审批支持「允许 / 拒绝 / 本会话始终允许 / 始终允许此类命令（execpolicy amendment）/ 网络策略修订（network policy amendment）」；
  存在 `availableDecisions` 时界面只展示 Codex 允许的动作。旧版审批会把用户拒绝理由作为 `denied.rejection` 回传；
  Codex v2 命令/文件审批协议没有拒绝理由字段，因此 v2 拒绝不伪造理由。审批回包不能替换输入，所以界面不再提供「编辑后运行」。
- `/context` 只能报总占用（Codex 协议不提供按系统提示 / 工具 / 技能的归因，不计划实现）；
  `/usage` 在 Codex 官方账号且接口可用时补充当前对话费用估算（credits / USD）与账号额度窗口、
  套餐和 credits 信息；第三方提供商、未登录或官方接口失败时降级为现有会话 token 统计并说明原因，
  不会让命令报错。内联 PDF/文档附件会保存到 uploads 后以路径引用交给模型（图片走 `localImage` 已支持；
  音频与其它二进制一样作为普通文件附件走路径引用，Codex 没有原生音频输入块）。
- 插件市场支持当前工作区的只读市场发现，但 Codex 插件安装仍落用户级（`CODEX_HOME`），不写工作区市场文件；工作区/共享市场不提供移除或刷新。`plugin/share/*`、共享市场与 `app/list` 需要 ChatGPT 官方账号（API key 模式不可用），应用授权在 ChatGPT 应用页完成，本应用只提供外链引导与手动重新检查；安装、启停、卸载、分享/检出或市场变更后需重开对话生效。
- 标准 MCP `form`、`openai/form` / `openaiForm` 与 `url` elicitation 已映射：可转换的
  `openai/form` 走结构化表单，超出能力时回落原始 JSON 表单卡片（`McpForm`）；
  `openai/userVerification` 明确自动拒绝并提示。MCP 配置读写 Codex 原生 `config.toml` /
  `.codex/config.toml`，暴露 Codex 原生高级字段（`env_vars` / `cwd` / `bearer_token_env_var` /
  `env_http_headers` / `enabled_tools` / `disabled_tools` / 超时）与手动 OAuth 客户端配置
  （`oauth.client_id` / `client_secret` / `callback_url`、`oauth_resource`），`client_secret`
  与请求头 / env / URL query 一样在接口中掩码。MCP OAuth 采用「打开授权页 → 复制 127.0.0.1
  回调链接粘贴回面板」流程（Codex 只监听本机 loopback），已添加的 http MCP 服务在
  「已添加 MCP」里也有授权 / 登出入口与取消（结束登录子进程），授权 → 连接 → 登出已用本地
  mock OAuth MCP 服务走通真实 CLI 流程；官方连接器同样走 `codex mcp login/logout` 子进程。
- 侧栏列表仍来自 shim 写的 claude 格式转录：外部 Codex CLI / 其他客户端在同一个 `CODEX_HOME`
  创建的 Thread 会自动导入侧栏（一次性快照，见 ADR 0008）；导入后不持续镜像外部的改名 /
  归档 / 删除 / 新增轮次，同一个 Thread 在 CLI 与 CodexUI 交替续聊时两边可能不一致。外部删除的
  Thread 会被标记 `thread_missing`（本地历史仍可查看 / 续期 / 删除，但禁止续聊）；本地改名 /
  归档 / 删除仍单向同步回 Codex；分叉已映射到 `thread/fork`，按回复分叉会用 `codex_turn_id`
  定位 `lastTurnId` 截断到对应轮次，旧对话没有 turn 标记时退回整条 fork。
- 官方账号支持模型页的设备码登录 / 额度和登出（仅在未选第三方提供商时生效）；没有网页 OAuth 回调式登录。
- 部署页二进制管理接口为 `/api/codex/runtime/*`（保留 `/api/claude/*` 兼容别名）；部署更新走 WS 事件 `codex.runtime.update`（旧客户端同时收到兼容事件 `claude.update`）。
- 飞牛 fpk：提供打包骨架、`packaging/fnos/build.sh` 与个人自用未签名流程（`make fpk-local V=...`）；正式证书签名安装尚未验证（没有 fnOS 开发者证书）。
- 全量前端测试（`make test-frontend`，322 个文件约 9–12 分钟）：最近一次全量 4460/4460 通过；改动后仍需定期全量回归。
- 会话 app-server 默认使用共享 daemon（主进程托管一个 `--listen unix://` 进程，见
  [ADR 0006](docs/adr/0006-shared-codex-app-server.md)）；实测空载约 86–88 MB、8 线程约 132–141 MB，
  对比每会话 8 进程 RSS 总和约 1018–1027 MB。可在「设置 → 通用 → 会话 app-server」切回每会话作为
  应急回退（设置只影响之后新建的会话）。

## 许可证与致谢

本项目以 Apache License 2.0 发布（见 [`LICENSE`](LICENSE) 与 [`NOTICE`](NOTICE)），fork 并改造自
[`shuangji66/claudecode-webui`](https://github.com/shuangji66/claudecode-webui)；
界面与部分后端能力（右侧栏、MCP 服务、调度、BOT、飞牛集成等）来自该项目，版权归原作者所有。
第三方组件声明见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。Codex CLI 本身来自
[`openai/codex`](https://github.com/openai/codex)（Apache-2.0），由本应用在部署页按版本下载，
不随本仓库或安装包分发。
