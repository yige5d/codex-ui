# codex-ui

Web 控制台，把本机 Codex CLI 包装成可视化界面。本术语表描述该系统的领域语言；实现细节不属于这里。

## Language

**Thread**:
一次完整对话，由 Codex app-server 分配唯一 id，归属于一个 **Workspace**，是对话历史与状态的唯一真源。
_Avoid_: session, conversation

**Turn**:
一个用户输入及其引发的全部代理行为，从开始处理到这一轮结束。
_Avoid_: round, message

**Item**:
**Turn** 事件流里的最小单元：用户消息、代理消息、推理、命令执行、文件改动、工具调用等。
_Avoid_: message, event

**Thread Runtime**:
直接驱动 **Thread**、**Turn**、**Item** 与审批的会话运行时，不经过协议兼容子进程。
_Avoid_: shim, claude session, agent loop

**Thread Projection**:
从 Codex **Thread** 的历史派生的本地只读副本（投影缓存），用于搜索、统计、导出与快速回放；
可以随时删除并从 Codex 重建，不是真源。
_Avoid_: transcript database, conversation backup, source of truth

**Workspace**:
被授权给应用使用、新 **Thread** 可以选择的目录。
_Avoid_: project, folder

**Approval Policy**:
Codex 在多长时间内、哪些动作需要先问用户：`untrusted`、`on-request` 或 `never`。
_Avoid_: permission mode, safety level

**Sandbox Mode**:
Codex 执行命令时的文件与网络边界：`read-only`、`workspace-write` 或 `danger-full-access`。
_Avoid_: sandbox toggle, permission level

**Plugin**:
Codex 侧的插件包，标识为 `<name>@<marketplace>`，可声明技能、hooks、MCP servers、apps 与定时任务，
安装在用户的 `CODEX_HOME` 下，在会话启动时加载。
_Avoid_: Claude plugin, 插件页

**Marketplace**:
向 Codex 提供插件目录的来源：可以是用户级配置注册的本地路径或 Git 仓库、随仓库发现的**工作区市场**，或远程共享目录。只有用户级注册的来源可添加、移除与刷新。
_Avoid_: plugin store, 插件市场条目

**工作区市场**:
放在仓库中的插件目录声明；当对应工作区被查询时由 Codex 发现，随仓库内容变化，不出现在用户级配置注册项里。
_Avoid_: 项目级安装、仓库内安装作用域

**Plugin Share**:
把一个本地插件的当前内容上传到 ChatGPT 工作区并生成分享链接；可设置可见范围与共享对象，也可更新内容、调整范围或删除分享。
_Avoid_: 插件同步、发布到项目

**Checkout**:
把共享给自己的插件内容检出到本地个人市场，之后可按普通插件查看与安装；检出本身不安装插件。
_Avoid_: 自动安装、克隆仓库

**App**:
插件可声明的外部连接器；用户需要在自己的 ChatGPT / Codex 应用页完成连接与授权后，插件才能调用它。不要与插件自带 MCP server 混用。
_Avoid_: 插件账号、MCP 服务

**Model ID**:
端点请求里使用的完整模型标识，可带来源前缀（如 `provider/model`）；解析模型列表时必须原样保留，只有 Gemini 的 `models/` 路径前缀会剥掉。
_Avoid_: 模型短名、按最后一个 `/` 截断的名字

**App-server**:
Codex CLI 提供的本地服务进程，承载 Thread、Turn、Item、审批与插件等能力；CodexUI 通过它与 Codex 会话交互。
_Avoid_: Codex daemon, agent server

**Shared app-server**:
由 CodexUI 主进程托管、多个 Thread 与管理请求共用的唯一 App-server 进程，经本地 Unix WebSocket 连接；与每会话独立 App-server 相对。
_Avoid_: 单进程模式、daemon 模式

**外部 Thread**:
由其他 Codex 客户端在同一个 `CODEX_HOME` 中创建的 **Thread**；与 CodexUI 创建的 Thread 地位相同，
统一出现在授权工作区的 Thread 列表中。
_Avoid_: imported thread, orphan, 历史对话

中文界面文案：Thread 显示为「对话」，Turn 为「一轮」，Item 为「条目」。权限相关界面直接呈现 Codex 的 **Approval Policy** 与 **Sandbox Mode** 原生取值；Plugin 显示为「插件」，Marketplace 显示为「市场」。旧 Claude 插件市场已移除，不作为本术语表的 Plugin。
