# codex-ui

Web 控制台，把本机 Codex CLI 包装成可视化界面。本术语表描述该系统的领域语言；实现细节不属于这里。

## Language

**Thread**:
一次完整对话，由 Codex app-server 分配唯一 id，归属于一个 **Workspace**。
_Avoid_: session, conversation

**Turn**:
一个用户输入及其引发的全部代理行为，从开始处理到这一轮结束。
_Avoid_: round, message

**Item**:
**Turn** 事件流里的最小单元：用户消息、代理消息、推理、命令执行、文件改动、工具调用等。
_Avoid_: message, event

**Workspace**:
被授权给应用使用、新 **Thread** 可以选择的目录。
_Avoid_: project, folder

**Approval Policy**:
Codex 在多长时间内、哪些动作需要先问用户：`untrusted`、`on-request` 或 `never`。
_Avoid_: permission mode, safety level

**Sandbox Mode**:
Codex 执行命令时的文件与网络边界：`read-only`、`workspace-write` 或 `danger-full-access`。
_Avoid_: sandbox toggle, permission level

中文界面文案：Thread 显示为「对话」，Turn 为「一轮」，Item 为「条目」。权限相关界面直接呈现 Codex 的 **Approval Policy** 与 **Sandbox Mode** 原生取值。
