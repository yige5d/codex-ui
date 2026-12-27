# 权限界面采用 Codex 原生轴，不保留 Claude 专属开关

界面直接暴露 Codex 的 **Approval Policy** 与 **Sandbox Mode** 两根独立轴，逐 Thread 生效、对话中可切换；**不**沿用 ccweb 的三档会话模式（标准 / 极简 / 聊天）和 Claude 权限档位名。Codex 没有等价物的 Claude 专属功能（claude.ai 同步技能等）从 UI 移除，不做假开关；Claude 插件市场的旧实现已移除，插件管理改造为 Codex 原生协议（见 [ADR 0005](0005-codex-native-plugin-market.md)）。有等价物的（`CLAUDE.md` → `AGENTS.md`、技能、MCP 配置、应用侧 MCP 服务、思考翻译、自动化任务、BOT）正常映射。假开关会让界面写的状态与实际执行的不一致，比没有更糟。

## Consequences

- 每移除一项必须在 README 的差异表中记录。
- 前端权限控件与后端会话配置直接以 Codex 协议字段为模型，不做中间档位翻译。
