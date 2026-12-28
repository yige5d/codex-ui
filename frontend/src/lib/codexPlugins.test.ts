import { describe, expect, it } from "vitest";
import {
  buildShareTargets,
  marketplaceOriginForName,
  normalizeCodexPluginApps,
  normalizeCodexPluginDetail,
  normalizeCodexPlugins,
  normalizeCodexPluginSearch,
  normalizeCodexPluginShares,
  pluginAppInstallURL,
  pluginCanShare,
  pluginComponentSummary,
  pluginDisplayName,
  pluginInstallBlockReason,
  pluginLongDescription,
  pluginMarketplaceName,
  pluginShareDiscoverability,
  pluginShareDiscoverabilityLabel,
  pluginSharePath,
  pluginSharePrincipalTypeLabel,
  pluginShareRemoteID,
  pluginShareRoleLabel,
  pluginShortDescription,
  pluginSourceLabel,
  pluginVersion,
  safeExternalUrl,
  shareTargetDraftsFromPlugin,
} from "./codexPlugins";
import type { CodexPlugin, CodexPluginDetail } from "../transport/types";

const basePlugin: CodexPlugin = {
  id: "sample@probe-market",
  name: "sample",
  version: "1.2.0",
  installed: false,
  enabled: false,
  install_policy: "AVAILABLE",
  auth_policy: "ON_INSTALL",
  availability: "AVAILABLE",
  source: { type: "local", path: "/tmp/market/sample" },
  keywords: [],
};

describe("codexPlugins 纯函数", () => {
  it("展示名 / 简介 / 版本 / 来源按字段优先级回落", () => {
    const p: CodexPlugin = {
      ...basePlugin,
      version: "1.2.0",
      local_version: "1.1.0",
      interface: {
        display_name: "Sample Plugin",
        short_description: "short",
        long_description: "long",
        capabilities: ["skills"],
      },
    };
    expect(pluginDisplayName(p)).toBe("Sample Plugin");
    expect(pluginDisplayName({ ...basePlugin, name: "" })).toBe("sample@probe-market");
    expect(pluginShortDescription(p)).toBe("short");
    expect(pluginLongDescription(p)).toBe("long");
    expect(pluginLongDescription({ ...p, interface: { ...p.interface!, long_description: "" } }, "detail desc")).toBe("detail desc");
    expect(pluginVersion(p)).toBe("1.1.0");
    expect(pluginMarketplaceName(p)).toBe("probe-market");
    expect(pluginSourceLabel(p)).toBe("/tmp/market/sample");
    expect(pluginSourceLabel({ ...p, source: { type: "git", url: "https://example.com/p.git", ref: "main" } })).toBe(
      "https://example.com/p.git @ main",
    );
    expect(pluginSourceLabel({ ...p, source: { type: "npm", package: "@scope/plugin", version: "2.0.0" } })).toBe(
      "@scope/plugin@2.0.0",
    );
    expect(pluginSourceLabel({ ...p, source: { type: "remote" } })).toBe("远程市场");
  });

  it("安装禁用原因遵循 availability / installPolicy", () => {
    expect(pluginInstallBlockReason(basePlugin)).toBe("");
    expect(pluginInstallBlockReason({ ...basePlugin, installed: true, availability: "DISABLED_BY_ADMIN" })).toBe("");
    expect(pluginInstallBlockReason({ ...basePlugin, install_policy: "NOT_AVAILABLE" })).toBe("当前不可安装");
    expect(pluginInstallBlockReason({ ...basePlugin, availability: "DISABLED_BY_ADMIN", disabled_reason: "企业禁用" })).toBe(
      "企业禁用",
    );
  });

  it("外链只放行 http(s)", () => {
    expect(safeExternalUrl("https://example.com/a?b=1")).toBe("https://example.com/a?b=1");
    expect(safeExternalUrl(" http://example.com ")).toBe("http://example.com/");
    expect(safeExternalUrl("javascript:alert(1)")).toBe("");
    expect(safeExternalUrl("data:text/html,hi")).toBe("");
    expect(safeExternalUrl("/relative")).toBe("");
    expect(safeExternalUrl("")).toBe("");
  });

  it("归一化非法响应不抛错，数组字段保持非空", () => {
    const normalized = normalizeCodexPlugins({
      marketplaces: [{ name: "m", plugins: [{ ...basePlugin, keywords: undefined }] }],
      installed: null,
      job: { id: "j", kind: "install", phase: "weird" },
    });
    expect(normalized.marketplaces[0].plugins[0].keywords).toEqual([]);
    expect(normalized.installed).toEqual([]);
    expect(normalized.marketplace_load_errors).toEqual([]);
    expect(normalized.job?.phase).toBe("running");
    expect(normalizeCodexPlugins(null)).toMatchObject({ marketplaces: [], installed: [] });
    expect(normalizeCodexPluginSearch({ items: null })).toEqual({ items: [] });
    expect(normalizeCodexPluginDetail({})).toBeNull();
    expect(normalizeCodexPluginDetail({ plugin: basePlugin })?.mcp_servers).toEqual([]);
  });

  it("组件摘要只列实际存在的组件", () => {
    const detail = {
      marketplace_name: "m",
      plugin: basePlugin,
      skills: [{ name: "s", description: "", enabled: true }],
      hooks: [],
      apps: [],
      mcp_servers: ["mcp"],
      scheduled_tasks: [],
    } as CodexPluginDetail;
    expect(pluginComponentSummary(detail)).toBe("技能 1 · MCP 1");
    expect(pluginComponentSummary({ ...detail, skills: [], mcp_servers: [] })).toBe("");
  });

  it("归一化分享上下文、分享列表与应用状态", () => {
    const normalized = normalizeCodexPlugins({
      auth_required: true,
      marketplaces: [
        {
          name: "ws-market",
          origin: "workspace",
          plugins: [
            {
              ...basePlugin,
              remote_plugin_id: "plugins_1",
              share_context: { remote_plugin_id: "", discoverability: "unlisted" },
            },
          ],
        },
      ],
    });
    expect(normalized.auth_required).toBe(true);
    expect(normalized.marketplaces[0].origin).toBe("workspace");
    const ctx = normalized.marketplaces[0].plugins[0].share_context!;
    expect(ctx.remote_plugin_id).toBe("plugins_1");
    expect(ctx.share_principals).toEqual([]);

    const shares = normalizeCodexPluginShares({
      auth_required: true,
      items: [
        { plugin: { ...basePlugin, share_context: { remote_plugin_id: "p1" } }, local_plugin_path: " /tmp/plugin " },
        { plugin: null },
      ],
    });
    expect(shares.auth_required).toBe(true);
    expect(shares.items).toHaveLength(1);
    expect(shares.items[0].local_plugin_path).toBe("/tmp/plugin");

    const apps = normalizeCodexPluginApps({
      apps: [
        { id: "app-1", accessible: 1, enabled: undefined, name: "" },
        { id: " ", name: "bad" },
      ],
    });
    expect(apps.apps).toEqual([
      { id: "app-1", name: "app-1", accessible: true, enabled: true, plugin_display_names: [] },
    ]);
    expect(normalizeCodexPluginShares(null)).toEqual({ items: [] });
    expect(normalizeCodexPluginApps(undefined)).toEqual({ apps: [] });
  });

  it("分享路径、远端标识与市场来源按优先级判断", () => {
    const local = { ...basePlugin, source: { type: "local", path: "/tmp/source" } };
    expect(pluginSharePath(local)).toBe("/tmp/source");
    expect(pluginSharePath({ ...local, installed_path: "/tmp/installed" })).toBe("/tmp/installed");
    expect(pluginSharePath({ ...local, source: { type: "git", url: "https://example.com/p.git" } })).toBe("");
    expect(pluginShareRemoteID({ ...basePlugin, remote_plugin_id: "raw" })).toBe("");
    expect(
      pluginShareRemoteID({
        ...basePlugin,
        remote_plugin_id: "raw",
        share_context: { remote_plugin_id: "ctx" },
      }),
    ).toBe("ctx");
    expect(pluginCanShare(local)).toBe(true);
    expect(pluginCanShare({ ...basePlugin, source: { type: "remote" }, remote_plugin_id: "p1" })).toBe(false);
    expect(
      pluginCanShare({
        ...basePlugin,
        source: { type: "remote" },
        share_context: { remote_plugin_id: "ctx" },
      }),
    ).toBe(true);
    expect(pluginCanShare({ ...basePlugin, source: { type: "remote" } })).toBe(false);
    expect(
      pluginShareDiscoverability({ ...basePlugin, share_context: { remote_plugin_id: "p", discoverability: "unlisted" } }),
    ).toBe("UNLISTED");

    const marketplaces = [
      { name: "user-market", plugins: [] },
      { name: "ws-market", origin: "workspace", plugins: [] },
      { name: "shared-market", origin: " shared ", plugins: [] },
    ];
    expect(marketplaceOriginForName(marketplaces, "ws-market")).toBe("workspace");
    expect(marketplaceOriginForName(marketplaces, "shared-market")).toBe("shared");
    expect(marketplaceOriginForName(marketplaces, "missing")).toBe("user");
    expect(pluginShareDiscoverabilityLabel("unlisted", (zh) => zh)).toBe("未列出链接");
    expect(pluginSharePrincipalTypeLabel("workspace", (zh) => zh)).toBe("工作区");
    expect(pluginShareRoleLabel("editor", (zh) => zh)).toBe("可编辑");
    expect(pluginShareRoleLabel("custom", (zh) => zh)).toBe("custom");
  });

  it("共享对象草稿只收 user/group 与 reader/editor，空白行忽略", () => {
    expect(
      buildShareTargets([
        { principal_type: "user", principal_id: " u1 ", role: "editor" },
        { principal_type: "", principal_id: "", role: "" },
        { principal_type: "group", principal_id: "g1", role: "reader" },
      ]),
    ).toEqual({
      valid: true,
      targets: [
        { principal_type: "user", principal_id: "u1", role: "editor" },
        { principal_type: "group", principal_id: "g1", role: "reader" },
      ],
    });
    expect(buildShareTargets([{ principal_type: "workspace", principal_id: "w1", role: "reader" }])).toEqual({
      valid: false,
      targets: [],
    });
    expect(buildShareTargets([{ principal_type: "user", principal_id: "u1", role: "owner" }])).toEqual({
      valid: false,
      targets: [],
    });
    expect(buildShareTargets([{ principal_type: "user", principal_id: "u 1", role: "reader" }])).toEqual({
      valid: false,
      targets: [],
    });
    expect(buildShareTargets([{ principal_type: "workspace", principal_id: "", role: "reader" }]).valid).toBe(false);

    expect(
      shareTargetDraftsFromPlugin({
        ...basePlugin,
        share_context: {
          remote_plugin_id: "p1",
          share_principals: [
            { principal_type: "user", principal_id: "u1", role: "editor" },
            { principal_type: "group", principal_id: "g1", role: "reader" },
            { principal_type: "workspace", principal_id: "w1", role: "reader" },
            { principal_type: "user", principal_id: "u2", role: "owner" },
            { principal_type: "user", principal_id: "u3", role: "unknown" },
          ],
        },
      }),
    ).toEqual([
      { principal_type: "user", principal_id: "u1", role: "editor" },
      { principal_type: "group", principal_id: "g1", role: "reader" },
    ]);
  });

  it("应用授权链接只放行安全外链", () => {
    expect(pluginAppInstallURL({ install_url: "https://chatgpt.com/apps/x" })).toBe("https://chatgpt.com/apps/x");
    expect(pluginAppInstallURL({ install_url: "javascript:alert(1)" })).toBe("");
    expect(pluginAppInstallURL({})).toBe("");
  });
});
