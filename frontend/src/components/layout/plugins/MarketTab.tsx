// 「插件 → 市场」：从已注册的 Codex marketplace 里挑插件装上。
//
// 对齐上游 MarketTab 的布局：
//   - 工具条只有两个控件：搜索框与「市场来源（N）」按钮；
//   - 市场来源默认收起，展开后原位给「添加市场 + 逐个刷新/移除」；
//   - 市场行与已安装行共用 PluginRow；Codex 的 plugin/read 可用，所以市场行也点得进详情。
//
// 添加来源保留两个 Codex 能力：本地绝对路径 / owner/repo / Git URL，以及可选 Git ref。
// 非本地来源是否二次确认由调用方（PluginsSettings）负责。

import { useState } from "react";
import { useT } from "../../../lib/i18n";
import { NO_AUTOFILL } from "../../../lib/autofill";
import {
  pluginDisplayName,
  pluginInstallBlockReason,
  pluginShareRemoteID,
  pluginShortDescription,
} from "../../../lib/codexPlugins";
import { Button } from "../../common/Button";
import { IconChevronDown, IconPlus, IconRefresh, IconSearch, IconTrash } from "../../common/Icons";
import type {
  CodexPlugin,
  CodexPluginMarketplace,
  CodexPluginSearchItem,
} from "../../../transport/types";
import { PluginRow, PluginTag } from "./PluginRow";

interface SearchState {
  query: string;
  items: CodexPluginSearchItem[];
  loading: boolean;
  loadingMore: boolean;
  cursor: string;
  error: string | null;
}

export function MarketTab({
  marketplaces,
  browsePlugins,
  installedByID,
  search,
  disabled,
  onSearch,
  onLoadMore,
  onOpen,
  onInstall,
  onCheckout,
  onUpgrade,
  onRemove,
  onAddMarketplace,
}: {
  marketplaces: CodexPluginMarketplace[];
  browsePlugins: CodexPlugin[];
  installedByID: Map<string, CodexPlugin>;
  search: SearchState;
  disabled: boolean;
  onSearch: (q: string) => void;
  onLoadMore: () => void;
  onOpen: (p: CodexPlugin) => void;
  onInstall: (p: CodexPlugin) => void;
  onCheckout: (p: CodexPlugin) => void;
  onUpgrade: (name: string) => void;
  onRemove: (name: string, path?: string) => void;
  onAddMarketplace: (source: string, ref: string) => Promise<boolean>;
}) {
  const t = useT();
  const [source, setSource] = useState("");
  const [gitRef, setGitRef] = useState("");
  const [showSources, setShowSources] = useState(false);

  const searching = search.query.trim() !== "";
  const originByName = new Map(marketplaces.map((m) => [m.name, (m.origin || "user").trim() || "user"]));
  const originLabel = (origin: string) => {
    if (origin === "workspace") return t("工作区", "Workspace");
    if (origin === "shared") return t("共享给我", "Shared with me");
    return t("用户级", "User");
  };

  const addMarketplace = () => {
    const src = source.trim();
    if (!src) return;
    void onAddMarketplace(src, gitRef.trim()).then((ok) => {
      if (ok) {
        setSource("");
        setGitRef("");
      }
    });
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-1.5">
        <label className="relative min-w-[11rem] flex-1">
          <IconSearch size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-faint" />
          <input
            {...NO_AUTOFILL}
            type="search"
            value={search.query}
            onChange={(e) => onSearch(e.target.value)}
            placeholder={t("搜索插件名或说明", "Search plugins")}
            aria-label={t("搜索插件名或说明", "Search plugins")}
            className="w-full rounded-[10px] border border-line-strong bg-canvas py-1.5 pl-8 pr-2.5 text-[12px] text-ink outline-none transition placeholder:text-faint focus:border-brand/60"
          />
        </label>
        <Button
          size="sm"
          variant="secondary"
          onClick={() => setShowSources((v) => !v)}
          aria-expanded={showSources}
          icon={<IconChevronDown size={12} className={`transition-transform ${showSources ? "rotate-180" : ""}`} />}
        >
          {t(`市场来源（${marketplaces.length}）`, `Marketplace sources (${marketplaces.length})`)}
        </Button>
      </div>

      {showSources && (
        <div className="rounded-xl border border-line bg-panel/40 p-3">
          <div className="flex flex-wrap items-center gap-1.5">
            <input
              {...NO_AUTOFILL}
              className="min-w-[12rem] flex-1 rounded-[10px] border border-line-strong bg-canvas px-2.5 py-1.5 font-mono text-[12px] text-ink outline-none transition placeholder:text-faint focus:border-brand/60"
              value={source}
              onChange={(e) => setSource(e.target.value)}
              placeholder={t("例如 /vol1/plugins/market 或 owner/repo", "e.g. /vol1/plugins/market or owner/repo")}
              aria-label={t("市场来源", "Marketplace source")}
            />
            <Button
              size="sm"
              variant="secondary"
              disabled={disabled || !source.trim()}
              onClick={addMarketplace}
              icon={<IconPlus size={12} />}
            >
              {t("添加", "Add")}
            </Button>
          </div>
          <div className="mt-1.5 flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
            <p className="text-[10.5px] leading-relaxed text-faint">
              {t(
                "可以填本地绝对路径、owner/repo（自动补成 https）或 Git URL。",
                "Use an absolute local path, owner/repo (expanded to https), or a Git URL.",
              )}
            </p>
            <label className="flex items-center gap-1.5 text-[10.5px] text-faint">
              <span className="shrink-0">{t("Git ref（可选）", "Git ref (optional)")}</span>
              <input
                {...NO_AUTOFILL}
                className="w-24 rounded-md border border-line-strong bg-canvas px-1.5 py-0.5 font-mono text-[10.5px] text-ink outline-none transition placeholder:text-faint focus:border-brand/60"
                value={gitRef}
                onChange={(e) => setGitRef(e.target.value)}
                placeholder="main"
                aria-label={t("Git ref（可选）", "Git ref (optional)")}
              />
            </label>
          </div>
          {marketplaces.length > 0 && (
            <ul className="mt-2 divide-y divide-line">
              {marketplaces.map((m) => {
                const origin = (m.origin || "user").trim() || "user";
                const removable = origin === "user";
                return (
                  <li key={m.name} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
                    <div className="min-w-0">
                      <span className="font-mono text-[12px] text-ink">{m.name}</span>
                      {m.display_name && m.display_name !== m.name && (
                        <span className="ml-1.5 text-[10.5px] text-muted">{m.display_name}</span>
                      )}
                      <span className="ml-1.5">
                        <PluginTag tone={origin === "user" ? "neutral" : "brand"}>{originLabel(origin)}</PluginTag>
                      </span>
                      {m.path && (
                        <div className="truncate font-mono text-[10px] text-faint" title={m.path}>
                          {m.path}
                        </div>
                      )}
                    </div>
                    {removable ? (
                      <div className="flex shrink-0 items-center gap-0.5">
                        <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onUpgrade(m.name)}>
                          {t("刷新", "Refresh")}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={disabled}
                          onClick={() => onRemove(m.name, m.path)}
                          icon={<IconTrash size={12} />}
                          aria-label={t(`移除市场「${m.name}」`, `Remove marketplace "${m.name}"`)}
                        >
                          {""}
                        </Button>
                      </div>
                    ) : (
                      <span className="shrink-0 text-[10px] text-faint">
                        {origin === "workspace"
                          ? t("随工作区发现", "Discovered from workspace")
                          : t("远程共享目录", "Remote shared catalog")}
                      </span>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}

      {search.error && (
        <div className="rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] text-danger">
          {search.error}
        </div>
      )}

      {searching ? (
        search.loading && search.items.length === 0 ? (
          <p className="py-10 text-center text-[12px] text-muted">{t("读取中…", "Loading…")}</p>
        ) : search.items.length === 0 && !search.error ? (
          <p className="py-10 text-center text-[12px] text-muted">
            {t(`没有匹配「${search.query.trim()}」的插件。`, `No plugins match “${search.query.trim()}”.`)}
          </p>
        ) : (
          <>
            <ul>
              {search.items.map((item) => (
                <MarketRow
                  key={`search:${item.marketplace_name}:${item.plugin.id}`}
                  plugin={item.plugin}
                  marketplaceName={item.marketplace_name}
                  origin={originByName.get(item.marketplace_name) || "user"}
                  installed={item.plugin.installed || installedByID.has(item.plugin.id)}
                  disabled={disabled}
                  onOpen={onOpen}
                  onInstall={onInstall}
                  onCheckout={onCheckout}
                />
              ))}
            </ul>
            {search.cursor && (
              <div className="pt-1 text-center">
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={disabled || search.loadingMore}
                  onClick={onLoadMore}
                  icon={<IconRefresh size={12} />}
                >
                  {search.loadingMore ? t("读取中…", "Loading…") : t("加载更多", "Show more")}
                </Button>
              </div>
            )}
          </>
        )
      ) : browsePlugins.length === 0 ? (
        marketplaces.length === 0 ? (
          <div className="py-14 text-center">
            <p className="text-[13px] font-medium text-ink">{t("还没配置插件市场", "No marketplace configured yet")}</p>
            <p className="mx-auto mt-1 max-w-sm text-[11.5px] leading-relaxed text-muted">
              {t(
                "展开上方「市场来源」，添加本地路径或 Git 仓库后，这里会列出可安装的插件。",
                "Open “Marketplace sources” above and add a local path or Git repository to list installable plugins.",
              )}
            </p>
          </div>
        ) : (
          <p className="py-10 text-center text-[12px] text-muted">
            {t("当前市场里没有可用插件。", "There are no plugins in the current marketplaces.")}
          </p>
        )
      ) : (
        <ul>
          {browsePlugins.map((p) => {
            const marketplaceName = p.marketplace_name || "";
            const origin = originByName.get(marketplaceName) || "user";
            return (
              <MarketRow
                key={`browse:${marketplaceName}:${p.id}`}
                plugin={p}
                marketplaceName={marketplaceName}
                origin={origin}
                installed={p.installed || installedByID.has(p.id)}
                disabled={disabled}
                onOpen={onOpen}
                onInstall={onInstall}
                onCheckout={onCheckout}
              />
            );
          })}
        </ul>
      )}
    </div>
  );
}

function MarketRow({
  plugin,
  marketplaceName,
  origin,
  installed,
  disabled,
  onOpen,
  onInstall,
  onCheckout,
}: {
  plugin: CodexPlugin;
  marketplaceName: string;
  origin?: string;
  installed: boolean;
  disabled: boolean;
  onOpen: (p: CodexPlugin) => void;
  onInstall: (p: CodexPlugin) => void;
  onCheckout: (p: CodexPlugin) => void;
}) {
  const t = useT();
  const name = pluginDisplayName(plugin);
  const block = installed ? "" : pluginInstallBlockReason(plugin);
  const short = pluginShortDescription(plugin);
  const remoteID = pluginShareRemoteID(plugin);
  const shared = origin === "shared";
  const description =
    short || (!installed && block) ? (
      <>
        {short && <span>{short}</span>}
        {!installed && block && <span className={`block text-warn ${short ? "mt-1" : ""}`}>{block}</span>}
      </>
    ) : undefined;

  return (
    <PluginRow
      title={name}
      titleTitle={plugin.id}
      openLabel={t(`查看「${name}」详情`, `Open details for "${name}"`)}
      onOpen={() => onOpen(plugin)}
      tags={
        <>
          {marketplaceName && <PluginTag>@{marketplaceName}</PluginTag>}
          {shared && <PluginTag tone="brand">{t("共享给我", "Shared with me")}</PluginTag>}
          {installed && <PluginTag tone="brand">{t("已安装", "installed")}</PluginTag>}
        </>
      }
      description={description}
      trailing={
        shared && remoteID ? (
          <>
            <Button
              size="sm"
              variant="ghost"
              disabled={disabled}
              onClick={() => onCheckout(plugin)}
            >
              {t("检出", "Check out")}
            </Button>
            {!installed && (
              <Button
                size="sm"
                variant="secondary"
                disabled={disabled || Boolean(block)}
                onClick={() => onInstall(plugin)}
                title={block || undefined}
              >
                {t("安装", "Install")}
              </Button>
            )}
          </>
        ) : installed ? undefined : (
          <Button
            size="sm"
            variant="secondary"
            disabled={disabled || Boolean(block)}
            onClick={() => onInstall(plugin)}
            title={block || undefined}
          >
            {t("安装", "Install")}
          </Button>
        )
      }
    />
  );
}
