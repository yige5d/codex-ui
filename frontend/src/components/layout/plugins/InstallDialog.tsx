// 安装确认弹窗：点任何一处「安装」都会经过它。
//
// 对齐上游 InstallDialog 的排版，但 Codex 插件只装在用户级（CODEX_HOME），
// 没有 user/project 作用域可选。这里用一张只读的选中卡片说明落点，
// 不摆一个点了没用的假单选项。

import { useT } from "../../../lib/i18n";
import { Button } from "../../common/Button";
import { Dialog } from "../../common/Dialog";
import { IconAlert, IconCheck, IconPlugin } from "../../common/Icons";
import {
  pluginDisplayName,
  pluginMarketplaceName,
  pluginSourceLabel,
} from "../../../lib/codexPlugins";
import type { CodexPlugin } from "../../../transport/types";

export function InstallDialog({
  target,
  busy,
  onClose,
  onConfirm,
}: {
  target: CodexPlugin;
  busy: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const t = useT();
  const name = pluginDisplayName(target);
  const source = pluginSourceLabel(target);
  const market = pluginMarketplaceName(target);

  return (
    <Dialog
      open
      onClose={onClose}
      label={t("安装插件", "Install plugin")}
      title={t("安装插件", "Install plugin")}
      icon={<IconPlugin size={16} />}
      size="md"
      bodyClassName="px-4 py-3.5"
      footer={
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t("取消", "Cancel")}</Button>
          <Button variant="primary" disabled={busy} onClick={onConfirm}>
            {t("安装", "Install")}
          </Button>
        </div>
      }
    >
      <div className="space-y-3.5">
        <div className="min-w-0">
          <div className="break-all font-mono text-[13px] text-ink">{target.id}</div>
          {name && name !== target.id && <p className="mt-1 text-[11.5px] text-muted">{name}</p>}
        </div>

        <div>
          <p className="mb-1.5 text-[11.5px] text-muted">{t("安装到", "Install to")}</p>
          <div className="flex w-full items-start gap-2.5 rounded-[10px] border border-brand/50 bg-brand-soft px-3 py-2.5 text-left">
            <span
              aria-hidden
              className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-brand bg-brand text-white"
            >
              <IconCheck size={11} />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block text-[12.5px] font-medium text-ink">
                {t("Codex 用户配置", "Codex user config")}
              </span>
              <span className="mt-0.5 block break-all text-[11px] leading-relaxed text-muted">
                {t(
                  "安装到 CODEX_HOME 的用户级插件目录，所有对话共用；即使来自工作区市场也装到用户级。",
                  "Installed into CODEX_HOME's user-level plugin directory and shared by all conversations; workspace-market plugins also install at user level.",
                )}
              </span>
            </span>
          </div>
        </div>

        {(source || market) && (
          <div>
            <p className="mb-1 text-[11.5px] text-muted">{t("来源", "Source")}</p>
            <div className="min-w-0 break-all rounded-[10px] border border-line bg-panel/60 px-3 py-2">
              {market && <div className="font-mono text-[10.5px] text-ink">@{market}</div>}
              {source && <div className="font-mono text-[10.5px] text-muted">{source}</div>}
            </div>
          </div>
        )}

        <p className="flex items-start gap-1.5 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11px] leading-relaxed text-danger">
          <IconAlert size={12} className="mt-0.5 shrink-0" />
          <span>
            {t(
              "插件能执行命令（hooks）或起进程（自带 MCP server），安装等于运行第三方代码：只装你信任的来源。装完之后要重开会话才生效。",
              "Plugins can run commands (hooks) or spawn processes (bundled MCP servers). Installing runs third-party code: only install from sources you trust. Reopen the conversation afterwards.",
            )}
          </span>
        </p>
      </div>
    </Dialog>
  );
}
