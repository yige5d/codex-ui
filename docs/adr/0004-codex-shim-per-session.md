# 会话进程以 claude stream-json 兼容层接入 Codex，每会话一个 app-server

网关、会话状态机与前端都建立在 claude CLI 的 stream-json 协议上。为了在不重写前端的
前提下让 Codex 驱动整条链路，codexui 把自己当作 `claude` 二进制供 manager 拉起，
`codex-shim` 子命令在 stdin/stdout 上说 claude 协议，底下把每轮的 Thread/Turn/Item
转成 Codex app-server 调用，并把对话追加成 claude 格式的 jsonl 转录供列表与回放读取。
每个会话各起一个 `codex app-server` 子进程：实现简单、互不干扰；`codex app-server daemon`
的共享连接（`app-server proxy` 复用 daemon socket）尚未验证通过，等它稳定后再把多个会话
收敛到一个共享进程。

## Considered Options

- 单个常驻共享 app-server（原 ADR 0002 的方案）：内存更省，但 daemon/proxy 链路在本机
  未验证通，先不阻塞对话闭环。
- 重写 gateway/manager/session 为原生 Codex 数据模型：前端 56k 行都按 claude 事件归一化，
  工作量与风险都大得多。

## Consequences

- 每会话多一个 app-server 进程（约 150–200 MB）；会话数上限仍是 8，后续要评估内存。
- claude 专属能力（审批卡、子代理、插件等）需要在 shim 里逐项映射；未映射的帧不会出现，
  但不会把外壳弄坏。

## 后续

2026-12-27 已在 Codex 0.180.0 上完成共享 app-server 的隔离验证，方案、验证边界与实施清单见
[ADR 0006](0006-shared-codex-app-server.md)。当前默认仍为每会话一个 app-server；共享模式已
实现为「设置 → 通用 → 会话 app-server」的可选开关，保留每会话回退。
