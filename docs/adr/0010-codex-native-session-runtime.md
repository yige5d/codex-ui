# 直接使用 Codex 原生 Thread 运行时

2026-12-29。状态：已接受，分阶段实施中。

取代 [ADR 0004](0004-codex-shim-per-session.md)（以 claude stream-json 兼容层接入）与
[ADR 0008](0008-import-external-codex-threads.md)（外部 Thread 导入）；调整
[ADR 0006](0006-shared-codex-app-server.md) 的连接拓扑：仍保留共享 app-server，但由会话运行时
直接连接，不再经过每会话 shim 子进程。

## 背景

当前链路为了复用 ccweb 的 claude 协议状态机与渲染，在 Codex 前面放了一层兼容进程：

- 会话：`gateway → agent/manager → agent/session → agent/process → codex-shim`，shim 在
  stdin/stdout 上说 claude stream-json，底层再调共享 `codex app-server`；
- 历史：shim 把 Codex 事件翻译后写成 `$CODEXUI_CLAUDE_HOME/.claude/projects/**/*.jsonl`，
  侧栏列表、历史回放、搜索、分叉、用量与导出都以这份转录为真源；
- 身份：会话 UUID ↔ Codex thread id 需要 `codexui/threads/<id>.json` 映射，外部 Thread 还要
  一次性导入、写墓碑并做去重；
- 前端：`WireEvent` / `InitPayload` 仍是 claude 形状，`ClaudeClient` 与 claude 事件类型贯穿
  传输层；旧 Claude MCP 配置导入与权限档位迁移也仍在运行路径里。

这层兼容曾让迁移成本最低，但现在已经变成第二套协议、第二份数据与第二套身份体系：Codex
侧已有的改名、归档、删除与新增轮次不会自然反映到本地，外部 Thread 需要导入快照，旧转录与
投影会漂移，前端和网关也无法直接使用 Codex 原生的 Thread / Turn / Item / Approval 语义。

本 fork 的界面、右侧栏、内置 MCP 服务、调度、BOT、代码评审与飞牛集成没有 Codex 原生替代品，
是产品外壳，应当保留；要移除的是会话层的 Claude 协议兼容与由此产生的数据副本。

## Decision

1. **Codex Thread 是唯一真源。** 会话运行时直接连接共享 `codex app-server`，使用原生
   Thread / Turn / Item / Approval 协议；不再启动 `codex-shim` 子进程，也不再以 claude
   stream-json 作为内部会话协议。Thread id 就是对话 id，不维护映射文件。
2. **本地历史只是可重建投影缓存。** 投影缓存放在
   `$CODEXUI_DATA_DIR/threads/<thread-id>.jsonl`，内容为 Codex 原生条目模型，供搜索、统计、
   导出与快速回放使用；删除缓存后必须能从 `thread/turns/list` 与 `thread/items/list` 重建。
   投影缓存不具备权威性，不能覆盖 Codex Thread 的当前状态。
3. **线程列表直接来自 Codex。** 列出当前授权工作区下所有顶层、非临时 Thread
   （`thread/list`，只保留 `parentThreadId` 为空的顶层 Thread、排除 ephemeral，并按授权目录校验 `cwd`）。
   其他 Codex CLI / IDE 客户端创建的 Thread 与 CodexUI 创建的 Thread 地位相同，外部改名、
   归档、删除与新增轮次自然可见。删除外部 Thread 导入、映射、墓碑与 `thread_missing` 快照
   语义；子代理/exec/ephemeral Thread 不进入主列表，子代理仍通过父 Thread 关联呈现。
4. **前后端协议换成薄的 Codex 原生事件封装。** 传输层直接使用 Thread / Turn / Item /
   Approval 模型；继续保留 gateway 的序号与断线重放（`seq` / `replay` / `resync`）、审批跨设备
   广播与 `permission.resolved`、挂起审批系统提示、prompt 回显与系统通道事件。仓库内 HTTP / WS
   消费者（前端、调度、BOT、测试）一起迁移；不承诺旧载荷兼容，也不长期保留两套协议。
5. **保留产品外壳，不保留 Claude 协议层。** 右侧栏（文件 / Git / 终端 / 浏览器 / 轨迹 /
   本轮改动）、内置 MCP 服务、调度、BOT、代码评审、插件与市场、技能、提供商、语音朗读与
   飞牛宿主集成保留，只把依赖会话运行时的调用改接到新运行时。
6. **删除 Claude 兼容资产。** Phase 4 删除 `codexshim`、`agent/protocol`、`agent/process`、
   旧的 `agent/session` / `agent/manager` 实现、`CODEXUI_CLAUDE_HOME`、`.claude/projects`
   写入、`/api/claude/*`、`claude.update`、`ClaudeClient`、claude `WireEvent` / `InitPayload`
   等类型，以及旧 `.claude.json` / `.mcp.json` / `mcp-disabled.json` 一次性导入和旧权限档位
   迁移。旧文件保留在磁盘上不主动删除，只停止读取与写入。
7. **逐 Thread 的真实设置以 Codex 为准。** 模型、提供商、推理强度、Approval Policy 与
   Sandbox Mode 从 Codex Thread 的有效配置读取并写回 Codex；本地只保留不属于 Codex 的 UI
   元数据（如置顶、草稿与附件引用），不再另存一套对话配置真源。
8. **clean break，不自动迁移旧转录。** 旧 `.claude` 转录、旧映射与旧 `conversations.json`
   记录不会被迁移或展示，也不会被主动删除；需要保留的用户自行备份。回退旧版本使用旧 fpk
   或旧 git 提交。
9. **分阶段实施，不做长期双轨。** 按 Phase 0–4 推进：Phase 0 契约、术语、功能等价矩阵与
   Codex 原生类型模型；Phase 1 新运行时与投影缓存（不切默认）；Phase 2 前后端会话链路切换
   （最高风险，旧实现文件暂留作回退）；Phase 3 历史/列表/搜索/用量/导出/分叉切到 Codex 真源
   并删除导入/映射/墓碑；Phase 4 删除旧模块与兼容资产、更新文档与打包并验证 0.2.0 fpk。
   切换失败时回退到上一个可用 fpk / git 提交，不设置长期双运行时开关。

## Considered Options

- **长期保留 `codex-shim`，只逐步补 Codex 原生事件**：改动最小，但兼容层、claude 转录与映射
  会一直存在，外部 Thread 与逐对话状态永远需要二次同步。
- **新旧运行时长期双轨并按开关切换**：能降低单次切换风险，但会让协议、历史、身份与测试
  组合爆炸；本决定只在 Phase 2–4 之间暂留旧实现文件用于回退。
- **自动迁移旧 claude 转录到投影缓存**：会引入一次性转换器、无法还原的字段与迁移状态机，
  而旧转录本身并非 Codex 真源；选择 clean break，旧文件留在磁盘。
- **删除全部继承自 ccweb 的外壳能力**：能彻底变成 Codex 原生界面，但右侧栏、MCP 服务、
  调度、BOT 与飞牛集成没有 Codex 等价物，删除会回退产品能力，不采用。

## Consequences

- 旧 `.claude` 转录、旧映射与基于它们的分叉/历史记录在 0.2.0 起不再可见；旧文件仍在磁盘。
- 外部 Thread 不再有「一次性快照」边界：Codex 侧的改名、归档、删除与新增轮次会直接反映，
  本地不再是独立副本；在 CodexUI 中删除 Thread 会删除 Codex 侧 Thread，确认文案必须保持明确。
- 会话运行时、网关、前端传输层、调度、BOT 与大量测试需要迁移；Phase 2 是风险最高的一次
  切换，必须靠功能等价矩阵与真实 Codex E2E 验收，并保留上一个可用 fpk 作为回退。
- `docs/architecture.md`、根 `AGENTS.md` 中关于 claude 子进程、转录与映射的约定需要随阶段
  更新；本文档不直接修改运行路径，实施从 Phase 0 的类型模型与矩阵开始。
- 新版本以 0.2.0 为目标；原 ADR 0008 的导入、映射与墓碑规则全部失效。
