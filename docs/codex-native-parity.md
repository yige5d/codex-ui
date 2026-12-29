# Codex 原生会话功能等价矩阵

> 状态：Phase 0 契约文档，随 Phase 1–4 实施更新。
> 基线：CodexUI 0.1.x（`codexshim` + Claude stream-json 外壳）。
> 目标：Codex `app-server` 原生 Thread / Turn / Item 协议（以本机托管的 Codex 0.180.0 生成 schema 为准）。
> 关联决策见 [ADR 0010](adr/0010-codex-native-session-runtime.md)，术语见 [GLOSSARY.md](../GLOSSARY.md)。

## 1. 判定规则

- **Thread 是唯一真源**：标题、归档、删除、分叉、回合、条目、用量、目标、设置都以 Codex 返回为准。`$CODEXUI_DATA_DIR/threads/<thread-id>.jsonl` 只是可删除、可重建的投影缓存，不能反过来覆盖 Codex。
- **不保留 Claude 兼容语义**：矩阵里的「当前实现」只说明产品原来提供了什么；「目标实现」是 Codex 原生等价物，不是把 `codexshim` 的外壳换个名字。
- **外部 Thread 统一可见**：其他 Codex 客户端在同一个 `CODEX_HOME` 里创建的顶层 Thread 直接出现在授权工作区列表中，不需要导入、映射或墓碑。
- **逐 Thread 设置以 Codex 为准**：模型、提供商、推理强度、审批策略、沙箱策略从 Thread 启动/恢复响应与 `thread/read` 读取；应用侧只保存 Codex 没有的界面偏好（置顶、工作树关联、入口来源等），键为 thread id。
- **清理式切换（clean break）**：旧 `.claude/projects` 转录不迁移、不删除，但 0.2.0 不再展示、搜索、统计或导出它们。旧 `/clear` 的“原地换会话 id + `superseded_by` 墓碑”随 Claude 会话身份一起删除；清空上下文使用 Codex compaction 或新建 Thread。
- **验证统一口径**：每行「验收」描述 Phase 1–4 完成后的可观察结果，测试优先落在纯函数、协议解码和关键状态机上。

## 2. 会话身份与生命周期

| 能力 | 当前实现（0.1.x） | 目标实现（Codex 原生） | 验收 |
|---|---|---|---|
| 新建对话 | 前端草稿态，首条消息才 `POST /api/session`；后端生成 UUID，`StartFresh` 传给假 CLI | 前端仍保持草稿态；首条消息时调用 `thread/start`（`cwd`、模型、提供商、权限、沙箱），随后 `turn/start`；对话 id 即返回的 `thread.id` | 新建后 id 稳定；刷新后仍能恢复；空对话不提前在 Codex 落盘，除非用户已发消息 |
| 打开既有对话 | `openConversation` 只回放 `.claude` 转录，不发 `POST /api/session` | 只读 `thread/read` + 投影缓存/`thread/items/list`；不启动 turn、不写 Codex | 点历史对话不产生新回合；侧栏活跃状态不被刷新改变 |
| 继续对话 / 恢复 | `POST /api/session` with `ResumeWithModel`，UUID `--resume`，shim 查 `codexui/threads/<id>.json` 找 thread id | 直接 `thread/resume`（必要时带当前模型/权限覆盖）；thread id 就是对话 id，无查找表 | 重启面板后继续同一 Thread，Codex 侧回合连续，不存在第二份映射文件 |
| 会话列表 | `history` 扫 `.claude/projects` + `conversations.json`；外部 Thread 需一次性导入 | 按授权工作区调用 `thread/list`（分页、`archived`、排除 `ephemeral` 与子代理 `parentThreadId != nil`），合并应用侧界面元数据 | 列表按工作区授权过滤；外部 Thread 直接出现；不存在导入状态与墓碑 |
| 外部 Thread | ADR 0008 一次性导入、去重、缺失检测（`thread_missing`） | 与 CodexUI 创建的 Thread 完全同权；外部改名/归档/删除直接反映 | 另一个客户端创建、改名、归档、删除后，CodexUI 刷新即一致，不需要“导入”按钮 |
| 重命名 / 自动标题 | 前端 PATCH + shim `thread/name/set`；应用侧自动生成标题写回 `conversations.json` | 用户改名调用 `thread/name/set`；自动标题仍按现有策略生成后写回 Codex；订阅 `thread/name/updated` 同步其他设备 | 改名跨设备同步；自动标题不覆盖用户手动标题 |
| 归档 / 取消归档 | `PATCH /api/conversations` + `thread/archive|unarchive` + 本地 `archived` | 直接调用 `thread/archive` / `thread/unarchive`，订阅 `thread/archived` / `thread/unarchived`；列表按 `archived` 参数查询 | 归档后侧栏隐藏、历史页可找回；其他客户端操作同样生效 |
| 删除对话 | 关闭进程、删 `.claude` 转录、写 `conversations.json` 墓碑、调 `thread/delete` | 显式确认后：关闭本地运行时，调用 `thread/delete`，删除投影缓存和应用侧元数据；无墓碑 | 删除后 Codex、列表、历史页、搜索、用量、导出都找不到；Codex 侧失败时必须明确报错，不假装删成功 |
| 置顶 / 列表分组 | `conversations.json` 的 UI 元数据 | 保留为应用侧元数据（键 thread id）；不伪造 Codex RPC | 置顶不因重开/刷新丢失；Codex 侧无对应字段也不影响 |
| 切换工作树 / cwd | 会话记录里保存 worktree 路径，`Session.CurrentCwd()` 处理 `Enter/ExitWorktree` | Thread 自身 `cwd` 为准；工作树关联作为界面元数据记录（键 thread id）。回合中 cwd 变化以 Thread/Item 返回为准 | 打开工作树内对话时右侧栏、终端、Git 用同一 cwd；不允许用启动时旧路径覆盖 |
| 逐对话模型 / 提供商 / 推理强度 | `conversations.json` + 每会话进程启动参数 / shim 映射 | `thread/start`、`thread/resume`、`turn/start` 的 `model`、`modelProvider`、`effort` 等原生字段；从响应与 `thread/read` 回读生效值 | 重开旧对话保持其原设置，不回落全局默认；界面显示值等于实际请求值 |
| 逐对话权限档位 | 前端 `permissionModes` → 后端 `sandboxFor` → shim 环境/参数；`conversations.json` 保存 | `approvalPolicy`、`approvalsReviewer`、`sandbox` / `sandboxPolicy` 直接传给 `thread/start|resume` 与 `turn/start`；档位仍由产品层做映射 | 权限档位跨设备一致；切档只影响本对话；不再依赖 Claude 权限模式字符串 |
| `/clear` 换会话 id | Claude 自己换 id，manager/hub/store 四处改名，旧 id 写 `superseded_by` | **不保留**：Codex 没有等价“原地换 id”语义；需要新上下文时用 compaction 或新建 Thread；不提供 `superseded_by` 墓碑 | 旧 `/clear` 换 id 与 `/clear` 历史页过滤代码全部删除；不存在残留旧 id 路由 |

## 3. 回合、消息与输入

| 能力 | 当前实现（0.1.x） | 目标实现（Codex 原生） | 验收 |
|---|---|---|---|
| 发送消息 | `prompt` 控制帧 → shim `turn/start` → 映射成 claude `user`/`result` 事件 | 前端/网关直接 `turn/start`，`input` 为 `UserInput[]`；以 `turn/started`、`item/started`、`item/completed`、`turn/completed` 驱动界面 | 发送后立即出现用户消息；回合结束状态与 Codex `turn.status` 一致 |
| 流式正文 | `stream_event` 增量 + `assistant` 快照，前端替换而非追加 | `item/agentMessage/delta` 增量；`item/completed` 的 `agentMessage.text` 为权威快照 | 增量渲染最终与 completed 文本完全一致；无重复追加 |
| 思考摘要 | claude `thinking` 块 / `thinking_delta` → 前端 thinking 条目 | `item/reasoning/summaryTextDelta`、`summaryPartAdded`、`textDelta`；completed `reasoning` 的 `summary` / `content` | 折叠面板显示摘要；刷新后从投影/`thread/items/list` 恢复正常 |
| 插话 / steer | `priority=now` 走进程写入或 `turn/steer`，失败按发送处理 | `turn/steer`（`expectedTurnId` 必填）；不匹配当前回合时按产品规则明确报错/回落新回合，不静默丢消息 | 插话进入当前回合；无活跃回合时不误调 steer；跨设备能看到消息 |
| 中断回合 | `interrupt` 控制帧 → CLI 中断，`result` 为中断 | `turn/interrupt`（threadId + turnId）；等待 `turn/completed` 的 `interrupted`，并撤回/取消挂起审批 | 界面立即转为非运行态但不丢已到事件；审批卡关闭；不自动发送待发送队列 |
| 待发送队列 | 前端队列，只在“正常结束的 result”后自动发送 | 保持前端队列规则；触发条件改为 `turn.completed.status == completed` | 中断/失败不自动发下一条；切换会话不清空其他对话队列 |
| 回合状态 / 运行中 | shim 发 `system/status` + claude `result`；后端推断 busy | 由 `turn/started` / `turn/completed` + `thread/status/changed` 驱动；后台子代理用线程/活动计数补充 | 跨设备开始与结束都能看到；不会出现“永远进行中” |
| 取消审批 / 关闭会话 | shim 撤回或拒绝挂起审批 | 运行时对挂起 server request 回 `cancel`/`decline`；订阅 `serverRequestResolved` 清理；连接断开后重连能重新同步 | 关闭会话或中断后无孤儿审批卡；重连设备收到 resolved |
| 模型 / 推理强度单轮覆盖 | prompt 参数 + shim 启动参数 | `turn/start` 的 `model`、`effort`（以及 `thread` 级配置）；不再重启进程才能换模型 | 下一回合生效；旧回合不受影响；界面显示与请求值一致 |
| `/compact` | shim 本地识别 `/compact` → `thread/compact/start` | 前端/运行时直接调用 `thread/compact/start`；处理 `contextCompaction` item 与 `thread/compacted` 通知 | 压缩期间不误报“无响应”；完成后历史有压缩边界 |
| `/context` | shim 用 `thread/tokenUsage` 合成文本结果 | 直接读取 `thread/tokenUsage` / `thread/tokenUsage/updated` 与 `modelContextWindow`，由产品层格式化 | 显示与 Codex 计量一致；缺字段时明确显示未知而非 0 |
| `/usage` | shim 调账户用量并合成结果 | 保留现有产品层用量入口；会话内用量来自 `thread/tokenUsage/updated`，账户额度来自 Codex 账户接口 | 会话用量实时变化；账户额度请求失败有降级提示 |
| `/goal` | shim 本地识别 → `thread/goal/get|set|clear` | 直接调用同一组 RPC；订阅 `thread/goal/updated|cleared`；保留 `GoalRow` 渲染 | 设置目标后立即启动回合；clear/查询不挂起“进行中”；刷新后从 `thread/goal/get` 恢复 |
| 文本 / 图片 / 音频输入 | 附件经 `attachstore` 转路径或 claude image block 发给 CLI | 映射到 `UserInput`：`text`、`image`（`url`/`fileId`）、`localImage`、`audio`、`localAudio`；文件附件按路径提示词/mention 组织 | 图片预览与发送一致；刷新草稿附件仍可从服务端取回；不把图片字节塞进投影 JSONL |
| `@` 文件引用 / skill | 前端插入路径文本；技能列表来自技能目录/CLI | 使用 `UserInput` 的 `mention` / `skill`（`name`+`path`）；不支持时退回等价文本，不依赖 Claude `@` 扩展语义 | 选择文件/技能后 Codex 收到对应输入；路径仍受工作区围栏约束 |
| `/` 命令面板 | 内置 `compact`/`context`/`usage`/`goal`；技能列表从 CLI 回包读 | 四项内置命令保留并直接走上述原生 RPC；技能列表从 Codex `skills/list` 与 `.codex/skills` 读取 | 面板不再出现 `/clear` 等 Claude 本地命令；命令执行结果有明确收尾 |

## 4. Item 渲染映射

| Codex Item / 通知 | 当前 shim 映射 | 目标前端/投影语义 | 验收 |
|---|---|---|---|
| `userMessage` | 映射为 claude `user` 消息 | 用户气泡；`content []UserInput` 渲染文本、图片、mention/skill；保留 `clientId` | 刷新后用户消息不重复、不丢图片 |
| `agentMessage` | 映射为 assistant 文本块；`phase` 用于最终答复区分 | 正文流 + `phase`（`commentary` / `partial_answer` / `final_answer`）；`fileEnvironment`、`memoryCitation` 等未知字段原样保留在投影 | 最终答复分隔线只在 `final_answer` 出现；旧数据缺 `phase` 时仍按兼容规则渲染 |
| `reasoning` | 映射为 thinking 块 | 思考/摘要折叠块；`summary[]` 与 `content[]` 分开保存，delta 只作用于流式期间 | 刷新后内容与最终快照一致 |
| `hookPrompt` | 目前无独立映射 | 作为系统/上下文提示处理（插件 hook 注入的 prompt 片段），不冒充用户消息 | 不因 hook 提示改变消息角色与计数 |
| `functionCallOutput` | 目前无独立映射 | 通用函数输出条目；有对应工具卡片时并入其输出，否则作为系统/工具结果折叠显示 | 不丢失输出；`output` 为字符串或内容块数组都能渲染 |
| `plan` | `onItemCompleted` 映射为计划条目；`plan/delta` 通知需保留 | 计划卡片；以 completed `plan.text` 为准，delta 仅流式预览 | 刷新后计划不重复、不回退为半个文本 |
| `commandExecution` | Bash 工具卡片；`outputDelta` 流式；completed 带 exitCode | 命令卡片 + 可流式输出；字段含 `command`、`cwd`、`status`、`exitCode`、`durationMs`、`processId`、`source`、`aggregatedOutput` | 命令输出、退出码、耗时正确；后台进程可关联到后台终端列表 |
| `fileChange` | Write/Edit 卡片；`patchUpdated` 更新 diff | 文件变更卡片；`changes[]` 的 `path`、`kind`（`add`/`delete`/`update`，含 `move_path`）、`diff` 直接渲染；`turn/diff/updated` 作为轮末汇总 | 增删改/重命名图标正确；轮末改动卡与 Codex diff 一致 |
| `mcpToolCall` | `mcp__<server>__<tool>` 工具卡片；`mcpToolCall/progress` | MCP 工具卡片；`arguments`、`result`、`error`、`status`、`durationMs` 结构化展示；进度消息流式追加 | 工具名含 server/tool；失败显示 `error.message`；结果内容块保真 |
| `dynamicToolCall` | 通用工具结果 | 动态工具卡片；`namespace`/`tool`/`arguments`/`status`/`success`/`contentItems` | 未知动态工具不白屏 |
| `collabAgentToolCall` | 目前靠 Claude `Task` 工具/子代理旁路转录 | 子代理协作卡片；`tool`、`senderThreadId`、`receiverThreadIds[]`、`agentsStates`、`status` 驱动子代理列表与跳转 | 生成/等待/关闭子代理状态准确；可点进子代理 Thread |
| `subAgentActivity` | 无独立映射 | 子代理活动行（`started`/`interacted`/`interrupted`/`completed`，`agentThreadId`、`agentPath`）；关联子代理 Thread | 子代理启动、完成、中断跨设备同步 |
| `webSearch` | WebSearch 卡片 | 搜索卡片；`query`、`action`、`results` 结构化展示，保留原始 results（opaque JSON） | 搜索查询可见；结果刷新后仍在 |
| `imageView` | 无独立映射 | 图片查看工具卡片/缩略图，路径走既有工作区文件预览授权 | 不绕过路径围栏 |
| `imageGeneration` | 映射为图片工具结果 | 生成图片卡片；支持 `savedPath` / `fileId` / inline `result`、`revisedPrompt`、`failure`；交付卡仍只认模型 `present_files`，不按扩展名猜 | 生成失败显示明确错误；交付卡规则不变 |
| `sleep` | 无独立映射 | 忽略视觉噪声或显示轻量系统占位，不产生“卡住”提示 | 回合状态仍正确 |
| `enteredReviewMode` / `exitedReviewMode` | 无独立映射 | 评审模式边界提示；与产品评审页/时间线关联，不当作普通 assistant 消息 | 进入/退出标记在回放中保留 |
| `contextCompaction` | 映射为压缩边界 | 压缩边界系统条目；与 `thread/compacted` 幂等去重 | 刷新后边界不重复 |
| 未知新 Item 类型 | shim 多数忽略 | 投影保留原始 JSON（带 `type`/`id`/时间戳），前端以可折叠“未知条目”兜底，不崩溃、不丢旧条目 | 新 Codex 版本新增类型时页面可正常渲染其余内容且原始数据可导出 |

## 5. 审批与用户交互

| 场景 | 当前实现（0.1.x） | 目标实现（Codex 原生） | 验收 |
|---|---|---|---|
| 命令审批 | shim 处理 `item/commandExecution/requestApproval`，折成 claude `can_use_tool`，回包映射 decision | 运行时直接挂接 server request：展示 `command`、`cwd`、`reason`、`kind`、`availableDecisions`、网络上下文；响应严格使用 `CommandExecutionApprovalDecision`（含 `acceptWithExecpolicyAmendment`、`applyNetworkPolicyAmendment`） | 四种基本决策 + 两种结构化决策正确编码；只展示服务端 `availableDecisions` 允许的按钮 |
| 文件变更审批 | shim 处理 `item/fileChange/requestApproval` | 直接展示 `reason`/`grantRoot`；响应 `accept`/`acceptForSession`/`decline`/`cancel` | 按会话批准后同文件不再重复弹；取消会中断回合 |
| 权限申请 | shim 处理 `item/permissions/requestApproval`，`scope` 等 | 直接展示 `permissions` 与 `cwd`/`reason`；响应 `permissions`、`scope`（`turn`/`session`）、`strictAutoReview` | 只回传用户确认的权限范围；不把空 profile 当全部允许 |
| 提问 / 选择题 | shim 处理 `item/tool/requestUserInput` → `can_use_tool` / AskUserQuestion | 直接渲染 `questions[]`（`header`、`question`、`options[]`、`isOther`、`isSecret`）；响应 `answers{questionId:{answers[]}}` | 多问题、多选、自由输入、秘密输入都不回显；`isBlocking=false` 不阻塞其他更新且能自动收尾 |
| MCP 工具审批 elicitation | shim 解析 `mcpServer/elicitation/request` 的 `_meta.codex_approval_kind=mcp_tool_call` | 直接识别 `_meta`，展示工具名/描述/参数；响应 `action`（`accept`/`decline`/`cancel`） | 非审批 elicitation 不误走工具审批卡 |
| MCP 表单 elicitation（`form`） | shim 解析 `requestedSchema` → 问题表单 | 原生解析 `requestedSchema`（对象属性/required/枚举/数字/布尔）→ 表单 → `content` 对象 | 必填校验；取消回 `cancel`；字符串/数字/布尔类型正确 |
| MCP `openai/form` / `openaiForm` | shim 按 JSON schema 渲染或回退原始 JSON | 保留同能力：结构化表单优先，无法解析时用原始 JSON 编辑；响应 `content` | 表单字段提交值与 schema 匹配 |
| MCP `url` 模式 | shim 只允许 http(s) 链接并审批 | 继续只允许 http(s)，展示链接；接受/拒绝走 `action`，不回传不可信 HTML | 非 http(s) 自动拒绝并提示 |
| 不支持的 elicitation 模式 | shim 明确 decline | 同规则：明确拒绝并通知用户，不挂起 | 服务端收到 `decline`，界面有原因 |
| 旧版 `execCommandApproval` / `applyPatchApproval` | shim 兼容处理 | 运行时继续兼容 Codex 旧方法，响应使用 `ReviewDecision`（含 `approved_execpolicy_amendment`、`network_policy_amendment`、`denied.rejection`） | 兼容编解码测试覆盖全部 `ReviewDecision` 变体 |
| 多人/多设备审批 | 会话级挂起表，广播 `permission.resolved` | 运行时按 thread/turn/item/approvalId 建挂起表；决策后广播 resolved 给同 Thread 所有连接，后到设备看到已解决卡片 | 两台设备同时看到审批；任一台处理后另一台撤卡且不能重复提交 |
| 审批超时 / 回合结束 | 中断/结束时撤回或拒绝 | 订阅 `turn/completed`、`serverRequestResolved` 清理挂起；关闭连接时对挂起请求回 `cancel`，重连后从投影/实时同步恢复 | 无“幽灵审批”；后到设备不会看到已失效按钮 |

## 6. 历史、搜索、用量、导出与子代理

| 能力 | 当前实现（0.1.x） | 目标实现（Codex 原生） | 验收 |
|---|---|---|---|
| 历史回放 | `history` 读 `.claude/projects/**/*.jsonl`，过滤 sidechain/meta/压缩提示并保留原始时间戳 | 读 `$CODEXUI_DATA_DIR/threads/<thread-id>.jsonl` 投影；缓存缺失/损坏时从 `thread/items/list` + `thread/turns/list` 重建。投影只做事件归一化，不掺 Claude 字段 | 删掉投影文件后打开对话能自动重建；时间戳与 Codex 一致；旧 `.claude` 文件不参与 |
| 历史分页 / 刻度条 | 按 claude 轮边界切窗口，`turnOutline` 给全量轮清单 | 投影按 `turnId` 分组；窗口切点只落在 Turn 边界；`turnOutline` 从投影或 `thread/turns/list` 生成 | 长对话首屏不加载全量；向上翻页不丢/不重；刻度条与 Turn 数一致 |
| 会话内搜索 / 全局搜索 | 扫 claude 转录/标题缓存 | 扫投影缓存 + `thread/list` 的 `searchTerm`（标题预筛）；所有命中仍按工作区授权过滤 | 搜索结果可跳转到 Thread 与具体条目；无权限工作区不出现 |
| 用量看板 | `usagestat` 扫 `.claude` 转录累计 token | 实时值来自 `thread/tokenUsage/updated`；历史从投影里的 `turn.completed`/usage 记录汇总；字段直接使用 `TokenUsageBreakdown`（区分 `cachedInputTokens`、`cacheWriteInputTokens`、`reasoningOutputTokens`） | 新对话用量实时增加；重启后历史汇总不丢；旧 `.claude` 用量不混入 0.2.0 |
| `/context` 与会话用量环 | shim 用 `thread/tokenUsage` 合成一条 system 结果 | 直接读 `ThreadTokenUsage.last`/`total` 与 `modelContextWindow`，前端订阅更新 | 上下文占用与 Codex 返回一致；`modelContextWindow` 为空时不画假百分比 |
| 导出对话 | 打包 claude 原始转录 + 子代理旁路文件 | 导出服务从 Thread 元数据 + 投影/`thread/items/list` 生成导出包；包含主 Thread、子代理 Thread（如有）、附件引用；投影媒体仍用内容寻址文件 | 导出包可独立阅读；不引用 `.claude` 路径；外部 Thread 也能导出 |
| 子代理 / 后台代理 | Claude `Task` 工具 + `subagents/*.jsonl` + `task_started`/`task_notification` 帧 | Codex 子代理 Thread（`parentThreadId`、`thread/list` 按父/祖先过滤） + `collabAgentToolCall` + `subAgentActivity`；子代理详情用 `thread/items/list`，不混入主侧栏 | 主对话显示子代理卡片与计数；点开子代理看到其回合；主侧栏不重复列子代理 Thread |
| 子代理回放 | 从 `subagents/*.jsonl` 读旁路转录 | 从子代理 Thread 的导出/投影读取；主 Thread 投影保留 `collabAgentToolCall`/`subAgentActivity` 作为关联索引 | 刷新后子代理状态不变成“全部已停止”；已完成子代理仍可回看 |
| 后台终端 / 长命令 | Claude `Bash(run_in_background)` + `task_*` 任务帧，前端任务条 | `thread/backgroundTerminals/list|terminate|clean` + `commandExecution.processId` + `item/commandExecution/terminalInteraction`；任务条数据源改为这些原生状态 | 后台终端启动/停止/清理与 Codex 一致；关闭会话不遗留孤儿进程提示 |
| 轮末改动卡 | `turn_capture.go` 改前捕获 + 工具 `tool_use_result`；git 不可见路径兜底 | 保留“轮初↔轮末内容源”机制与改前捕获；结构化来源优先用 `fileChange`/`turn/diff/updated`；`turn_capture` 继续兜底 git 不可见路径 | 改动卡 `+N −N` 与新建标记正确；点开右侧栏“本轮改动”显示真实 diff |
| 轮末交付卡 | 只认模型声明的 `present_files` | 规则不变；Codex 图片生成/文件工具产出的产物若由模型声明 `present_files` 才进交付卡，不按扩展名猜 | 不把普通代码/预览文件误列为交付 |
| 时间线 / 任务树 | `timeline` 内部存储 + 工具/任务事件 | 保留时间线存储与产品逻辑；事件写入改由 Codex Item/审批/子代理事件驱动，主键使用 thread id | 时间线节点与对话内容对应；重启后不重复 |
| 孤儿清理 | 清理 `.claude` 中无元数据的孤儿转录 | 改为清理不属于任何 Codex Thread 的过期投影缓存（明确提示、可重建）；不再扫 `.claude` | 清理只影响缓存；误删后能重建 |
| 旧转录兼容 | `history` 直接展示旧 `.claude` 转录 | **不迁移、不展示、不删除**；设置页可说明旧目录仍在磁盘但 0.2.0 不再读取 | 0.2.0 界面无旧对话；旧文件未被改动 |

## 7. 产品外壳与周边域

| 域 | 影响 | 目标与验收 |
|---|---|---|
| 右侧栏（文件 / Office / 浏览器 / Git / 终端） | 基本不变 | 继续走现有授权与路径围栏；终端会话归属改用 thread id；打开/关闭标签只隐藏不卸载；Git 规则（无裸 `--force`、PR 写操作确认）不变 |
| 内置浏览器 + 网页搜索/抓取 | 基本不变 | 工具卡片入口与审批仍由当前会话驱动；网页工具结果作为 Codex 工具/MCP 结果展示，不回到 Claude 协议 |
| MCP 管理 | 旧配置一次性导入将删除 | 真源继续是 `config.toml` / 项目 `.codex/config.toml`；列表掩码/保存恢复掩码规则不变；项目级配置通过 Thread 配置覆盖注入，不自动信任工作区；旧 `.claude.json`/`.mcp.json` 不再导入 |
| 技能管理 | 目录与前端不变 | 静态/工作区技能目录继续 `.codex/skills`；列表来源改为 Codex `skills/list` 与插件技能；`/` 面板不再依赖假 CLI 回包 |
| 插件市场 | ADR 0009 已原生 | 继续使用 Codex 原生 `plugin/*` / `marketplace/*`；会话运行时切换不改变插件已安装状态；配置更新后按现有方式刷新 |
| 模型 / 提供商设置 | shim 曾把设置翻译成 Codex 配置环境 | 运行时直接构造 `modelProviders` / Thread 配置覆盖；仍只支持已验证的兼容端点，不恢复协议选择器；设置页与模型探测保留 |
| 自动化任务（schedule） | 通过 manager 投递 prompt，靠 `/clear` 迁 id | 投递改为对 thread id 调 `thread/resume` + `turn/start`（或新建 Thread 后启动）；`schedules.json` 并发写与文件指纹监听保留；不再有 `/clear` 迁移路径 |
| IM 机器人（飞书/钉钉/QQ/Telegram/微信） | 经 gateway/session 发消息、审批、回传媒体 | 机器人协议与凭据隔离逻辑不变；会话层 API 改为 Thread Runtime 的 prompt/interject/approval；群聊审批禁按钮、入站媒体取字节在读循环外等规则全部保留 |
| 代码评审页 / forge | 不变 | PR/MR 快照、`head_sha` 复核、不自动重试、托管工作树规则不变；评审结果仍可作为对话内容/条目展示 |
| 附件与草稿 | `attachstore` 与前端草稿键不变 | 清单在浏览器、字节在服务端；`draftKeyFor` 三处搬迁规则保留；发送时 `UserInput` 引用内容寻址文件，不内联大文件 |
| 调试模式 / 鉴权 / 两条监听通道 | 不变 | 入口、`channelOf(r)`、TCP 登录、unix 免密、调试通道三条约束全部不动；新增或改写的路由仍挂 `s.authed`，WS 校验 token |
| 运行时页 / 自定义运行时 | 不变 | 内置托管项与 `runtime_register` 审批规则不变；Codex 二进制仍只能来自托管版本目录 |
| 配置与数据目录 | `CODEXUI_CLAUDE_HOME` 及 `.claude` 相关路径删除 | 新投影缓存固定在 `$CODEXUI_DATA_DIR/threads/`；删除 `CODEXUI_CLAUDE_HOME`、`/api/claude/*`、`claude.update`、`ClaudeClient`、`agent/protocol`、`codexshim`；不删除旧 `.claude` 磁盘文件 |

## 8. 阶段验收清单

- **Phase 0**：ADR 0010、GLOSSARY、本矩阵；`internal/codex` 类型化 Thread/Turn/Item/审批/通知模型与单测；不改变运行路径。
- **Phase 1**：新 Thread Runtime 直接连接共享 app-server；投影缓存可建/可删/可重建；审批与事件序列化单元测试覆盖本矩阵第 4、5 节。
- **Phase 2**：前端与网关切到新事件封装；RFC：流式替换而非追加、seq/replay、审批跨设备同步、断线重连、草稿/发送/插话/中断、右侧栏联调。旧 `codexshim` 停止被生产路径使用。
- **Phase 3**：列表、历史、搜索、用量、导出、分叉、子代理、后台终端全部切 Codex 真源；删除外部 Thread 导入/映射/墓碑与旧转录读取；验证旧 `.claude` 目录不被读取或删除。
- **Phase 4**：删除 `codexshim`、`ClaudeClient`、`agent/protocol`、Claude 路由/事件、`CODEXUI_CLAUDE_HOME` 等兼容资产；更新 README/AGENTS/architecture/pitfalls；`make vet`、`make test`、`npx tsc --noEmit` 通过；构建并手工验收 0.2.0 fpk。
