// Codex 原生插件页的纯函数：响应归一化、显示名、来源标签与安全外链。
//
// 后端已保证 snake_case 形状与数组非空，这里再兜一层是为了异常/旧版响应
// 不会把页面打白（与其它 store 的 normalize 同一条约定）。

import type {
  CodexPlugin,
  CodexPluginApp,
  CodexPluginAppsPayload,
  CodexPluginAppStatus,
  CodexPluginDetail,
  CodexPluginJob,
  CodexPluginLoadError,
  CodexPluginMarketplace,
  CodexPluginSearchItem,
  CodexPluginSearchPayload,
  CodexPluginShareContext,
  CodexPluginShareItem,
  CodexPluginShareTargetInput,
  CodexPluginSharesPayload,
  CodexPluginsPayload,
} from "../transport/types";

export type { CodexPluginShareTargetInput } from "../transport/types";

export const EMPTY_CODEX_PLUGINS: CodexPluginsPayload = {
  marketplaces: [],
  installed: [],
  marketplace_load_errors: [],
  featured_plugin_ids: [],
  job: null,
};

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function asArray<T>(v: unknown): T[] {
  return Array.isArray(v) ? (v as T[]) : [];
}

/** 归一化一个插件条目；数组字段缺失时用空数组而不是 undefined。 */
export function normalizeCodexPlugin(raw: CodexPlugin): CodexPlugin {
  const share = raw.share_context
    ? normalizeShareContext(raw.share_context, raw.remote_plugin_id)
    : undefined;
  return {
    ...raw,
    keywords: Array.isArray(raw.keywords) ? raw.keywords : [],
    eligible_plan_types: Array.isArray(raw.eligible_plan_types) ? raw.eligible_plan_types : undefined,
    source: isRecord(raw.source) ? (raw.source as CodexPlugin["source"]) : { type: "" },
    interface: raw.interface
      ? {
          ...raw.interface,
          capabilities: Array.isArray(raw.interface.capabilities) ? raw.interface.capabilities : [],
          default_prompt: Array.isArray(raw.interface.default_prompt) ? raw.interface.default_prompt : undefined,
        }
      : undefined,
    share_context: share,
  };
}

function normalizeShareContext(
  raw: CodexPluginShareContext,
  fallbackRemoteID?: string,
): CodexPluginShareContext {
  return {
    ...raw,
    remote_plugin_id: (raw.remote_plugin_id || fallbackRemoteID || "").trim(),
    share_principals: Array.isArray(raw.share_principals) ? raw.share_principals : [],
  };
}

export function normalizeCodexJob(raw: unknown): CodexPluginJob | null {
  if (!isRecord(raw)) return null;
  const phase = raw.phase === "done" || raw.phase === "error" ? raw.phase : "running";
  return {
    ...(raw as unknown as CodexPluginJob),
    phase,
    apps_needing_auth: asArray<CodexPluginApp>(raw.apps_needing_auth),
  };
}

export function normalizeCodexPlugins(raw: unknown): CodexPluginsPayload {
  if (!isRecord(raw)) return EMPTY_CODEX_PLUGINS;
  const marketplaces = asArray<CodexPluginMarketplace>(raw.marketplaces).map((m) => ({
    ...m,
    plugins: asArray<CodexPlugin>(m.plugins).map(normalizeCodexPlugin),
  }));
  return {
    marketplaces,
    installed: asArray<CodexPlugin>(raw.installed).map(normalizeCodexPlugin),
    marketplace_load_errors: asArray<CodexPluginLoadError>(raw.marketplace_load_errors),
    featured_plugin_ids: asArray<string>(raw.featured_plugin_ids),
    auth_required: Boolean(raw.auth_required),
    job: normalizeCodexJob(raw.job),
  };
}

export function normalizeCodexPluginShares(raw: unknown): CodexPluginSharesPayload {
  if (!isRecord(raw)) return { items: [] };
  const items = asArray<CodexPluginShareItem>(raw.items)
    .filter((item) => isRecord(item) && isRecord(item.plugin))
    .map((item) => ({
      plugin: normalizeCodexPlugin(item.plugin),
      local_plugin_path:
        typeof item.local_plugin_path === "string" && item.local_plugin_path.trim()
          ? item.local_plugin_path.trim()
          : undefined,
    }));
  return { items, auth_required: Boolean(raw.auth_required) };
}

export function normalizeCodexPluginApps(raw: unknown): CodexPluginAppsPayload {
  if (!isRecord(raw)) return { apps: [] };
  const apps = asArray<CodexPluginAppStatus>(raw.apps)
    .filter((app) => isRecord(app) && typeof app.id === "string" && app.id.trim() !== "")
    .map((app) => ({
      ...app,
      name: app.name || app.id,
      accessible: Boolean(app.accessible),
      enabled: app.enabled !== false,
      plugin_display_names: Array.isArray(app.plugin_display_names) ? app.plugin_display_names : [],
    }));
  return { apps, auth_required: Boolean(raw.auth_required) };
}

export function normalizeCodexPluginSearch(raw: unknown): CodexPluginSearchPayload {
  if (!isRecord(raw)) return { items: [] };
  const items = asArray<CodexPluginSearchItem>(raw.items).map((it) => ({
    ...it,
    plugin: normalizeCodexPlugin(it.plugin),
  }));
  const next = typeof raw.next_cursor === "string" && raw.next_cursor.trim() ? raw.next_cursor.trim() : "";
  return next ? { items, next_cursor: next } : { items };
}

export function normalizeCodexPluginDetail(raw: unknown): CodexPluginDetail | null {
  if (!isRecord(raw) || !isRecord(raw.plugin)) return null;
  const d = raw as unknown as CodexPluginDetail;
  return {
    ...d,
    plugin: normalizeCodexPlugin(d.plugin),
    skills: asArray(d.skills),
    hooks: asArray(d.hooks),
    apps: asArray(d.apps),
    mcp_servers: asArray<string>(d.mcp_servers),
    scheduled_tasks: asArray(d.scheduled_tasks),
  };
}

/** 插件展示名：优先插件包声明的 displayName，其次 name，最后回退 id。 */
export function pluginDisplayName(p: CodexPlugin): string {
  return (p.interface?.display_name || p.name || p.id || "").trim();
}

/** 列表里的一句简介。 */
export function pluginShortDescription(p: CodexPlugin): string {
  return (p.interface?.short_description || "").trim();
}

/** 详情里的完整描述：优先 longDescription，其次详情返回的 description。 */
export function pluginLongDescription(p: CodexPlugin, detailDescription?: string): string {
  return (p.interface?.long_description || detailDescription || p.interface?.short_description || "").trim();
}

/** 版本：本地已物化版本优先，其次市场声明版本。 */
export function pluginVersion(p: CodexPlugin): string {
  return (p.local_version || p.version || "").trim();
}

/** 插件来源的可读说明（不拼 shell，只展示 Codex 返回的结构化来源）。 */
export function pluginSourceLabel(p: CodexPlugin): string {
  const s = p.source;
  if (!s) return "";
  switch (s.type) {
    case "local":
      return s.path || "本地路径";
    case "git": {
      const base = s.url || "Git 仓库";
      return s.ref ? `${base} @ ${s.ref}` : base;
    }
    case "npm":
      return [s.package || "npm", s.version ? `@${s.version}` : ""].join("");
    case "remote":
      return "远程市场";
    default:
      return s.path || s.url || s.package || s.type || "";
  }
}

/** 插件所属市场名。 */
export function pluginMarketplaceName(p: CodexPlugin): string {
  if (p.marketplace_name) return p.marketplace_name;
  const at = p.id.lastIndexOf("@");
  return at > 0 ? p.id.slice(at + 1) : "";
}

/** 插件可分享的本地路径：优先新版 Codex 的 installedPath，其次本地来源路径。 */
export function pluginSharePath(p: CodexPlugin): string {
  const installed = (p.installed_path || "").trim();
  if (installed) return installed;
  if (p.source?.type === "local") return (p.source.path || "").trim();
  return "";
}

/** 已有分享的远端标识：只认插件分享上下文，不能拿通用的 catalog remotePluginId 冒充。 */
export function pluginShareRemoteID(p: CodexPlugin): string {
  return (p.share_context?.remote_plugin_id || "").trim();
}

/** 是否可以发起/更新分享：需要本地路径，或已有分享上下文（更新时后端可回落 localPluginPath）。 */
export function pluginCanShare(p: CodexPlugin): boolean {
  return Boolean(pluginSharePath(p) || pluginShareRemoteID(p));
}

/** 分享的可读可见范围值（后端已给大写枚举，这里只做兜底）。 */
export function pluginShareDiscoverability(p: CodexPlugin): string {
  return (p.share_context?.discoverability || "").trim().toUpperCase();
}

/** 分享可见范围的用户界面文案。 */
export function pluginShareDiscoverabilityLabel(value: string, t: (zh: string, en: string) => string): string {
  switch ((value || "").trim().toUpperCase()) {
    case "PRIVATE":
      return t("私有", "Private");
    case "UNLISTED":
      return t("未列出链接", "Unlisted");
    case "LISTED":
      return t("已列出", "Listed");
    default:
      return value.trim() || t("未知", "Unknown");
  }
}

/** 共享对象类型的用户界面文案。 */
export function pluginSharePrincipalTypeLabel(value: string, t: (zh: string, en: string) => string): string {
  switch ((value || "").trim().toLowerCase()) {
    case "user":
      return t("用户", "User");
    case "group":
      return t("组", "Group");
    case "workspace":
      return t("工作区", "Workspace");
    default:
      return value.trim() || t("未知", "Unknown");
  }
}

/** 共享角色的用户界面文案。 */
export function pluginShareRoleLabel(value: string, t: (zh: string, en: string) => string): string {
  switch ((value || "").trim().toLowerCase()) {
    case "reader":
      return t("只读", "Reader");
    case "editor":
      return t("可编辑", "Editor");
    case "owner":
      return t("所有者", "Owner");
    default:
      return value.trim() || t("未知", "Unknown");
  }
}

/** 按市场名解析来源标签，统一 trim 与默认值。 */
export function marketplaceOriginForName(marketplaces: CodexPluginMarketplace[], name: string): string {
  const market = marketplaces.find((m) => m.name === name);
  return (market?.origin || "user").trim() || "user";
}

export interface CodexPluginShareTargetDraft {
  principal_type: string;
  principal_id: string;
  role: string;
}

/** 把界面里的共享对象草稿清成可提交的 targets；空白行忽略，非法行返回 valid=false。 */
export function buildShareTargets(rows: CodexPluginShareTargetDraft[]): {
  targets: CodexPluginShareTargetInput[];
  valid: boolean;
} {
  const targets: CodexPluginShareTargetInput[] = [];
  for (const row of rows) {
    const id = (row.principal_id || "").trim();
    const type = (row.principal_type || "").trim().toLowerCase();
    const role = (row.role || "").trim().toLowerCase();
    if (!id) {
      if (type && type !== "user" && type !== "group") return { targets: [], valid: false };
      if (role && role !== "reader" && role !== "editor") return { targets: [], valid: false };
      continue;
    }
    if (type !== "user" && type !== "group") return { targets: [], valid: false };
    if (role !== "reader" && role !== "editor") return { targets: [], valid: false };
    if (/\s/.test(id)) return { targets: [], valid: false };
    targets.push({
      principal_type: type,
      principal_id: id,
      role,
    });
  }
  return { targets, valid: true };
}

/** 编辑已有分享时，把已有可编辑主体转成草稿（workspace/owner 由 Codex 管理，不放进输入）。 */
export function shareTargetDraftsFromPlugin(p: CodexPlugin): CodexPluginShareTargetDraft[] {
  return (p.share_context?.share_principals || [])
    .filter(
      (item) =>
        (item.principal_type === "user" || item.principal_type === "group") &&
        (item.role === "reader" || item.role === "editor"),
    )
    .map((item) => ({
      principal_type: item.principal_type,
      principal_id: item.principal_id,
      role: item.role,
    }));
}

/** 应用授权页地址只放行 http(s)，与其它外链同一口径。 */
export function pluginAppInstallURL(app: { install_url?: string }): string {
  return safeExternalUrl(app.install_url);
}

/** 为什么当前不能点安装；返回空串表示可以安装。 */
export function pluginInstallBlockReason(p: CodexPlugin): string {
  if (p.installed) return "";
  if (p.availability === "DISABLED_BY_ADMIN") return p.disabled_reason || "管理员已禁用";
  if (p.install_policy === "NOT_AVAILABLE") return "当前不可安装";
  if (p.availability && p.availability !== "AVAILABLE") return p.disabled_reason || p.availability;
  return "";
}

/** 只允许 http(s) 外链，避免把 javascript:/data: 之类直接塞进 href。 */
export function safeExternalUrl(raw?: string): string {
  const text = (raw || "").trim();
  if (!text) return "";
  try {
    const url = new URL(text);
    return url.protocol === "http:" || url.protocol === "https:" ? url.href : "";
  } catch {
    return "";
  }
}

/** 插件组件的简短计数摘要（例如“技能 1 · hooks 0 · MCP 0”）。 */
export function pluginComponentSummary(d: CodexPluginDetail): string {
  const parts: string[] = [];
  if (d.skills.length > 0) parts.push(`技能 ${d.skills.length}`);
  if (d.hooks.length > 0) parts.push(`Hooks ${d.hooks.length}`);
  if (d.mcp_servers.length > 0) parts.push(`MCP ${d.mcp_servers.length}`);
  if (d.apps.length > 0) parts.push(`应用 ${d.apps.length}`);
  if (d.scheduled_tasks.length > 0) parts.push(`任务 ${d.scheduled_tasks.length}`);
  return parts.join(" · ");
}
