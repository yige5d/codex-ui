import { describe, expect, it } from "vitest";
import {
  normalizeCodexPluginDetail,
  normalizeCodexPlugins,
  normalizeCodexPluginSearch,
  pluginComponentSummary,
  pluginDisplayName,
  pluginInstallBlockReason,
  pluginLongDescription,
  pluginMarketplaceName,
  pluginShortDescription,
  pluginSourceLabel,
  pluginVersion,
  safeExternalUrl,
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
});
