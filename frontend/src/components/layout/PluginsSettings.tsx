// 「插件」整页视图：Codex 原生插件管理（marketplace / 已安装 / 详情）。
//
// 三条面向用户的约束：
//   1. 插件能带 hooks、MCP 进程与技能，安装/启停/卸载与市场变更都要先确认；
//   2. 插件在会话启动时加载：变更后提示「重开对话后生效」，不自动重启会话；
//   3. 写操作走后端单槽后台任务，这里轮询 job 状态再刷新列表。
//
// 不照搬旧 Claude 版的 user/project/local 作用域：Codex 插件装在 CODEX_HOME，
// 没有项目级安装作用域；市场也只列用户级来源。

import { useEffect, useMemo, useState, type ReactNode } from "react";
import { NO_AUTOFILL } from "../../lib/autofill";
import { useT } from "../../lib/i18n";
import {
  pluginComponentSummary,
  pluginDisplayName,
  pluginInstallBlockReason,
  pluginLongDescription,
  pluginMarketplaceName,
  pluginShortDescription,
  pluginSourceLabel,
  pluginVersion,
  safeExternalUrl,
} from "../../lib/codexPlugins";
import { useCodexPluginStore } from "../../store/useCodexPluginStore";
import type { CodexPlugin, CodexPluginDetail, CodexPluginJob } from "../../transport/types";
import { Button } from "../common/Button";
import { Dialog } from "../common/Dialog";
import { Switch } from "../common/Switch";
import { askConfirm } from "../common/SystemDialogs";
import {
  IconAlert,
  IconCheck,
  IconChevronLeft,
  IconExternal,
  IconInfo,
  IconPlugin,
  IconPlus,
  IconRefresh,
  IconSearch,
  IconTrash,
} from "../common/Icons";
import { PageShell } from "./FeaturePage";
import { SETTINGS_INPUT } from "./settings/Section";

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
  const [addOpen, setAddOpen] = useState(false);
  const [source, setSource] = useState("");
  const [gitRef, setGitRef] = useState("");
  const [addError, setAddError] = useState("");

  useEffect(() => {
    void load(false);
  }, [load]);

  const running = job?.phase === "running";
  const actionDisabled = busy || running;
  const installed = data.installed;
  const installedByID = useMemo(() => new Map(installed.map((p) => [p.id, p])), [installed]);

  const confirmInstall = async (p: CodexPlugin) => {
    const name = pluginDisplayName(p);
    const src = pluginSourceLabel(p);
    const ok = await askConfirm({
      title: t(`安装插件「${name}」？`, `Install plugin "${name}"?`),
      message: t(
        `插件可能包含可执行的 hooks、MCP 进程或技能，请确认来源可信。安装后需要重开对话才会生效。\n来源：${src || p.id}`,
        `Plugins can contain executable hooks, MCP processes, or skills. Only install from sources you trust; reopen conversations after installing.\nSource: ${src || p.id}`,
      ),
      confirmText: t("安装", "Install"),
    });
    if (!ok) return;
    const ref = detailRefOf(p);
    await install(p.name, ref.marketplacePath, ref.remoteMarketplaceName);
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

  const confirmUpgradeMarketplace = async (name?: string) => {
    const ok = await askConfirm({
      title: name
        ? t(`刷新市场「${name}」？`, `Refresh marketplace "${name}"?`)
        : t("刷新全部市场？", "Refresh all marketplaces?"),
      message: t(
        "刷新会访问配置的 Git 来源并更新本地市场快照，需要网络连接。",
        "Refreshing visits configured Git sources and updates local marketplace snapshots; network access is required.",
      ),
      confirmText: t("刷新", "Refresh"),
    });
    if (ok) await marketplaceUpgrade(name);
  };

  const submitAddMarketplace = async () => {
    const src = source.trim();
    if (!src) {
      setAddError(t("请填写市场来源", "Enter a marketplace source"));
      return;
    }
    if (!src.startsWith("/")) {
      const ok = await askConfirm({
        title: t("添加非本地插件市场？", "Add non-local marketplace?"),
        message: t(
          `Codex 会从下面这个来源拉取市场内容，请确认地址可信：\n${src}`,
          `Codex will fetch marketplace contents from this source; confirm it is trustworthy:\n${src}`,
        ),
        confirmText: t("继续添加", "Add"),
      });
      if (!ok) return;
    }
    setAddError("");
    const ok = await marketplaceAdd(src, gitRef.trim());
    if (ok) {
      setAddOpen(false);
      setSource("");
      setGitRef("");
      setTab("market");
    }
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
      <div className="dsh-scroll h-full overflow-y-auto px-4 pb-[calc(var(--codexui-safe-bottom)+24px)] pt-1 md:px-8">
        <div className="mx-auto w-full max-w-3xl">
          {detail || detailLoading || detailError ? (
            <PluginDetailView
              detail={detail}
              loading={detailLoading}
              error={detailError}
              installed={detail ? installedByID.get(detail.plugin.id) : undefined}
              busy={actionDisabled}
              onBack={() => closeDetail()}
              onRetry={() => {
                if (detailTarget) void openDetail(detailTarget);
              }}
              onInstall={confirmInstall}
              onUninstall={confirmUninstall}
              onToggle={confirmToggle}
              t={t}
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
                  <InstalledList
                    installed={installed}
                    loaded={loaded}
                    disabled={actionDisabled}
                    onOpen={openPluginDetail}
                    onToggle={(p) => void confirmToggle(p)}
                    onUninstall={(p) => void confirmUninstall(p)}
                    t={t}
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
                    onInstall={(p) => void confirmInstall(p)}
                    onUpgrade={(name) => void confirmUpgradeMarketplace(name)}
                    onRemove={(name, path) => void confirmRemoveMarketplace(name, path)}
                    onOpenAdd={() => {
                      setAddError("");
                      setAddOpen(true);
                    }}
                    t={t}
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

      <Dialog
        open={addOpen}
        onClose={() => {
          if (!actionDisabled) setAddOpen(false);
        }}
        label={t("添加插件市场", "Add plugin marketplace")}
        title={t("添加插件市场", "Add plugin marketplace")}
        size="md"
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="ghost" size="sm" disabled={actionDisabled} onClick={() => setAddOpen(false)}>
              {t("取消", "Cancel")}
            </Button>
            <Button
              variant="primary"
              size="sm"
              disabled={actionDisabled || !source.trim()}
              onClick={() => void submitAddMarketplace()}
            >
              {t("添加", "Add")}
            </Button>
          </div>
        }
      >
        <div className="space-y-3 text-[12px]">
          <div className="flex items-start gap-1.5 rounded-lg bg-warn/10 px-2.5 py-2 text-[11.5px] leading-relaxed text-warn">
            <IconAlert size={13} className="mt-0.5 shrink-0" />
            <span>
              {t(
                "市场可能包含可执行 hooks、MCP 进程或技能。添加 Git/远程市场会拉取远端内容，请确认来源可信。",
                "Marketplaces can contain executable hooks, MCP processes, or skills. Git/remote sources fetch external content; only add sources you trust.",
              )}
            </span>
          </div>
          <label className="block">
            <span className="mb-1 block text-[11.5px] text-muted">
              {t("来源（本地绝对路径 / owner/repo / Git URL）", "Source (absolute local path / owner/repo / Git URL)")}
            </span>
            <input
              {...NO_AUTOFILL}
              type="text"
              value={source}
              onChange={(e) => {
                setSource(e.target.value);
                setAddError("");
              }}
              placeholder={t("例如 /vol1/plugins/market 或 owner/repo", "e.g. /vol1/plugins/market or owner/repo")}
              className={SETTINGS_INPUT}
            />
          </label>
          <label className="block">
            <span className="mb-1 block text-[11.5px] text-muted">{t("Git ref（可选）", "Git ref (optional)")}</span>
            <input
              {...NO_AUTOFILL}
              type="text"
              value={gitRef}
              onChange={(e) => setGitRef(e.target.value)}
              placeholder="main"
              className={SETTINGS_INPUT}
            />
          </label>
          {addError && <p className="text-[11.5px] text-danger">{addError}</p>}
        </div>
      </Dialog>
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

function InstalledList({
  installed,
  loaded,
  disabled,
  onOpen,
  onToggle,
  onUninstall,
  t,
}: {
  installed: CodexPlugin[];
  loaded: boolean;
  disabled: boolean;
  onOpen: (p: CodexPlugin) => void;
  onToggle: (p: CodexPlugin) => void;
  onUninstall: (p: CodexPlugin) => void;
  t: (zh: string, en: string) => string;
}) {
  if (!loaded) return null;
  if (installed.length === 0) {
    return (
      <div className="py-14 text-center">
        <p className="text-[13px] font-medium text-ink">{t("还没有安装任何插件", "No plugins installed yet")}</p>
        <p className="mx-auto mt-1 max-w-sm text-[11.5px] leading-relaxed text-muted">
          {t(
            "到「插件市场」里选择插件安装。插件可能包含可执行 hooks、MCP 与技能，安装前请先看详情里的组件清单。",
            "Install one from the Marketplace tab. Plugins can include executable hooks, MCP servers, and skills; review the inventory before installing.",
          )}
        </p>
      </div>
    );
  }
  return (
    <ul className="space-y-2">
      {installed.map((p) => {
        const name = pluginDisplayName(p);
        const version = pluginVersion(p);
        const market = pluginMarketplaceName(p);
        const source = pluginSourceLabel(p);
        return (
          <li key={p.id} className="rounded-xl border border-line bg-panel px-3 py-2.5">
            <div className="flex items-start gap-2">
              <div className="min-w-0 flex-1">
                <button
                  type="button"
                  onClick={() => onOpen(p)}
                  className="max-w-full break-words text-left text-[13px] font-medium text-ink hover:text-brand"
                  title={p.id}
                >
                  {name}
                </button>
                <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-muted">
                  <span className="font-mono">{p.id}</span>
                  {version && <span>· v{version}</span>}
                  {market && <span>· @{market}</span>}
                  {!p.enabled && (
                    <span className="rounded bg-warn/15 px-1.5 py-0.5 text-[10.5px] text-warn">
                      {t("已停用", "disabled")}
                    </span>
                  )}
                </div>
                {pluginShortDescription(p) && (
                  <p className="mt-1 line-clamp-2 break-words text-[11.5px] leading-relaxed text-muted">
                    {pluginShortDescription(p)}
                  </p>
                )}
                {source && <p className="mt-1 truncate font-mono text-[10.5px] text-faint">{source}</p>}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <Switch
                  checked={p.enabled}
                  disabled={disabled}
                  label={t(`${p.enabled ? "停用" : "启用"}「${name}」`, `${p.enabled ? "Disable" : "Enable"} "${name}"`)}
                  onChange={() => onToggle(p)}
                />
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={disabled}
                  onClick={() => onUninstall(p)}
                  aria-label={t(`卸载「${name}」`, `Uninstall "${name}"`)}
                  title={t("卸载", "Uninstall")}
                  icon={<IconTrash size={13} />}
                />
              </div>
            </div>
          </li>
        );
      })}
    </ul>
  );
}

function MarketTab({
  marketplaces,
  browsePlugins,
  installedByID,
  search,
  disabled,
  onSearch,
  onLoadMore,
  onOpen,
  onInstall,
  onUpgrade,
  onRemove,
  onOpenAdd,
  t,
}: {
  marketplaces: { name: string; path?: string; display_name?: string; plugins: CodexPlugin[] }[];
  browsePlugins: CodexPlugin[];
  installedByID: Map<string, CodexPlugin>;
  search: { query: string; items: { plugin: CodexPlugin; marketplace_name: string; marketplace_path?: string }[]; loading: boolean; loadingMore: boolean; cursor: string; error: string | null };
  disabled: boolean;
  onSearch: (q: string) => void;
  onLoadMore: () => void;
  onOpen: (p: CodexPlugin) => void;
  onInstall: (p: CodexPlugin) => void;
  onUpgrade: (name?: string) => void;
  onRemove: (name: string, path?: string) => void;
  onOpenAdd: () => void;
  t: (zh: string, en: string) => string;
}) {
  const searching = search.query.trim() !== "";
  return (
    <div className="space-y-4">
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
          disabled={disabled}
          onClick={() => onUpgrade()}
          icon={<IconRefresh size={12} />}
        >
          {t("刷新市场", "Refresh markets")}
        </Button>
        <Button size="sm" variant="secondary" disabled={disabled} onClick={onOpenAdd} icon={<IconPlus size={12} />}>
          {t("添加市场", "Add market")}
        </Button>
      </div>

      <section>
        <h4 className="mb-1.5 flex items-center gap-1.5 text-[12px] font-medium text-ink">
          {t("市场来源", "Marketplace sources")}
          <span className="font-normal text-faint">{marketplaces.length}</span>
        </h4>
        {marketplaces.length === 0 ? (
          <p className="rounded-lg border border-line bg-panel-strong px-2.5 py-2 text-[11.5px] leading-relaxed text-muted">
            {t(
              "还没有配置插件市场。可以添加本地路径或 Git 仓库，Codex 会从中发现插件。",
              "No plugin marketplaces configured yet. Add a local path or Git repository for Codex to discover plugins.",
            )}
          </p>
        ) : (
          <ul className="space-y-1.5">
            {marketplaces.map((m) => (
              <li key={m.name} className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-panel px-2.5 py-2">
                <div className="min-w-0 flex-1">
                  <p className="break-words text-[12px] font-medium text-ink">
                    {m.display_name || m.name}
                    <span className="ml-1.5 font-mono text-[10.5px] font-normal text-faint">{m.name}</span>
                  </p>
                  {m.path && <p className="truncate font-mono text-[10.5px] text-faint" title={m.path}>{m.path}</p>}
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onUpgrade(m.name)} icon={<IconRefresh size={12} />}>
                    {t("刷新", "Refresh")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={disabled}
                    onClick={() => onRemove(m.name, m.path)}
                    aria-label={t(`移除市场 ${m.name}`, `Remove marketplace ${m.name}`)}
                    title={t("移除市场", "Remove marketplace")}
                    icon={<IconTrash size={12} />}
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      {searching ? (
        <section>
          <h4 className="mb-1.5 text-[12px] font-medium text-ink">{t("搜索结果", "Search results")}</h4>
          {search.error && (
            <div className="mb-2 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] text-danger">
              {search.error}
            </div>
          )}
          {search.loading && search.items.length === 0 ? (
            <p className="py-2 text-[12px] text-muted">{t("正在搜索…", "Searching…")}</p>
          ) : search.items.length === 0 && !search.error ? (
            <p className="rounded-lg border border-line bg-panel-strong px-2.5 py-2 text-[11.5px] text-muted">
              {t("没有找到匹配的插件。", "No matching plugins found.")}
            </p>
          ) : (
            <ul className="space-y-2">
              {search.items.map((item) => (
                <MarketPluginRow
                  key={`${item.marketplace_name}:${item.plugin.id}`}
                  plugin={item.plugin}
                  marketplaceName={item.marketplace_name}
                  installed={item.plugin.installed || installedByID.has(item.plugin.id)}
                  disabled={disabled}
                  onOpen={onOpen}
                  onInstall={onInstall}
                  t={t}
                />
              ))}
            </ul>
          )}
          {search.cursor && (
            <div className="mt-2 flex justify-center">
              <Button size="sm" variant="secondary" disabled={disabled || search.loadingMore} onClick={onLoadMore}>
                {search.loadingMore ? t("加载中…", "Loading…") : t("加载更多", "Load more")}
              </Button>
            </div>
          )}
        </section>
      ) : (
        <section>
          <h4 className="mb-1.5 text-[12px] font-medium text-ink">
            {t("市场插件", "Marketplace plugins")}
            <span className="ml-1.5 font-normal text-faint">{browsePlugins.length}</span>
          </h4>
          {browsePlugins.length === 0 ? (
            <p className="rounded-lg border border-line bg-panel-strong px-2.5 py-2 text-[11.5px] leading-relaxed text-muted">
              {t("当前市场里没有可用插件。", "There are no plugins in the current marketplaces.")}
            </p>
          ) : (
            <ul className="space-y-2">
              {browsePlugins.map((p) => (
                <MarketPluginRow
                  key={`${p.marketplace_name}:${p.id}`}
                  plugin={p}
                  marketplaceName={p.marketplace_name || pluginMarketplaceName(p)}
                  installed={p.installed || installedByID.has(p.id)}
                  disabled={disabled}
                  onOpen={onOpen}
                  onInstall={onInstall}
                  t={t}
                />
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}

function MarketPluginRow({
  plugin,
  marketplaceName,
  installed,
  disabled,
  onOpen,
  onInstall,
  t,
}: {
  plugin: CodexPlugin;
  marketplaceName: string;
  installed: boolean;
  disabled: boolean;
  onOpen: (p: CodexPlugin) => void;
  onInstall: (p: CodexPlugin) => void;
  t: (zh: string, en: string) => string;
}) {
  const name = pluginDisplayName(plugin);
  const block = installed ? "" : pluginInstallBlockReason(plugin);
  const version = pluginVersion(plugin);
  return (
    <li className="rounded-xl border border-line bg-panel px-3 py-2.5">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <button
            type="button"
            onClick={() => onOpen(plugin)}
            className="max-w-full break-words text-left text-[13px] font-medium text-ink hover:text-brand"
            title={plugin.id}
          >
            {name}
          </button>
          <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-muted">
            {marketplaceName && <span className="font-mono">@{marketplaceName}</span>}
            {version && <span>· v{version}</span>}
            {installed && (
              <span className="rounded bg-brand-soft px-1.5 py-0.5 text-[10.5px] text-brand">
                {t("已安装", "installed")}
              </span>
            )}
          </div>
          {pluginShortDescription(plugin) && (
            <p className="mt-1 line-clamp-2 break-words text-[11.5px] leading-relaxed text-muted">
              {pluginShortDescription(plugin)}
            </p>
          )}
          {plugin.keywords.length > 0 && (
            <div className="mt-1 flex flex-wrap gap-1">
              {plugin.keywords.slice(0, 4).map((k) => (
                <span key={k} className="rounded bg-panel-strong px-1.5 py-0.5 text-[10px] text-faint">
                  {k}
                </span>
              ))}
            </div>
          )}
          {!installed && block && <p className="mt-1 text-[11px] text-warn">{block}</p>}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button size="sm" variant="ghost" onClick={() => onOpen(plugin)}>
            {t("详情", "Details")}
          </Button>
          {!installed && (
            <Button
              size="sm"
              variant="primary"
              disabled={disabled || Boolean(block)}
              onClick={() => onInstall(plugin)}
              title={block || undefined}
            >
              {t("安装", "Install")}
            </Button>
          )}
        </div>
      </div>
    </li>
  );
}

function PluginDetailView({
  detail,
  loading,
  error,
  installed,
  busy,
  onBack,
  onRetry,
  onInstall,
  onUninstall,
  onToggle,
  t,
}: {
  detail: CodexPluginDetail | null;
  loading: boolean;
  error: string | null;
  installed?: CodexPlugin;
  busy: boolean;
  onBack: () => void;
  onRetry: () => void;
  onInstall: (p: CodexPlugin) => void;
  onUninstall: (p: CodexPlugin) => void;
  onToggle: (p: CodexPlugin, next?: boolean) => void;
  t: (zh: string, en: string) => string;
}) {
  if (loading) {
    return (
      <div className="py-8">
        <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={14} />}>
          {t("返回", "Back")}
        </Button>
        <p className="mt-4 text-[12px] text-muted">{t("读取插件详情…", "Loading plugin details…")}</p>
      </div>
    );
  }
  if (error || !detail) {
    return (
      <div className="py-6">
        <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={14} />}>
          {t("返回", "Back")}
        </Button>
        <div className="mt-3 flex flex-wrap items-start justify-between gap-2 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] leading-relaxed text-danger">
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
  const source = pluginSourceLabel(p);
  const website = safeExternalUrl(p.interface?.website_url);
  const privacy = safeExternalUrl(p.interface?.privacy_policy_url);
  const terms = safeExternalUrl(p.interface?.terms_of_service_url);
  const block = current ? "" : pluginInstallBlockReason(p);
  const hasComponents =
    detail.skills.length > 0 ||
    detail.hooks.length > 0 ||
    detail.mcp_servers.length > 0 ||
    detail.apps.length > 0 ||
    detail.scheduled_tasks.length > 0;

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-2">
        <Button size="sm" variant="ghost" onClick={onBack} icon={<IconChevronLeft size={14} />}>
          {t("返回", "Back")}
        </Button>
        <div className="flex shrink-0 flex-wrap justify-end gap-1.5">
          {current ? (
            <>
              <Button
                size="sm"
                variant="secondary"
                disabled={busy}
                onClick={() => onToggle(current, !current.enabled)}
              >
                {current.enabled ? t("停用", "Disable") : t("启用", "Enable")}
              </Button>
              <Button
                size="sm"
                variant="danger"
                disabled={busy}
                onClick={() => onUninstall(current)}
                icon={<IconTrash size={12} />}
              >
                {t("卸载", "Uninstall")}
              </Button>
            </>
          ) : (
            <Button
              size="sm"
              variant="primary"
              disabled={busy || Boolean(block)}
              onClick={() => onInstall(p)}
              title={block || undefined}
            >
              {t("安装", "Install")}
            </Button>
          )}
        </div>
      </div>

      <header>
        <div className="flex flex-wrap items-center gap-2">
          <IconPlugin size={18} className="shrink-0 text-brand" />
          <h2 className="min-w-0 break-words text-[16px] font-semibold text-ink">{name}</h2>
          {current?.enabled && (
            <span className="rounded bg-brand-soft px-1.5 py-0.5 text-[10.5px] text-brand">
              {t("已启用", "enabled")}
            </span>
          )}
          {current && !current.enabled && (
            <span className="rounded bg-warn/15 px-1.5 py-0.5 text-[10.5px] text-warn">
              {t("已停用", "disabled")}
            </span>
          )}
        </div>
        <p className="mt-1 break-all font-mono text-[11px] text-faint">{p.id}</p>
        {description && <p className="mt-2 whitespace-pre-wrap break-words text-[12px] leading-relaxed text-muted">{description}</p>}
        {!current && block && (
          <p className="mt-2 rounded-lg border border-warn/40 bg-warn/10 px-2.5 py-2 text-[11.5px] text-warn">{block}</p>
        )}
      </header>

      <section className="rounded-xl border border-line bg-panel p-3">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-[11.5px]">
          {p.interface?.developer_name && (
            <>
              <dt className="text-faint">{t("开发者", "Developer")}</dt>
              <dd className="break-words text-ink">{p.interface.developer_name}</dd>
            </>
          )}
          {p.interface?.category && (
            <>
              <dt className="text-faint">{t("分类", "Category")}</dt>
              <dd className="break-words text-ink">{p.interface.category}</dd>
            </>
          )}
          {version && (
            <>
              <dt className="text-faint">{t("版本", "Version")}</dt>
              <dd className="break-words text-ink">{version}</dd>
            </>
          )}
          <dt className="text-faint">{t("市场", "Marketplace")}</dt>
          <dd className="break-words text-ink">
            {detail.marketplace_name || pluginMarketplaceName(p) || "—"}
            {detail.marketplace_path && (
              <span className="mt-0.5 block break-all font-mono text-[10.5px] text-faint">{detail.marketplace_path}</span>
            )}
          </dd>
          {source && (
            <>
              <dt className="text-faint">{t("来源", "Source")}</dt>
              <dd className="break-words font-mono text-[10.5px] text-muted">{source}</dd>
            </>
          )}
          <dt className="text-faint">{t("安装策略", "Install policy")}</dt>
          <dd className="text-ink">{p.install_policy || "—"}</dd>
          <dt className="text-faint">{t("认证策略", "Auth policy")}</dt>
          <dd className="text-ink">{p.auth_policy || "—"}</dd>
          {p.availability && p.availability !== "AVAILABLE" && (
            <>
              <dt className="text-faint">{t("可用性", "Availability")}</dt>
              <dd className="text-warn">
                {p.disabled_reason || p.availability}
              </dd>
            </>
          )}
        </dl>
        {p.interface && (p.interface.capabilities.length > 0 || p.keywords.length > 0) && (
          <div className="mt-2 flex flex-wrap gap-1">
            {p.interface.capabilities.map((c) => (
              <span key={`cap:${c}`} className="rounded bg-brand-soft px-1.5 py-0.5 text-[10px] text-brand">
                {c}
              </span>
            ))}
            {p.keywords.map((k) => (
              <span key={`kw:${k}`} className="rounded bg-panel-strong px-1.5 py-0.5 text-[10px] text-faint">
                {k}
              </span>
            ))}
          </div>
        )}
        {(website || privacy || terms) && (
          <div className="mt-2 flex flex-wrap gap-3 text-[11.5px]">
            {website && (
              <a href={website} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-brand hover:underline">
                {t("官网", "Website")} <IconExternal size={11} />
              </a>
            )}
            {privacy && (
              <a href={privacy} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-brand hover:underline">
                {t("隐私政策", "Privacy")} <IconExternal size={11} />
              </a>
            )}
            {terms && (
              <a href={terms} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-brand hover:underline">
                {t("服务条款", "Terms")} <IconExternal size={11} />
              </a>
            )}
          </div>
        )}
      </section>

      <section className="rounded-xl border border-line bg-panel p-3">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-[12px] font-medium text-ink">{t("组件清单", "Inventory")}</h3>
          {pluginComponentSummary(detail) && <span className="text-[11px] text-faint">{pluginComponentSummary(detail)}</span>}
        </div>
        {!hasComponents ? (
          <p className="mt-2 text-[11.5px] text-muted">
            {t("该插件没有声明技能、hooks、MCP servers、apps 或定时任务。", "This plugin declares no skills, hooks, MCP servers, apps, or scheduled tasks.")}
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
                {detail.mcp_servers.map((name) => (
                  <li key={name} className="break-words font-mono text-[11px] text-ink">
                    {name}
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
    </div>
  );
}

function ComponentGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h4 className="mb-1 flex items-center gap-1 text-[11px] font-medium text-muted">
        <IconInfo size={11} /> {title}
      </h4>
      <ul className="space-y-0.5 pl-3">{children}</ul>
    </div>
  );
}
