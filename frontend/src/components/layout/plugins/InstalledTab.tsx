// 「插件 → 已安装」：本机装了哪些插件，以及每一条的启停。
//
// Codex 插件只装在 CODEX_HOME 的用户级位置，没有 Claude 的 user/project/local
// 作用域分组，因此这里是一份平铺列表。
//
// 行尾只有一颗开关：启停是这一页唯一的高频动作。卸载在详情页里（点名字进去），
// 不给已安装列表再挂一排垃圾桶按钮。

import { useT } from "../../../lib/i18n";
import {
  pluginDisplayName,
  pluginMarketplaceName,
  pluginShortDescription,
  pluginVersion,
} from "../../../lib/codexPlugins";
import { Switch } from "../../common/Switch";
import type { CodexPlugin } from "../../../transport/types";
import { PluginRow, PluginTag } from "./PluginRow";

export function InstalledTab({
  installed,
  loaded,
  disabled,
  onOpen,
  onToggle,
}: {
  installed: CodexPlugin[];
  loaded: boolean;
  disabled: boolean;
  onOpen: (p: CodexPlugin) => void;
  onToggle: (p: CodexPlugin) => void;
}) {
  const t = useT();

  if (!loaded) return null;
  if (installed.length === 0) {
    return (
      <div className="py-14 text-center">
        <p className="text-[13px] font-medium text-ink">{t("还没有安装任何插件", "No plugins installed yet")}</p>
        <p className="mx-auto mt-1 max-w-sm text-[11.5px] leading-relaxed text-muted">
          {t(
            "到「插件市场」里挑一个装上。插件能执行命令或起进程，装之前先看详情里的组件清单。",
            "Install one from the marketplace. Plugins can run commands or spawn processes, so check the inventory first.",
          )}
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <ul>
        {installed.map((p) => {
          const name = pluginDisplayName(p);
          const version = pluginVersion(p);
          const market = pluginMarketplaceName(p);
          return (
            <PluginRow
              key={p.id}
              title={name}
              titleTitle={p.id}
              openLabel={t(`查看「${name}」详情`, `Open details for "${name}"`)}
              onOpen={() => onOpen(p)}
              tags={
                <>
                  <PluginTag>{version || "?"}</PluginTag>
                  {market && <PluginTag>@{market}</PluginTag>}
                  {!p.enabled && <PluginTag tone="warn">{t("已停用", "disabled")}</PluginTag>}
                </>
              }
              description={pluginShortDescription(p) || undefined}
              trailing={
                <Switch
                  checked={p.enabled}
                  disabled={disabled}
                  label={t(
                    `${p.enabled ? "停用" : "启用"}「${name}」`,
                    `${p.enabled ? "Disable" : "Enable"} "${name}"`,
                  )}
                  onChange={() => onToggle(p)}
                />
              }
            />
          );
        })}
      </ul>
    </div>
  );
}
