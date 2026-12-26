# 单个常驻 codex app-server 复用所有 Thread

后端在数据目录下只维持一个常驻 `codex app-server`（stdio JSON-RPC）进程，所有 Thread 通过 `thread/start` / `thread/resume` 复用它；进程退出或断连后自动重启，并按 thread id 恢复。app-server 本身就是为多线程复用设计的（IDE 插件即如此），而本机只有 8 GB 内存，每 Thread 起一个进程代价过高。

## Consequences

- Codex 自身的线程与转录（`CODEX_HOME` 下）是 Thread 状态的事实来源，应用侧只存界面元数据。
- 需要一个共享连接的请求/响应/通知分发层，把事件按 thread id 路由到对应订阅者。
