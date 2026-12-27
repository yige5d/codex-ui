// 插件详情：页内视图，不是「弹窗上再开一层弹窗」。
//
// 布局对齐上游 PluginDetailsView：
//   返回 → ID / 标签 → 风险提示 → 组件计数格 → 描述/元信息 → 组件清单 → 底部操作条。
//
// 这里只有「改这个插件」的动作（安装或卸载），没有启停：启停属于已安装列表行上的
// Switch，不在详情页出现第二次。组件清单必须展示：插件能带 hooks、MCP server 与
// 定时任务，安装前先看清它要做什么。

import type { ReactNode } from "react";
import { useT } from "../../../lib/i18n";
import {
  pluginComponentSummary,
  pluginDisplayName,
  pluginInstallBlockReason,
  pluginLongDescription,
  pluginMarketplaceName,
  pluginSourceLabel,
  pluginVersion,
  safeExternalUrl,
} from "../../../lib/codexPlugins";
import { Button } from "../../common/Button";
import { IconAlert, IconChevronLeft, IconExternal, IconRefresh, IconTrash } from "../../common/Icons";
import type { CodexPlugin, CodexPluginDetail } from "../../../transport/types";
import { PluginTag } from "./PluginRow";

export function PluginDetailsView({
  detail,
  loading,
  error,
  installed,
  busy,
  onBack,
  onRetry,
  onInstall,
  onUninstall,
}: {
  detail: CodexPluginDetail | null;
  loading: boolean;
  error: string | null;
  /** 已安装时是列表里那条记录；未安装（从市场点进来）时为 undefined。 */
  installed?: CodexPlugin;
  busy: boolean;
  onBack: () => void;
  onRetry: () => void;
  onInstall: (p: CodexPlugin) => void;
  onUninstall: (p: CodexPlugin) => void;
}) {
  const t = useT();

  if (loading) {
    return (
      <div className="space-y-4 pb-2">
        <div className="flex items-center gap-1.5">
          <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={12} />}>
            {t("返回", "Back")}
          </Button>
        </div>
        <p className="py-6 text-center text-[11px] text-muted">{t("读取中…", "Loading…")}</p>
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="space-y-4 pb-2">
        <div className="flex items-center gap-1.5">
          <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={12} />}>
            {t("返回", "Back")}
          </Button>
        </div>
        <div className="flex flex-wrap items-start justify-between gap-2 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] leading-relaxed text-danger">
          <span className="min-w-0 break-words">{error || t("未找到插件详情", "Plugin details not available")}</span>
          <Button size="sm" variant="ghost" onClick={onRetry} icon={<IconRefresh size={12} />}>
            {t("重试", "Retry")}
          </Button>
        </div>
      </div>
    );
  }

  const p = detail.plugin;
  const current = installed ?? (p.installed ? p : undefined);
  const name = pluginDisplayName(p);
  const description = pluginLongDescription(p, detail.description);
  const version = pluginVersion(p);
  const market = detail.marketplace_name || pluginMarketplaceName(p);
  const source = pluginSourceLabel(p);
  const website = safeExternalUrl(p.interface?.website_url);
  const privacy = safeExternalUrl(p.interface?.privacy_policy_url);
  const terms = safeExternalUrl(p.interface?.terms_of_service_url);
  const block = current ? "" : pluginInstallBlockReason(p);
  const risky = detail.hooks.length > 0 || detail.mcp_servers.length > 0;
  const hasComponents =
    detail.skills.length > 0 ||
    detail.hooks.length > 0 ||
    detail.mcp_servers.length > 0 ||
    detail.apps.length > 0 ||
    detail.scheduled_tasks.length > 0;

  const facts: [string, number][] = [
    [t("技能", "Skills"), detail.skills.length],
    ["Hooks", detail.hooks.length],
    ["MCP server", detail.mcp_servers.length],
    [t("应用", "Apps"), detail.apps.length],
    [t("定时任务", "Scheduled tasks"), detail.scheduled_tasks.length],
  ];

  const meta: [string, string][] = [];
  if (p.interface?.developer_name) meta.push([t("开发者", "Developer"), p.interface.developer_name]);
  if (p.interface?.category) meta.push([t("分类", "Category"), p.interface.category]);
  if (source) meta.push([t("来源", "Source"), source]);
  if (p.install_policy) meta.push([t("安装策略", "Install policy"), p.install_policy]);
  if (p.auth_policy) meta.push([t("认证策略", "Auth policy"), p.auth_policy]);
  if (p.availability && p.availability !== "AVAILABLE") {
    meta.push([t("可用性", "Availability"), p.disabled_reason || p.availability]);
  }

  return (
    <div className="space-y-4 pb-2">
      <div className="flex items-center gap-1.5">
        <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={12} />}>
          {t("返回", "Back")}
        </Button>
      </div>

      <div>
        <h3 className="break-all font-mono text-[14px] font-medium text-ink">{p.id}</h3>
        {name && name !== p.id && <p className="mt-1 break-words text-[12px] font-medium text-ink">{name}</p>}
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
          {current ? (
            <>
              <PluginTag>{version || "?"}</PluginTag>
              {market && <PluginTag>@{market}</PluginTag>}
              <PluginTag tone={current.enabled ? "neutral" : "warn"}>
                {current.enabled ? t("已启用", "enabled") : t("已停用", "disabled")}
              </PluginTag>
            </>
          ) : (
            <>
              {market && <PluginTag>@{market}</PluginTag>}
              <PluginTag>{t("未安装", "not installed")}</PluginTag>
            </>
          )}
        </div>
      </div>

      {risky && (
        <p className="flex items-start gap-1.5 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11px] leading-relaxed text-danger">
          <IconAlert size={12} className="mt-0.5 shrink-0" />
          <span>
            {t(
              "这个插件会执行代码（hooks 或自带 MCP server）：只在信任来源时启用。",
              "This plugin runs code (hooks or bundled MCP servers). Only enable it if you trust the source.",
            )}
          </span>
        </p>
      )}

      {!current && block && (
        <p className="rounded-lg border border-warn/40 bg-warn/10 px-2.5 py-2 text-[11px] leading-relaxed text-warn">
          {block}
        </p>
      )}

      <dl className="grid grid-cols-2 gap-1.5 sm:grid-cols-5">
        {facts.map(([label, n]) => (
          <div key={label} className="rounded-[10px] border border-line bg-panel/60 px-2.5 py-2">
            <dt className="text-[10px] text-faint">{label}</dt>
            <dd className="mt-0.5 text-[13px] text-ink">{n}</dd>
          </div>
        ))}
      </dl>

      {description && (
        <p className="whitespace-pre-wrap break-words text-[11.5px] leading-relaxed text-muted">{description}</p>
      )}

      {(website || privacy || terms) && (
        <div className="flex flex-wrap gap-3 text-[11.5px]">
          {website && (
            <a
              href={website}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-brand hover:underline"
            >
              {t("官网", "Website")} <IconExternal size={11} />
            </a>
          )}
          {privacy && (
            <a
              href={privacy}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-brand hover:underline"
            >
              {t("隐私政策", "Privacy")} <IconExternal size={11} />
            </a>
          )}
          {terms && (
            <a
              href={terms}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-brand hover:underline"
            >
              {t("服务条款", "Terms")} <IconExternal size={11} />
            </a>
          )}
        </div>
      )}

      {detail.marketplace_path && (
        <div className="break-all rounded-[10px] border border-line bg-panel/60 px-2.5 py-1.5 font-mono text-[10px] text-faint">
          {detail.marketplace_path}
        </div>
      )}

      {meta.length > 0 && (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 rounded-[10px] border border-line bg-panel/60 px-2.5 py-2 text-[11px]">
          {meta.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-faint">{label}</dt>
              <dd className="break-words text-ink">{value}</dd>
            </div>
          ))}
        </dl>
      )}

      {((p.interface?.capabilities?.length ?? 0) > 0 || p.keywords.length > 0) && (
        <div className="flex flex-wrap gap-1">
          {p.interface?.capabilities?.map((c) => (
            <PluginTag key={`cap:${c}`} tone="brand">
              {c}
            </PluginTag>
          ))}
          {p.keywords.map((k) => (
            <PluginTag key={`kw:${k}`}>{k}</PluginTag>
          ))}
        </div>
      )}

      <section className="rounded-[10px] border border-line bg-panel/60 p-3">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-[12px] font-medium text-ink">{t("组件清单", "Inventory")}</h3>
          {pluginComponentSummary(detail) && (
            <span className="text-[10.5px] text-faint">{pluginComponentSummary(detail)}</span>
          )}
        </div>
        {!hasComponents ? (
          <p className="mt-2 text-[11.5px] text-muted">
            {t(
              "该插件没有声明技能、hooks、MCP servers、apps 或定时任务。",
              "This plugin declares no skills, hooks, MCP servers, apps, or scheduled tasks.",
            )}
          </p>
        ) : (
          <div className="mt-2 space-y-3 text-[11.5px]">
            {detail.skills.length > 0 && (
              <ComponentGroup title={t("技能", "Skills")}>
                {detail.skills.map((sk) => (
                  <li key={sk.name} className="break-words">
                    <span className="font-mono text-[11px] text-ink">{sk.name}</span>
                    {!sk.enabled && <span className="ml-1.5 text-[10.5px] text-warn">{t("已停用", "disabled")}</span>}
                    {sk.description && <span className="text-muted"> — {sk.description}</span>}
                  </li>
                ))}
              </ComponentGroup>
            )}
            {detail.hooks.length > 0 && (
              <ComponentGroup title="Hooks">
                {detail.hooks.map((h) => (
                  <li key={h.key} className="break-words">
                    <span className="font-mono text-[11px] text-ink">{h.key}</span>
                    <span className="text-muted"> — {h.event_name}</span>
                  </li>
                ))}
              </ComponentGroup>
            )}
            {detail.mcp_servers.length > 0 && (
              <ComponentGroup title="MCP servers">
                {detail.mcp_servers.map((server) => (
                  <li key={server} className="break-words font-mono text-[11px] text-ink">
                    {server}
                  </li>
                ))}
              </ComponentGroup>
            )}
            {detail.apps.length > 0 && (
              <ComponentGroup title={t("应用", "Apps")}>
                {detail.apps.map((app) => (
                  <li key={app.id} className="break-words">
                    <span className="text-ink">{app.name || app.id}</span>
                    {app.category && <span className="text-faint"> · {app.category}</span>}
                    {app.description && <span className="text-muted"> — {app.description}</span>}
                  </li>
                ))}
              </ComponentGroup>
            )}
            {detail.scheduled_tasks.length > 0 && (
              <ComponentGroup title={t("定时任务", "Scheduled tasks")}>
                {detail.scheduled_tasks.map((task) => (
                  <li key={task.key} className="break-words">
                    <span className="font-mono text-[11px] text-ink">{task.name || task.key}</span>
                  </li>
                ))}
              </ComponentGroup>
            )}
          </div>
        )}
      </section>

      <div className="flex flex-wrap items-center gap-1.5 border-t border-line pt-3">
        {current ? (
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={() => onUninstall(current)}
            icon={<IconTrash size={12} />}
          >
            {t("卸载", "Uninstall")}
          </Button>
        ) : (
          <Button
            size="sm"
            variant="secondary"
            disabled={busy || Boolean(block)}
            onClick={() => onInstall(p)}
            title={block || undefined}
          >
            {t("安装", "Install")}
          </Button>
        )}
      </div>
    </div>
  );
}

function ComponentGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h4 className="mb-1 text-[10.5px] font-medium text-muted">{title}</h4>
      <ul className="space-y-0.5 pl-3">{children}</ul>
    </div>
  );
}
