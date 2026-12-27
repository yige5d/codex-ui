// Codex 原生插件页的纯函数：响应归一化、显示名、来源标签与安全外链。
//
// 后端已保证 snake_case 形状与数组非空，这里再兜一层是为了异常/旧版响应
// 不会把页面打白（与其它 store 的 normalize 同一条约定）。

import type {
  CodexPlugin,
  CodexPluginApp,
  CodexPluginDetail,
  CodexPluginJob,
  CodexPluginLoadError,
  CodexPluginMarketplace,
  CodexPluginSearchItem,
  CodexPluginSearchPayload,
  CodexPluginsPayload,
} from "../transport/types";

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
    job: normalizeCodexJob(raw.job),
  };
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
