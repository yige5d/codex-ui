# 飞牛 fnOS（fnOS）打包

`CodexUI/` 是 fnpack 原生应用骨架，`build.sh` 把 `bin/codexui`（前端已内嵌的单二进制）
放进 `app/bin/` 并调用 `fnpack build` 生成 `CodexUI-<版本>.fpk`。

## 构建

前置：仓库工作区已具备 Go（`.toolchain/go` 或 PATH）、Node/npm 与 `fnpack` 1.3+。

```bash
# 个人自用未签名包（必须显式给新版本号，默认拒绝覆盖同版本产物）
make fpk-local V=0.1.10
# 等价：./packaging/fnos/build-local.sh 0.1.10

# 正式包（先按 fnpack 文档导入开发者证书，仅对外分发需要）
./packaging/fnos/build.sh

# 指定版本（同时改写打包副本 manifest 的 version）
V=0.1.10 ./packaging/fnos/build.sh --nosign
```

产物在 `packaging/fnos/dist/CodexUI-<版本>.fpk`（`dist/` 不进仓库）；包内 `share/` 附带
`LICENSE`、`NOTICE` 与 `THIRD_PARTY_NOTICES.md`。
飞牛应用中心 → 手动安装 → 选择该 fpk 即可安装。

> 当前版本为 `0.1.10`；旧的 `0.1.9.fpk` 已过期并移除；`--nosign` 包仅用于自己设备测试，不要对外分发。
> 正式发布前仍需用 fnpack 开发者证书签名（不带 `--nosign`）。

## 个人自用：未签名安装与升级

不需要飞牛开发者证书时的推荐做法：

1. 每次改动后递增版本号构建（`make fpk-local V=0.1.10`，下一次用 `0.1.11`）。
   `build-local.sh` 会拒绝没有版本号的调用；已存在同版本 `CodexUI-<V>.fpk` 时也会拒绝，
   真要在本机重建同版本需显式加 `FORCE=1`（不建议，容易和已安装版本混淆）。
2. 在飞牛应用中心选择“手动安装”，选 `packaging/fnos/dist/CodexUI-<V>.fpk`。
3. 升级时保留数据目录 `/vol1/@appdata/CodexUI`（卸载向导里选择保留数据/只卸程序）。
   对话、设置、Codex 登录态与已下载的 Codex 版本都在这里。
4. 该包只供个人飞牛测试使用；不要上传到公开下载源或分发给其他人。

如果以后飞牛应用中心拒绝安装未签名包，可改用下面的独立运行方式。

## 备用方案：不经过应用中心直接运行二进制

CodexUI 的后端与前端都打进同一个 `bin/codexui`，不依赖应用中心启动器：

```bash
# 先构建单二进制（与当前仓库源码一致）
make release V=0.1.10

# 直接在终端/后台运行；默认复用可写的 /vol1/@appdata/CodexUI，否则用 $HOME/.codexui
./packaging/fnos/run-standalone.sh
```

- 运行前请先在应用中心停止 CodexUI（避免两个进程共用数据目录）。
- 连接方式为 TCP 端口：在面板「设置 → 访问」中开启端口访问、设置端口与访问密码；
  默认端口 `3141`。脚本会设置 `CODEXUI_TCP_HOST=0.0.0.0`（可用同名环境变量覆盖）。
- 需要保留现有配置时，把 `CODEXUI_DATA_DIR` 指到原数据目录；如果当前用户无权写入
  `/vol1/@appdata/CodexUI`，可先复制到自己的目录再指定：
  ```bash
  CODEXUI_DATA_DIR=/vol1/1000/我的文件/codexui-data ./packaging/fnos/run-standalone.sh
  ```
- 脚本还支持 `CODEXUI_AUTH_TOKEN`（Bearer 鉴权）与 `--debug=127.0.0.1:3456`（本机诊断）；
  这些环境变量会原样传给 `codexui`。放到后台可用 `nohup ... > run.log 2>&1 &` 或自己的
  systemd 用户服务。
- 独立运行不注册飞牛桌面入口和网关反代；浏览器直接访问 `http://<NAS-IP>:<端口>` 即可。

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
