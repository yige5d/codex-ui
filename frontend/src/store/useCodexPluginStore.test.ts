import { beforeEach, describe, expect, it, vi } from "vitest";
import { resetCodexPluginStoreForTest, useCodexPluginStore } from "./useCodexPluginStore";
import type { CodexPluginDetail, CodexPluginsPayload } from "../transport/types";

const apiFetch = vi.fn();
vi.mock("../lib/runtime", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));

const plugin = {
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
  marketplace_name: "probe-market",
  marketplace_path: "/tmp/market/.agents/plugins/marketplace.json",
};

const PAYLOAD: CodexPluginsPayload = {
  marketplaces: [{ name: "probe-market", path: plugin.marketplace_path, display_name: "Probe", plugins: [plugin] }],
  installed: [],
  marketplace_load_errors: [],
  featured_plugin_ids: [],
  job: null,
};

const DETAIL: CodexPluginDetail = {
  marketplace_name: "probe-market",
  marketplace_path: plugin.marketplace_path,
  plugin,
  description: "detail",
  skills: [],
  hooks: [],
  apps: [],
  mcp_servers: [],
  scheduled_tasks: [],
};

beforeEach(() => {
  resetCodexPluginStoreForTest();
  apiFetch.mockReset();
});

describe("useCodexPluginStore", () => {
  it("load 支持普通与强制刷新，并归一化 job", async () => {
    apiFetch.mockResolvedValueOnce({
      ...PAYLOAD,
      job: { id: "j1", kind: "install", phase: "done", message: "ok", started_at: "2026-01-01T00:00:00Z" },
    });
    await useCodexPluginStore.getState().load(false);
    expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins");
    expect(useCodexPluginStore.getState().loaded).toBe(true);
    expect(useCodexPluginStore.getState().job?.phase).toBe("done");
    expect(useCodexPluginStore.getState().data.marketplaces[0].plugins[0].keywords).toEqual([]);

    apiFetch.mockResolvedValueOnce(PAYLOAD);
    await useCodexPluginStore.getState().reload();
    expect(apiFetch).toHaveBeenLastCalledWith("/api/codex/plugins?refresh=1");
  });

  it("load 失败写 error 且不标记 loaded", async () => {
    apiFetch.mockRejectedValueOnce(new Error("当前 Codex 版本不支持插件管理"));
    await useCodexPluginStore.getState().load(false);
    expect(useCodexPluginStore.getState().loaded).toBe(false);
    expect(useCodexPluginStore.getState().error).toContain("不支持插件管理");
    expect(useCodexPluginStore.getState().loading).toBe(false);
  });

  it("install 启动任务、轮询 job、结束后刷新列表", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins/install") {
        return Promise.resolve({
          job: { id: "j1", kind: "install", phase: "running", target: "sample", started_at: "2026-01-01T00:00:00Z" },
        });
      }
      if (path === "/api/codex/plugins/job") {
        return Promise.resolve({
          job: {
            id: "j1",
            kind: "install",
            phase: "done",
            message: "插件已安装",
            apps_needing_auth: [{ id: "a", name: "App" }],
            started_at: "2026-01-01T00:00:00Z",
          },
        });
      }
      if (path === "/api/codex/plugins") {
        return Promise.resolve({
          ...PAYLOAD,
          job: {
            id: "j1",
            kind: "install",
            phase: "done",
            message: "插件已安装",
            apps_needing_auth: [{ id: "a", name: "App" }],
            started_at: "2026-01-01T00:00:00Z",
          },
        });
      }
      return Promise.resolve({});
    });
    const ok = await useCodexPluginStore
      .getState()
      .install("sample", plugin.marketplace_path, undefined);
    expect(ok).toBe(true);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/install",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          plugin_name: "sample",
          marketplace_path: plugin.marketplace_path,
          remote_marketplace_name: "",
        }),
      }),
    );
    expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/job");
    expect(useCodexPluginStore.getState().job?.message).toBe("插件已安装");
    expect(useCodexPluginStore.getState().busy).toBe(false);
    expect(useCodexPluginStore.getState().loaded).toBe(true);
  });

  it("enabled/uninstall/marketplace 写入对应请求体", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins/job") {
        return Promise.resolve({
          job: { id: "j", kind: "x", phase: "done", started_at: "2026-01-01T00:00:00Z" },
        });
      }
      if (path === "/api/codex/plugins") return Promise.resolve(PAYLOAD);
      return Promise.resolve({ job: { id: "j", kind: "x", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    });
    await useCodexPluginStore.getState().setEnabled(plugin.id, false);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/enabled",
      expect.objectContaining({ body: JSON.stringify({ plugin_id: plugin.id, enabled: false }) }),
    );
    await useCodexPluginStore.getState().uninstall(plugin.id);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/uninstall",
      expect.objectContaining({ body: JSON.stringify({ plugin_id: plugin.id }) }),
    );
    await useCodexPluginStore.getState().marketplaceAdd("/tmp/m", "main", ["plugins/a"]);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({
        body: JSON.stringify({ action: "add", source: "/tmp/m", ref: "main", sparse_paths: ["plugins/a"] }),
      }),
    );
    await useCodexPluginStore.getState().marketplaceRemove("m");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({ body: JSON.stringify({ action: "remove", name: "m" }) }),
    );
    await useCodexPluginStore.getState().marketplaceUpgrade("m");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({ body: JSON.stringify({ action: "upgrade", name: "m" }) }),
    );
  });

  it("搜索防抖后发请求并支持游标追加", async () => {
    const page1 = { items: [{ plugin, marketplace_name: "probe-market", marketplace_path: plugin.marketplace_path }], next_cursor: "c2" };
    const page2 = { items: [{ plugin: { ...plugin, id: "two@probe-market", name: "two" }, marketplace_name: "probe-market" }] };
    apiFetch.mockImplementation((path: string) => {
      if (path.includes("cursor=c2")) return Promise.resolve(page2);
      return Promise.resolve(page1);
    });
    useCodexPluginStore.getState().setSearchQuery("sam");
    expect(useCodexPluginStore.getState().search.loading).toBe(true);
    await new Promise((r) => setTimeout(r, 300));
    expect(apiFetch).toHaveBeenCalledWith(expect.stringMatching(/^\/api\/codex\/plugins\/search\?q=sam&limit=20$/));
    expect(useCodexPluginStore.getState().search.items).toHaveLength(1);
    expect(useCodexPluginStore.getState().search.cursor).toBe("c2");

    await useCodexPluginStore.getState().loadMoreSearch();
    expect(apiFetch).toHaveBeenLastCalledWith(expect.stringContaining("cursor=c2"));
    expect(useCodexPluginStore.getState().search.items.map((i) => i.plugin.name)).toEqual(["sample", "two"]);
    // 清空查询立即复位，不发请求
    apiFetch.mockClear();
    useCodexPluginStore.getState().setSearchQuery("   ");
    expect(useCodexPluginStore.getState().search.items).toEqual([]);
    expect(apiFetch).not.toHaveBeenCalled();
  });

  it("openDetail 带上市场来源，closeDetail 清空状态", async () => {
    apiFetch.mockResolvedValueOnce(DETAIL);
    await useCodexPluginStore.getState().openDetail({
      pluginName: "sample",
      marketplacePath: plugin.marketplace_path,
    });
    expect(apiFetch).toHaveBeenCalledWith(
      expect.stringContaining("/api/codex/plugins/detail?"),
    );
    expect(apiFetch.mock.calls[0][0]).toContain("plugin=sample");
    expect(useCodexPluginStore.getState().detail?.plugin.id).toBe(plugin.id);
    useCodexPluginStore.getState().closeDetail();
    expect(useCodexPluginStore.getState().detail).toBeNull();
    expect(useCodexPluginStore.getState().detailTarget).toBeNull();
  });
});
