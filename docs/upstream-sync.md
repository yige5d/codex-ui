# 上游自动同步策略

本文档约束每天定时执行的「Codex UI 上游自动同步」任务。定时任务 prompt 只负责入口，
具体判定与操作步骤以本文档为准；执行前必须先完整阅读本文档。

- 定时任务：`Codex UI 原仓库同步巡检`（id `1462b74e8dda0a69`，每天 09:30 Asia/Shanghai）
- 工作区：`/vol1/1000/我的文件/codex-ui`
- 上游：`https://github.com/shuangji66/claudecode-webui.git`（remote `upstream`）
- 目标：只同步对 Codex UI fork 仍有用的上游改动，测试全绿后自动提交并推送。

## 1. 同步范围

### 纳入

- 前端 UI / 交互 / 样式结构 / 流式渲染 / 通用组件修复。
- 共享后端中与 Claude CLI 无关的修复与改进。
- 依赖与锁文件的 patch/minor 升级。
- 仍适用的文档、坑库经验；应用时按本仓库 Codex 语义改写。

### 跳过

- 只服务原版 `claude` CLI 的改动。
- 本 fork 已移除的功能，例如旧 Claude 插件市场（已由 Codex 原生插件市场替代）、CLI 设置页、Claude 会话模式、官方 Anthropic 预设。
- 纯上游 README / 项目品牌描述。
- 依赖主版本升级（report only，见第 6 节）。

### 品牌与已移除功能保护

- 必须保留本仓库的 Codex 品牌视觉：蓝青配色（`frontend/src/styles.css` 的 brand token）、
  图标、`Codex UI` 命名、`AGENTS.md` 引导、用户可见文案。
- 上游提交同时包含适用改动和 Claude 品牌/已移除功能时，**手工拆分 patch，只取适用 hunk**；
  不整条 cherry-pick 后再改回。不得把已删除的插件、CLI 设置页、旧 Claude 主题带回来。

## 2. 运行前置检查

开始修改任何文件前，依次检查：

1. 当前分支为 `master`，且 `git status --porcelain` 为空。
2. 拉取 `origin` 后，`master == origin/master`。若本地有未推送提交或落后于远端，停止并报告。
3. 读取 `.git/codexui-upstream-sync.json`；若不存在，以当前已合入 master 的上游基线初始化
   （首次初始化基线为 `07fc31ef376abca25f38f457f49a73139a7f34f4`），不追补历史。
4. 拉取 upstream 成功；若拉取失败，重试后仍失败则停止并报告，不推进基线。
5. `baseline_sha` 必须是新 `upstream/master` 的祖先；否则判定上游 force-push/历史改写，
   停止并报告，不推进基线。
6. 若期间发现工作区或 HEAD 出现非本轮产生的改动，停止并报告，不覆盖用户内容。

网络不稳定时可使用 `git -c http.version=HTTP/1.1`、`gh api` 等方式重试；不得输出或保存任何凭据。

## 3. 同步流程与容量上限

1. 候选范围：`baseline_sha..upstream/master`，按从旧到新的顺序处理。
2. 若候选超过 15 条，或遇到明显大规模重构（例如单条有效 diff 超过 1500 行）：
   整轮不自动修改，不推进基线，报告请人工处理。
3. 对每条候选判断是否属于第 1 节范围：
   - 适用：适配后应用；需要时手工拆分 hunk。
   - 不适用：跳过并记录原因。
   - 适配失败或相关测试失败：剔除该候选，回退该候选改动，记录原因，继续其他候选。
4. 仅当前置检查通过且完成候选评估后，才推进状态文件；前置失败、拉取失败、容量超限不推进。
5. 被跳过的提交不会每天自动重试；原因保存在状态文件与报告中，需要重试时人工发起。

## 4. 测试门禁

- 本轮只要有采纳改动，就必须跑完以下四项且全部通过：
  - `make test-backend`
  - `make test-frontend`
  - `make vet`
  - `cd frontend && npx tsc --noEmit`
- 没有采纳改动时：不运行测试、不提交、不推送。
- 已知偶发 flake 可复跑一次确认；仍失败按失败处理。
- 全量门禁未通过前，不 push。若最终无法得到全绿候选集合，则不 push，
  记录跳过原因并报告；本轮已评估到的范围仍写入状态文件，避免每日重复同一批失败提交。
- 本轮新生成且尚未推送的本地提交可在剔除失败候选时重建或回退；已经存在或已推送的历史
  一律不改写，不使用 rebase。

## 5. 提交与推送

### 提交

- 每个被采纳的上游提交形成一个本地 commit，直接提交到 `master`：
  - 保留原提交说明，并在正文附加：
    - `Upstream-Commit: <原上游提交完整 SHA>`
    - `Sync-Note: sync from upstream (adapted for Codex UI)`
- 提交沿用仓库当前 git 身份，不设置或修改 `user.name` / `user.email`。
- 不开分支、不建 worktree、不开 PR，不提交构建产物或状态文件。

### 推送

- push 前再次 fetch origin，确认 `origin/master` 未前进且当前 `HEAD` 是它的后代。
- 只执行普通快进 push：`git push origin master`；绝不 force push、不 rebase。
- 若 push 被拒或网络失败：**保留本轮本地同步 commit，不自动删除，停止并报告**。
  下次运行会因为 `master != origin/master` 在前置检查处停止，等待人工处理；不要自动补推。
- 若 push 成功，确认工作区干净并报告结果。

## 6. 依赖升级

- patch / minor 与锁文件更新：按普通候选处理，必须通过第 4 节全量门禁。
- 主版本升级（React、Vite、Go 依赖等）：只报告，不自动修改。

## 7. 状态文件

路径：`.git/codexui-upstream-sync.json`，仅保存在本地 git 目录，不提交。

```json
{
  "baseline_sha": "<最后已评估的 upstream/master 提交 SHA>",
  "baseline_subject": "<该提交标题>",
  "updated_at": "<ISO 8601 时间>",
  "skipped": [
    {
      "sha": "<上游提交 SHA>",
      "subject": "<提交标题>",
      "reason": "<跳过原因>",
      "skipped_at": "<ISO 8601 时间>"
    }
  ]
}
```

- `baseline_sha` 表示「已评估到的上游提交」，下次只处理其后的新提交。
- 跳过项追加记录；不自动清理。
- 完成候选评估后更新 `baseline_sha`（包括跳过项），即使 push 失败也如实记录「已评估 + 本地提交待推送」。
- 前置条件不满足、拉取失败、容量超限而停止时不更新。

## 8. 报告格式

每次运行结束时在定时任务对话中报告，无改动也给简短结论：

```markdown
## 上游同步结果 — <日期>

- 上游范围：<旧 baseline>..<新 upstream>（N 条候选）
- 采纳：...
- 跳过：...（逐条原因）
- 容量/停止原因：无 / ...
- 测试：...
- 本地提交：...
- Push：成功 / 失败 / 未尝试
- 当前基线：...
- 需人工处理：...
```
