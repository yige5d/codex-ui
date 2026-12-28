# 插件市场改用 Codex 原生 plugin / marketplace 协议

ccweb 继承下来的插件市场通过 `claude plugin` 子命令读写 Claude 的插件状态文件。后端换成
`codex-shim` 之后普通会话不再依赖系统里的 `claude` 二进制，这套实现成为死代码（ADR 0003 曾
把 Claude 插件市场作为「没有 Codex 等价物」移除）。当前 Codex（0.180 起）已有自己的插件/市场
体系：CLI 提供 `codex plugin`，app-server 暴露 `plugin/*` 与 `marketplace/*` RPC，插件可以
携带技能、hooks、MCP servers、apps 与定时任务。

因此本 fork 恢复插件管理，但**不复用任何 Claude 插件实现**：以 Codex 原生协议为准，界面只做
展示与操作入口，真源始终是 Codex 自己维护的配置与缓存。

## Considered Options

- 继续不提供插件管理：与 Codex 已有能力脱节，用户只能手敲 CLI。
- 启动 `codex plugin` 子进程并解析 JSON：与旧 Claude 实现同构，但多一套子进程生命周期与
  输出解析，状态还可能和共享 app-server 不一致。
- **复用共享 `codex.Service` 的 app-server JSON-RPC（选定）**：连接已常驻、请求/错误模型已有，
  插件状态直接读 Codex 自己的 RPC。

## Decision

- 后端 `/api/codex/plugins*` 全部调用共享 `codex.Service` 的 `plugin/*`、`marketplace/*`
  与 `config/value/write` RPC；不启 `codex plugin` 子进程。
- 写操作（安装/卸载/启停/市场来源变更）进入单槽后台任务，最多 5 分钟；同一时刻只允许一个，
  忙时 409；前端轮询 `GET /api/codex/plugins/job`，完成后刷新列表。
- 启停通过 `config/value/write` 写 `plugins."<id>".enabled`，随后重新读 `plugin/list` 确认；
  Codex 没提供可用的写回时只展示状态，不做假开关。
- 左侧栏恢复「插件」整页入口，默认收进「更多」，页面分「已安装 / 插件市场」两个标签；
  详情页展示插件声明的组件清单，不加载远程图标/截图。
- 插件页视觉与组件结构对齐上游：共用 `PluginRow`（图标框 / 整行点击 / 标签）、
  默认收起的「市场来源」面板、专用安装确认弹窗与详情页骨架。保留 Codex 差异：
  不显示 Claude 作用域、市场行可点开详情、来源支持本地路径与可选 Git ref、
  不提供没有 RPC 支撑的「更新」以及额外的重装入口；启停只在已安装列表行，卸载在详情页。
- 首版只做用户级（`CODEX_HOME`）市场与插件：支持本地路径、`owner/repo` 与 Git URL 的
  marketplace 添加/移除/刷新、目录搜索与安装/卸载；`plugin/share/*`、应用授权引导与
  项目级工作区市场当时未纳入（已由 ADR 0009 扩展）。
- 安装/卸载/启停/市场变更全部先确认；安装结果带 `appsNeedingAuth` 时只提示，不自动发起授权。
- 插件在会话启动时加载：变更后提示重开对话，不自动重启会话。
- 旧版 Codex 没有 `plugin/*` RPC 时保留入口并提示升级，不硬编码最低版本禁用页面。

## Consequences

- 插件状态的唯一真源是 `$CODEXUI_CODEX_HOME` 下的 Codex 配置与插件缓存；本应用不另存目录缓存。
- `README.md`、`AGENTS.md`、`docs/architecture.md` 与 ADR 0003 中「插件市场已移除 / 无等价物」
  的表述需要同步修正。
- 远程插件分享、应用授权与项目级市场在首版范围之外；这三项已由
  [ADR 0009](0009-plugin-market-extensions.md) 扩展实现，仍以 Codex 原生协议为真源。
