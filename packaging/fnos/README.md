# 飞牛 fnOS（fnOS）打包

`CodexUI/` 是 fnpack 原生应用骨架，`build.sh` 把 `bin/codexui`（前端已内嵌的单二进制）
放进 `app/bin/` 并调用 `fnpack build` 生成 `CodexUI-<版本>.fpk`。

## 构建

前置：仓库工作区已具备 Go（`.toolchain/go` 或 PATH）、Node/npm 与 `fnpack` 1.3+。

```bash
# 本机调试包（不签名，不用于分发）
./packaging/fnos/build.sh --nosign

# 正式包（先按 fnpack 文档导入开发者证书）
./packaging/fnos/build.sh

# 指定版本（同时改写打包副本 manifest 的 version）
V=0.1.1 ./packaging/fnos/build.sh --nosign
```

产物在 `packaging/fnos/dist/CodexUI-<版本>.fpk`（`dist/` 不进仓库）；包内 `share/` 附带
`LICENSE`、`NOTICE` 与 `THIRD_PARTY_NOTICES.md`。
飞牛应用中心 → 手动安装 → 选择该 fpk 即可安装。

> 当前版本为 `0.1.1`；旧的 `0.1.0.fpk` 已过期并移除，请勿再分发。正式发布前仍需用
> fnpack 开发者证书签名（不带 `--nosign`）。

## 运行时约定

`cmd/main` 启动 `${TRIM_APPDEST}/bin/codexui` 并设置：

| 环境变量 | 值 |
|---|---|
| `CODEXUI_DATA_DIR` | `${TRIM_PKGVAR}`（`/vol1/@appdata/CodexUI`） |
| `CODEXUI_ADMIN_SOCK` | `${TRIM_APPDEST}/app.sock`（网关反代用） |
| `CODEXUI_BASEURL` | `/app/CodexUI` |
| `CODEXUI_CLAUDE_HOME` | `${TRIM_PKGVAR}/claude`（shim 转录与 MCP 配置） |
| `CODEXUI_CODEX_HOME` | `${TRIM_PKGVAR}/codex/home`（Codex 登录态 / config.toml / Thread） |
| `CODEXUI_CODEX_VERSIONS` | `${TRIM_PKGVAR}/codex/versions`（托管 Codex 二进制） |
| `HOME` | `${TRIM_DATA_SHARE_PATHS%%:*}`（用户工作区与共享目录的归属） |

`app/ui/config` 把桌面入口注册为 `CodexUI.Application`：`gatewayPrefix=/app/CodexUI`、
`gatewaySocket=app.sock`、`type=iframe`，由飞牛网关把 `/app/CodexUI` 反代到 unix socket。
`config/resource` 声明与 ccweb 相同的 `trim.file.*` / `trim.system.getPlatformConfig`
开放 API 权限与 `CodexUI` 数据共享目录；`wizard/uninstall` 提供保留/删除数据选项。

## 首次启动

1. 应用中心启动 CodexUI，打开桌面入口 `/app/CodexUI`（必要时先设置访问密码）。
2. **部署**页从 npm 镜像下载托管 Codex 二进制（默认安装到
   `${CODEXUI_CODEX_HOME}/../versions`），面板切换生效版本。
3. **设置 → 模型提供商**填 OpenAI 兼容端点与密钥（或放一份 config.toml 到
   `${CODEXUI_CODEX_HOME}/config.toml`）。
4. 建一个工作区目录（须在飞牛「已授权目录」内）即可开始对话。

> 首版没有内置 Codex 二进制：fpk 包只包含 `codexui` 本身，避免把 300MB+ 的
> 第三方二进制与许可证混进安装包。Codex 的版本与来源在部署页管理。
