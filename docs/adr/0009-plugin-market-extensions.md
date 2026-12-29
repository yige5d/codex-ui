# 插件市场扩展：分享、应用授权引导与工作区市场

2026-12-28。状态：已实施。

ADR 0005 首版只覆盖用户级（`CODEX_HOME`）市场与插件管理，明确把远程插件分享、应用
（connectors）OAuth 授权引导和项目级工作区市场留作后续议题。本决定补齐这三项能力，
继续以 Codex app-server 原生 `plugin/*`、`marketplace/*`、`app/*` RPC 为唯一真源，
不引入旧 Claude 插件实现或第二套目录缓存。

## Decision

- **分享范围**：后端封装并暴露 Codex 0.180 的全部 `plugin/share/*` RPC：`save`
  （新建分享或带 `remotePluginId` 更新已有分享）、`list`（我创建的分享）、
  `updateTargets`（可见范围与共享对象）、`checkout`（把共享给自己的插件检出到本地个人
  市场）与 `delete`（删除远端分享）。写操作仍进入既有单槽后台任务、先确认；`checkout`
  不自动安装，检出后由用户按普通插件安装。
- **分享入口与界面**：插件详情页对可分享插件提供「分享 / 更新分享」；插件页新增「分享」
  页签展示我创建的分享、可见范围、共享对象、本地路径与分享链接，并提供更新内容、修改
  可见范围、删除与复制/打开安全外链；市场页把 `shared-with-me` 远程市场纳入浏览，并提供
  「检出」入口；共享来源只提供检出，不提供直接安装。所有对外上传、删除与权限变更先确认，
  分享链接只接受 http(s) 外链。
- **本地插件路径来源**：分享所需的本地路径不信任前端手填。后端按 `plugin_id` 从 Codex
  的插件列表/已安装结果解析：优先使用新版协议返回的 `installedPath`，否则使用
  `source.type == "local"` 的 `source.path`；更新已有分享找不到当前路径时，回落到
  `plugin/share/list` 的 `localPluginPath`。两者都没有时明确报错，不扫描
  `CODEX_HOME/plugins/cache`，也不提供手填路径。
- **可见范围与共享对象**：创建分享默认 `PRIVATE`，可选 `UNLISTED`；`LISTED` 只能创建后
  通过 `updateTargets` 修改，并在分享上下文 `canPublishToWorkspace === false` 时禁用入口。
  共享对象使用可展开的高级手动输入（`user`/`group` + `principalId` + `reader`/`editor`），
  不发送 workspace 主体（与 Codex 校验一致）；已有 `user`/`group` 主体预填为可编辑/可移除，
  由 Codex 自动管理的 `workspace`/`owner` 等主体只读展示。`UNLISTED` 的 workspace
  只读访问由 Codex 自动补全。
- **工作区市场**：插件列表、已安装列表与搜索接受当前工作区 `cwd`，经后端
  `ensureCwdAuthorizedReal` 校验后作为 `cwds` 传给 Codex，发现仓库内的
  `.agents/plugins/marketplace.json` 等市场声明并标记为「工作区」来源。来源判定以
  Codex 为准：额外读取不带 `cwds` 的用户级 `plugin/list`，路径虽在工作区内但属于
  用户级注册的市场仍标为「用户级」，只有不在用户级列表中的仓库市场才标为「工作区」；
  该辅助查询失败时退回路径判定。工作区市场只支持浏览、详情、搜索与安装（安装仍落
  用户级）；不提供移除/刷新（不写工作区文件，也不调用只针对用户级配置的
  `marketplace/remove|upgrade`），切换工作区后重新加载。
- **应用授权引导**：不新增应用 OAuth RPC 或第二套 OAuth 流程。安装结果中的
  `appsNeedingAuth` 与插件详情页的应用清单展示说明、分类和安全的外链「打开授权页」
  （`installUrl`，仅允许 http/https，不自动打开浏览器）；提供手动「重新检查」，调用
  `app/list` 更新每个应用的可用/需授权状态。未登录 ChatGPT 账号或旧版 Codex 不支持时
  降级为只展示链接与说明。插件自带 MCP server 的 OAuth 仍由 Codex 安装时处理。
- **ChatGPT 账号边界与降级**：分享、共享市场与 `app/list` 依赖 ChatGPT 官方账号，API key
  模式不支持远程目录。后端优先从 JSON-RPC `error.data` 识别 `AuthRequired` /
  `UnsupportedAuthMode`（错误文本匹配兜底），并将主 `plugin/list`、`plugin/installed`、
  共享目录与 `app/list` 的认证错误统一降级为结构化 `auth_required` 标记：列表仍返回
  本地与工作区结果，两者都因认证失败时返回 `auth_required` 空列表；分享页签显示前往
  「设置 → 模型」登录的提示并禁用写操作，不新增登录流程。
- **生效方式**：保持现有语义——插件在会话启动时加载，安装、启停、卸载、分享/检出与
  市场变更后需重开对话生效；不自动重启或批量中断运行中的对话，界面继续明确提示。
- **安全与状态边界**：`pluginPath` 由后端根据 Codex 返回的插件元数据解析；分享/删除/
  权限修改等对外动作全部二次确认；不把账号 ID 或远程图标/截图转发到浏览器；不另存
  插件目录缓存，插件、分享与授权的真源仍是 Codex 的配置、缓存与远端服务。

## Considered Options

- **信任前端传入的 `pluginPath`**：会让已登录用户在分享请求里指定任意本地目录并上传到
  远端，扩大数据外泄面；改为后端只从 Codex 返回的插件元数据解析路径。
- **扫描 `CODEX_HOME/plugins/cache` 拼已安装路径**：缓存目录结构属于 Codex 内部实现，
  版本间可变；协议已在新版提供 `installedPath`，旧版仅对本地来源提供 `source.path`，
  拿不到就明确不可分享。
- **首版全量暴露共享对象输入**：没有主体搜索 RPC，手动输入 ID 成本高且容易误操作；默认
  只选可见范围，高级用户再展开输入。
- **把所有授权工作区都传给 `cwds`**：会一次拉取多个仓库的市场，来源与当前页面上下文
  不直观；首版只发现当前工作区的市场。
- **插件变更后自动重启活跃对话**：会打断进行中的轮次；保留显式重开语义并清晰提示。
- **自己实现应用 OAuth**：Codex 没有应用授权 RPC，授权页由应用连接器所属服务提供；
  CodexUI 只做引导与外链，授权状态通过 `app/list` 查询。

## Validation

- 后端单测覆盖：分享 RPC 参数与解析、分享路径解析（`installedPath` / 本地来源 /
  `localPluginPath` 回落）、分享/共享对象/可见范围/检出/删除请求校验与单槽任务、工作区
  `cwd` 授权与市场来源标记、`shared-with-me` 降级、`app/list` 分页/过滤与认证错误降级。
- 前端单测覆盖：分享页签与创建/更新/可见范围弹窗、工作区市场隐藏移除/刷新与共享市场
  检出入口、应用授权外链与重新检查、无 ChatGPT 登录提示与本地功能不受影响。
- `gofmt -l backend/` 为空，`make vet`、`npx tsc --noEmit` 与 `make test` 通过；真实
  ChatGPT 账号发布/检出与应用授权不在本地自动化验证范围内（需账号与远端服务）。

## Consequences

- 需要为 `plugin/list` / `plugin/installed` / `plugin/search` / `plugin/share/*` /
  `app/list` 增加协议封装与网关解析层；继续用单槽后台任务串行化写操作。
- 当前 Codex 0.180 不为非本地来源暴露 `installedPath`：Git / 远程安装的插件在旧版本上
  可能看不到分享入口；升级 Codex 后自动受益，不需要改前端。
- 工作区市场仍只能把插件安装到用户级；遇到“项目里只想要这个插件”的诉求仍需 Codex 提供
  项目级安装能力，不在本决定范围内。
- 应用授权在应用页完成，CodexUI 不保存应用 token；授权后是否需要刷新连接器或重开会话
  仍由 Codex 的 `app/list` 状态与现有会话加载机制决定。
