# 导入外部 Codex Thread

2026-12-28。状态：已实施。

侧栏列表目前只来自 shim 写的 claude 格式转录（`$CODEXUI_CLAUDE_HOME/.claude/projects/`），
Codex 原生 rollout / state db 从未被读取，因此外部 Codex CLI / 其他客户端在同一个
`CODEX_HOME` 中创建的 Thread 不会出现在侧栏、打开会 404、续聊会走新建 Thread。本决定引入
「外部 Thread」的自动导入：识别符合条件的外部 Thread，把它一次性物化为本地对话，之后按普通
对话的路径回放、续聊、改名、归档与删除。

## Decision

- **导入范围**：同一个 `$CODEXUI_CODEX_HOME` 下，非 CodexUI 管理、顶层（`parentThreadId`
  为空）、非 `ephemeral`、至少有 1 条用户消息、来源为交互式（CLI / VSCode / 其他
  app-server 客户端，排除 `exec` 与子代理）的 Thread；`cwd` 必须通过现有授权目录判定
  （`workspace.Allows`）。未授权目录的 Thread 暂不导入，授权后下一次扫描再纳入。
- **对话身份与去重**：导入对话的 id 直接使用 Codex thread id（UUIDv7，满足转录文件名与
  `validSessionID` 约束），映射文件名、转录文件名、`conversations.json` key 与前端 active id
  全部同值。去重时跳过任何已被映射文件占用（文件名或 `thread_id` 值任一命中，覆盖
  CodexUI 自己创建的会话）、已有 `conversations.json` 记录（含 `Deleted` 墓碑与
  `SupersededBy`）、或已有同名转录的 Thread。删除留下的墓碑永久阻止同一 Thread 被再次导入。
- **导入即物化**：首次导入时一次性把完整历史转换为 claude 格式 `.jsonl`，写入
  `codexui/threads/<id>.json` 映射与 `conversations.json` 记录；转录、映射、记录全部成功后
  才对侧栏可见。单个 Thread 导入原子化：失败不留半成品，下次扫描重试；单个坏 Thread 只记
  日志跳过，不阻塞其他 Thread；一次扫描只在新导入成功时广播一次 `conversations.changed`。
- **历史来源与保真度**：历史转换只走 Codex app-server 协议分页 API
  （`thread/turns/list` + `thread/items/list`），不解析 rollout 文件来还原历史。能映射的
  Item 尽量完整保留（用户/助手消息、推理、plan、命令执行、文件改动、MCP/动态工具调用、
  Web 搜索、图片引用等）；未知 Item 类型折成可读占位而非丢弃；每行写 `codex_turn_id` 支持
  按回复分叉；用量统计仅在可还原时写入，不造假。`CreatedAt` 取最早事件时间，
  `LastMessageAt` 只取真实用户消息，排序继续走 `conversationTime`。
- **所有权：一次性快照，不持续镜像**：导入时读取一次初始状态；之后本地是权威，本地改名 /
  归档 / 取消归档 / 删除继续尽力写回 Codex（`thread/name/set`、
  `thread/archive|unarchive`、`thread/delete`）。外部 CLI 对已导入 Thread 的后续改名、
  归档、删除与新增轮次都不自动回灌（现有活跃会话收到 `thread/name/updated` 的行为保留）。
- **标题与重命名**：Codex `name` 非空时写入本地 `Title=name` 且 `TitleSource=user`
  （pinned，自动标题不可覆盖）；`name` 为空时标题留空，沿用现有首条用户消息回退，不自动
  调用模型生成标题。本地重命名继续走 `PATCH /api/conversations` 与 `thread/name/set`。
- **归档**：外部已归档的 Thread 仍然导入，并映射为本地 `Archived=true`，默认侧栏隐藏、
  归档视图/历史页可见、取消归档前禁止点开；本地取消归档继续同步 `thread/unarchive`。
- **会话设置**：优先固化原 Thread 的设置而不是回落全局默认：`model` / `modelProvider` /
  `reasoningEffort` 从协议 `Thread` 读取；`approval_policy` / `sandbox_policy` 通过
  `Thread.path` 指向的 rollout 文件做**元数据 best-effort 读取**（`session_meta` 与最后
  一条 `turn_context`，仅此一处窄例外，不用于还原历史），折成
  `codex:<approval>:<sandbox>`；读不到或不认识则回落 CodexUI 默认权限档；不读 state SQLite。
  `Mode` 默认 `standard`。若原 Thread 使用 Codex 原生配置（如 `openai` / ChatGPT 账号）而
  CodexUI 没有对应提供商，不强行注入 CodexUI 全局第三方提供商覆盖，保持「沿用 Codex 原生
  配置」，等用户显式修改后才切换。
- **删除**：在应用内删除导入的对话与普通有映射的对话一致：`thread/delete` 删 Codex 侧
  Thread / rollout，删除本地转录与会话目录，写墓碑；删除确认文案更新为明确说明「会同时删除
  Codex 侧 Thread / 历史」。外部删除已导入 Thread 时，本地快照保留、不自动删除；扫描发现
  已映射 Thread 缺失时标记为「Codex 侧已不存在」（历史仍可查看/续期/删除，禁止续聊）；
  `thread/resume` 失败时绝不静默退回 `thread/start` 新建空 Thread 并覆盖映射，而是明确报错，
  只有用户显式新建/分叉才创建新 Thread。
- **触发时机**：启动后首个列表请求触发一次扫描；之后仅在有前端在线且距上次扫描超过约 30 秒、
  或页面重新可见 / WS 重连时后台再扫；不阻塞本次列表返回，不设独立常驻定时轮询；发现新 Thread
  才广播 `conversations.changed`。
- **界面与边界默认值**：不加常驻「来源」徽标，不弹导入 toast，导入后的对话与普通对话完全
  一致；`forkedFromId` 能对应到已有映射/已导入对话时写入 `ForkedFrom`，否则留空；导入物化
  的本地转录沿用现有保留期与续期机制（不设特例），若日后被清理按现有「丢失转录记录」处理，
  不自动重新导入。

## Considered Options

- **持续镜像（每次扫描回灌外部改名 / 归档 / 删除 / 新轮次）**：会让后台扫描覆盖用户刚在界面
  上做的操作，并需要合并外部追加轮次与本地转录，冲突规则复杂；首版选择一次性快照，把双端
  交替续聊的一致性作为已知限制。
- **导入时生成新 UUID**：需要额外维护 thread id → 对话 id 反向索引与去重映射；直接沿用 thread
  id 让去重、墓碑、映射文件都与同一 id 对齐。
- **懒加载 / 直接读 Codex RPC 回放**：需要改回放层并绕开现有侧栏摘要、搜索、分叉、续聊与轮末
  统计路径；一次性物化让导入对话复用全部现有机制。
- **直接解析 rollout 文件还原历史**：`Thread.path` 标注 unstable、格式随版本变化；只在读取
  协议缺失的 approval / sandbox 元数据时做 best-effort 窄读取。
- **导入时读取 state SQLite**：属于 Codex 内部存储，版本间更易变；不采用。

## Validation

- 后端单测覆盖：`thread/list`、`thread/turns/list`、`thread/items/list` 的分页与参数；
  Codex Item → claude 转录转换（含写入后由 `history.LoadTranscript` / `history.List` 回放）；
  外部 Thread 导入范围、去重、墓碑防复活、外部归档、缺失标记与恢复；rollout 元数据读取；
  `NativeProvider` 的 `ModelRef.Native` 选择与恢复；`thread/resume` 失败不静默新建 Thread；
  列表请求触发节流；缺失/原生设置下的 `POST /api/session` 行为。
- 前端单测覆盖：`thread_missing` 列表徽标、聊天区横幅与发送拦截、历史页/侧栏删除确认文案、
  原生模型回退展示、可见性恢复/重连触发列表刷新。
- `make vet`、`npx tsc --noEmit` 与全量 `make test` 通过。

## Consequences

- 外部 CLI 对已导入 Thread 的后续修改不会反映到本地（除活跃会话的标题通知）；同一个 Thread
  在 CLI 与 CodexUI 之间交替续聊时两边可能不一致，需要在文档中写明。
- 导入的本地转录是 Codex rollout 之外的第二份副本，并遵循现有保留期生命周期；被保留期清理
  后只剩空壳记录，不会自动重新导入。
- 需要新增 `thread/list`、`thread/read`、`thread/turns/list`、`thread/items/list` 的协议
  封装与 Codex Item → claude 转录转换器；需要把导入对话的身份、映射与既有稳定 id 约定对齐。
- 在应用内删除导入对话会同时删除用户在 Codex CLI 中的历史，确认文案必须写清这一破坏性后果。
- 外部删除检测与 `thread/resume` 失败不再静默新建 Thread，是对现有回退行为的收窄；用户需要
  显式新建/分叉才能继续。
