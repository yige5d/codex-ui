# Fork claudecode-webui 并为 Codex 更换代理层

目标是对标 `shuangji66/claudecode-webui`（ccweb，Apache-2.0）的全功能，而不是重写一个同类界面。我们把它 fork 为 `codex-ui`：保留 Go 单二进制 + 内嵌前端的形态、前端界面与组件、外围 MCP 服务（web / browser / office / ccweb）、飞牛宿主集成、调度与 BOT，只把后端驱动代理进程的那一层从 `claude` CLI 换成 Codex `app-server` 适配层。全功能的主要体量在前端与外围能力，fork 能省掉绝大部分；Codex 差异集中在协议与会话进程。

## Considered Options

- 从零重写：对等全功能的工作量与风险都不可接受。
- 保留 Claude 后端并做双后端：与项目目的不符，且会把两套协议揉进同一适配层。

## Consequences

- 必须保留 Apache-2.0 `LICENSE` 与 `THIRD_PARTY_NOTICES.md`，并注明来源；Claude 专属功能需要逐项映射到 Codex 等价物或明确移除。
