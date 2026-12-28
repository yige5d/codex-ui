// 「插件」整页视图：Codex 原生插件管理（marketplace / 已安装 / 详情）。
//
// 三条面向用户的约束：
//   1. 插件能带 hooks、MCP 进程与技能，安装/启停/卸载与市场变更都要先确认；
//   2. 插件在会话启动时加载：变更后提示「重开对话后生效」，不自动重启会话；
//   3. 写操作走后端单槽后台任务，这里轮询 job 状态再刷新列表。
//
// 不照搬旧 Claude 版的 user/project/local 作用域：Codex 插件装在 CODEX_HOME，
// 没有项目级安装作用域；市场也只列用户级来源。视觉与组件结构与上游插件页对齐
// （共享 PluginRow、收起的市场来源面板、专用安装确认弹窗、上游骨架的详情页），
// 但保留 Codex 的真实能力：市场行可点开详情、可选 Git ref、组件计数格。

import { useEffect, useMemo, useState } from "react";
import { useT } from "../../lib/i18n";
import { pluginDisplayName, pluginMarketplaceName } from "../../lib/codexPlugins";
import { useCodexPluginStore } from "../../store/useCodexPluginStore";
import type { CodexPlugin, CodexPluginJob } from "../../transport/types";
import { Button } from "../common/Button";
import { askConfirm } from "../common/SystemDialogs";
import { IconAlert, IconCheck, IconRefresh } from "../common/Icons";
import { FEATURE_PAGE_MAX_W, PageShell } from "./FeaturePage";
import { InstallDialog } from "./plugins/InstallDialog";
import { InstalledTab } from "./plugins/InstalledTab";
import { MarketTab } from "./plugins/MarketTab";
import { PluginDetailsView } from "./plugins/PluginDetailsView";

type Tab = "installed" | "market";

function jobLabels(kind: string, t: (zh: string, en: string) => string): { running: string; done: string } {
  const map: Record<string, [{ running: string; done: string }, { running: string; done: string }]> = {
    install: [{ running: "正在安装插件", done: "插件已安装" }, { running: "Installing plugin", done: "Plugin installed" }],
    uninstall: [{ running: "正在卸载插件", done: "插件已卸载" }, { running: "Uninstalling plugin", done: "Plugin uninstalled" }],
    enable: [{ running: "正在启用插件", done: "插件已启用" }, { running: "Enabling plugin", done: "Plugin enabled" }],
    disable: [{ running: "正在停用插件", done: "插件已停用" }, { running: "Disabling plugin", done: "Plugin disabled" }],
    "marketplace-add": [{ running: "正在添加市场", done: "市场已添加" }, { running: "Adding marketplace", done: "Marketplace added" }],
    "marketplace-remove": [{ running: "正在移除市场", done: "市场已移除" }, { running: "Removing marketplace", done: "Marketplace removed" }],
    "marketplace-upgrade": [{ running: "正在刷新市场", done: "市场已刷新" }, { running: "Refreshing marketplace", done: "Marketplace refreshed" }],
  };
  const hit = map[kind];
  return hit ? { running: t(hit[0].running, hit[1].running), done: t(hit[0].done, hit[1].done) } : { running: kind, done: kind };
}

function detailRefOf(p: CodexPlugin) {
  const marketplacePath = p.marketplace_path || undefined;
  return {
    pluginName: p.name,
    marketplacePath,
    remoteMarketplaceName: marketplacePath ? undefined : p.marketplace_name || pluginMarketplaceName(p) || undefined,
  };
}

export function PluginsSettings({
  onClose,
  onOpenSidebar,
}: {
  /** 当前工作区（保留 props 形状与其它功能区页一致；插件本身是用户级）。 */
  cwd?: string;
  onClose?: () => void;
  onOpenSidebar?: () => void;
}) {
  const t = useT();
  const data = useCodexPluginStore((s) => s.data);
  const loaded = useCodexPluginStore((s) => s.loaded);
  const loading = useCodexPluginStore((s) => s.loading);
  const refreshing = useCodexPluginStore((s) => s.refreshing);
  const busy = useCodexPluginStore((s) => s.busy);
  const error = useCodexPluginStore((s) => s.error);
  const job = useCodexPluginStore((s) => s.job);
  const search = useCodexPluginStore((s) => s.search);
  const detail = useCodexPluginStore((s) => s.detail);
  const detailTarget = useCodexPluginStore((s) => s.detailTarget);
  const detailLoading = useCodexPluginStore((s) => s.detailLoading);
  const detailError = useCodexPluginStore((s) => s.detailError);
  const load = useCodexPluginStore((s) => s.load);
  const install = useCodexPluginStore((s) => s.install);
  const uninstall = useCodexPluginStore((s) => s.uninstall);
  const setEnabled = useCodexPluginStore((s) => s.setEnabled);
  const marketplaceAdd = useCodexPluginStore((s) => s.marketplaceAdd);
  const marketplaceRemove = useCodexPluginStore((s) => s.marketplaceRemove);
  const marketplaceUpgrade = useCodexPluginStore((s) => s.marketplaceUpgrade);
  const setSearchQuery = useCodexPluginStore((s) => s.setSearchQuery);
  const loadMoreSearch = useCodexPluginStore((s) => s.loadMoreSearch);
  const openDetail = useCodexPluginStore((s) => s.openDetail);
  const closeDetail = useCodexPluginStore((s) => s.closeDetail);
  const setError = useCodexPluginStore((s) => s.setError);

  const [tab, setTab] = useState<Tab>("installed");
  const [installTarget, setInstallTarget] = useState<CodexPlugin | null>(null);

  useEffect(() => {
    void load(false);
  }, [load]);

  const running = job?.phase === "running";
  const actionDisabled = busy || running;
  const installed = data.installed;
  const installedByID = useMemo(() => new Map(installed.map((p) => [p.id, p])), [installed]);

  const askInstall = (p: CodexPlugin) => {
    setInstallTarget(p);
  };

  const confirmInstall = () => {
    if (!installTarget) return;
    const ref = detailRefOf(installTarget);
    void install(installTarget.name, ref.marketplacePath, ref.remoteMarketplaceName);
    setInstallTarget(null);
  };

  const confirmUninstall = async (p: CodexPlugin) => {
    const name = pluginDisplayName(p);
    const ok = await askConfirm({
      title: t(`卸载插件「${name}」？`, `Uninstall plugin "${name}"?`),
      message: t(
        "会卸载插件并删除它的本地缓存；配置里的启用状态可能保留。重开对话后生效。",
        "The plugin and its local cache are removed; its enable override in config may remain. Reopen conversations to apply.",
      ),
      danger: true,
      confirmText: t("卸载", "Uninstall"),
    });
    if (ok) await uninstall(p.id);
  };

  const confirmToggle = async (p: CodexPlugin, next?: boolean) => {
    const target = next ?? !p.enabled;
    const name = pluginDisplayName(p);
    const ok = await askConfirm({
      title: target
        ? t(`启用插件「${name}」？`, `Enable plugin "${name}"?`)
        : t(`停用插件「${name}」？`, `Disable plugin "${name}"?`),
      message: t(
        "启用状态写入 Codex 的 config.toml；插件的 hooks / MCP / 技能会在重开对话后加载或移除。",
        "The enabled state is written to Codex's config.toml; hooks, MCP servers, and skills load or disappear after reopening conversations.",
      ),
      confirmText: target ? t("启用", "Enable") : t("停用", "Disable"),
    });
    if (ok) await setEnabled(p.id, target);
  };

  const confirmRemoveMarketplace = async (name: string, path?: string) => {
    const ok = await askConfirm({
      title: t(`移除市场「${name}」？`, `Remove marketplace "${name}"?`),
      message: t(
        `只移除市场来源注册，不会自动卸载已安装的插件。\n来源：${path || name}`,
        `Only the marketplace source registration is removed; installed plugins stay installed.\nSource: ${path || name}`,
      ),
      danger: true,
      confirmText: t("移除", "Remove"),
    });
    if (ok) await marketplaceRemove(name);
  };

  const confirmUpgradeMarketplace = async (name: string) => {
    const ok = await askConfirm({
      title: t(`刷新市场「${name}」？`, `Refresh marketplace "${name}"?`),
      message: t(
        "刷新会访问配置的 Git 来源并更新本地市场快照，需要网络连接。",
        "Refreshing visits configured Git sources and updates local marketplace snapshots; network access is required.",
      ),
      confirmText: t("刷新", "Refresh"),
    });
    if (ok) await marketplaceUpgrade(name);
  };

  const addMarketplace = async (rawSource: string, rawRef: string): Promise<boolean> => {
    const src = rawSource.trim();
    if (!src) return false;
    if (!src.startsWith("/")) {
      const ok = await askConfirm({
        title: t("添加非本地插件市场？", "Add non-local marketplace?"),
        message: t(
          `Codex 会从下面这个来源拉取市场内容，请确认地址可信：\n${src}`,
          `Codex will fetch marketplace contents from this source; confirm it is trustworthy:\n${src}`,
        ),
        confirmText: t("继续添加", "Add"),
      });
      if (!ok) return false;
    }
    return await marketplaceAdd(src, rawRef.trim());
  };

  const browsePlugins = useMemo(() => {
    const out: CodexPlugin[] = [];
    for (const m of data.marketplaces) {
      for (const p of m.plugins) out.push(p);
    }
    return out;
  }, [data.marketplaces]);

  const openPluginDetail = (p: CodexPlugin) => {
    void openDetail(detailRefOf(p));
  };

  return (
    <PageShell
      title={t("插件", "Plugins")}
      onClose={onClose}
      onOpenSidebar={onOpenSidebar}
      actions={
        <Button
          size="sm"
          variant="secondary"
          disabled={loading || refreshing || actionDisabled}
          onClick={() => void load(true)}
          icon={<IconRefresh size={13} />}
          aria-label={t("刷新插件", "Refresh plugins")}
        >
          {refreshing ? t("刷新中…", "Refreshing…") : t("刷新", "Refresh")}
        </Button>
      }
    >
      <div className="dsh-scroll h-full overflow-y-auto px-4 pb-[calc(var(--codexui-safe-bottom)+24px)] pt-1 md:pl-8 md:pr-8">
        <div className={`mx-auto w-full ${FEATURE_PAGE_MAX_W}`}>
          {detail || detailLoading || detailError ? (
            <PluginDetailsView
              detail={detail}
              loading={detailLoading}
              error={detailError}
              installed={detail ? installedByID.get(detail.plugin.id) : undefined}
              busy={actionDisabled}
              onBack={() => closeDetail()}
              onRetry={() => {
                if (detailTarget) void openDetail(detailTarget);
              }}
              onInstall={askInstall}
              onUninstall={confirmUninstall}
            />
          ) : (
            <>
              <div role="tablist" aria-label={t("插件", "Plugins")} className="flex items-end gap-5 border-b border-line">
                {(
                  [
                    ["installed", t("已安装", "Installed")],
                    ["market", t("插件市场", "Marketplace")],
                  ] as const
                ).map(([key, label]) => {
                  const active = tab === key;
                  return (
                    <button
                      key={key}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      onClick={() => setTab(key)}
                      className={`relative -mb-px shrink-0 border-b-2 pb-2 pt-1.5 text-[13px] transition ${
                        active ? "border-ink font-medium text-ink" : "border-transparent text-muted hover:text-ink"
                      }`}
                    >
                      {label}
                      {key === "installed" && installed.length > 0 && (
                        <span className="ml-1.5 text-[11px] font-normal text-faint">{installed.length}</span>
                      )}
                    </button>
                  );
                })}
              </div>

              <div className="pt-4">
                {!loaded && !error && (
                  <p className="py-2 text-[12px] text-muted">{t("读取插件状态…", "Loading plugin state…")}</p>
                )}

                {error && (
                  <div className="mb-3 flex flex-wrap items-start justify-between gap-2 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] leading-relaxed text-danger">
                    <span className="min-w-0 break-words">{error}</span>
                    <div className="flex shrink-0 gap-1">
                      <Button size="sm" variant="ghost" onClick={() => setError(null)}>
                        {t("关闭", "Dismiss")}
                      </Button>
                      <Button size="sm" variant="ghost" onClick={() => void load(false)} icon={<IconRefresh size={12} />}>
                        {t("重试", "Retry")}
                      </Button>
                    </div>
                  </div>
                )}

                {data.marketplace_load_errors.length > 0 && (
                  <div className="mb-3 rounded-lg border border-warn/40 bg-warn/10 px-2.5 py-2 text-[11.5px] leading-relaxed text-warn">
                    <p className="font-medium">{t("部分市场加载失败", "Some marketplaces failed to load")}</p>
                    <ul className="mt-1 space-y-0.5">
                      {data.marketplace_load_errors.map((e, i) => (
                        <li key={`${e.marketplace_path}:${i}`} className="break-words">
                          <span className="font-mono text-[10.5px]">{e.marketplace_path}</span>：{e.message}
                        </li>
                      ))}
                    </ul>
                  </div>
                )}

                {job && <JobBanner job={job} t={t} />}

                {tab === "installed" ? (
                  <InstalledTab
                    installed={installed}
                    loaded={loaded}
                    disabled={actionDisabled}
                    onOpen={openPluginDetail}
                    onToggle={(p) => void confirmToggle(p)}
                  />
                ) : (
                  <MarketTab
                    marketplaces={data.marketplaces}
                    browsePlugins={browsePlugins}
                    installedByID={installedByID}
                    search={search}
                    disabled={actionDisabled}
                    onSearch={setSearchQuery}
                    onLoadMore={() => void loadMoreSearch()}
                    onOpen={openPluginDetail}
                    onInstall={askInstall}
                    onUpgrade={(name) => void confirmUpgradeMarketplace(name)}
                    onRemove={(name, path) => void confirmRemoveMarketplace(name, path)}
                    onAddMarketplace={addMarketplace}
                  />
                )}

                <p className="mt-5 border-t border-line pt-3 text-[11px] leading-relaxed text-faint">
                  {t(
                    "插件在会话启动时加载：安装、卸载、启用/停用或切换市场后，请重开相关对话使其生效。",
                    "Plugins load when a conversation starts. After installing, uninstalling, enabling/disabling, or switching marketplaces, reopen affected conversations.",
                  )}
                </p>
              </div>
            </>
          )}
        </div>
      </div>

      {installTarget && (
        <InstallDialog
          key={installTarget.id}
          target={installTarget}
          busy={actionDisabled}
          onClose={() => setInstallTarget(null)}
          onConfirm={confirmInstall}
        />
      )}
    </PageShell>
  );
}

function JobBanner({ job, t }: { job: CodexPluginJob; t: (zh: string, en: string) => string }) {
  const labels = jobLabels(job.kind, t);
  const tone =
    job.phase === "error"
      ? "border-danger/40 bg-danger/5 text-danger"
      : job.phase === "running"
        ? "border-line bg-panel-strong text-muted"
        : "border-line bg-panel-strong text-muted";
  return (
    <div role="status" className={`mb-3 rounded-lg border px-2.5 py-2 text-[11.5px] leading-relaxed ${tone}`}>
      <div className="flex items-start gap-1.5">
        {job.phase === "error" ? (
          <IconAlert size={13} className="mt-0.5 shrink-0" />
        ) : job.phase === "done" ? (
          <IconCheck size={13} className="mt-0.5 shrink-0 text-brand" />
        ) : (
          <IconRefresh size={13} className="mt-0.5 shrink-0 animate-spin" />
        )}
        <div className="min-w-0 flex-1">
          <p className="break-words">
            {job.phase === "running"
              ? `${labels.running}${job.target ? ` · ${job.target}` : ""}…`
              : job.phase === "error"
                ? `${labels.running}${t("失败", " failed")}${job.target ? ` · ${job.target}` : ""}：${job.error || t("未知错误", "Unknown error")}`
                : `${job.message || labels.done}${job.target && !job.message ? ` · ${job.target}` : ""}`}
          </p>
          {job.warning && <p className="mt-1 text-warn">{job.warning}</p>}
          {job.phase === "done" && job.apps_needing_auth && job.apps_needing_auth.length > 0 && (
            <div className="mt-1.5 rounded-md border border-warn/40 bg-warn/10 px-2 py-1.5 text-warn">
              <p>{t("以下应用仍需在 Codex 中完成授权：", "These apps still need authorization in Codex:")}</p>
              <ul className="mt-0.5 list-inside list-disc">
                {job.apps_needing_auth.map((app) => (
                  <li key={app.id} className="break-words">
                    {app.name || app.id}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
