import { useMemo } from "react";
import type { PermissionPayload, PermissionSuggestion } from "../../transport/types";
import { useLocale, useT } from "../../lib/i18n";
import { IconAlert, IconShield, IconSubagent } from "../common/Icons";
import { useAppStore } from "../../store/useAppStore";
import { subagentLabel } from "../../lib/subagents";
import { describeToolInput } from "../../lib/toolInput";
import { runtimePermissionTitle } from "../../lib/runtimeTools";
import { InputBody } from "./InputBody";

export interface PermissionReply {
  allow: boolean;
  updatedInput?: unknown;
  updatedPermissions?: unknown;
  message?: string;
}

interface Props {
  perm: PermissionPayload;
  onReply: (opts: PermissionReply) => void;
}

/**
 * 工具审批面板。
 *
 * `permission_suggestions` 是后端原样透传的「可选项」，但这里**只接 `setMode`**：
 *   setMode → 切到更宽松的权限模式（真正省掉后续审批的那一档）
 *
 * **`addRules`（「始终允许」）刻意不渲染**：它写回的是 `Bash(<这条命令>:*)` 这类规则，
 * 而命令一改就又是另一条规则、照样弹审批——实际用下来没人点，却给每张卡片多一个
 * 需要判断的按钮。想少弹审批的路径是权限档位 / 沙箱 / 设置里的 Bash 前缀豁免，
 * 那些都是显式配置，比在审批卡上顺手点一下更可预期。
 *
 * **没有「编辑后运行」**：Codex app-server 的审批回包只能 allow/deny，不能替换命令或
 * 文件改动；摆一个改了却跑原命令的按钮就是骗人。
 *
 * **正文不再按工具名分支**：入参怎么摊由 `lib/toolInput.describeToolInput` 按**形状**
 * 决定（命令 → 命令区、`file_path` → 文件行、`old_string`/`content` → diff……）。
 * 按工具名写 `switch` 的结果是「来一个工具补一个分支」，漏掉的那个在卡片上只剩一块
 * JSON（截图里的 `Read` 就是这样：一个折成三行的绝对路径夹在引号里）。
 */
export function PermissionPanel({ perm, onReply }: Props) {
  const t = useT();
  const locale = useLocale();

  // 子代理里的工具调用会带 agent_id：标出归属，并允许跳到那个子代理的对话。
  const agentId = perm.agent_id;
  const showSubagent = useAppStore((s) => s.showSubagent);
  /**
   * 只订阅当前会话的消息数组：整份 `s.items` 会让别的会话的每一帧都把这张审批卡
   * 重画一遍（审批卡在界面上是常驻的，重画的代价比消息行更高）。
   */
  const sessionItems = useAppStore((s) => (s.activeId ? s.items[s.activeId] : undefined));
  const fromSubagent = agentId ? subagentLabel(sessionItems ?? [], agentId) : undefined;

  /**
   * 正文的每一块。`description` 不在这里——它已经在标题下面显示过一次，摊进正文
   * 就是同一句话说两遍（`Skill` 的那份更是整段技能说明，见 `SkillView`）。
   */
  const parts = useMemo(() => describeToolInput(perm.input, t, locale, { toolName: perm.tool_name }), [perm.input, t, locale, perm.tool_name]);
  /**
   * `description` 要不要显示。技能审批里它是**技能清单那段说明**（实测 `claude-api`
   * 那条 1000+ 字符），不是这次调用要执行什么：铺开它会把卡撑到浮层之外、把按钮挤掉。
   * 放行与否看的是技能名，所以这一档整段不显示。
   */
  const showDescription = Boolean(perm.description) && !parts.some((p) => p.kind === "skill");

  const suggestions = useMemo(() => perm.permission_suggestions ?? [], [perm.permission_suggestions]);
  const setMode = suggestions.find((s) => s.type === "setMode") as Extract<PermissionSuggestion, { type: "setMode" }> | undefined;
  // Codex 的 command/fileChange 审批支持 acceptForSession：本会话内同类操作不再询问。
  const allowSession = suggestions.find((s) => s.type === "allowSession");

  // Codex 命令审批可能带 proposedExecpolicyAmendment：以后匹配该前缀的命令免询问。
  const execpolicy = suggestions.find((s) => s.type === "execpolicy") as Extract<PermissionSuggestion, { type: "execpolicy" }> | undefined;

  // Codex 网络策略修订（host + allow/deny）：可用时作为独立按钮，回包命中服务端
  // 记录的允许集合才应用策略，否则退回普通允许。
  const networkPolicies = suggestions.filter(
    (s): s is Extract<PermissionSuggestion, { type: "networkPolicy" }> =>
      s.type === "networkPolicy" &&
      typeof (s as { amendment?: { host?: unknown; action?: unknown } }).amendment?.host === "string" &&
      ((s as { amendment?: { host?: unknown; action?: unknown } }).amendment?.action === "allow" ||
        (s as { amendment?: { host?: unknown; action?: unknown } }).amendment?.action === "deny"),
  );

  // availableDecisions 收窄时后端会给显式 can_allow / can_deny；缺省保持可用。
  const canAllow = perm.can_allow !== false;
  const canDeny = perm.can_deny !== false;

  const allowOnce = () => onReply({ allow: true });
  const allowForSession = () => onReply({ allow: true, updatedPermissions: { type: "allowSession" } });
  const allowExecpolicy = () => onReply({ allow: true, updatedPermissions: { type: "execpolicy" } });
  const applyNetworkPolicy = (host: string, action: "allow" | "deny") =>
    onReply({ allow: true, updatedPermissions: { type: "networkPolicy", amendment: { host, action } } });
  const switchMode = () => onReply({ allow: true, updatedPermissions: setMode });
  const deny = () => onReply({ allow: false, message: t("用户拒绝", "User denied") });

  return (
    <div
      role="dialog"
      aria-label={t("工具调用审批", "Tool permission request")}
      // 背景**必须不透明**：这块浮在对话之上，半透明时下面的消息会透上来，和审批的
      // 命令/JSON 叠在一起（截图里「需要授权：Bash」的正文与工具输出糊成一团）。
      // 浅色用 amber-50、深色用 amber-950，别写 `/80`、`/20` 这类透明度。
      // `shadow-soft` 与提问卡片同一条理由不能用在浮层里：28px 的大外扩阴影会在圆角
      // 外侧留下矩形浅灰块，看起来像「圆角外还有一层方角」。
      //
      // **`max-h` + `flex-col` 是必须的**：这张卡挂在 `ChatPane` 的浮层里，浮层自己
      // 限高 64dvh 且 `overflow-y-auto`。卡片不限高时，`Skill` 那种一千多字符的描述
      // 会把卡片撑到浮层之外——浮层滚到底才看得见「允许 / 拒绝」，手机上就是「按钮被
      // 挤掉了」（截图复现过）。限高之后头部与底栏 `shrink-0` 固定，只有正文区滚动，
      // 放行/拒绝按钮永远在视野里。
      className="flex max-h-[60dvh] flex-col overflow-hidden rounded-2xl border border-amber-300/70 bg-amber-50 shadow-sm dark:border-amber-800/60 dark:bg-amber-950"
    >
      <div className="flex shrink-0 items-center gap-2 px-3.5 pt-3 text-[13px] font-semibold text-amber-900 dark:text-amber-200">
        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">
          <IconAlert size={15} />
        </span>
        <span className="shrink-0">{t("需要授权：", "Permission required: ")}{runtimePermissionTitle(perm.tool_name, t) ?? perm.display_name ?? perm.tool_name}</span>
        {agentId && (
          <button
            type="button"
            onClick={() => showSubagent(agentId, fromSubagent || agentId)}
            className="inline-flex min-w-0 items-center gap-1 rounded-full bg-amber-100/70 px-2 py-0.5 text-[10px] font-normal text-amber-800 hover:bg-amber-200/70 dark:bg-amber-900/40 dark:text-amber-300"
            title={t("这次调用来自子代理，点开看它的对话", "This call comes from a subagent; open its chat")}
          >
            <IconSubagent size={11} />
            <span className="truncate">{fromSubagent || t("子代理", "Subagent")}</span>
          </button>
        )}
        <span className="ml-auto inline-flex shrink-0 items-center gap-1 rounded-full bg-amber-100/70 px-2 py-0.5 text-[10px] font-normal text-amber-800 dark:bg-amber-900/40 dark:text-amber-300">
          <IconShield size={11} />
          {t("待确认", "Pending")}
        </span>
      </div>

      {/* 正文区：**唯一**可滚动的部分（见外层 `max-h` 的注释）。`min-h-0` 不能省——
          没有它 flex 子项的最小高度是内容高度，`overflow-y-auto` 永远不会生效。 */}
      <div className="dsh-scroll min-h-0 flex-1 overflow-y-auto pb-1">
        {showDescription && (
          <p className="px-3.5 pt-1 text-[11.5px] leading-relaxed text-amber-800 dark:text-amber-300">{perm.description}</p>
        )}
        {perm.blocked_path && (
          <p className="px-3.5 pt-1 break-all font-mono text-[10.5px] text-amber-700 dark:text-amber-400">{t("路径：", "Path: ")}{perm.blocked_path}</p>
        )}

        <InputBody parts={parts} />
      </div>

      {/* 底栏 `shrink-0`：正文再长也不许把它压扁（见外层 `max-h` 的注释）。 */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-t border-amber-200/60 px-3.5 py-3 dark:border-amber-900/40">
        {canAllow && (
          <button
            type="button"
            onClick={allowOnce}
            className="rounded-lg bg-ink px-3 py-1.5 text-[11.5px] font-medium text-canvas hover:opacity-90"
          >
            {t("允许", "Allow")}
          </button>
        )}
        {allowSession && (
          <button
            type="button"
            onClick={allowForSession}
            className="rounded-lg bg-emerald-50 px-3 py-1.5 text-[11.5px] font-medium text-emerald-800 ring-1 ring-emerald-300 hover:bg-emerald-100 dark:bg-emerald-950/40 dark:text-emerald-300 dark:ring-emerald-800"
          >
            {t("本会话始终允许", "Allow for session")}
          </button>
        )}
        {execpolicy && (
          <button
            type="button"
            onClick={allowExecpolicy}
            title={execpolicy.amendment?.join(" ")}
            className="rounded-lg bg-emerald-50 px-3 py-1.5 text-[11.5px] font-medium text-emerald-800 ring-1 ring-emerald-300 hover:bg-emerald-100 dark:bg-emerald-950/40 dark:text-emerald-300 dark:ring-emerald-800"
          >
            {t("始终允许此类命令", "Always allow commands like this")}
          </button>
        )}
        {networkPolicies.map((s) => {
          const host = s.amendment!.host!;
          const action = s.amendment!.action!;
          return (
            <button
              key={`network-${action}-${host}`}
              type="button"
              onClick={() => applyNetworkPolicy(host, action)}
              className="max-w-full rounded-lg bg-emerald-50 px-3 py-1.5 text-left text-[11.5px] font-medium break-all text-emerald-800 ring-1 ring-emerald-300 hover:bg-emerald-100 dark:bg-emerald-950/40 dark:text-emerald-300 dark:ring-emerald-800"
            >
              {action === "allow"
                ? t(`始终允许访问 ${host}`, `Always allow ${host}`)
                : t(`始终拒绝访问 ${host}`, `Always deny ${host}`)}
            </button>
          );
        })}
        {setMode?.mode && (
          <button
            type="button"
            onClick={switchMode}
            className="rounded-lg bg-sky-50 px-3 py-1.5 text-[11.5px] font-medium text-sky-800 ring-1 ring-sky-300 hover:bg-sky-100 dark:bg-sky-950/40 dark:text-sky-300 dark:ring-sky-800"
          >
            {t("切到", "Switch to")} {setMode.mode} {t("模式", "mode")}
          </button>
        )}
        {canDeny && (
          <button
            type="button"
            onClick={deny}
            className="ml-auto rounded-lg px-3 py-1.5 text-[11.5px] font-medium text-danger ring-1 ring-rose-300 hover:bg-rose-50 dark:ring-rose-900"
          >
            {t("拒绝", "Deny")}
          </button>
        )}
      </div>
    </div>
  );
}
